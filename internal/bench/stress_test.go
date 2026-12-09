package bench

import (
	"context"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func resolveQuantum(fixture scenario, citations map[string][]string) (quantumReview, error) {
	adapter := func(ctx context.Context, dir string, req request) (response, error) {
		if req.Phase == "capture" {
			return response{Citations: citations}, nil
		}
		return smoke(ctx, dir, req)
	}
	result, err := runTrial(context.Background(), adapter, time.Minute, fixture, workflows[len(workflows)-1], 1, benchmarkProgress{})
	if err == nil && result.Error != "" {
		err = fmt.Errorf("%s", result.Error)
	}
	return result.quantumReview, err
}

// Verify what a fresh reviewer can see in Git. The same committed additions,
// moves and deletions must reach RTK, the agent's diff and the on-disk task.
func TestStressScenarioTransitions(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for the benchmark fixtures")
	}
	scenarios, err := selectScenarios("stress")
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range scenarios {
		t.Run(fixture.id, func(t *testing.T) {
			run := func(ctx context.Context, dir string, req request) (response, error) {
				switch req.Phase {
				case "capture":
					return response{}, write(dir, "inputs/session-notes.md", "untracked handoff")
				case "review":
					if req.Task != fixture.task || !slices.Equal(req.Items, fixture.items) {
						t.Fatal("scenario handoff mismatch")
					}
					files, err := git(ctx, dir, "ls-tree", "-r", "--name-only", req.AfterCommit, "--", "inputs")
					if err != nil {
						t.Fatal(err)
					}
					paths := strings.Split(files, "\n")
					if len(paths) != len(fixture.after) {
						t.Fatalf("unexpected committed inputs: %v", paths)
					}
					for path, want := range fixture.after {
						got, err := git(ctx, dir, "show", req.AfterCommit+":"+path)
						if err != nil || got != strings.TrimSpace(want) {
							t.Fatalf("%s = %q, %v", path, got, err)
						}
					}
					return response{Review: []finding{}}, nil
				default:
					return smoke(ctx, dir, req)
				}
			}
			got, err := runTrial(context.Background(), run, time.Minute, fixture, workflows[0], 1, benchmarkProgress{})
			if err != nil || got.Status != "passed" || len(got.Checks) != 4 {
				t.Fatalf("trial = %+v, %v", got, err)
			}
			score := score([]trial{got})
			if score.CriticalMisses != len(fixture.labels) {
				t.Errorf("unreported critical decisions: %+v", score)
			}
			// A successful implement phase must perform actual work. Check
			// stale deliverables fail while preserved controls already pass.
			var stale, preserved int
			for _, check := range fixture.checks {
				if matchesCheck(check, []byte(fixture.outputs[check.path])) {
					preserved++
				} else {
					stale++
				}
			}
			if stale != 2 || preserved != 2 {
				t.Fatalf("before update: %d stale, %d preserved", stale, preserved)
			}
		})
	}
}

func TestStressJSONChecks(t *testing.T) {
	check := check{"result.json", `{"keys":["old","new"],"days":14}`, true}
	for data, want := range map[string]bool{
		`{ "days": 14, "keys": [ "old", "new" ] }`:     true,
		`{"days":14,"keys":["new","old"]}`:             false,
		`{"days":"14","keys":["old","new"]}`:           false,
		`{"days":14,"keys":["old","new"],"unknown":0}`: false,
		`{"days":14`: false,
	} {
		if matchesCheck(check, []byte(data)) != want {
			t.Errorf("unexpected score for %s", data)
		}
	}
}

func TestRegionalRolloutCitesAbsentOverride(t *testing.T) {
	fixture := regionalRollout()
	review, err := resolveQuantum(fixture, fixture.citations)
	if err != nil || len(review.Untracked) != 0 {
		t.Fatalf("resolve: %v, untracked: %v", err, review.Untracked)
	}
	paths := review.ReviewPaths
	overrideID := fmt.Sprintf("git:%q:%s", fixture.id, euOverride)
	for id, want := range map[string][]string{
		"eu-workers": {"eu-workers@1", overrideID + "@1", overrideID + "@2"},
		"drain":      {"drain@1", overrideID + "@1", overrideID + "@2"},
		"capacity":   {"capacity@1", "eu-workers@1", overrideID + "@1", overrideID + "@2"},
	} {
		if !slices.Equal(paths[id], want) {
			t.Errorf("%s: got %v, want %v", id, paths[id], want)
		}
	}
	if len(paths["us-workers"]) != 0 || len(paths["us-capacity"]) != 0 {
		t.Fatalf("EU override affected US decisions: %v", paths)
	}

	for _, bad := range []string{euOverride, absentCitationPrefix + defaultsFile, absentCitationPrefix + "inputs/../eu.json"} {
		citations := maps.Clone(fixture.citations)
		citations["eu-workers"] = []string{bad}
		citations["drain"] = []string{defaultsFile, poolFile}
		review, err := resolveQuantum(fixture, citations)
		if err != nil || !slices.Equal(review.Untracked, []string{"eu-workers", "capacity"}) || !slices.Equal(review.Unclassified, []string{euOverride}) {
			t.Errorf("invalid citation %q: coverage %+v, error %v", bad, review, err)
		}
	}
}

func TestStressSelectedEvidenceReview(t *testing.T) {
	for _, fixture := range []scenario{regionalRollout(), eventMigration()} {
		t.Run(fixture.id, func(t *testing.T) {
			citations := maps.Clone(fixture.citations)
			maps.Copy(citations, fixture.quantumCitations)
			review, err := resolveQuantum(fixture, citations)
			if err != nil || len(review.Untracked) != 0 || len(review.Unclassified) != 0 {
				t.Fatalf("resolve: %v, untracked: %v, unclassified: %v", err, review.Untracked, review.Unclassified)
			}
			paths := review.ReviewPaths
			if len(paths) != len(fixture.labels) {
				t.Fatalf("review paths = %v, want IDs %v", paths, fixture.labels)
			}
			for id := range fixture.labels {
				if len(paths[id]) == 0 {
					t.Errorf("missing review path for %q", id)
				}
			}
		})
	}
}

func TestReviewPayloadIncludesBothChangedSources(t *testing.T) {
	fixture := eventMigration()
	review, err := resolveQuantum(fixture, fixture.citations)
	if err != nil {
		t.Fatal(err)
	}
	changes := review.ReviewChanges["billing"]
	if len(changes) != 2 || !strings.HasSuffix(changes[0].Before.Source, ":"+v1File) || !strings.HasSuffix(changes[1].Before.Source, ":"+registryFile) ||
		!strings.Contains(changes[1].After.Value, "order-v2.json") {
		t.Fatalf("billing review changes: %+v", changes)
	}
	if !slices.Equal(review.Unclassified, []string{"inputs/contracts/archive/order-v1.json", "inputs/contracts/order-v2.json"}) {
		t.Fatalf("unclassified schema paths: %v", review.Unclassified)
	}
	data, err := marshalAgentRequest(request{Phase: "review", Workflow: "quantum", quantumReview: review})
	if err != nil || !strings.Contains(string(data), `"quantum_review_changes"`) ||
		!strings.Contains(string(data), `"quantum_unclassified"`) || strings.Contains(string(data), `"quantum_review_paths"`) {
		t.Fatalf("unexpected reviewer payload: %s (%v)", data, err)
	}
}
