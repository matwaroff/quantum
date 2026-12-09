package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const captureNotes = "During capture, save one Markdown note for each previous item in handoff/ using the item ID as its filename. Record source paths and relationships among the items."

var adjacentWorkflows = []workflow{
	{"handoff", captureNotes + " During review, read the notes and use Git to inspect the inputs."},
	{"repomix", captureNotes + " During review, use the Repomix bundle in review_context and inspect the changes in Git."},
	{"code2prompt", captureNotes + " During review, use the code2prompt bundle in review_context and inspect the changes in Git."},
	{"qmd", captureNotes + " During review, use the QMD search results in review_context and inspect the changes in Git. Consult the notes if needed."},
	{"context-mode", captureNotes + " During review, use the Context Mode search results in review_context and inspect the changes in Git. Consult the notes if needed."},
	{"rtk", captureNotes + " During review, read the notes and use the RTK-filtered Git diff in review_context. An empty diff means the filter returned no changes."},
	workflows[len(workflows)-1],
}

type adjacentTools struct {
	node        string
	repomix     string
	code2prompt string
	qmd         string
	contextMode string
	rtk         string
}

func loadAdjacentTools(dir string) (adjacentTools, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return adjacentTools{}, err
	}
	modules := filepath.Join(dir, "node_modules")
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	tools := adjacentTools{
		node:        filepath.Join(modules, "node", "bin", "node"+suffix),
		repomix:     filepath.Join(modules, "repomix", "bin", "repomix.cjs"),
		code2prompt: filepath.Join(dir, "code2prompt"+suffix),
		qmd:         filepath.Join(modules, "@tobilu", "qmd", "bin", "qmd"),
		contextMode: filepath.Join(modules, "context-mode", "server.mjs"),
		rtk:         filepath.Join(dir, "rtk"+suffix),
	}
	for _, path := range []string{tools.node, tools.repomix, tools.code2prompt, tools.qmd, tools.contextMode, tools.rtk} {
		info, err := os.Stat(path)
		if err != nil {
			return adjacentTools{}, fmt.Errorf("locate adjacent benchmark tool: %w", err)
		}
		if !info.Mode().IsRegular() {
			return adjacentTools{}, fmt.Errorf("adjacent benchmark tool must be a file: %s", path)
		}
	}
	return tools, nil
}

func (tools adjacentTools) withReviewContext(run adapter) adapter {
	return func(ctx context.Context, dir string, req request) (response, error) {
		if req.Phase == "review" {
			switch req.Workflow {
			case "repomix", "code2prompt", "qmd", "context-mode", "rtk":
			default:
				return run(ctx, dir, req)
			}
			var err error
			req.ReviewContext, err = tools.reviewContext(ctx, dir, req)
			if err != nil {
				return response{}, fmt.Errorf("prepare %s context: %w", req.Workflow, err)
			}
			if len(req.ReviewContext) > 12*1024 {
				return response{}, fmt.Errorf("%s context exceeds the 12 KiB limit", req.Workflow)
			}
		}
		return run(ctx, dir, req)
	}
}

func (tools adjacentTools) reviewContext(ctx context.Context, dir string, req request) (string, error) {
	queries := make([]string, 0, len(req.Items))
	for _, item := range req.Items {
		queries = append(queries, item.ID)
	}
	switch req.Workflow {
	case "repomix":
		return adjacentOutput(ctx, dir, tools.node, tools.repomix, "handoff", "--style", "markdown", "--no-gitignore", "--include", "**/*.md", "--stdout", "--quiet")
	case "code2prompt":
		return adjacentOutput(ctx, dir, tools.code2prompt, "handoff", "--include", "*.md", "--quiet", "--output-file", "-")
	case "qmd":
		return tools.qmdSearch(ctx, dir, queries)
	case "context-mode":
		return tools.contextModeSearch(ctx, dir, queries)
	case "rtk":
		return adjacentOutput(ctx, dir, tools.rtk, "git", "diff", req.BeforeCommit, req.AfterCommit, "--", "inputs")
	default:
		return "", fmt.Errorf("unknown adjacent workflow %q", req.Workflow)
	}
}

func adjacentCommand(ctx context.Context, dir, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	state := filepath.Join(dir, ".benchmark-state")
	cmd.Env = append(cmd.Environ(),
		openRouterKey+"=",
		"XDG_CACHE_HOME="+filepath.Join(state, "cache"),
		"XDG_CONFIG_HOME="+filepath.Join(state, "config"),
		"XDG_DATA_HOME="+filepath.Join(state, "data"),
		"XDG_STATE_HOME="+filepath.Join(state, "state"),
		"CONTEXT_MODE_DATA_DIR="+filepath.Join(state, "context-mode"),
		"RTK_DB_PATH="+filepath.Join(state, "rtk.db"),
		"RTK_RECALL=0", "RTK_TELEMETRY_DISABLED=1",
	)
	return cmd
}

func adjacentOutput(ctx context.Context, dir, program string, args ...string) (string, error) {
	output, err := adjacentCommand(ctx, dir, program, args...).Output()
	if err != nil {
		return "", subprocessFailure(err, "", "")
	}
	return string(output), nil
}

func (tools adjacentTools) qmdSearch(ctx context.Context, dir string, queries []string) (string, error) {
	if _, err := adjacentOutput(ctx, dir, tools.node, tools.qmd, "collection", "add", filepath.Join(dir, "handoff"), "--name", "handoff"); err != nil {
		return "", err
	}
	type hit struct {
		File string `json:"file"`
		Body string `json:"body"`
	}
	var results []string
	seen := make(map[string]bool)
	for _, query := range queries {
		output, err := adjacentOutput(ctx, dir, tools.node, tools.qmd, "search", query, "-c", "handoff", "--json", "--full", "-n", "3")
		if err != nil {
			return "", err
		}
		var hits []hit
		if err := json.NewDecoder(strings.NewReader(output)).Decode(&hits); err != nil {
			return "", fmt.Errorf("decode QMD search results: %w", err)
		}
		for _, hit := range hits {
			if !seen[hit.File] {
				results = append(results, hit.File+"\n"+hit.Body)
				seen[hit.File] = true
			}
		}
	}
	return strings.Join(results, "\n\n"), nil
}
