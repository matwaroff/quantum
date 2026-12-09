package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"quantum"
	"quantum/internal/gitevidence"
)

const AbsentCitationPrefix = "absent:"

type CaptureItem struct {
	ID        string       `json:"id"`
	Kind      quantum.Kind `json:"kind"`
	Text      string       `json:"text"`
	Source    string       `json:"source"`
	Citations []string     `json:"citations"`
}

type GitCapture struct {
	Commit string `json:"commit"`
	quantum.Resolution
}

// CaptureGit refreshes existing evidence and optionally records a batch of
// conclusions and their citations in one transaction. A nil batch reuses the
// recorded conclusions, including any that still need review.
func CaptureGit(ctx context.Context, db, scope string, snapshot gitevidence.Snapshot, items []CaptureItem) (GitCapture, error) {
	var result GitCapture
	err := update(db, func(tx *writeTx) error {
		checkpoint, err := tx.gitCheckpoint(scope, snapshot.Repository)
		if err != nil {
			return err
		}
		advance := checkpoint.Commit != snapshot.Commit
		switch {
		case checkpoint.Commit != "":
			if advance {
				if _, err := tx.refreshGit(ctx, scope, snapshot, &checkpoint); err != nil {
					return err
				}
			}
		case items == nil:
			return fmt.Errorf("scope %q has no Git capture", scope)
		}
		if items != nil {
			if err := tx.captureBatch(ctx, scope, snapshot, items, &checkpoint); err != nil {
				return err
			}
		}
		result = GitCapture{Commit: snapshot.Commit, Resolution: checkpoint.resolve(tx.runtime, scope)}
		if err := ctx.Err(); err != nil {
			return err
		}
		if advance || items != nil {
			checkpoint.Snapshot = snapshot
			return tx.saveGitCheckpoint(scope, checkpoint)
		}
		return nil
	})
	if err != nil {
		return GitCapture{}, err
	}
	return result, nil
}

func (tx *writeTx) captureBatch(ctx context.Context, scope string, snapshot gitevidence.Snapshot, items []CaptureItem, checkpoint *gitCheckpoint) error {
	ids := make(map[string]bool, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Text) == "" || strings.TrimSpace(item.Source) == "" ||
			(item.Kind != quantum.Decision && item.Kind != quantum.Plan) {
			return fmt.Errorf("capture items require an ID, decision or plan kind, text, and source")
		}
		if ids[item.ID] {
			return fmt.Errorf("duplicate capture item %q", item.ID)
		}
		ids[item.ID] = true
	}

	refs := make(map[string]quantum.Ref)
	pending := pathSet(checkpoint.Unclassified)
	// An invalid citation has a zero ref so other items sharing it do not
	// repeat the same validation. Item IDs are assigned only after recording.
	for _, item := range items {
		for _, citation := range item.Citations {
			if _, checked := refs[citation]; ids[citation] || checked {
				continue
			}
			id, path, absent, selection, err := parseCitation(citation)
			id = fmt.Sprintf("git:%q:%s", scope, id)
			if err != nil || ids[id] {
				refs[citation] = quantum.Ref{}
				continue
			}
			ref, err := tx.trackGit(ctx, scope, id, path, snapshot, absent, selection, checkpoint, pending)
			if err != nil && !errors.Is(err, gitevidence.ErrUnavailable) {
				return err
			}
			refs[citation] = ref
		}
	}
	checkpoint.Unclassified = sortedPaths(pending)
	if checkpoint.Unresolved == nil {
		checkpoint.Unresolved = make(map[string][]string)
	}
	remaining := slices.Clone(items)
	for len(remaining) > 0 {
		var deferred []CaptureItem
		for _, item := range remaining {
			var dependencies []quantum.Ref
			var missing []string
			for _, citation := range item.Citations {
				if ref := refs[citation]; ref.Revision == 0 {
					missing = append(missing, citation)
				} else if !slices.Contains(dependencies, ref) {
					dependencies = append(dependencies, ref)
				}
			}
			if len(missing) != 0 || len(dependencies) == 0 {
				checkpoint.Unresolved[item.ID] = missing
				deferred = append(deferred, item)
				continue
			}
			ref, err := tx.record(quantum.Entry{
				ID: item.ID, Scope: scope, Kind: item.Kind, Text: item.Text,
				Source: item.Source, DependsOn: dependencies,
			})
			if err != nil {
				return err
			}
			refs[item.ID] = ref
			delete(checkpoint.Unresolved, item.ID)
		}
		if len(deferred) == len(remaining) {
			break
		}
		remaining = deferred
	}
	return nil
}

func parseCitation(citation string) (id, path string, absent bool, selection *quantum.GitSelection, err error) {
	path, absent = strings.CutPrefix(citation, AbsentCitationPrefix)
	id = path
	kind, source, _ := strings.Cut(citation, ":")
	if kind == gitevidence.JSONPointer || kind == gitevidence.EventRoute {
		var argument string
		var found bool
		path, argument, found = strings.Cut(source, "#")
		selection = &quantum.GitSelection{Kind: kind, Argument: argument}
		if !found || gitevidence.ValidateSelection(*selection) != nil {
			return "", "", false, nil, fmt.Errorf("invalid selector citation %q", citation)
		}
	}
	if normalized, err := gitevidence.FilePath(path); err != nil || normalized != path {
		return "", "", false, nil, fmt.Errorf("invalid citation path %q", path)
	}
	return id, path, absent, selection, nil
}

func (checkpoint gitCheckpoint) resolve(runtime *quantum.Runtime, scope string) quantum.Resolution {
	result := runtime.Resolve(scope)
	result.Unclassified = checkpoint.Unclassified
	if len(checkpoint.Unresolved) == 0 {
		return result
	}
	result.Unresolved = checkpoint.Unresolved
	result.Current = slices.DeleteFunc(result.Current, func(item quantum.Knowledge) bool {
		_, unresolved := checkpoint.Unresolved[item.ID]
		return unresolved
	})
	return result
}
