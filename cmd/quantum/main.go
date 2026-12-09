package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"quantum"
)

const usage = `Usage: quantum <command>

  record  Record a fact, decision, or plan from JSON on stdin
  read    Read the latest or an exact revision
  resolve List current entries and the review queue for a scope
  git     Capture, track, and refresh evidence from committed Git files
  demo    Show the storage migration example
  bench   Run the benchmark`

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		usageError()
	}
	var err error
	switch args[0] {
	case "bench":
		err = bench(args[1:], os.Stdout, os.Stderr)
	case "record", "read", "resolve":
		err = knowledgeCommand(args[0], args[1:], os.Stdin, os.Stdout)
	case "git":
		err = gitCommand(args[1:], os.Stdin, os.Stdout)
	case "demo":
		if len(args) != 1 {
			usageError()
		}
		err = demo(os.Stdout)
	case "-h", "--help", "help":
		if len(args) != 1 {
			usageError()
		}
		fmt.Println(usage)
	default:
		usageError()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func usageError() {
	fmt.Fprintln(os.Stderr, usage)
	os.Exit(2)
}

func demo(out io.Writer) error {
	var runtime quantum.Runtime
	const scope = "authentication"
	store := quantum.Entry{
		ID: "session-store", Kind: quantum.Fact, Scope: scope,
		Text: "The service stores sessions in Redis.", Source: "config/sessions@v1",
	}
	original, err := runtime.Record(store)
	if err != nil {
		return err
	}
	decision, err := runtime.Record(quantum.Entry{
		ID: "expiry-policy", Kind: quantum.Decision, Scope: scope,
		Text: "Use a Redis TTL to expire sessions.", Source: "ADR-12", DependsOn: []quantum.Ref{original},
	})
	if err != nil {
		return err
	}
	_, err = runtime.Record(quantum.Entry{
		ID: "rollout", Kind: quantum.Plan, Scope: scope,
		Text: "Verify that the TTL is set during rollout.", Source: "release-8", DependsOn: []quantum.Ref{decision},
	})
	if err != nil {
		return err
	}
	_, err = runtime.Record(quantum.Entry{
		ID: "cookie-policy", Kind: quantum.Fact, Scope: scope,
		Text: "Session cookies require HTTPS.", Source: "config/cookies@v1",
	})
	if err != nil {
		return err
	}

	fmt.Fprintln(out, "Before migration:", ids(runtime.Resolve(scope).Current))
	store.Text = "The service stores sessions in PostgreSQL."
	store.Source = "config/sessions@v2"
	if _, err := runtime.Record(store); err != nil {
		return err
	}
	result := runtime.Resolve(scope)
	fmt.Fprintln(out, "Current after migration:", ids(result.Current))
	for _, row := range result.Review {
		fmt.Fprintln(out, reviewLine(row))
	}
	return nil
}

func reviewLine(row quantum.Review) string {
	var chain []string
	for _, ref := range row.Path {
		chain = append(chain, ref.String())
	}
	return fmt.Sprintf("Review %s (now %s)", strings.Join(chain, " -> "), row.Replacement)
}

func ids(entries []quantum.Knowledge) string {
	var names []string
	for _, entry := range entries {
		names = append(names, entry.ID)
	}
	return strings.Join(names, ", ")
}
