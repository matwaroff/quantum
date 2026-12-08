package bench

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

const heartbeatInterval = 15 * time.Second

type benchmarkProgress struct {
	out io.Writer
}

func (p benchmarkProgress) log(format string, args ...any) {
	if p.out != nil {
		fmt.Fprintf(p.out, format, args...)
	}
}

// Stop the heartbeat before writing subsequent progress to the same writer.
func (p benchmarkProgress) phaseStarted(phase string, started, deadline time.Time) func() {
	if p.out == nil {
		return func() {}
	}
	p.log("  %s started\n", phase)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				p.log("  %s still running · %s elapsed · %s left in trial\n",
					phase, now.Sub(started).Round(time.Second), max(0, deadline.Sub(now)).Round(time.Second))
			}
		}
	}()
	return func() {
		close(stop)
		<-stopped
	}
}

func (p benchmarkProgress) phaseDone(phase phaseResult, err error) {
	status := "completed"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		status = "timed out"
	case errors.Is(err, context.Canceled):
		status = "canceled"
	case err != nil:
		status = "failed"
	}
	elapsed := time.Duration(phase.ElapsedMS * float64(time.Millisecond))
	p.log("  %s %s in %s · %s tokens · %s tool calls\n",
		phase.Phase, status, elapsed.Round(time.Millisecond), countLabel(phase.Tokens), countLabel(phase.ToolCalls))
}

func (p benchmarkProgress) trialDone(index, total int, result trial, elapsed time.Duration) {
	passed := 0
	for _, check := range result.Checks {
		if check.Passed {
			passed++
		}
	}
	fileChecks := "file checks skipped"
	if len(result.Checks) > 0 {
		fileChecks = fmt.Sprintf("%d/%d file checks passed", passed, len(result.Checks))
	}
	p.log("[%d/%d] %s in %s · %s · %d items flagged for review\n",
		index, total, result.Status, elapsed.Round(time.Millisecond), fileChecks, len(result.Review))
	if result.Error != "" {
		p.log("  Error · %s\n", result.Error)
	}
	for _, check := range result.Checks {
		if !check.Passed {
			p.log("  Failed file check · %s\n", check.Path)
		}
	}
}

func (p benchmarkProgress) summary(report Report, elapsed time.Duration) {
	passed, timedOut := 0, 0
	for _, group := range report.Summaries {
		passed += group.Passed
		timedOut += group.TimedOut
	}
	p.log("\nBenchmark completed in %s · %d/%d passed · %d failed · %d timed out\n",
		elapsed.Round(time.Millisecond), passed, len(report.Trials), len(report.Trials)-passed-timedOut, timedOut)
	for _, group := range report.Summaries {
		p.log("  %s · %d/%d passed · %s recall · %s precision · %d critical misses · %d timed out\n",
			group.Workflow, group.Passed, group.Runs, percentLabel(group.Recall), percentLabel(group.Precision),
			group.CriticalMisses, group.TimedOut)
	}
}

func countLabel(value *int64) string {
	if value == nil {
		return "n/a"
	}
	return fmt.Sprint(*value)
}

func percentLabel(value *float64) string {
	if value == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", *value*100)
}
