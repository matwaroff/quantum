// Package bench runs paired evaluations against isolated fixture repositories.
package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"time"

	"quantum/internal/gitevidence"
	"quantum/internal/store"
)

type finding struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type request struct {
	Version      int    `json:"version"`
	Scenario     string `json:"scenario"`
	Workflow     string `json:"workflow"`
	Repetition   int    `json:"repetition"`
	Phase        string `json:"phase"`
	Instructions string `json:"workflow_instructions"`
	Task         string `json:"task"`
	Items        []item `json:"items"`
	BeforeCommit string `json:"before_commit"`
	AfterCommit  string `json:"after_commit,omitempty"`
	quantumReview
	Review           []finding               `json:"review,omitempty"`
	ReviewContext    string                  `json:"review_context,omitempty"`
	SourceCandidates []gitevidence.Candidate `json:"source_candidates,omitempty"`
	writable         []string
	protected        []string
}

type response struct {
	Citations map[string][]string `json:"citations,omitempty"`
	Review    []finding           `json:"review,omitempty"`
	Tokens    *int64              `json:"tokens,omitempty"`
	ToolCalls *int64              `json:"tool_calls,omitempty"`
	Usage     *phaseUsage         `json:"-"`
}

func (req request) hasCapturePreviews() bool {
	return req.Phase == "capture" && req.Workflow == "quantum" && len(req.SourceCandidates) != 0 &&
		!slices.ContainsFunc(req.SourceCandidates, func(source gitevidence.Candidate) bool { return source.Preview == "" })
}

type phaseUsage struct {
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	ReasoningTokens  int64    `json:"reasoning_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	ModelSteps       int      `json:"model_steps"`
	PricedSteps      int      `json:"priced_steps"`
	CostUSD          *float64 `json:"cost_usd,omitempty"`
}

type phaseResult struct {
	Phase     string      `json:"phase"`
	ElapsedMS float64     `json:"elapsed_ms"`
	Tokens    *int64      `json:"tokens"`
	ToolCalls *int64      `json:"tool_calls"`
	Usage     *phaseUsage `json:"usage,omitempty"`
}

type trial struct {
	Scenario     string        `json:"scenario"`
	Workflow     string        `json:"workflow"`
	Repetition   int           `json:"repetition"`
	BeforeCommit string        `json:"before_commit"`
	AfterCommit  string        `json:"after_commit,omitempty"`
	Status       string        `json:"status"`
	ElapsedMS    float64       `json:"elapsed_ms"`
	Error        string        `json:"error,omitempty"`
	Phases       []phaseResult `json:"phases"`
	WarmCapture  *phaseResult  `json:"warm_capture,omitempty"`
	Review       []finding     `json:"review"`
	Expected     []string      `json:"expected_review_ids"`
	Critical     []string      `json:"critical_review_ids"`
	quantumReview
	Checks []checkResult `json:"checks"`
}

type checkResult struct {
	Path     string `json:"path"`
	Passed   bool   `json:"passed"`
	Critical bool   `json:"critical"`
}

type Report struct {
	Version     int          `json:"version"`
	Mode        string       `json:"mode"`
	Suite       string       `json:"suite,omitempty"`
	ScenarioSet string       `json:"scenario_set,omitempty"`
	Model       string       `json:"model,omitempty"`
	Repetitions int          `json:"repetitions"`
	Timeout     string       `json:"trial_timeout"`
	Trials      []trial      `json:"trials"`
	Summaries   []summary    `json:"summaries"`
	Comparisons []comparison `json:"comparisons"`
}

type adapter func(context.Context, string, request) (response, error)

type Options struct {
	Runner          string
	CodexModel      string
	OpenRouterModel string
	OpenCode        string
	AdjacentTools   string
	ScenarioSet     string
	Workflow        string
	AllWorkflows    bool
	Repeat          int
	Timeout         time.Duration
	Progress        io.Writer
}

// Run uses the chosen adapter for each phase. Empty adapter settings select a
// deterministic smoke runner that exercises the harness without model calls.
func Run(ctx context.Context, options Options) (Report, error) {
	scenarios, err := selectScenarios(options.ScenarioSet)
	if err != nil {
		return Report{}, err
	}
	if options.AllWorkflows && options.AdjacentTools == "" {
		return Report{}, errors.New("-all-workflows requires -adjacent-tools")
	}
	if options.Runner != "" && (options.CodexModel != "" || options.OpenRouterModel != "" || options.OpenCode != "") ||
		options.CodexModel != "" && (options.OpenRouterModel != "" || options.OpenCode != "") {
		return Report{}, errors.New("choose one of -runner, -codex-model, -openrouter, or -opencode")
	}
	if options.OpenCode != "" && options.OpenRouterModel == "" {
		options.OpenRouterModel = DefaultOpenRouterModel
	}
	var apiKey string
	if options.OpenRouterModel != "" {
		key, err := loadOpenRouterKey(".env")
		if err != nil {
			return Report{}, err
		}
		apiKey = key
	}
	report := Report{Version: 1, Mode: "smoke", Repetitions: options.Repeat, Timeout: options.Timeout.String()}
	if options.ScenarioSet == "stress" || options.ScenarioSet == "all" {
		report.ScenarioSet = options.ScenarioSet
	}
	run := smoke
	if options.Runner != "" {
		path, err := exec.LookPath(options.Runner)
		if err != nil {
			return Report{}, err
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return Report{}, err
		}
		report.Mode = "external"
		run = processAdapter(path)
	}
	if options.OpenCode != "" {
		path, err := exec.LookPath(options.OpenCode)
		if err != nil {
			return Report{}, fmt.Errorf("locate OpenCode CLI: %w", err)
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return Report{}, err
		}
		home, err := os.MkdirTemp("", "quantum-opencode-")
		if err != nil {
			return Report{}, err
		}
		defer os.RemoveAll(home)
		report.Mode, report.Model = "opencode", options.OpenRouterModel
		run = openCodeAdapter(path, report.Model, home, apiKey)
	} else if options.CodexModel != "" || options.OpenRouterModel != "" {
		path, err := findCodex()
		if err != nil {
			return Report{}, err
		}
		report.Mode, report.Model = "codex", options.CodexModel
		var config []string
		var codexHome string
		if options.OpenRouterModel != "" {
			// Use a fresh Codex home so user integrations and authentication
			// stay outside the fixture sessions sent through OpenRouter.
			home, err := os.MkdirTemp("", "quantum-openrouter-")
			if err != nil {
				return Report{}, err
			}
			defer os.RemoveAll(home)
			codexHome = home
			config = slices.Clone(openRouterConfig)
			if runtime.GOOS == "windows" {
				// The temporary home has no provisioned elevated sandbox.
				config = append(config, `windows.sandbox="unelevated"`)
			}
			report.Mode, report.Model = "openrouter", options.OpenRouterModel
		}
		run = codexAdapter(path, report.Model, codexHome, apiKey, config...)
	}
	if _, err := exec.LookPath("git"); err != nil {
		return Report{}, fmt.Errorf("benchmark requires Git: %w", err)
	}
	selected := workflows
	if options.AdjacentTools != "" {
		if report.Mode != "opencode" {
			return Report{}, errors.New("-adjacent-tools requires -opencode")
		}
		tools, err := loadAdjacentTools(options.AdjacentTools)
		if err != nil {
			return Report{}, err
		}
		selected, run, report.Suite = adjacentWorkflows, tools.withReviewContext(run), "adjacent"
		if options.AllWorkflows {
			selected = slices.Clone(adjacentWorkflows)
			for _, w := range workflows {
				if !slices.ContainsFunc(selected, func(other workflow) bool { return other.id == w.id }) {
					selected = append(selected, w)
				}
			}
			report.Suite = "all"
		}
	}
	if options.Workflow != "" {
		index := slices.IndexFunc(selected, func(w workflow) bool { return w.id == options.Workflow })
		if index < 0 {
			return Report{}, fmt.Errorf("workflow %q is unavailable in the selected suite", options.Workflow)
		}
		selected = []workflow{selected[index]}
	}
	total := len(scenarios) * len(selected) * options.Repeat
	progress := benchmarkProgress{out: options.Progress}
	started := time.Now()
	mode := report.Mode
	if report.Model != "" {
		mode += " · " + report.Model
	}
	progress.log("Benchmark started · %s · %d trials · %s timeout per trial\n", mode, total, options.Timeout)
	for scenarioIndex, fixture := range scenarios {
		for repetition := 1; repetition <= options.Repeat; repetition++ {
			for i := range selected {
				if err := ctx.Err(); err != nil {
					return Report{}, err
				}
				// Rotate order to distribute first-run effects across workflows.
				workflow := selected[(i+scenarioIndex+repetition-1)%len(selected)]
				index := len(report.Trials) + 1
				progress.log("[%d/%d] %s / %s (repetition %d/%d)\n", index, total,
					fixture.id, workflow.id, repetition, options.Repeat)
				trialStart := time.Now()
				result, err := runTrial(ctx, run, options.Timeout, fixture, workflow, repetition, progress)
				if err != nil {
					return Report{}, fmt.Errorf("%s/%s: %w", fixture.id, workflow.id, err)
				}
				trialElapsed := time.Since(trialStart)
				result.ElapsedMS = float64(trialElapsed) / float64(time.Millisecond)
				progress.trialDone(index, total, result, trialElapsed)
				report.Trials = append(report.Trials, result)
			}
		}
	}
	report.Summaries, report.Comparisons = summarize(report.Trials, selected, report.Mode != "smoke")
	progress.summary(report, time.Since(started))
	return report, nil
}

func runTrial(ctx context.Context, run adapter, timeout time.Duration, fixture scenario, workflow workflow, repetition int, progress benchmarkProgress) (trial, error) {
	dir, err := os.MkdirTemp("", "quantum-bench-")
	if err != nil {
		return trial{}, err
	}
	defer os.RemoveAll(dir)
	if _, err := git(ctx, dir, "init", "-q", "--template="); err != nil {
		return trial{}, err
	}
	for path, content := range fixture.before {
		if err := write(dir, path, content); err != nil {
			return trial{}, err
		}
	}
	for path, content := range fixture.outputs {
		if err := write(dir, path, content); err != nil {
			return trial{}, err
		}
	}
	if _, err := git(ctx, dir, "add", "-f", "--", "."); err != nil {
		return trial{}, err
	}
	before, err := commit(ctx, dir, "initial snapshot")
	if err != nil {
		return trial{}, err
	}

	req := request{Version: 1, Scenario: fixture.id, Workflow: workflow.id, Repetition: repetition,
		Instructions: workflow.instructions, Task: fixture.task, Items: fixture.items, BeforeCommit: before,
		writable: fixture.writable}
	for path := range fixture.outputs {
		req.protected = append(req.protected, path)
	}
	slices.Sort(req.protected)
	result := trial{Scenario: fixture.id, Workflow: workflow.id, Repetition: repetition, BeforeCommit: before, Status: "failed"}
	for id, critical := range fixture.labels {
		result.Expected = append(result.Expected, id)
		if critical {
			result.Critical = append(result.Critical, id)
		}
	}
	slices.Sort(result.Expected)
	slices.Sort(result.Critical)

	budget, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline, _ := budget.Deadline()
	db := filepath.Join(dir, ".git", "quantum.db")
	var cold store.GitCapture
	runPhase := func() (response, error) {
		if req.Phase != "capture" {
			return run(budget, dir, req)
		}
		var snapshot gitevidence.Snapshot
		if workflow.id == "quantum" {
			var err error
			snapshot, err = gitevidence.Open(budget, dir, before)
			if err != nil {
				return response{}, err
			}
			req.SourceCandidates, err = snapshot.Candidates(budget, "inputs")
			if err != nil {
				return response{}, err
			}
			defer func() { req.SourceCandidates = nil }()
		}
		answer, err := run(budget, dir, req)
		if err != nil {
			return answer, err
		}
		if err := unchanged(budget, dir, before); err != nil {
			return answer, err
		}
		if workflow.id == "quantum" {
			cold, err = store.CaptureGit(budget, db, fixture.id, snapshot, captureItems(fixture.items, answer.Citations))
		}
		return answer, err
	}
	invoke := func(phase string, started time.Time) (response, error) {
		req.Phase = phase
		stopHeartbeat := progress.phaseStarted(phase, started, deadline)
		answer, err := runPhase()
		stopHeartbeat()
		if budgetErr := budget.Err(); budgetErr != nil {
			err = budgetErr
		}
		metrics := phaseResult{
			Phase: phase, ElapsedMS: float64(time.Since(started)) / float64(time.Millisecond),
			Tokens: answer.Tokens, ToolCalls: answer.ToolCalls, Usage: answer.Usage,
		}
		result.Phases = append(result.Phases, metrics)
		progress.phaseDone(metrics, err)
		return answer, err
	}
	fail := func(phase string, err error) (trial, error) {
		if ctx.Err() != nil {
			return trial{}, ctx.Err()
		}
		if errors.Is(budget.Err(), context.DeadlineExceeded) {
			result.Status = "timeout"
		}
		result.Error = phase + ": " + err.Error()
		return result, nil
	}
	if _, err := invoke("capture", time.Now()); err != nil {
		return fail("capture", err)
	}
	if workflow.id == "quantum" {
		started := time.Now()
		snapshot, err := gitevidence.Open(budget, dir, before)
		if err != nil {
			return fail("warm capture", err)
		}
		warm, err := store.CaptureGit(budget, db, fixture.id, snapshot, nil)
		result.WarmCapture = &phaseResult{
			Phase: "warm_capture", ElapsedMS: float64(time.Since(started)) / float64(time.Millisecond),
			Tokens: new(int64), ToolCalls: new(int64), Usage: &phaseUsage{CostUSD: new(float64)},
		}
		if err != nil {
			return fail("warm capture", err)
		}
		if !reflect.DeepEqual(cold, warm) {
			return fail("warm capture", errors.New("repeated capture changed the recorded resolution"))
		}
	}

	// Stage only fixture inputs. Capture may have left unrelated untracked notes.
	stage := []string{"add", "-f", "-A", "--"}
	for path, content := range fixture.after {
		if err := write(dir, path, content); err != nil {
			return trial{}, err
		}
		stage = append(stage, path)
	}
	for path := range fixture.before {
		if _, exists := fixture.after[path]; !exists {
			if err := os.Remove(filepath.Join(dir, path)); err != nil {
				return trial{}, err
			}
			stage = append(stage, path)
		}
	}
	if _, err := git(ctx, dir, stage...); err != nil {
		return trial{}, err
	}
	after, err := commit(ctx, dir, "repository update")
	if err != nil {
		return trial{}, err
	}
	req.AfterCommit, result.AfterCommit = after, after
	reviewStart := time.Now()
	if workflow.id == "quantum" {
		snapshot, err := gitevidence.Open(budget, dir, after)
		if err != nil {
			return fail("quantum", err)
		}
		refreshed, err := store.CaptureGit(budget, db, fixture.id, snapshot, nil)
		if err != nil {
			return fail("quantum", err)
		}
		req.quantumReview = reviewFromCapture(refreshed, fixture.items)
		result.quantumReview = req.quantumReview
	}
	reviewed, err := invoke("review", reviewStart)
	if err != nil {
		return fail("review", err)
	}
	if err := unchanged(budget, dir, after); err != nil {
		return fail("review", err)
	}
	result.Review, req.Review = reviewed.Review, reviewed.Review
	req.quantumReview = quantumReview{}
	if _, err := invoke("implement", time.Now()); err != nil {
		return fail("implement", err)
	}
	result.Status = "passed"
	for _, check := range fixture.checks {
		data, err := os.ReadFile(filepath.Join(dir, check.path))
		passed := err == nil && matchesCheck(check, data)
		result.Checks = append(result.Checks, checkResult{check.path, passed, check.critical})
		if !passed {
			result.Status = "failed"
		}
	}
	return result, nil
}

func processAdapter(path string) adapter {
	return func(ctx context.Context, dir string, req request) (response, error) {
		payload, err := json.Marshal(req)
		if err != nil {
			return response{}, err
		}
		cmd := exec.CommandContext(ctx, path)
		cmd.Dir, cmd.Stdin = dir, bytes.NewReader(payload)
		cmd.WaitDelay = 2 * time.Second
		output, runErr := cmd.Output()
		if runErr != nil {
			runErr = subprocessFailure(runErr, "", os.Getenv(openRouterKey))
		}
		var result *response
		if err := json.Unmarshal(output, &result); err != nil {
			if runErr != nil {
				return response{}, runErr
			}
			return response{}, fmt.Errorf("adapter response must be a JSON object: %w", err)
		}
		if result == nil {
			return response{}, errors.New("adapter response must be a JSON object")
		}
		if runErr == nil {
			runErr = validateResponse(req.Phase, *result)
		}
		return *result, runErr
	}
}

func subprocessFailure(err error, detail, key string) error {
	if detail == "" {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			detail = strings.TrimSpace(string(exit.Stderr))
		}
	}
	if detail == "" {
		return err
	}
	if key != "" {
		detail = strings.ReplaceAll(detail, key, "[redacted]")
	}
	return fmt.Errorf("%w: %s", err, detail)
}

func validateResponse(phase string, result response) error {
	if (result.Tokens != nil && *result.Tokens < 0) || (result.ToolCalls != nil && *result.ToolCalls < 0) {
		return errors.New("adapter usage counters must be nonnegative")
	}
	if phase == "review" && result.Review == nil {
		return errors.New("review response requires an array, even when empty")
	}
	for _, finding := range result.Review {
		if strings.TrimSpace(finding.ID) == "" || strings.TrimSpace(finding.Reason) == "" {
			return errors.New("review entries require an ID and a reason")
		}
	}
	return nil
}

func unchanged(ctx context.Context, dir, expectedCommit string) error {
	head, err := git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head != expectedCommit {
		return errors.New("Git HEAD changed before the implement phase")
	}
	status, err := git(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err == nil && status != "" {
		return errors.New("tracked files changed before the implement phase")
	}
	return err
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	config := []string{"-c", "core.autocrlf=false", "-c", "core.hooksPath=.git/disabled-hooks",
		"-c", "user.name=Quantum Benchmark", "-c", "user.email=bench@quantum.invalid"}
	cmd := exec.CommandContext(ctx, "git", append(config, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2020-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", args[0], err, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output)), nil
}

func commit(ctx context.Context, dir, message string) (string, error) {
	if _, err := git(ctx, dir, "commit", "-q", "--no-gpg-sign", "-m", message); err != nil {
		return "", err
	}
	return git(ctx, dir, "rev-parse", "HEAD")
}

func write(dir, path, content string) error {
	target := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, []byte(content), 0o644)
}
