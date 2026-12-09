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
	Unclassified    []string            `json:"unclassified,omitempty"`
	SelectionInputs map[string][]string `json:"selection_inputs,omitempty"`
	Unresolved      map[string][]string `json:"unresolved,omitempty"`
}

// TrackGit binds an evidence ID to a file, its expected absence, or a selected value.
func TrackGit(ctx context.Context, db, scope, id, path string, snapshot gitevidence.Snapshot, absent bool, selection *quantum.GitSelection) (quantum.Ref, error) {
	var ref quantum.Ref
	err := update(db, func(tx *writeTx) error {
		checkpoint, err := tx.gitCheckpoint(scope, snapshot.Repository)
		if err != nil {
			return err
		}
		if checkpoint.Commit != "" && checkpoint.Commit != snapshot.Commit {
			return fmt.Errorf("scope %q is at commit %s. Refresh the scope before tracking a file at %s", scope, checkpoint.Commit, snapshot.Commit)
		}
		pending := pathSet(checkpoint.Unclassified)
		ref, err = tx.trackGit(ctx, scope, id, path, snapshot, absent, selection, &checkpoint, pending)
		if err != nil {
			return err
		}
		checkpoint.Snapshot = snapshot
		checkpoint.Unclassified = sortedPaths(pending)
		return tx.saveGitCheckpoint(scope, checkpoint)
	})
	if err != nil {
		return quantum.Ref{}, err
	}
	return ref, nil
}

func (tx *writeTx) trackGit(ctx context.Context, scope, id, path string, snapshot gitevidence.Snapshot, absent bool, selection *quantum.GitSelection, checkpoint *gitCheckpoint, pending map[string]bool) (quantum.Ref, error) {
	if err := ctx.Err(); err != nil {
		return quantum.Ref{}, err
	}
	if selection != nil {
		if absent {
			return quantum.Ref{}, errors.New("a value selection cannot be tracked with -absent")
		}
		if err := gitevidence.ValidateSelection(*selection); err != nil {
			return quantum.Ref{}, err
		}
	}
	previous, lookupErr := tx.runtime.Latest(id)
	if lookupErr == nil && previous.Scope == scope && previous.Git != nil && previous.Git.Path == path &&
		sameSelection(previous.Git.Selection, selection) {
		if err := checkPresence(path, previous.Git.Blob, snapshot.Commit, absent); err != nil {
			return quantum.Ref{}, err
		}
		if selection != nil && previous.Git.Selection.Value == "" {
			return quantum.Ref{}, fmt.Errorf("%w: %s", gitevidence.ErrUnavailable, previous.Text)
		}
		return quantum.Ref{ID: previous.ID, Revision: previous.Revision}, nil
	}
	blob, err := snapshot.Blob(ctx, path)
	if err != nil {
		return quantum.Ref{}, err
	}
	if err := checkPresence(path, blob, snapshot.Commit, absent); err != nil {
		return quantum.Ref{}, err
	}
	if lookupErr == nil {
		return quantum.Ref{}, fmt.Errorf("evidence ID %q is already in use", id)
	}
	entry, err := gitEntry(ctx, scope, id, path, blob, snapshot, selection)
	if err != nil {
		return quantum.Ref{}, err
	}
	if absent {
		entry.Text = fmt.Sprintf("Git file %q is absent", path)
	}
	ref, err := tx.record(entry)
	if err != nil {
		return quantum.Ref{}, err
	}
	checkpoint.classify(pending, id, entry.Git)
	return ref, nil
}

func checkPresence(path, blob, commit string, absent bool) error {
	if blob == "" && !absent {
		return fmt.Errorf("%w: no tracked file %q at commit %s", gitevidence.ErrUnavailable, path, commit)
	}
	if blob != "" && absent {
		return fmt.Errorf("%w: expected %q to be absent at commit %s, but a file exists", gitevidence.ErrUnavailable, path, commit)
	}
	return nil
}

// RefreshGit records changed evidence and advances the scope together.
func RefreshGit(ctx context.Context, db, scope string, snapshot gitevidence.Snapshot) (GitRefresh, error) {
	var result GitRefresh
	err := update(db, func(tx *writeTx) error {
		checkpoint, err := tx.gitCheckpoint(scope, snapshot.Repository)
		if err != nil {
			return err
		}
		if checkpoint.Commit == "" {
			return fmt.Errorf("scope %q has no tracked Git files", scope)
		}
		advance := checkpoint.Commit != snapshot.Commit
		result, err = tx.refreshGit(ctx, scope, snapshot, &checkpoint)
		if err != nil || !advance {
			return err
		}
		return tx.saveGitCheckpoint(scope, checkpoint)
	})
	if err != nil {
		return GitRefresh{}, err
	}
	return result, nil
}

func (tx *writeTx) refreshGit(ctx context.Context, scope string, snapshot gitevidence.Snapshot, checkpoint *gitCheckpoint) (GitRefresh, error) {
	result := GitRefresh{Commit: snapshot.Commit, Changed: []quantum.Ref{}, Unchanged: []quantum.Ref{}}
	if err := snapshot.RequireDescendant(ctx, checkpoint.Commit); err != nil {
		return result, err
	}
	delta, err := snapshot.ChangedPaths(ctx, checkpoint.Commit)
	if err != nil {
		return result, err
	}
	pending := pathSet(checkpoint.Unclassified)
	for path, status := range delta {
		switch status {
		case 'A':
			pending[path] = true
		case 'D':
			delete(pending, path)
		}
	}
	for _, previous := range tx.runtime.GitFacts(scope) {
		ref := quantum.Ref{ID: previous.ID, Revision: previous.Revision}
		evidence := previous.Git
		inputs, known := checkpoint.SelectionInputs[previous.ID]
		affected := delta[evidence.Path] != 0 || slices.ContainsFunc(inputs, func(path string) bool { return delta[path] != 0 })
		// Older checkpoints did not save current selector inputs. Rebuild
		// their coverage on the first advance, even when the delta is empty.
		legacy := evidence.Selection != nil && !known && checkpoint.Commit != snapshot.Commit
		if !affected && !legacy {
			result.Unchanged = append(result.Unchanged, ref)
			continue
		}
		blob, err := snapshot.Blob(ctx, evidence.Path)
		if err != nil {
			return result, err
		}
		selection := evidence.Selection
		if selection == nil && blob == evidence.Blob {
			result.Unchanged = append(result.Unchanged, ref)
			continue
		}
		entry, err := gitEntry(ctx, scope, previous.ID, evidence.Path, blob, snapshot, selection)
		if err != nil && !errors.Is(err, gitevidence.ErrUnavailable) {
			return result, err
		}
		checkpoint.classify(pending, previous.ID, entry.Git)
		if selection != nil && entry.Git.Selection.Value == selection.Value &&
			(selection.Value != "" || entry.Text == previous.Text) {
			result.Unchanged = append(result.Unchanged, ref)
			continue
		}
		ref, err = tx.record(entry)
		if err != nil {
			return result, err
		}
		result.Changed = append(result.Changed, ref)
	}
	checkpoint.Snapshot = snapshot
	checkpoint.Unclassified = sortedPaths(pending)
	result.Unclassified = checkpoint.Unclassified
	return result, ctx.Err()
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

func (checkpoint *gitCheckpoint) classify(pending map[string]bool, id string, evidence *quantum.GitEvidence) {
	delete(pending, evidence.Path)
	if evidence.Selection != nil {
		inputs := make([]string, 0, len(evidence.Selection.Inputs))
		for _, input := range evidence.Selection.Inputs {
			delete(pending, input.Path)
			inputs = append(inputs, input.Path)
		}
		if checkpoint.SelectionInputs == nil {
			checkpoint.SelectionInputs = make(map[string][]string)
		}
		checkpoint.SelectionInputs[id] = inputs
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
