package bench

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"quantum"
)

func resolveQuantum(fixture scenario, citations map[string][]string) (map[string][]string, []string, error) {
	var runtime quantum.Runtime
	refs := make(map[string]quantum.Ref)
	fact := func(path, content string) quantum.Entry {
		return quantum.Entry{ID: path, Kind: quantum.Fact, Scope: fixture.id, Text: content, Source: path}
	}
	for path, content := range fixture.before {
		ref, err := runtime.Record(fact(path, fmt.Sprintf("contents: %q", content)))
		if err != nil {
			return nil, nil, err
		}
		refs[path] = ref
	}
	pending := slices.Clone(items)
	for len(pending) > 0 {
		var deferred []item
		for _, item := range pending {
			evidence := citations[item.ID]
			var dependencies []quantum.Ref
			for _, id := range evidence {
				if ref, exists := refs[id]; exists && !slices.Contains(dependencies, ref) {
					dependencies = append(dependencies, ref)
				}
			}
			if len(dependencies) == 0 || len(dependencies) != len(evidence) {
				deferred = append(deferred, item)
				continue
			}
			ref, err := runtime.Record(quantum.Entry{ID: item.ID, Kind: quantum.Kind(item.Kind),
				Scope: fixture.id, Text: item.Text, Source: "agent handoff", DependsOn: dependencies})
			if err != nil {
				return nil, nil, err
			}
			refs[item.ID] = ref
		}
		if len(deferred) == len(pending) {
			break
		}
		pending = deferred
	}
	var untracked []string
	for _, item := range pending {
		untracked = append(untracked, item.ID)
	}
	for path := range fixture.before {
		content := "source removed"
		if after, exists := fixture.after[path]; exists {
			content = fmt.Sprintf("contents: %q", after)
		}
		if _, err := runtime.Record(fact(path, content)); err != nil {
			return nil, nil, err
		}
	}
	paths := make(map[string][]string)
	for _, row := range runtime.Resolve(fixture.id).Review {
		path := make([]string, 0, len(row.Path)+1)
		for _, ref := range row.Path {
			path = append(path, ref.String())
		}
		paths[row.Item.ID] = append(path, row.Replacement.String())
	}
	return paths, untracked, nil
}

func smoke(ctx context.Context, dir string, req request) (response, error) {
	switch req.Phase {
	case "capture":
		return response{Citations: map[string][]string{
			"expiry": {storePath}, "rollout": {"expiry"}, "cookies": {cookiePath},
		}}, nil
	case "review":
		var review []finding
		if req.Workflow == "quantum" {
			for _, item := range items {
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
