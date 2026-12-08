package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"quantum"
)

func TestPersistentCLI(t *testing.T) {
	dir := t.TempDir()
	executable := buildQuantum(t, dir)

	t.Run("storage migration", func(t *testing.T) {
		db := filepath.Join(dir, "migration history.db")
		const scope = "authentication"
		const redis = `{"id":"session-store","scope":"authentication","kind":"fact","text":"Redis","source":"config/sessions@v1"}`
		const postgres = `{"id":"session-store","scope":"authentication","kind":"fact","text":"PostgreSQL","source":"config/sessions@v2"}`
		const expiry = `{"id":"expiry-policy","scope":"authentication","kind":"decision","text":"Use Redis TTLs","source":"ADR-12","depends_on":[{"id":"session-store","revision":1}]}`
		const rollout = `{"id":"rollout","scope":"authentication","kind":"plan","text":"Verify expiry","source":"release-8","depends_on":[{"id":"expiry-policy","revision":1}]}`
		const cookie = `{"id":"cookie-policy","scope":"authentication","kind":"fact","text":"Require HTTPS","source":"config/cookies"}`
		const newExpiry = `{"id":"expiry-policy","scope":"authentication","kind":"decision","text":"Use database expiry","source":"ADR-12","depends_on":[{"id":"session-store","revision":2}]}`

		call := func(input, command string, args ...string) []byte {
			t.Helper()
			output, err := runQuantum(executable, input, command, db, args...)
			if err != nil {
				t.Fatal(err)
			}
			return output
		}
		record := func(input string, want quantum.Ref) {
			t.Helper()
			var got quantum.Ref
			if err := json.Unmarshal(call(input, "record"), &got); err != nil || got != want {
				t.Fatalf("record ref = %v, want %v (decode error %v)", got, want, err)
			}
		}
		resolve := func() quantum.Resolution {
			t.Helper()
			var got quantum.Resolution
			if err := json.Unmarshal(call("", "resolve", scope), &got); err != nil {
				t.Fatal(err)
			}
			return got
		}

		if got := string(bytes.TrimSpace(call("", "resolve", scope))); got != `{"current":[],"review":[]}` {
			t.Fatalf("empty resolve: %s", got)
		}
		if _, err := os.Stat(db); !os.IsNotExist(err) {
			t.Fatalf("resolve created a database: %v", err)
		}
		if _, err := runQuantum(executable, redis+redis, "record", db); err == nil || !strings.Contains(err.Error(), "exactly one") {
			t.Fatalf("record accepted multiple entries: %v", err)
		}

		original := quantum.Ref{ID: "session-store", Revision: 1}
		decision := quantum.Ref{ID: "expiry-policy", Revision: 1}
		plan := quantum.Ref{ID: "rollout", Revision: 1}
		replacement := quantum.Ref{ID: "session-store", Revision: 2}
		revisedDecision := quantum.Ref{ID: "expiry-policy", Revision: 2}
		record(redis, original)
		record(expiry, decision)
		record(rollout, plan)
		record(cookie, quantum.Ref{ID: "cookie-policy", Revision: 1})
		if got := resolve(); len(got.Current) != 4 || len(got.Review) != 0 {
			t.Fatalf("before change: %+v", got)
		}
		record(postgres, replacement)
		record(postgres, replacement)

		got := resolve()
		if len(got.Current) != 2 || got.Current[0].ID != "session-store" || got.Current[1].ID != "cookie-policy" || len(got.Review) != 2 {
			t.Fatalf("after change: %+v", got)
		}
		for i, path := range [][]quantum.Ref{{decision, original}, {plan, decision, original}} {
			row := got.Review[i]
			if row.Item.ID != path[0].ID || !slices.Equal(row.Path, path) || row.Replacement != replacement {
				t.Fatalf("review row %d: %+v", i, row)
			}
		}
		human := call("", "resolve", "-human", scope)
		for _, want := range []string{"rollout@1 -> expiry-policy@1 -> session-store@1", "config/sessions@v1] Redis", "config/sessions@v2] PostgreSQL"} {
			if !bytes.Contains(human, []byte(want)) {
				t.Fatalf("expected %q in human review:\n%s", want, human)
			}
		}
		for _, tc := range []struct {
			args     []string
			text     string
			revision int
		}{
			{[]string{"-rev", "1", "session-store"}, "Redis", 1},
			{[]string{"session-store"}, "PostgreSQL", 2},
		} {
			var item quantum.Knowledge
			if err := json.Unmarshal(call("", "read", tc.args...), &item); err != nil || item.Text != tc.text || item.Revision != tc.revision {
				t.Fatalf("read %v returned %+v (%v)", tc.args, item, err)
			}
		}
		if _, err := runQuantum(executable, expiry, "record", db); err == nil || !strings.Contains(err.Error(), "stale evidence") {
			t.Fatalf("record accepted stale dependencies: %v", err)
		}
		record(newExpiry, revisedDecision)
		got = resolve()
		if len(got.Review) != 1 || !slices.Equal(got.Review[0].Path, []quantum.Ref{plan, decision}) || got.Review[0].Replacement != revisedDecision {
			t.Fatalf("after updating expiry: %+v", got)
		}
	})

	t.Run("concurrent records", func(t *testing.T) {
		db := filepath.Join(dir, "parallel.db")
		const writers = 12
		done := make(chan error, writers)
		for i := range writers {
			go func() {
				id := fmt.Sprintf("fact-%d", i/2)
				input := fmt.Sprintf(`{"id":%q,"scope":"shared","kind":"fact","text":"Evidence","source":"source"}`, id)
				output, err := runQuantum(executable, input, "record", db)
				if err == nil {
					var ref quantum.Ref
					if decodeErr := json.Unmarshal(output, &ref); decodeErr != nil || ref.ID != id || ref.Revision != 1 {
						err = fmt.Errorf("record %s returned %s (%v)", id, output, decodeErr)
					}
				}
				done <- err
			}()
		}
		for range writers {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
		output, err := runQuantum(executable, "", "resolve", db, "shared")
		if err != nil {
			t.Fatal(err)
		}
		var got quantum.Resolution
		if err := json.Unmarshal(output, &got); err != nil || len(got.Current) != writers/2 || len(got.Review) != 0 {
			t.Fatalf("concurrent resolve returned %s (%v)", output, err)
		}
	})
}

func buildQuantum(t *testing.T, dir string) string {
	t.Helper()
	goTool := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		goTool += ".exe"
	}
	executable := filepath.Join(dir, "quantum.exe")
	if output, err := exec.Command(goTool, "build", "-o", executable, ".").CombinedOutput(); err != nil {
		t.Fatalf("build quantum: %v\n%s", err, output)
	}
	return executable
}

func runQuantum(executable, input, command, db string, args ...string) ([]byte, error) {
	return execQuantum(executable, input, append([]string{command, "-db", db}, args...)...)
}

func execQuantum(executable, input string, args ...string) ([]byte, error) {
	cmd := exec.Command(executable, args...)
	cmd.Stdin = strings.NewReader(input)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("quantum %v: %w\n%s", args, err, output)
	}
	return output, nil
}
