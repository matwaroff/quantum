package bench

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"quantum"
	"quantum/internal/gitevidence"
)

const absentCitationPrefix = "absent:"

type quantumReview struct {
	ReviewPaths   map[string][]string                 `json:"quantum_review_paths,omitempty"`
	ReviewChanges map[string][]quantum.EvidenceChange `json:"quantum_review_changes,omitempty"`
	Untracked     []string                            `json:"quantum_untracked,omitempty"`
	Unclassified  []string                            `json:"quantum_unclassified,omitempty"`
}

func resolveQuantum(fixture scenario, citations map[string][]string) (quantumReview, error) {
	var runtime quantum.Runtime
	refs := make(map[string]quantum.Ref)
	fact := func(path, content string) quantum.Entry {
		return quantum.Entry{ID: path, Kind: quantum.Fact, Scope: fixture.id, Text: content, Source: path}
	}
	for path, content := range fixture.before {
		ref, err := runtime.Record(fact(path, fmt.Sprintf("contents: %q", content)))
		if err != nil {
			return quantumReview{}, err
		}
		refs[path] = ref
	}
	absentPaths := make(map[string]quantum.Ref)
	selected := make(map[string]string)
	for _, item := range fixture.items {
		for _, citation := range citations[item.ID] {
			if file, selection, ok := parseSelectionCitation(citation); ok {
				if _, exists := selected[citation]; exists {
					continue
				}
				content, _, err := fixtureSelection(fixture.before, file, selection)
				if err != nil {
					continue
				}
				ref, err := runtime.Record(fact(citation, content))
				if err != nil {
					return quantumReview{}, err
				}
				refs[citation], selected[citation] = ref, content
				continue
			}
			path, absent := strings.CutPrefix(citation, absentCitationPrefix)
			if !absent || !strings.HasPrefix(path, "inputs/") {
				continue
			}
			if canonical, err := gitevidence.FilePath(path); err != nil || canonical != path {
				continue
			}
			if _, exists := refs[path]; exists {
				continue
			}
			if _, exists := absentPaths[path]; exists {
				continue
			}
			ref, err := runtime.Record(fact(path, "source absent"))
			if err != nil {
				return quantumReview{}, err
			}
			absentPaths[path] = ref
		}
	}
	pending := slices.Clone(fixture.items)
	for len(pending) > 0 {
		var deferred []item
		for _, item := range pending {
			evidence := citations[item.ID]
			var dependencies []quantum.Ref
			for _, id := range evidence {
				ref := refs[id]
				if path, absent := strings.CutPrefix(id, absentCitationPrefix); absent {
					ref = absentPaths[path]
				}
				if ref.Revision != 0 && !slices.Contains(dependencies, ref) {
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
				return quantumReview{}, err
			}
			refs[item.ID] = ref
		}
		if len(deferred) == len(pending) {
			break
		}
		pending = deferred
	}
	result := quantumReview{
		ReviewPaths:   make(map[string][]string),
		ReviewChanges: make(map[string][]quantum.EvidenceChange),
	}
	for _, item := range pending {
		result.Untracked = append(result.Untracked, item.ID)
	}
	added := make(map[string]bool)
	for path := range fixture.after {
		if _, exists := fixture.before[path]; !exists {
			added[path] = true
		}
	}
	for path := range fixture.before {
		content := "source removed"
		if after, exists := fixture.after[path]; exists {
			content = fmt.Sprintf("contents: %q", after)
		}
		if _, err := runtime.Record(fact(path, content)); err != nil {
			return quantumReview{}, err
		}
	}
	for path := range absentPaths {
		delete(added, path)
		if after, exists := fixture.after[path]; exists {
			if _, err := runtime.Record(fact(path, fmt.Sprintf("contents: %q", after))); err != nil {
				return quantumReview{}, err
			}
		}
	}
	for citation, before := range selected {
		file, selection, _ := parseSelectionCitation(citation)
		after, inputs, err := fixtureSelection(fixture.after, file, selection)
		for _, input := range inputs {
			delete(added, input)
		}
		if err != nil {
			after = err.Error()
		}
		if after != before {
			if _, err := runtime.Record(fact(citation, after)); err != nil {
				return quantumReview{}, err
			}
		}
	}
	for _, row := range runtime.Resolve(fixture.id).Review {
		path := make([]string, 0, len(row.Path)+1)
		for _, ref := range row.Path {
			path = append(path, ref.String())
		}
		result.ReviewPaths[row.Item.ID] = append(path, row.Replacement.String())
		result.ReviewChanges[row.Item.ID] = row.Changes
	}
	for path := range added {
		result.Unclassified = append(result.Unclassified, path)
	}
	slices.Sort(result.Unclassified)
	return result, nil
}

func parseSelectionCitation(citation string) (string, quantum.GitSelection, bool) {
	kind, source, _ := strings.Cut(citation, ":")
	file, argument, found := strings.Cut(source, "#")
	selection := quantum.GitSelection{Kind: kind, Argument: argument}
	if !found || !strings.HasPrefix(file, "inputs/") ||
		kind == gitevidence.EventRoute && !strings.HasPrefix(argument, "inputs/") {
		return "", selection, false
	}
	canonical, err := gitevidence.FilePath(file)
	return file, selection, err == nil && canonical == file && gitevidence.ValidateSelection(selection) == nil
}

func fixtureSelection(files map[string]string, file string, selection quantum.GitSelection) (string, []string, error) {
	var inputs []string
	value, err := gitevidence.Select(file, selection, func(path string) ([]byte, error) {
		inputs = append(inputs, path)
		content, exists := files[path]
		if !exists {
			return nil, fmt.Errorf("%w: source %q absent", gitevidence.ErrUnavailable, path)
		}
		return []byte(content), nil
	})
	return value, inputs, err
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
