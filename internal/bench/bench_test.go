package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"quantum/internal/gitevidence"
)

// The test binary can double as a subprocess adapter without model access.
func TestMain(m *testing.M) {
	if os.Getenv("QUANTUM_TEST_CODEX_HANDLES") == "1" {
		child := exec.Command("sh", "-c", "sleep 2")
		if runtime.GOOS == "windows" {
			child = exec.Command("powershell.exe", "-NoProfile", "-Command", "Start-Sleep -Seconds 2")
		}
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("codex completed")
		os.Exit(0)
	}
	if os.Getenv("QUANTUM_TEST_BENCH_ADAPTER") == "1" {
		var req request
		if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
			os.Exit(2)
		}
		if req.Phase == "capture" && req.Workflow == "quantum" && !req.hasCapturePreviews() {
			fmt.Fprintln(os.Stderr, "Quantum capture is missing its source previews")
			os.Exit(2)
		}
		result, err := smoke(context.Background(), ".", req)
		if err != nil {
			os.Exit(3)
		}
		tokens := int64(100)
		if req.Workflow == "quantum" {
			tokens = 75
		}
		result.Tokens = &tokens
		if err := json.NewEncoder(os.Stdout).Encode(struct {
			response
			Review []finding `json:"review"`
		}{result, append([]finding{}, result.Review...)}); err != nil {
			os.Exit(4)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCodexCommandReturnsWithInheritedOutputHandles(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path)
	cmd.Env = append(cmd.Environ(), "QUANTUM_TEST_CODEX_HANDLES=1")
	cmd.WaitDelay = 100 * time.Millisecond
	got, err := runAgentCommand(cmd, "fixture prompt")
	if err != nil || strings.TrimSpace(string(got)) != "codex completed" {
		t.Fatalf("got %q, %v, want completed Codex output", got, err)
	}
}

func TestExternalAdapterAndPairedMetrics(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for the subprocess integration test")
	}
	t.Setenv("QUANTUM_TEST_BENCH_ADAPTER", "1")
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var progress strings.Builder
	report, err := Run(context.Background(), Options{Runner: path, Repeat: 1, Timeout: time.Minute, Progress: &progress})
	if err != nil {
		t.Fatal(err)
	}
	if report.Mode != "external" || len(report.Trials) != 18 || len(report.Comparisons) != 5 {
		t.Fatalf("unexpected report dimensions: %s, %d trials, %d comparisons", report.Mode, len(report.Trials), len(report.Comparisons))
	}
	for _, group := range report.Summaries {
		if group.Passed != 3 || group.TruePositives != 4 || group.FalsePositives != 0 || group.CriticalMisses != 0 {
			t.Errorf("unexpected %s summary: %+v", group.Workflow, group)
		}
	}
	for _, comparison := range report.Comparisons {
		if comparison.Pairs != 3 || comparison.TokenPairs != 3 || comparison.MedianTokenSavings == nil || *comparison.MedianTokenSavings != 0.25 {
			t.Errorf("unexpected %s comparison: %+v", comparison.Baseline, comparison)
		}
	}
	for _, result := range report.Trials {
		if !slices.EqualFunc(result.Phases, []string{"capture", "review", "implement"},
			func(phase phaseResult, name string) bool { return phase.Phase == name }) {
			t.Errorf("unexpected phases for %s/%s: %+v", result.Scenario, result.Workflow, result.Phases)
		}
		if result.Workflow == "quantum" {
			warm := result.WarmCapture
			if warm == nil || warm.Usage == nil || warm.Usage.ModelSteps != 0 ||
				warm.Usage.CostUSD == nil || *warm.Usage.CostUSD != 0 || warm.ToolCalls == nil || *warm.ToolCalls != 0 {
				t.Errorf("expected model-free warm capture for %s: %+v", result.Scenario, warm)
			}
		} else if result.WarmCapture != nil {
			t.Errorf("unexpected warm capture for %s", result.Workflow)
		}
	}
	for _, want := range []string{"Benchmark started", "[18/18]", "capture started", "100 tokens", "18/18 passed", "100.0% recall"} {
		if !strings.Contains(progress.String(), want) {
			t.Errorf("missing %q in benchmark progress", want)
		}
	}
}

func TestTrialTimeoutProgress(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required to prepare the trial")
	}
	var output strings.Builder
	progress := benchmarkProgress{out: &output}
	run := func(ctx context.Context, _ string, _ request) (response, error) {
		<-ctx.Done()
		return response{}, ctx.Err()
	}
	result, err := runTrial(context.Background(), run, 20*time.Millisecond, fixtures()[0], workflows[0], 1, progress)
	if err != nil || result.Status != "timeout" {
		t.Fatalf("expected timed-out trial, got %q and %v", result.Status, err)
	}
	progress.trialDone(1, 1, result, 20*time.Millisecond)
	for _, want := range []string{"capture timed out", "file checks skipped", "context deadline exceeded"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("missing %q in timeout progress", want)
		}
	}
}

func TestReviewScoring(t *testing.T) {
	got := score([]trial{
		{Status: "passed", Expected: []string{"expiry", "rollout"}, Critical: []string{"rollout"},
			Review: []finding{{ID: "expiry"}, {ID: "expiry"}}},
		{Status: "timeout", Review: []finding{{ID: "unrelated"}}},
	})
	if got.TruePositives != 1 || got.FalsePositives != 1 || got.FalseNegatives != 1 || got.CriticalMisses != 1 ||
		got.TimedOut != 1 || got.PassRate != 0.5 || *got.Precision != 0.5 || *got.Recall != 0.5 {
		t.Fatal(got)
	}
	if empty := score([]trial{{Status: "passed"}}); empty.Precision != nil || empty.Recall != nil {
		t.Fatal("zero denominators must remain unscored")
	}
}

func TestMissingEvidenceLeavesDependentItemsUntracked(t *testing.T) {
	review, err := resolveQuantum(fixtures()[0], map[string][]string{
		"rollout": {"expiry"}, "cookies": {cookiePath},
	})
	if err != nil || len(review.ReviewPaths) != 0 || !slices.Equal(review.Untracked, []string{"expiry", "rollout"}) {
		t.Fatal(review, err)
	}
}

func TestCodexEventUsageAndReview(t *testing.T) {
	events := strings.Join([]string{
		`{"type":"item.completed","item":{"type":"command_execution"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"One moment."}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"{\"review\":[{\"id\":\"expiry\",\"reason\":\"store changed\"}],\"citations\":[]}"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":90,"cached_input_tokens":20,"output_tokens":10}}`,
	}, "\n")
	got, err := parseCodex([]byte(events), true)
	if err != nil || got.Tokens == nil || *got.Tokens != 100 || *got.ToolCalls != 1 ||
		len(got.Review) != 1 || got.Review[0].ID != "expiry" {
		t.Fatal(got, err)
	}
}

func TestCodexImplementationUsageWithPlainTextResponse(t *testing.T) {
	_, structured := agentPhaseInstructions(request{Phase: "implement"})
	if structured {
		t.Fatal("implementation should not request a structured response")
	}
	events := strings.Join([]string{
		`{"type":"item.completed","item":{"type":"command_execution"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"Updated both files and verified their contents."}}`,
		`{"type":"turn.completed","usage":{"input_tokens":90,"output_tokens":10}}`,
	}, "\n")
	got, err := parseCodex([]byte(events), structured)
	if err != nil || got.Tokens == nil || *got.Tokens != 100 || got.ToolCalls == nil || *got.ToolCalls != 1 {
		t.Fatal(got, err)
	}
}

func TestQuantumCapturePromptUsesOnlyInitialEvidence(t *testing.T) {
	req := request{
		Phase: "capture", Workflow: "quantum", Scenario: "store-removed",
		Task: sessionTask, Items: sessionItems,
		SourceCandidates: []gitevidence.Candidate{{Path: storePath, Preview: "redis"}},
	}
	payload, err := marshalAgentRequest(req)
	if err != nil || strings.Contains(string(payload), req.Scenario) || strings.Contains(string(payload), "task") ||
		!strings.Contains(string(payload), storePath) || !strings.Contains(string(payload), "redis") {
		t.Fatalf("unexpected capture payload: %s (%v)", payload, err)
	}
}

func TestOpenCodeUsageAndStructuredReview(t *testing.T) {
	events := strings.Join([]string{
		`{"type":"text","part":{"text":"Checking the fixture."}}`,
		`{"type":"tool_use","part":{"state":{"status":"completed"}}}`,
		`{"type":"step_finish","part":{"cost":0.001,"tokens":{"input":10,"output":5,"reasoning":2,"cache":{"read":20,"write":3}}}}`,
		`{"type":"step_finish","part":{"tokens":{"input":5,"output":3,"total":12}}}`,
		`{"type":"step_finish","part":{"cost":0}}`,
		`{"type":"text","part":{"text":"` + "```" + `json\n{\"review\":[{\"id\":\"expiry\",\"reason\":\"store changed\"}],\"citations\":[]}\n` + "```" + `"}}`,
	}, "\n")
	got, err := parseOpenCode([]byte(events), true)
	if err != nil || got.Tokens == nil || *got.Tokens != 52 || got.ToolCalls == nil || *got.ToolCalls != 1 ||
		len(got.Review) != 1 || got.Review[0].ID != "expiry" {
		t.Fatal(got, err)
	}
	usage := got.Usage
	if usage == nil || usage.ModelSteps != 3 || usage.PricedSteps != 2 || usage.CostUSD == nil || *usage.CostUSD != 0.001 ||
		usage.InputTokens != 15 || usage.OutputTokens != 8 || usage.ReasoningTokens != 2 ||
		usage.CacheReadTokens != 20 || usage.CacheWriteTokens != 3 {
		t.Fatalf("unexpected step accounting: %+v", usage)
	}
}

func TestFindCodexDesktopWithoutPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows desktop installation only")
	}
	t.Setenv("PATH", t.TempDir())
	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)
	binDir := filepath.Join(localAppData, "OpenAI", "Codex", "bin")
	oldPath := filepath.Join(binDir, "zzz-older", "codex.exe")
	newPath := filepath.Join(binDir, "aaa-newer", "codex.exe")
	for _, path := range []string{oldPath, newPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	older := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldPath, older, older); err != nil {
		t.Fatal(err)
	}
	got, err := findCodex()
	if err != nil || got != newPath {
		t.Fatalf("findCodex() = %q, %v, want %q", got, err, newPath)
	}
}

func TestLoadOpenRouterKey(t *testing.T) {
	t.Setenv(openRouterKey, "")
	path := filepath.Join(t.TempDir(), ".env")
	if _, err := loadOpenRouterKey(path); err == nil {
		t.Fatal("a missing key must stop the OpenRouter run")
	}
	content := "\ufeff# Local settings\r\nOTHER_KEY=ignored\r\nOPENROUTER_API_KEY=\"test-file-key\"\r\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if key, err := loadOpenRouterKey(path); err != nil || key != "test-file-key" {
		t.Fatalf("expected the key from the .env file, got error %v", err)
	}
	t.Setenv(openRouterKey, "test-env-key")
	if key, err := loadOpenRouterKey(path); err != nil || key != "test-env-key" {
		t.Fatalf("expected the shell key to take precedence, got error %v", err)
	}
}
