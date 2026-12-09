package bench

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"quantum"
	"quantum/internal/store"
)

const absentCitationPrefix = store.AbsentCitationPrefix

type quantumReview struct {
	ReviewPaths   map[string][]string                 `json:"quantum_review_paths,omitempty"`
	ReviewChanges map[string][]quantum.EvidenceChange `json:"quantum_review_changes,omitempty"`
	Untracked     []string                            `json:"quantum_untracked,omitempty"`
	Unclassified  []string                            `json:"quantum_unclassified,omitempty"`
}

func captureItems(items []item, citations map[string][]string) []store.CaptureItem {
	batch := make([]store.CaptureItem, 0, len(items))
	for _, item := range items {
		batch = append(batch, store.CaptureItem{
			ID: item.ID, Kind: quantum.Kind(item.Kind), Text: item.Text,
			Source: "agent handoff", Citations: citations[item.ID],
		})
	}
	return batch
}

func reviewFromCapture(capture store.GitCapture, items []item) quantumReview {
	result := quantumReview{
		ReviewPaths:   make(map[string][]string),
		ReviewChanges: make(map[string][]quantum.EvidenceChange),
		Unclassified:  slices.Clone(capture.Unclassified),
	}
	for _, item := range items {
		if _, unresolved := capture.Unresolved[item.ID]; unresolved {
			result.Untracked = append(result.Untracked, item.ID)
		}
	}
	for _, row := range capture.Review {
		path := make([]string, 0, len(row.Path)+1)
		for _, ref := range row.Path {
			path = append(path, ref.String())
		}
		result.ReviewPaths[row.Item.ID] = append(path, row.Replacement.String())
		result.ReviewChanges[row.Item.ID] = row.Changes
	}
	return result
}

func smoke(ctx context.Context, dir string, req request) (response, error) {
	if req.Scenario == regionScenario || req.Scenario == eventScenario {
		return stressSmoke(ctx, dir, req)
	}
	switch req.Phase {
	case "capture":
		return response{Citations: map[string][]string{
			"expiry": {storePath}, "rollout": {"expiry"}, "cookies": {cookiePath},
		}}, nil
	case "review":
		var review []finding
		if req.Workflow == "quantum" {
			for _, item := range req.Items {
				if path := req.ReviewPaths[item.ID]; len(path) > 0 {
					review = append(review, finding{item.ID, strings.Join(path, " -> ")})
				}
			}
		} else {
			diff, err := git(ctx, dir, "diff", "--name-only", req.BeforeCommit, req.AfterCommit, "--", "inputs")
			if err != nil {
				return response{}, err
			}
			for _, path := range strings.Split(diff, "\n") {
				switch path {
				case storePath:
					review = append(review, finding{"expiry", "session store changed"}, finding{"rollout", "expiry policy depends on session store"})
				case cookiePath:
					review = append(review, finding{"cookies", "cookie source changed"})
				}
			}
		}
		return response{Review: review}, nil
	case "implement":
		content, err := git(ctx, dir, "ls-tree", "--name-only", "HEAD", "--", storePath)
		if err != nil {
			return response{}, err
		}
		policy, rollout := "manual-review", "pause-rollout"
		if content != "" {
			store, err := git(ctx, dir, "show", "HEAD:"+storePath)
			if err != nil {
				return response{}, err
			}
			switch store {
			case "redis":
				policy, rollout = "redis-ttl", "check-redis-ttl"
			case "postgres":
				policy, rollout = "database-expiry", "check-database-expiry"
			default:
				return response{}, fmt.Errorf("unknown session store %q", store)
			}
		}
		if err := write(dir, expiryPath, policy+"\n"); err != nil {
			return response{}, err
		}
		return response{}, write(dir, rolloutPath, rollout+"\n")
	default:
		return response{}, fmt.Errorf("unknown phase %q", req.Phase)
	}
}
