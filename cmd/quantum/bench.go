package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"time"

	benchmark "quantum/internal/bench"
)

func bench(args []string, out, diagnostics io.Writer) error {
	flags := flag.NewFlagSet("quantum bench", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	runner := flags.String("runner", "", "adapter executable (default: deterministic smoke runner)")
	model := flags.String("codex-model", "", "use the installed Codex CLI with this model (uses model quota)")
	openRouter := flags.Bool("openrouter", false, "run Codex CLI through OpenRouter (uses API credits)")
	openCode := flags.String("opencode", "", "run OpenCode through OpenRouter using this executable (uses API credits)")
	openRouterModel := flags.String("openrouter-model", "", "run through OpenRouter with this model ID (default: "+benchmark.DefaultOpenRouterModel+")")
	adjacentTools := flags.String("adjacent-tools", "", "run the adjacent-project suite using the tools installed in this directory")
	scenarioSet := flags.String("scenarios", "starter", "fixture set: starter, stress, or all")
	workflow := flags.String("workflow", "", "run only this workflow")
	allWorkflows := flags.Bool("all-workflows", false, "include all conventional and adjacent workflows (requires -adjacent-tools)")
	repeat := flags.Int("repeat", 1, "repetitions per scenario and workflow")
	timeout := flags.Duration("timeout", 5*time.Minute, "time budget for each two-session trial")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *repeat < 1 || *timeout <= 0 {
		return errors.New("bench requires a positive repeat count and timeout, with no positional arguments")
	}
	if *openRouter && *openCode != "" {
		return errors.New("choose either -openrouter or -opencode")
	}
	if (*openRouter || *openCode != "") && *openRouterModel == "" {
		*openRouterModel = benchmark.DefaultOpenRouterModel
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	report, err := benchmark.Run(ctx, benchmark.Options{
		Runner: *runner, CodexModel: *model, OpenRouterModel: *openRouterModel, OpenCode: *openCode,
		AdjacentTools: *adjacentTools, ScenarioSet: *scenarioSet, Workflow: *workflow, AllWorkflows: *allWorkflows,
		Repeat: *repeat, Timeout: *timeout, Progress: diagnostics,
	})
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
