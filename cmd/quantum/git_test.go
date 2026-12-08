package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"quantum"
	"quantum/internal/store"
)

func TestGitEvidenceCLI(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required")
	}
	dir := t.TempDir()
	executable := buildQuantum(t, dir)
	repo := filepath.Join(dir, "fixture repo")
	if err := os.MkdirAll(filepath.Join(repo, "inputs"), 0o755); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "evidence.db")
	git := func(args ...string) string {
		t.Helper()
		options := []string{"-C", repo, "-c", "user.name=Quantum Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}
		output, err := exec.Command("git", append(options, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, path), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	call := func(input string, args ...string) []byte {
		t.Helper()
		output, err := execQuantum(executable, input, args...)
		if err != nil {
			t.Fatal(err)
		}
		return output
	}
	gitArgs := func(command string, args ...string) []string {
		return append([]string{"git", command, "-db", db, "-repo", filepath.Join(repo, "inputs")}, args...)
	}
	refresh := func(revision string) store.GitRefresh {
		t.Helper()
		return decodeGitResponse[store.GitRefresh](t, call("", gitArgs("refresh", "-commit", revision, "auth")...))
	}
	resolve := func() quantum.Resolution {
		t.Helper()
		return decodeGitResponse[quantum.Resolution](t, call("", "resolve", "-db", db, "auth"))
	}
	read := func(args ...string) quantum.Knowledge {
		t.Helper()
		return decodeGitResponse[quantum.Knowledge](t, call("", append([]string{"read", "-db", db}, args...)...))
	}

	const storePath = "inputs/session[store].txt"
	const cookiePath = "inputs/cookie policy.txt"
	git("init", "--quiet")
	write(storePath, "Redis\n")
	write(cookiePath, "HTTPS\n")
	write("owner.txt", "Platform\n")
	git("--literal-pathspecs", "add", "--", storePath, cookiePath, "owner.txt")
	git("commit", "--quiet", "-m", "Initial configuration")
	before := git("rev-parse", "HEAD")
	storeRef := quantum.Ref{ID: "store", Revision: 1}
	cookieRef := quantum.Ref{ID: "cookies", Revision: 1}
	track := gitArgs("track", "-commit", before, "auth", "store", storePath)
	for range 2 {
		if ref := decodeGitResponse[quantum.Ref](t, call("", track...)); ref != storeRef {
			t.Fatalf("track returned %v, want %v", ref, storeRef)
		}
	}
	if ref := decodeGitResponse[quantum.Ref](t, call("", gitArgs("track", "auth", "cookies", cookiePath)...)); ref != cookieRef {
		t.Fatalf("track returned %v, want %v", ref, cookieRef)
	}
	for _, input := range []string{
		`{"id":"expiry","kind":"decision","scope":"auth","text":"Use Redis TTLs","source":"ADR","depends_on":[{"id":"store","revision":1}]}`,
		`{"id":"rollout","kind":"plan","scope":"auth","text":"Verify expiry","source":"Release plan","depends_on":[{"id":"expiry","revision":1}]}`,
		`{"id":"cookie-policy","kind":"decision","scope":"auth","text":"Require HTTPS","source":"ADR","depends_on":[{"id":"cookies","revision":1}]}`,
	} {
		call(input, "record", "-db", db)
	}
	if _, err := runQuantum(executable, `{"id":"store","kind":"fact","scope":"auth","text":"manual","source":"manual"}`, "record", db); err == nil || !strings.Contains(err.Error(), "managed by") {
		t.Fatalf("manual write to Git evidence: %v", err)
	}

	write(storePath, "PostgreSQL\n") // Keep this edit uncommitted in the next snapshot.
	write("owner.txt", "Operations\n")
	git("add", "--", "owner.txt")
	git("commit", "--quiet", "-m", "Change owner")
	unrelated := git("rev-parse", "HEAD")
	if got := refresh(unrelated); got.Commit != unrelated || len(got.Changed) != 0 || !slices.Equal(got.Unchanged, []quantum.Ref{storeRef, cookieRef}) {
		t.Fatalf("unrelated refresh: %+v", got)
	}
	if got := resolve(); len(got.Review) != 0 {
		t.Fatalf("unrelated edit triggered review: %+v", got.Review)
	}
	if _, err := execQuantum(executable, "", gitArgs("refresh", "-commit", before, "auth")...); err == nil || !strings.Contains(err.Error(), "does not descend") {
		t.Fatalf("rewind after unchanged refresh: %v", err)
	}

	git("--literal-pathspecs", "add", "--", storePath)
	git("commit", "--quiet", "-m", "Change session store")
	changed := git("rev-parse", "HEAD")
	newStoreRef := quantum.Ref{ID: "store", Revision: 2}
	if got := refresh(changed); !slices.Equal(got.Changed, []quantum.Ref{newStoreRef}) || !slices.Equal(got.Unchanged, []quantum.Ref{cookieRef}) {
		t.Fatalf("source change: %+v", got)
	}
	if got := refresh(changed); len(got.Changed) != 0 || !slices.Equal(got.Unchanged, []quantum.Ref{newStoreRef, cookieRef}) {
		t.Fatalf("repeated refresh: %+v", got)
	}
	decision := quantum.Ref{ID: "expiry", Revision: 1}
	plan := quantum.Ref{ID: "rollout", Revision: 1}
	if got := resolve(); len(got.Review) != 2 ||
		!slices.Equal(got.Review[0].Path, []quantum.Ref{decision, storeRef}) ||
		!slices.Equal(got.Review[1].Path, []quantum.Ref{plan, decision, storeRef}) ||
		got.Review[0].Replacement != newStoreRef || got.Review[1].Replacement != newStoreRef {
		t.Fatalf("review after change: %+v", got.Review)
	}
	old := read("-rev", "1", "store")
	if old.Git == nil || old.Git.Commit != before || old.Git.Blob != git("rev-parse", before+":"+storePath) || old.Git.Path != storePath {
		t.Fatalf("historical evidence: %+v", old.Git)
	}

	git("--literal-pathspecs", "rm", "--quiet", "--", storePath)
	git("commit", "--quiet", "-m", "Remove session store file")
	deleted := git("rev-parse", "HEAD")
	removed := quantum.Ref{ID: "store", Revision: 3}
	if got := refresh(deleted); !slices.Equal(got.Changed, []quantum.Ref{removed}) {
		t.Fatalf("deletion refresh: %+v", got)
	}
	if got := refresh(deleted); len(got.Changed) != 0 || !slices.Equal(got.Unchanged, []quantum.Ref{removed, cookieRef}) {
		t.Fatalf("repeated deletion refresh: %+v", got)
	}
	latest := read("store")
	if latest.Revision != removed.Revision || latest.Git == nil || !latest.Git.Deleted || latest.Git.Commit != deleted || latest.Git.Path != storePath || latest.Git.Blob != "" {
		t.Fatalf("deleted evidence: %+v", latest)
	}
	if got := call("", "resolve", "-db", db, "-human", "auth"); !bytes.Contains(got, []byte(`Git file "`+storePath+`" was deleted`)) {
		t.Fatalf("missing deletion in review:\n%s", got)
	}
}

func decodeGitResponse[T any](t *testing.T, output []byte) T {
	t.Helper()
	var decoded T
	if err := json.Unmarshal(output, &decoded); err != nil {
		t.Fatalf("decode %s: %v", output, err)
	}
	return decoded
}
