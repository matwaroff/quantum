package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"go.etcd.io/bbolt"

	"quantum"
	"quantum/internal/gitevidence"
)

const gitScopesBucket = "git-scopes-v1"

type GitRefresh struct {
	Commit       string        `json:"commit"`
	Changed      []quantum.Ref `json:"changed"`
	Unchanged    []quantum.Ref `json:"unchanged"`
	Unclassified []string      `json:"unclassified,omitempty"`
}

type gitCheckpoint struct {
	gitevidence.Snapshot
	Unclassified []string `json:"unclassified,omitempty"`
}

// TrackGit binds an evidence ID to a file, its expected absence, or a selected value.
func TrackGit(ctx context.Context, db, scope, id, path string, snapshot gitevidence.Snapshot, absent bool, selection *quantum.GitSelection) (quantum.Ref, error) {
	if selection != nil {
		if absent {
			return quantum.Ref{}, errors.New("a value selection cannot be tracked with -absent")
		}
		if err := gitevidence.ValidateSelection(*selection); err != nil {
			return quantum.Ref{}, err
		}
	}
	blob, err := snapshot.Blob(ctx, path)
	if err != nil {
		return quantum.Ref{}, err
	}
	if blob == "" && !absent {
		return quantum.Ref{}, fmt.Errorf("no tracked file %q at commit %s", path, snapshot.Commit)
	}
	if blob != "" && absent {
		return quantum.Ref{}, fmt.Errorf("expected %q to be absent at commit %s, but a file exists", path, snapshot.Commit)
	}
	entry, err := gitEntry(ctx, scope, id, path, blob, snapshot, selection)
	if err != nil {
		return quantum.Ref{}, err
	}
	if absent {
		entry.Text = fmt.Sprintf("Git file %q is absent", path)
	}
	var ref quantum.Ref
	err = update(db, func(tx *writeTx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		checkpoint, err := tx.gitCheckpoint(scope, snapshot.Repository)
		if err != nil {
			return err
		}
		if checkpoint.Commit != "" && checkpoint.Commit != snapshot.Commit {
			return fmt.Errorf("scope %q is at commit %s. Refresh the scope before tracking a file at %s", scope, checkpoint.Commit, snapshot.Commit)
		}
		if previous, err := tx.runtime.Latest(id); err == nil {
			if previous.Scope != scope || previous.Git == nil || previous.Git.Path != path ||
				!sameSelection(previous.Git.Selection, selection) {
				return fmt.Errorf("evidence ID %q is already in use", id)
			}
			ref = quantum.Ref{ID: previous.ID, Revision: previous.Revision}
			return nil
		}
		ref, err = tx.record(entry)
		if err != nil {
			return err
		}
		pending := pathSet(checkpoint.Unclassified)
		classifyPaths(pending, entry.Git)
		return tx.saveGitCheckpoint(scope, gitCheckpoint{Snapshot: snapshot, Unclassified: sortedPaths(pending)})
	})
	if err != nil {
		return quantum.Ref{}, err
	}
	return ref, nil
}

// RefreshGit records changed evidence and advances the scope together.
func RefreshGit(ctx context.Context, db, scope string, snapshot gitevidence.Snapshot) (GitRefresh, error) {
	result := GitRefresh{Commit: snapshot.Commit, Changed: []quantum.Ref{}, Unchanged: []quantum.Ref{}}
	err := update(db, func(tx *writeTx) error {
		checkpoint, err := tx.gitCheckpoint(scope, snapshot.Repository)
		if err != nil {
			return err
		}
		if checkpoint.Commit == "" {
			return fmt.Errorf("scope %q has no tracked Git files", scope)
		}
		if err := snapshot.RequireDescendant(ctx, checkpoint.Commit); err != nil {
			return err
		}
		added, removed, err := snapshot.ChangedPaths(ctx, checkpoint.Commit)
		if err != nil {
			return err
		}
		pending := pathSet(checkpoint.Unclassified)
		for _, path := range added {
			pending[path] = true
		}
		for _, path := range removed {
			delete(pending, path)
		}
		for _, previous := range tx.runtime.GitFacts(scope) {
			path := previous.Git.Path
			blob, err := snapshot.Blob(ctx, path)
			if err != nil {
				return err
			}
			selection := previous.Git.Selection
			if selection == nil && blob == previous.Git.Blob {
				classifyPaths(pending, previous.Git)
				result.Unchanged = append(result.Unchanged, quantum.Ref{ID: previous.ID, Revision: previous.Revision})
				continue
			}
			entry, err := gitEntry(ctx, scope, previous.ID, path, blob, snapshot, selection)
			if err != nil && !errors.Is(err, gitevidence.ErrUnavailable) {
				return err
			}
			classifyPaths(pending, entry.Git)
			if selection != nil && entry.Git.Selection.Value == selection.Value &&
				(selection.Value != "" || entry.Text == previous.Text) {
				result.Unchanged = append(result.Unchanged, quantum.Ref{ID: previous.ID, Revision: previous.Revision})
				continue
			}
			ref, err := tx.record(entry)
			if err != nil {
				return err
			}
			result.Changed = append(result.Changed, ref)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		result.Unclassified = sortedPaths(pending)
		return tx.saveGitCheckpoint(scope, gitCheckpoint{Snapshot: snapshot, Unclassified: result.Unclassified})
	})
	if err != nil {
		return GitRefresh{}, err
	}
	return result, nil
}

func readGitCheckpoint(tx *bbolt.Tx, scope string) (gitCheckpoint, error) {
	var checkpoint gitCheckpoint
	bucket := tx.Bucket([]byte(gitScopesBucket))
	if bucket == nil {
		return checkpoint, nil
	}
	data := bucket.Get([]byte(scope))
	if data == nil {
		return checkpoint, nil
	}
	if err := json.Unmarshal(data, &checkpoint); err != nil {
		return checkpoint, fmt.Errorf("decode Git checkpoint for %q: %w", scope, err)
	}
	return checkpoint, nil
}

func (tx *writeTx) gitCheckpoint(scope, repository string) (gitCheckpoint, error) {
	checkpoint, err := readGitCheckpoint(tx.Tx, scope)
	if err != nil {
		return checkpoint, err
	}
	if checkpoint.Commit != "" && checkpoint.Repository != repository {
		return checkpoint, fmt.Errorf("scope %q tracks files in repository %q", scope, checkpoint.Repository)
	}
	return checkpoint, nil
}

func (tx *writeTx) saveGitCheckpoint(scope string, checkpoint gitCheckpoint) error {
	bucket, err := tx.CreateBucketIfNotExists([]byte(gitScopesBucket))
	if err != nil {
		return err
	}
	data, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	return bucket.Put([]byte(scope), data)
}

func pathSet(paths []string) map[string]bool {
	set := make(map[string]bool, len(paths))
	for _, path := range paths {
		set[path] = true
	}
	return set
}

func sortedPaths(set map[string]bool) []string {
	var paths []string
	for path := range set {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return paths
}

func classifyPaths(pending map[string]bool, evidence *quantum.GitEvidence) {
	delete(pending, evidence.Path)
	if evidence.Selection != nil {
		for _, input := range evidence.Selection.Inputs {
			delete(pending, input.Path)
		}
	}
}

func sameSelection(a, b *quantum.GitSelection) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Kind == b.Kind && a.Argument == b.Argument
}

func gitEntry(ctx context.Context, scope, id, path, blob string, snapshot gitevidence.Snapshot, selection *quantum.GitSelection) (quantum.Entry, error) {
	text := fmt.Sprintf("Git file %q (blob %s)", path, blob)
	if blob == "" {
		text = fmt.Sprintf("Git file %q was deleted", path)
	}
	entry := quantum.Entry{
		Scope: scope, ID: id, Kind: quantum.Fact, Text: text,
		Source: fmt.Sprintf("%s@%s:%s", snapshot.Repository, snapshot.Commit, path),
		Git: &quantum.GitEvidence{
			Repository: snapshot.Repository, Path: path, Commit: snapshot.Commit,
			Blob: blob, Deleted: blob == "",
		},
	}
	if selection == nil {
		if blob != "" {
			var err error
			entry.Git.Preview, err = snapshot.PreviewBlob(ctx, blob)
			if err != nil {
				return entry, err
			}
		}
		return entry, nil
	}
	var inputs []quantum.GitInput
	read := func(file string) ([]byte, error) {
		object := blob
		if file != path {
			var err error
			object, err = snapshot.Blob(ctx, file)
			if err != nil {
				return nil, err
			}
			inputs = append(inputs, quantum.GitInput{Path: file, Blob: object})
		}
		if object == "" {
			return nil, fmt.Errorf("%w: Git file %q is absent", gitevidence.ErrUnavailable, file)
		}
		return snapshot.ReadBlob(ctx, object)
	}
	value, err := gitevidence.Select(path, *selection, read)
	entry.Git.Selection = &quantum.GitSelection{Kind: selection.Kind, Argument: selection.Argument, Value: value, Inputs: inputs}
	entry.Text = fmt.Sprintf("Git %s selection %q from %q: %s", selection.Kind, selection.Argument, path, value)
	if err != nil {
		entry.Text = fmt.Sprintf("Git %s selection %q from %q: %v", selection.Kind, selection.Argument, path, err)
	}
	return entry, err
}
