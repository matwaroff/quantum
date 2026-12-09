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
	change := resolve().Review[0].Changes[0]
	if change.Before.Ref != storeRef || change.Before.Value != "Redis" || change.Before.Blob == "" ||
		change.After.Ref != newStoreRef || change.After.Value != "PostgreSQL" || change.After.Blob == "" {
		t.Fatalf("review evidence before and after: %+v", change)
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

	t.Run("absent override", func(t *testing.T) {
		const euPath = "inputs/eu[override].json"
		const usPath = "inputs/us[override].json"
		write(euPath, "{}\n")
		if _, err := execQuantum(executable, "", gitArgs("track", "workers", "eu-override", euPath)...); err == nil || !strings.Contains(err.Error(), "no tracked file") {
			t.Fatalf("ordinary track accepted an absent committed file: %v", err)
		}
		if _, err := execQuantum(executable, "", gitArgs("track", "-absent", "workers", "cookies", cookiePath)...); err == nil || !strings.Contains(err.Error(), "a file exists") {
			t.Fatalf("absent track accepted a committed file: %v", err)
		}
		euRef := quantum.Ref{ID: "eu-override", Revision: 1}
		usRef := quantum.Ref{ID: "us-override", Revision: 1}
		for range 2 {
			ref := decodeGitResponse[quantum.Ref](t, call("", gitArgs("track", "-absent", "workers", euRef.ID, euPath)...))
			if ref != euRef {
				t.Fatalf("absent track returned %v, want %v", ref, euRef)
			}
		}
		call("", gitArgs("track", "-absent", "workers", usRef.ID, usPath)...)
		for _, input := range []string{
			`{"id":"eu-workers","kind":"decision","scope":"workers","text":"Use EU defaults","source":"rollout","depends_on":[{"id":"eu-override","revision":1}]}`,
			`{"id":"drain","kind":"plan","scope":"workers","text":"Use default drain time","source":"rollout","depends_on":[{"id":"eu-override","revision":1}]}`,
			`{"id":"capacity","kind":"plan","scope":"workers","text":"Size the EU pool","source":"rollout","depends_on":[{"id":"eu-workers","revision":1}]}`,
			`{"id":"us-workers","kind":"decision","scope":"workers","text":"Use US defaults","source":"rollout","depends_on":[{"id":"us-override","revision":1}]}`,
		} {
			call(input, "record", "-db", db)
		}
		refreshWorkers := func() store.GitRefresh {
			t.Helper()
			return decodeGitResponse[store.GitRefresh](t, call("", gitArgs("refresh", "workers")...))
		}
		if got := refreshWorkers(); len(got.Changed) != 0 || !slices.Equal(got.Unchanged, []quantum.Ref{euRef, usRef}) {
			t.Fatalf("uncommitted override affected refresh: %+v", got)
		}
		git("--literal-pathspecs", "add", "--", euPath)
		git("commit", "--quiet", "-m", "Add EU override")
		added := git("rev-parse", "HEAD")
		euRevision := quantum.Ref{ID: euRef.ID, Revision: 2}
		if got := refreshWorkers(); got.Commit != added || !slices.Equal(got.Changed, []quantum.Ref{euRevision}) || !slices.Equal(got.Unchanged, []quantum.Ref{usRef}) {
			t.Fatalf("override addition: %+v", got)
		}
		if got := refreshWorkers(); len(got.Changed) != 0 || !slices.Equal(got.Unchanged, []quantum.Ref{euRevision, usRef}) {
			t.Fatalf("repeated override refresh: %+v", got)
		}
		resolution := decodeGitResponse[quantum.Resolution](t, call("", "resolve", "-db", db, "workers"))
		wantPaths := [][]quantum.Ref{
			{{ID: "eu-workers", Revision: 1}, euRef},
			{{ID: "drain", Revision: 1}, euRef},
			{{ID: "capacity", Revision: 1}, {ID: "eu-workers", Revision: 1}, euRef},
		}
		if !slices.EqualFunc(resolution.Review, wantPaths, func(row quantum.Review, path []quantum.Ref) bool {
			return slices.Equal(row.Path, path) && row.Replacement == euRevision
		}) {
			t.Fatalf("review after override addition: %+v", resolution.Review)
		}
		old := read("-rev", "1", euRef.ID)
		if old.Git == nil || old.Git.Commit != deleted || old.Git.Path != euPath || !old.Git.Deleted || old.Git.Blob != "" || !strings.Contains(old.Text, "is absent") {
			t.Fatalf("historical absence: %+v", old)
		}
		current := read(euRef.ID)
		if current.Revision != 2 || current.Git == nil || current.Git.Commit != added || current.Git.Deleted || current.Git.Blob != git("rev-parse", added+":"+euPath) {
			t.Fatalf("new override evidence: %+v", current)
		}
	})

	t.Run("selected values", func(t *testing.T) {
		const policy = "inputs/policy.json"
		const consumer = "inputs/warehouse.json"
		const registry = "inputs/registry.json"
		const v1 = `{"version":1,"topic":"orders.v1","key":"order_id"}`
		const v2 = `{"version":2,"topic":"orders.v2","key":"order_uuid"}`
		write(policy, `{"a/b":[9007199254740993],"page":"queue-lag","owner":"sre"}`)
		write(consumer, `{"supports":[1],"owner":"analytics"}`)
		write(registry, `{"published":["order-v1.json"]}`)
		write("inputs/order-v1.json", v1)
		git("add", "inputs")
		git("commit", "--quiet", "-m", "Track selected evidence")
		initial := git("rev-parse", "HEAD")
		trackValues := func(flag, argument, id, path string) []byte {
			t.Helper()
			return call("", gitArgs("track", flag, argument, "values", id, path)...)
		}
		page := decodeGitResponse[quantum.Ref](t, trackValues("-json-pointer", "/page", "page", policy))
		number := decodeGitResponse[quantum.Ref](t, trackValues("-json-pointer", "/a~1b/0", "number", policy))
		route := decodeGitResponse[quantum.Ref](t, trackValues("-event-route", registry, "route", consumer))
		if got := decodeGitResponse[quantum.Ref](t, trackValues("-json-pointer", "/page", "page", policy)); got != page {
			t.Fatalf("retracking selection: got %v, want %v", got, page)
		}
		if _, err := execQuantum(executable, "", gitArgs("track", "-json-pointer", "/owner", "values", "page", policy)...); err == nil {
			t.Fatal("reused a Git evidence ID with a different selection")
		}
		for _, input := range []string{
			`{"id":"paging","kind":"decision","scope":"values","text":"Page on queue lag","source":"ADR","depends_on":[{"id":"page","revision":1}]}`,
			`{"id":"warehouse-routing","kind":"decision","scope":"values","text":"Subscribe to orders.v1","source":"ADR","depends_on":[{"id":"route","revision":1}]}`,
		} {
			call(input, "record", "-db", db)
		}
		refreshValues := func() store.GitRefresh {
			t.Helper()
			return decodeGitResponse[store.GitRefresh](t, call("", gitArgs("refresh", "values")...))
		}
		resolveValues := func() quantum.Resolution {
			t.Helper()
			return decodeGitResponse[quantum.Resolution](t, call("", "resolve", "-db", db, "values"))
		}

		write(policy, `{"owner":"platform","page":"queue-lag","a/b":[9007199254740993.0]}`)
		write(consumer, `{"supports":[1],"owner":"warehouse-platform"}`)
		write(registry, `{"published":["order-v2.json","archived-order-v1.json"]}`)
		write("inputs/order-v2.json", v2)
		git("mv", "inputs/order-v1.json", "inputs/archived-order-v1.json")
		git("add", "inputs")
		git("commit", "--quiet", "-m", "Update metadata and archive v1")
		if got := refreshValues(); len(got.Changed) != 0 || !slices.Equal(got.Unchanged, []quantum.Ref{page, number, route}) {
			t.Fatalf("metadata and relocation: %+v", got)
		}
		if got := resolveValues(); len(got.Unclassified) != 0 {
			t.Fatalf("registry inputs are already classified: %v", got.Unclassified)
		}
		if got := resolveValues(); len(got.Review) != 0 {
			t.Fatalf("metadata and relocation triggered review: %+v", got.Review)
		}

		// Revision 1 still pins the old path. Refresh must use the
		// relocated input when only that file changes.
		write("inputs/archived-order-v1.json", `{"version":1,"topic":"orders.v1","key":"new_order_id"}`)
		git("add", "inputs/archived-order-v1.json")
		git("commit", "--quiet", "-m", "Change only the relocated schema")
		if got := refreshValues(); !slices.Equal(got.Changed, []quantum.Ref{{ID: route.ID, Revision: 2}}) {
			t.Fatalf("relocated schema edit: %+v", got)
		}

		write(policy, `{"page":null,"a/b":[9007199254740992]}`)
		write(consumer, `{"supports":[1,2]}`)
		git("add", "inputs")
		git("commit", "--quiet", "-m", "Change paging and adopt v2")
		if got := refreshValues(); !slices.Equal(got.Changed, []quantum.Ref{{ID: page.ID, Revision: 2}, {ID: number.ID, Revision: 2}, {ID: route.ID, Revision: 3}}) {
			t.Fatalf("selected value changes: %+v", got)
		}
		if got := resolveValues(); len(got.Review) != 2 || got.Review[0].Item.ID != "paging" || got.Review[1].Item.ID != "warehouse-routing" {
			t.Fatalf("selected value changes triggered unexpected review: %+v", got.Review)
		}
		historical := read("-rev", "1", "route").Git
		if historical == nil || historical.Commit != initial || historical.Selection == nil || historical.Selection.Value != v1 ||
			!slices.Equal(historical.Selection.Inputs, []quantum.GitInput{
				{Path: registry, Blob: git("rev-parse", initial+":"+registry)},
				{Path: "inputs/order-v1.json", Blob: git("rev-parse", initial+":inputs/order-v1.json")},
			}) {
			t.Fatalf("historical route provenance: %+v", historical)
		}
		if got := read("page").Git.Selection.Value; got != "null" {
			t.Fatalf("selected null: %q", got)
		}
		if got := read("route").Git.Selection.Value; got != v2 {
			t.Fatalf("selected v2: %q", got)
		}

		write(policy, `{"a/b":[9007199254740992]}`)
		git("add", "inputs")
		git("commit", "--quiet", "-m", "Remove paging field")
		if got := refreshValues(); !slices.Equal(got.Changed, []quantum.Ref{{ID: page.ID, Revision: 3}}) {
			t.Fatalf("missing selected value: %+v", got)
		}
		if got := read("page").Git; got.Deleted || got.Selection.Value != "" {
			t.Fatalf("missing field state: %+v", got)
		}
		if got := refreshValues(); len(got.Changed) != 0 {
			t.Fatalf("repeated unavailable value: %+v", got)
		}

	})

	t.Run("unclassified Git additions", func(t *testing.T) {
		const extra = "inputs/new [policy].json"
		const transient = "inputs/transient.json"
		call("", gitArgs("track", "coverage", "base", cookiePath)...)
		write(extra, "{}")
		write(transient, "{}")
		git("add", "--", "inputs")
		git("commit", "--quiet", "-m", "Add unclassified inputs")
		refreshCoverage := func() store.GitRefresh {
			t.Helper()
			return decodeGitResponse[store.GitRefresh](t, call("", gitArgs("refresh", "coverage")...))
		}
		resolveCoverage := func() quantum.Resolution {
			t.Helper()
			return decodeGitResponse[quantum.Resolution](t, call("", "resolve", "-db", db, "coverage"))
		}
		for range 2 {
			if got := refreshCoverage(); !slices.Equal(got.Unclassified, []string{extra, transient}) {
				t.Fatalf("unclassified additions on refresh: %+v", got)
			}
		}
		if got := resolveCoverage(); len(got.Review) != 0 || !slices.Equal(got.Unclassified, []string{extra, transient}) {
			t.Fatalf("unclassified additions with an empty review queue: %+v", got)
		}
		if human := call("", "resolve", "-db", db, "-human", "coverage"); !bytes.Contains(human, []byte("Unclassified Git additions")) || !bytes.Contains(human, []byte(extra)) {
			t.Fatalf("missing Git coverage in human output: %s", human)
		}
		call("", gitArgs("track", "coverage", "new-policy", extra)...)
		if got := resolveCoverage(); !slices.Equal(got.Unclassified, []string{transient}) {
			t.Fatalf("tracking did not classify the new path: %+v", got)
		}
		git("rm", "--quiet", "--", transient)
		git("commit", "--quiet", "-m", "Remove unclassified input")
		if got := refreshCoverage(); len(got.Unclassified) != 0 {
			t.Fatalf("deleted path is still unclassified: %+v", got)
		}
	})

	t.Run("capture batch and reuse", func(t *testing.T) {
		write(cookiePath, "Uncommitted working-tree content")
		candidates := call("", "git", "candidates", "-repo", repo, "inputs")
		if !bytes.Contains(candidates, []byte(cookiePath)) || !bytes.Contains(candidates, []byte("HTTPS")) ||
			bytes.Contains(candidates, []byte("Uncommitted")) || bytes.Contains(candidates, []byte("owner.txt")) {
			t.Fatalf("unexpected source catalogue: %s", candidates)
		}
		batch := `[
			{"id":"launch","kind":"plan","text":"Check the policy before launch","source":"ADR","citations":["cookie-rule"]},
			{"id":"cookie-rule","kind":"decision","text":"Use HTTPS cookies","source":"ADR","citations":["inputs/cookie policy.txt"]},
			{"id":"missing-rule","kind":"decision","text":"Follow optional policy","source":"ADR","citations":["inputs/missing.txt"]},
			{"id":"dependent-rule","kind":"plan","text":"Check optional policy","source":"ADR","citations":["missing-rule"]}
		]`
		cold := call(batch, gitArgs("capture", "-batch", "capture")...)
		warm := call("", gitArgs("capture", "capture")...)
		if !bytes.Equal(cold, warm) || !bytes.Equal(cold, call(batch, gitArgs("capture", "-batch", "capture")...)) {
			t.Fatalf("capture changed on retry:\ncold %s\nwarm %s", cold, warm)
		}
		got := decodeGitResponse[store.GitCapture](t, warm)
		if !slices.Equal(got.Unresolved["missing-rule"], []string{"inputs/missing.txt"}) ||
			!slices.Equal(got.Unresolved["dependent-rule"], []string{"missing-rule"}) || len(got.Unresolved) != 2 {
			t.Fatalf("missing evidence was hidden: %s", warm)
		}
		if human := call("", "resolve", "-db", db, "-human", "capture"); !bytes.Contains(human, []byte("Unresolved citations")) {
			t.Fatalf("human review lost unresolved citations: %s", human)
		}
		if plan := read("launch"); plan.Revision != 1 || !slices.Equal(plan.DependsOn, []quantum.Ref{{ID: "cookie-rule", Revision: 1}}) {
			t.Fatalf("batch did not record the graph: %+v", plan)
		}
	})
}

func decodeGitResponse[T any](t *testing.T, output []byte) T {
	t.Helper()
	var decoded T
	if err := json.Unmarshal(output, &decoded); err != nil {
		t.Fatalf("decode %s: %v", output, err)
	}
	return decoded
}
