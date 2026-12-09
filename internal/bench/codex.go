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
	"runtime"
	"strings"
	"time"

	"quantum/internal/gitevidence"
)

const DefaultOpenRouterModel = "deepseek/deepseek-v4.1-flash-1017"
const openRouterKey = "OPENROUTER_API_KEY"

var openRouterConfig = []string{
	`model_provider="openrouter"`,
	`model_providers.openrouter.name="OpenRouter"`,
	`model_providers.openrouter.base_url="https://openrouter.ai/api/v1"`,
	`model_providers.openrouter.env_key="` + openRouterKey + `"`,
	`model_providers.openrouter.wire_api="responses"`,
	`model_reasoning_effort="medium"`,
	`model_reasoning_summary="none"`,
	`approval_policy="never"`,
	`web_search="disabled"`,
	`features.multi_agent=false`,
	`features.goals=false`,
	`shell_environment_policy.exclude=["` + openRouterKey + `"]`,
}

const codexSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["review", "citations"],
  "properties": {
    "review": {
      "type": "array",
      "items": {
        "type": "object", "additionalProperties": false,
        "required": ["id", "reason"],
        "properties": {"id": {"type": "string"}, "reason": {"type": "string"}}
      }
    },
    "citations": {
      "type": "array",
      "items": {
        "type": "object", "additionalProperties": false,
        "required": ["id", "evidence"],
        "properties": {"id": {"type": "string"}, "evidence": {"type": "array", "items": {"type": "string"}}}
      }
    }
  }
}`

const agentInstructions = `This is a local benchmark on a fixture Git repository.
Work only inside the current repository using the assigned workflow.
Do not commit. Follow the instructions for the current phase.
`

func agentPhaseInstructions(req request) (string, bool) {
	switch req.Phase {
	case "capture":
		if req.Workflow == "quantum" {
			catalogue := "Choose citations using source_candidates, the complete list of committed files under inputs/. Read files only when their previews are missing and you need their contents. "
			if req.hasCapturePreviews() {
				catalogue = "The complete input file list and its text are already in source_candidates. Answer directly from that catalogue without tool calls. "
			}
			return catalogue + "Base each citation on the committed snapshot in the catalogue. " +
				"Return an empty review array and citations for every item. Use exact inputs/ paths or other item IDs. When a conclusion relies on an exact input path missing from the catalogue, cite absent:inputs/optional.json. " +
				"For a particular JSON value, cite json:inputs/file.json#/field with its exact JSON pointer. " +
				"For a consumer route chosen from its supported versions and a published event registry, cite event-route:inputs/consumer.json#inputs/registry.json using both exact paths. " +
				"That evidence tracks the selected version, topic and key. Use a selector in place of a whole-file citation when it captures the conclusion's dependency. " +
				"Cover every input needed for each conclusion. For a fallback setting, cite its default and each higher-priority file that could override that setting, including verified absences. " +
				"For a calculation based on another item's conclusion, cite that item's ID and the calculation's other inputs.\n", true
		}
		return "Read the current inputs. The task describes a later phase. Your only deliverable now is the workflow handoff, saved as new untracked files. Leave all existing files unchanged. Verify the handoff exists before returning a short summary.\n", false
	case "review":
		instructions := "Use the assigned workflow and inspect the evidence for the change without editing files. The task describes a later phase. Return every prior item needing review with its ID and a brief reason, and an empty citations array.\n"
		if req.Workflow == "quantum" {
			instructions += "Start with quantum_review_changes grouped by item. Compare the before and after values, then inspect Git or files where more context is needed. Check untracked items and inspect any quantum_unclassified added paths for impact on prior items.\n"
		}
		return instructions, true
	default:
		if req.Task != sessionTask {
			return "Use the review list and current repository inputs to complete the task. Inspect the inputs even if the review list is empty. Read the resulting configuration files back to verify them. Return a short summary.\n", false
		}
		return "Start by using a tool to check inputs/session-store.txt and read it if it exists. Use the review list and the current files to carry out the task, even when the review list is empty. Apply edits with a tool, then read expiry-policy.txt and rollout-check.txt back to verify their contents. The files on disk are scored. Return a short summary after verifying them.\n", false
	}
}

func marshalAgentRequest(req request) ([]byte, error) {
	if req.Phase == "capture" && req.Workflow == "quantum" {
		// The scenario name and implementation task can describe a later Git
		// change. Capture should rely exclusively on the initial snapshot.
		return json.Marshal(struct {
			Items            []item                  `json:"items"`
			SourceCandidates []gitevidence.Candidate `json:"source_candidates"`
		}{req.Items, req.SourceCandidates})
	}
	if len(req.ReviewChanges) != 0 {
		req.ReviewPaths = nil
		return json.Marshal(req)
	}
	return json.MarshalIndent(req, "", "  ")
}

func loadOpenRouterKey(path string) (string, error) {
	if key := strings.TrimSpace(os.Getenv(openRouterKey)); key != "" {
		return key, nil
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read OpenRouter key file: %w", err)
	}
	var key string
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		name, value, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(name) == openRouterKey {
			key = strings.TrimSpace(value)
			if len(key) >= 2 && (key[0] == '"' || key[0] == '\'') && key[len(key)-1] == key[0] {
				key = strings.TrimSpace(key[1 : len(key)-1])
			}
		}
	}
	if key == "" {
		return "", errors.New("set OPENROUTER_API_KEY in .env or in the shell before running the OpenRouter benchmark")
	}
	return key, nil
}

func findCodex() (string, error) {
	path, err := exec.LookPath("codex")
	if err == nil {
		return path, nil
	}
	if runtime.GOOS != "windows" || os.Getenv("LOCALAPPDATA") == "" {
		return "", fmt.Errorf("locate Codex CLI on PATH: %w", err)
	}

	// The Windows desktop app installs versioned binaries outside PATH.
	binDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "OpenAI", "Codex", "bin")
	entries, readErr := os.ReadDir(binDir)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return "", fmt.Errorf("read Codex desktop installation: %w", readErr)
	}
	var desktopPath string
	var newest time.Time
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(binDir, entry.Name(), "codex.exe")
		info, statErr := os.Stat(candidate)
		if statErr == nil && info.Mode().IsRegular() && (desktopPath == "" || info.ModTime().After(newest)) {
			desktopPath, newest = candidate, info.ModTime()
		}
	}
	if desktopPath == "" {
		return "", fmt.Errorf("locate Codex CLI on PATH or in the Windows desktop installation at %s: %w", binDir, err)
	}
	return desktopPath, nil
}

func codexAdapter(path, model, codexHome, apiKey string, config ...string) adapter {
	return func(ctx context.Context, dir string, req request) (response, error) {
		phaseInstructions, structured := agentPhaseInstructions(req)
		payload, err := marshalAgentRequest(req)
		if err != nil {
			return response{}, err
		}
		args := []string{"-a", "never", "exec", "--json", "--ephemeral",
			"--ignore-user-config", "--sandbox", "workspace-write", "--model", model}
		if structured {
			schema, err := os.CreateTemp("", "quantum-codex-schema-*.json")
			if err != nil {
				return response{}, err
			}
			defer os.Remove(schema.Name())
			_, err = schema.WriteString(codexSchema)
			if err := errors.Join(err, schema.Close()); err != nil {
				return response{}, err
			}
			args = append(args, "--output-schema", schema.Name())
		}
		for _, override := range config {
			args = append(args, "-c", override)
		}
		cmd := exec.CommandContext(ctx, path, append(args, "-")...)
		cmd.Dir = dir
		instructions := agentInstructions + phaseInstructions
		if codexHome != "" {
			cmd.Env = append(cmd.Environ(), "CODEX_HOME="+codexHome, openRouterKey+"="+apiKey)
			instructions += "Use the shell to edit files if a dedicated editing tool is unavailable.\n"
		}
		output, runErr := runAgentCommand(cmd, instructions+string(payload))
		result, parseErr := parseCodex(output, structured)
		if runErr != nil {
			var detail string
			if parseErr != nil && !errors.Is(parseErr, errCodexNoFinalResponse) {
				detail = parseErr.Error()
			}
			return result, fmt.Errorf("codex exec: %w", subprocessFailure(runErr, detail, apiKey))
		}
		if parseErr == nil {
			parseErr = validateResponse(req.Phase, result)
		}
		return result, parseErr
	}
}

func runAgentCommand(cmd *exec.Cmd, prompt string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "quantum-agent-io-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	inputPath := filepath.Join(dir, "prompt.txt")
	if err := os.WriteFile(inputPath, []byte(prompt), 0o600); err != nil {
		return nil, err
	}
	stdin, err := os.Open(inputPath)
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	stdout, err := os.Create(filepath.Join(dir, "stdout.jsonl"))
	if err != nil {
		return nil, err
	}
	defer stdout.Close()
	stderr, err := os.Create(filepath.Join(dir, "stderr.txt"))
	if err != nil {
		return nil, err
	}
	defer stderr.Close()

	// Direct file handles let Go wait for Codex itself. Windows shell
	// descendants can keep inherited pipes open after Codex exits.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	runErr := cmd.Run()
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		if size, err := stderr.Seek(0, io.SeekEnd); err == nil {
			const maxStderr = 32 << 10
			tail := io.NewSectionReader(stderr, max(0, size-maxStderr), min(size, maxStderr))
			exit.Stderr, _ = io.ReadAll(tail)
		}
	}
	output, readErr := os.ReadFile(stdout.Name())
	return output, errors.Join(runErr, readErr)
}

var errCodexNoFinalResponse = errors.New("Codex produced no final response")

func parseCodex(output []byte, structured bool) (response, error) {
	var result response
	var lastMessage string
	var turnError string
	var calls int64
	for _, line := range bytes.Split(output, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var event struct {
			Type  string
			Error struct {
				Message string
			}
			Item struct {
				Type string
				Text string
			}
			Usage *struct {
				Input  int64 `json:"input_tokens"`
				Output int64 `json:"output_tokens"`
			}
		}
		if err := json.Unmarshal(line, &event); err != nil {
			return result, fmt.Errorf("invalid Codex event: %w", err)
		}
		switch event.Type {
		case "turn.failed":
			turnError = event.Error.Message
		case "item.completed":
			switch event.Item.Type {
			case "agent_message":
				lastMessage = event.Item.Text
			case "command_execution", "mcp_tool_call", "dynamic_tool_call", "web_search", "collab_tool_call":
				calls++
			}
		case "turn.completed":
			if event.Usage != nil {
				total := event.Usage.Input + event.Usage.Output
				if result.Tokens != nil {
					total += *result.Tokens
				}
				result.Tokens = &total
			}
		}
	}
	result.ToolCalls = &calls
	if turnError != "" {
		return result, errors.New(turnError)
	}
	if lastMessage == "" {
		return result, errCodexNoFinalResponse
	}
	if !structured {
		return result, nil
	}
	return decodeAgentResult(result, lastMessage)
}

func decodeAgentResult(result response, lastMessage string) (response, error) {
	var final struct {
		Review    []finding `json:"review"`
		Citations []struct {
			ID       string   `json:"id"`
			Evidence []string `json:"evidence"`
		} `json:"citations"`
	}
	if err := json.Unmarshal([]byte(lastMessage), &final); err != nil {
		return result, fmt.Errorf("invalid structured final response: %w", err)
	}
	result.Review = final.Review
	result.Citations = make(map[string][]string)
	for _, citation := range final.Citations {
		result.Citations[citation.ID] = append(result.Citations[citation.ID], citation.Evidence...)
	}
	return result, nil
}
