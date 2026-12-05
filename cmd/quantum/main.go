package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"quantum"
)

const usage = "Usage: quantum demo"

func main() {
	args := os.Args[1:]
	if len(args) == 1 {
		switch args[0] {
		case "-h", "--help", "help":
			fmt.Println(usage)
			return
		case "demo":
			if err := demo(os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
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
		var chain []string
		for _, ref := range row.Path {
			chain = append(chain, ref.String())
		}
		fmt.Fprintf(out, "Review %s (now %s)\n", strings.Join(chain, " -> "), row.Replacement)
	}
	return nil
}

func ids(entries []quantum.Knowledge) string {
	var names []string
	for _, entry := range entries {
		names = append(names, entry.ID)
	}
	return strings.Join(names, ", ")
}
