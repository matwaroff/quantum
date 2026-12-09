package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const openCodeJSONAnswer = `Return only one JSON object as the final answer, with these fields:
{"review":[{"id":"item id","reason":"brief reason"}],"citations":[{"id":"item id","evidence":["path or item id"]}]}
Use an empty array for fields that do not apply.
`

func openCodeAdapter(path, model, home, apiKey string) adapter {
	return func(ctx context.Context, dir string, req request) (response, error) {
		configHome := filepath.Join(home, "config")
		configDir := filepath.Join(configHome, "opencode")
		if err := os.MkdirAll(configDir, 0o700); err != nil {
			return response{}, err
		}
		if err := os.WriteFile(filepath.Join(configDir, "opencode.json"), openCodeConfig(req), 0o600); err != nil {
			return response{}, err
		}

		payload, err := marshalAgentRequest(req)
		if err != nil {
			return response{}, err
		}
		phaseInstructions, structured := agentPhaseInstructions(req)
		prompt := agentInstructions + phaseInstructions
		if req.Phase == "review" && req.Workflow != "rtk" {
			prompt += fmt.Sprintf("To inspect Git changes, use exactly: git diff %s %s -- inputs\n", req.BeforeCommit, req.AfterCommit)
		}
		if structured {
			prompt += openCodeJSONAnswer
		}
		cmd := exec.CommandContext(ctx, path, "run", "--standalone", "--archived", "--format", "json",
			"--model", "openrouter/"+model, prompt+string(payload))
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(),
			openRouterKey+"="+apiKey,
			"XDG_CONFIG_HOME="+configHome,
			"XDG_DATA_HOME="+filepath.Join(home, "data"),
			"XDG_CACHE_HOME="+filepath.Join(home, "cache"),
			"XDG_STATE_HOME="+filepath.Join(home, "state"),
		)
		output, runErr := runAgentCommand(cmd, "")
		result, parseErr := parseOpenCode(output, structured)
		if runErr != nil {
			var detail string
			if parseErr != nil && !errors.Is(parseErr, errOpenCodeNoResult) {
				detail = parseErr.Error()
			}
			return result, fmt.Errorf("opencode run: %w", subprocessFailure(runErr, detail, apiKey))
		}
		if parseErr != nil {
			return result, errors.New(strings.ReplaceAll(parseErr.Error(), apiKey, "[redacted]"))
		}
		return result, validateResponse(req.Phase, result)
	}
}

func openCodeConfig(req request) []byte {
	type rule struct {
		Action   string `json:"action"`
		Resource string `json:"resource"`
		Effect   string `json:"effect"`
	}
	rules := []rule{
		{"*", "*", "deny"},
	}
	if !req.hasCapturePreviews() {
		rules = append(rules,
			rule{"read", "*", "allow"},
			rule{"read", ".git", "deny"},
			rule{"read", ".git/*", "deny"},
			rule{"glob", "*", "allow"},
			rule{"grep", "*", "allow"},
		)
	}
	switch req.Phase {
	case "capture":
		if req.Workflow != "quantum" {
			rules = append(rules, rule{"edit", "*", "allow"},
				rule{"edit", ".git/*", "deny"}, rule{"edit", "inputs/*", "deny"})
			for _, path := range req.protected {
				rules = append(rules, rule{"edit", path, "deny"})
			}
		}
	case "review":
		if req.Workflow != "rtk" {
			rules = append(rules, rule{"shell", "git diff " + req.BeforeCommit + " " + req.AfterCommit + " -- inputs", "allow"})
		}
	case "implement":
		for _, path := range req.writable {
			rules = append(rules, rule{"edit", path, "allow"})
		}
	}
	config, _ := json.Marshal(struct {
		Permissions []rule `json:"permissions"`
	}{rules})
	return config
}

var errOpenCodeNoResult = errors.New("OpenCode produced no final response")

func parseOpenCode(output []byte, structured bool) (response, error) {
	var result response
	var lastText, sessionError string
	var calls int64
	for _, line := range bytes.Split(output, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var event struct {
			Type  string
			Error struct {
				Name string
				Data struct {
					Message string
				}
			}
			Part struct {
				Text   string
				Cost   *float64
				Tokens *struct {
					Total     *int64
					Input     int64
					Output    int64
					Reasoning int64
					Cache     struct {
						Read  int64
						Write int64
					}
				}
				State struct {
					Status string
				}
			}
		}
		if err := json.Unmarshal(line, &event); err != nil {
			return result, fmt.Errorf("invalid OpenCode event: %w", err)
		}
		switch event.Type {
		case "error":
			sessionError = event.Error.Data.Message
			if sessionError == "" {
				sessionError = "OpenCode session error: " + event.Error.Name
			}
		case "text":
			if text := strings.TrimSpace(event.Part.Text); text != "" {
				lastText = text
			}
		case "tool_use":
			if event.Part.State.Status == "completed" || event.Part.State.Status == "error" {
				calls++
			}
		case "step_finish":
			if result.Usage == nil {
				result.Usage = &phaseUsage{}
			}
			phase := result.Usage
			phase.ModelSteps++
			if cost := event.Part.Cost; cost != nil && *cost >= 0 {
				phase.PricedSteps++
				if phase.CostUSD == nil {
					phase.CostUSD = new(float64)
				}
				*phase.CostUSD += *cost
			}
			if usage := event.Part.Tokens; usage != nil {
				phase.InputTokens += usage.Input
				phase.OutputTokens += usage.Output
				phase.ReasoningTokens += usage.Reasoning
				phase.CacheReadTokens += usage.Cache.Read
				phase.CacheWriteTokens += usage.Cache.Write
				total := usage.Input + usage.Cache.Read + usage.Cache.Write + usage.Output + usage.Reasoning
				if usage.Total != nil {
					total = *usage.Total
				}
				if result.Tokens == nil {
					result.Tokens = new(int64)
				}
				*result.Tokens += total
			}
		}
	}
	result.ToolCalls = &calls
	if sessionError != "" {
		return result, errors.New(sessionError)
	}
	if lastText == "" {
		return result, errOpenCodeNoResult
	}
	if !structured {
		return result, nil
	}
	if strings.HasPrefix(lastText, "```") && strings.HasSuffix(lastText, "```") {
		_, body, ok := strings.Cut(lastText, "\n")
		if ok {
			lastText = strings.TrimSpace(strings.TrimSuffix(body, "```"))
		}
	}
	return decodeAgentResult(result, lastText)
}
