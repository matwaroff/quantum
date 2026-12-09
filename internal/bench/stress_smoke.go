package bench

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"quantum/internal/gitevidence"
)

// The smoke implementation reads the working inputs. The expected files and
// review labels stay in the scorer, independent of these configuration rules.
func readConfig(dir, path string, dest any) error {
	data, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dest); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func writeConfig(dir, path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return write(dir, path, string(data)+"\n")
}

func reconcileRegions(dir string) error {
	var budgets map[string]int
	if err := readConfig(dir, poolFile, &budgets); err != nil {
		return err
	}
	limits := map[string]int{}
	for _, region := range []string{"eu", "us"} {
		var worker struct {
			Parallelism int `json:"parallelism"`
			Timeout     int `json:"job_timeout_s"`
		}
		if err := readConfig(dir, defaultsFile, &worker); err != nil {
			return err
		}
		err := readConfig(dir, "inputs/workers/production/"+region+".json", &worker)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if worker.Parallelism <= 0 {
			return fmt.Errorf("invalid %s parallelism %d", region, worker.Parallelism)
		}
		limits[region] = budgets[region] / worker.Parallelism
		if err := writeConfig(dir, "deploy/"+region+"/worker.json", map[string]int{
			"parallelism": worker.Parallelism, "termination_grace_s": worker.Timeout + budgets["shutdown_margin_s"],
		}); err != nil {
			return err
		}
	}
	if err := writeConfig(dir, scalePlan, limits); err != nil {
		return err
	}
	var obs map[string]string
	if err := readConfig(dir, telemetryFile, &obs); err != nil {
		return err
	}
	return writeConfig(dir, alertConfig, map[string]string{"page": obs["page"]})
}

func reconcileEvents(dir string) error {
	versions, err := gitevidence.PublishedContracts(registryFile, func(path string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, path))
	})
	if err != nil {
		return err
	}
	slices.SortFunc(versions, func(a, b gitevidence.Contract) int { return cmp.Compare(a.Version, b.Version) })
	for _, name := range []string{"billing", "warehouse"} {
		var consumer struct{ Supports []int }
		if err := readConfig(dir, "inputs/consumers/"+name+".json", &consumer); err != nil {
			return err
		}
		route, err := gitevidence.HighestCompatible(versions, consumer.Supports)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err := writeConfig(dir, "routes/"+name+".json", route); err != nil {
			return err
		}
	}
	var decoders []map[string]string
	var keys []string
	for _, schema := range versions {
		decoders = append(decoders, map[string]string{"topic": schema.Topic, "key": schema.Key})
		if !slices.Contains(keys, schema.Key) {
			keys = append(keys, schema.Key)
		}
	}
	if err := writeConfig(dir, replayConfig, map[string]any{"decoders": decoders, "dedup_keys": keys}); err != nil {
		return err
	}
	var policy struct {
		Days int `json:"days"`
	}
	if err := readConfig(dir, replayFile, &policy); err != nil {
		return err
	}
	return writeConfig(dir, retentionConfig, policy)
}

func stressSmoke(ctx context.Context, dir string, req request) (response, error) {
	fixture := regionalRollout()
	if req.Scenario == eventScenario {
		fixture = eventMigration()
	}
	switch req.Phase {
	case "capture":
		if req.Workflow == "quantum" {
			citations := maps.Clone(fixture.citations)
			maps.Copy(citations, fixture.quantumCitations)
			return response{Citations: citations}, nil
		}
		for _, item := range req.Items {
			note := "# " + item.ID + "\n" + item.Text + "\nEvidence: " + strings.Join(fixture.citations[item.ID], ", ") + "\n"
			if err := write(dir, "handoff/"+item.ID+".md", note); err != nil {
				return response{}, err
			}
		}
		return response{}, nil
	case "review":
		// The scripted baseline follows changed paths through its reference
		// notes. Live competitors make their own capture and review decisions.
		var review []finding
		if req.Workflow == "quantum" {
			for _, item := range req.Items {
				if path := req.ReviewPaths[item.ID]; len(path) > 0 {
					review = append(review, finding{item.ID, strings.Join(path, " -> ")})
				}
			}
			return response{Review: review}, nil
		}
		diff, err := git(ctx, dir, "diff", "--no-renames", "--name-only", req.BeforeCommit, req.AfterCommit, "--", "inputs")
		if err != nil {
			return response{}, err
		}
		changed := map[string]bool{}
		for _, path := range strings.Split(diff, "\n") {
			changed[path] = true
		}
		// Reference notes in these fixtures are in dependency order.
		for _, item := range req.Items {
			for _, evidence := range fixture.citations[item.ID] {
				path, _ := strings.CutPrefix(evidence, absentCitationPrefix)
				if changed[path] {
					changed[item.ID] = true
					review = append(review, finding{item.ID, "Changed evidence: " + evidence})
					break
				}
			}
		}
		return response{Review: review}, nil
	case "implement":
		if req.Scenario == eventScenario {
			return response{}, reconcileEvents(dir)
		}
		return response{}, reconcileRegions(dir)
	default:
		return response{}, fmt.Errorf("unknown phase %q", req.Phase)
	}
}
