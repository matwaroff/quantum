package quantum_test

import (
	"slices"
	"strings"
	"testing"

	"quantum"
)

func record(t *testing.T, r *quantum.Runtime, entry quantum.Entry) quantum.Ref {
	t.Helper()
	ref, err := r.Record(entry)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func entry(id string, kind quantum.Kind, deps ...quantum.Ref) quantum.Entry {
	return quantum.Entry{ID: id, Kind: kind, Scope: "auth", Text: id, Source: "config@1", DependsOn: deps}
}

func TestReviewAndRepair(t *testing.T) {
	var r quantum.Runtime
	fact := entry("store", quantum.Fact)
	fact.Text = "Redis"
	original := record(t, &r, fact)
	decision := entry("expiry", quantum.Decision, original)
	expiry := record(t, &r, decision)
	plan := entry("rollout", quantum.Plan, expiry)
	rollout := record(t, &r, plan)
	record(t, &r, entry("cookie", quantum.Fact))
	if got := r.Resolve("auth"); len(got.Review) != 0 || len(got.Current) != 4 {
		t.Fatal(got)
	}

	fact.Text = "PostgreSQL"
	replacement := record(t, &r, fact)
	got := r.Resolve("auth")
	if len(got.Current) != 2 || got.Current[0].ID != "store" || got.Current[1].ID != "cookie" {
		t.Fatal(got.Current)
	}
	if len(got.Review) != 2 {
		t.Fatal(got.Review)
	}
	for i, want := range [][]quantum.Ref{{expiry, original}, {rollout, expiry, original}} {
		row := got.Review[i]
		if row.Item.ID != want[0].ID || !slices.Equal(row.Path, want) || row.Replacement != replacement {
			t.Fatal(row)
		}
	}
	if old, err := r.Read(original); err != nil || old.Text != "Redis" {
		t.Fatal(old, err)
	}
	for _, stale := range []quantum.Entry{decision, plan} {
		if _, err := r.Record(stale); err == nil || !strings.Contains(err.Error(), "stale") {
			t.Fatal(stale, err)
		}
	}
	decision.DependsOn = []quantum.Ref{replacement}
	decision.Text = "Check expiration on read"
	fixed := record(t, &r, decision)
	got = r.Resolve("auth")
	if len(got.Review) != 1 || !slices.Equal(got.Review[0].Path, []quantum.Ref{rollout, expiry}) || got.Review[0].Replacement != fixed {
		t.Fatal(got.Review)
	}
	if changes := got.Review[0].Changes; len(changes) != 2 || changes[0].After.Ref != fixed ||
		!slices.Equal(changes[1].Path, []quantum.Ref{rollout, expiry, original}) || changes[1].After.Ref != replacement {
		t.Fatalf("review after replacing an intermediate decision: %+v", changes)
	}
	plan.DependsOn = []quantum.Ref{fixed}
	record(t, &r, plan)
	if got := r.Resolve("auth"); len(got.Review) != 0 || len(got.Current) != 4 {
		t.Fatal(got)
	}
}

func TestReviewGroupsSharedAndIndependentEvidence(t *testing.T) {
	var r quantum.Runtime
	registry := entry("registry", quantum.Fact)
	schema := entry("schema", quantum.Fact)
	registryV1 := record(t, &r, registry)
	schemaV1 := record(t, &r, schema)
	billing := record(t, &r, entry("billing", quantum.Decision, registryV1, schemaV1))
	replay := record(t, &r, entry("replay", quantum.Decision, schemaV1))
	plan := record(t, &r, entry("migration", quantum.Plan, billing, replay, schemaV1))
	registry.Source, registry.Text = "config@2", "v1 and v2 published"
	registryV2 := record(t, &r, registry)
	schema.Source, schema.Text = "config@2", "v1 archived"
	schemaV2 := record(t, &r, schema)

	changes := r.Resolve("auth").Review[2].Changes
	if len(changes) != 2 {
		t.Fatalf("migration got %d changes, want 2", len(changes))
	}
	if !slices.Equal(changes[0].Path, []quantum.Ref{plan, schemaV1}) || changes[0].After.Ref != schemaV2 {
		t.Fatalf("shared evidence should appear once via its shortest path: %+v", changes[0])
	}
	if !slices.Equal(changes[1].Path, []quantum.Ref{plan, billing, registryV1}) ||
		changes[1].Before.Ref != registryV1 || changes[1].Before.Value != "registry" ||
		changes[1].After.Ref != registryV2 || changes[1].After.Value != registry.Text || changes[1].After.Source != registry.Source {
		t.Fatalf("independent evidence missing its before and after values: %+v", changes[1])
	}
}

func TestReplayAndIsolation(t *testing.T) {
	var r quantum.Runtime
	fact := entry("store", quantum.Fact)
	first := record(t, &r, fact)
	second := record(t, &r, entry("cookie", quantum.Fact))
	decision := entry("expiry", quantum.Decision, first, second)
	ref := record(t, &r, decision)
	decision.DependsOn[0] = quantum.Ref{}
	read, err := r.Read(ref)
	if err != nil {
		t.Fatal(err)
	}
	read.DependsOn[0] = quantum.Ref{}
	r.Resolve("auth").Current[2].DependsOn[0] = quantum.Ref{}
	decision.DependsOn = []quantum.Ref{second, first}
	if record(t, &r, fact) != first || record(t, &r, decision) != ref {
		t.Fatal("replay created a revision")
	}
	if got := r.Resolve("other"); len(got.Current)+len(got.Review) != 0 {
		t.Fatal(got)
	}
	fact.Source = "config@2"
	if newRef := record(t, &r, fact); newRef.Revision != first.Revision+1 {
		t.Fatal(newRef)
	}
}

func TestInvalidDependenciesLeaveHistoryIntact(t *testing.T) {
	var r quantum.Runtime
	store := record(t, &r, entry("store", quantum.Fact))
	expiry := record(t, &r, entry("expiry", quantum.Decision, store))
	rollout := record(t, &r, entry("rollout", quantum.Plan, expiry))
	other := entry("other", quantum.Fact)
	other.Scope = "billing"
	outside := record(t, &r, other)
	for _, tc := range []struct {
		deps    []quantum.Ref
		message string
	}{
		{nil, "cite evidence"},
		{[]quantum.Ref{outside}, "scope"},
		{[]quantum.Ref{rollout}, "cycle"},
		{[]quantum.Ref{store, store}, "duplicate"},
		{[]quantum.Ref{{ID: store.ID, Revision: 9}}, "unknown revision"},
		{[]quantum.Ref{{ID: store.ID}}, "unknown revision"},
	} {
		_, err := r.Record(entry("expiry", quantum.Decision, tc.deps...))
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("dependencies %v: %v", tc.deps, err)
		}
	}
	if latest, err := r.Latest("expiry"); err != nil || latest.Revision != expiry.Revision {
		t.Fatal(latest, err)
	}
	if got := r.Resolve("auth"); len(got.Review) != 0 {
		t.Fatal(got.Review)
	}
}
