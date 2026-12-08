package store

import (
	"context"
	"encoding/json"
	"fmt"

	"quantum"
	"quantum/internal/gitevidence"
)

const gitScopesBucket = "git-scopes-v1"

type GitRefresh struct {
	Commit    string        `json:"commit"`
	Changed   []quantum.Ref `json:"changed"`
	Unchanged []quantum.Ref `json:"unchanged"`
}

// TrackGit binds an evidence ID to a file in the scope's committed snapshot.
func TrackGit(ctx context.Context, db, scope, id, path string, snapshot gitevidence.Snapshot) (quantum.Ref, error) {
	blob, err := snapshot.Blob(ctx, path)
	if err != nil {
		return quantum.Ref{}, err
	}
	if blob == "" {
		return quantum.Ref{}, fmt.Errorf("no tracked file %q at commit %s", path, snapshot.Commit)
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
			if previous.Scope != scope || previous.Git == nil || previous.Git.Path != path {
				return fmt.Errorf("evidence ID %q is already in use", id)
			}
			ref = quantum.Ref{ID: previous.ID, Revision: previous.Revision}
			return nil
		}
		ref, err = tx.record(gitEntry(scope, id, path, blob, snapshot))
		if err != nil {
			return err
		}
		return tx.saveGitCheckpoint(scope, snapshot)
	})
	if err != nil {
		return quantum.Ref{}, err
	}
	return ref, nil
}

// RefreshGit records changed file identities and advances the scope together.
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
		for _, previous := range tx.runtime.Resolve(scope).Current {
			if previous.Git == nil {
				continue
			}
			path := previous.Git.Path
			blob, err := snapshot.Blob(ctx, path)
			if err != nil {
				return err
			}
			if blob == previous.Git.Blob {
				result.Unchanged = append(result.Unchanged, quantum.Ref{ID: previous.ID, Revision: previous.Revision})
				continue
			}
			ref, err := tx.record(gitEntry(scope, previous.ID, path, blob, snapshot))
			if err != nil {
				return err
			}
			result.Changed = append(result.Changed, ref)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.saveGitCheckpoint(scope, snapshot)
	})
	if err != nil {
		return GitRefresh{}, err
	}
	return result, nil
}

func (tx *writeTx) gitCheckpoint(scope, repository string) (gitevidence.Snapshot, error) {
	var snapshot gitevidence.Snapshot
	bucket := tx.Bucket([]byte(gitScopesBucket))
	if bucket == nil {
		return snapshot, nil
	}
	data := bucket.Get([]byte(scope))
	if data == nil {
		return snapshot, nil
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return snapshot, fmt.Errorf("decode Git checkpoint for %q: %w", scope, err)
	}
	if snapshot.Repository != repository {
		return snapshot, fmt.Errorf("scope %q tracks files in repository %q", scope, snapshot.Repository)
	}
	return snapshot, nil
}

func (tx *writeTx) saveGitCheckpoint(scope string, snapshot gitevidence.Snapshot) error {
	bucket, err := tx.CreateBucketIfNotExists([]byte(gitScopesBucket))
	if err != nil {
		return err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return bucket.Put([]byte(scope), data)
}

func gitEntry(scope, id, path, blob string, snapshot gitevidence.Snapshot) quantum.Entry {
	text := fmt.Sprintf("Git file %q (blob %s)", path, blob)
	if blob == "" {
		text = fmt.Sprintf("Git file %q was deleted", path)
	}
	return quantum.Entry{
		Scope: scope, ID: id, Kind: quantum.Fact, Text: text,
		Source: fmt.Sprintf("%s@%s:%s", snapshot.Repository, snapshot.Commit, path),
		Git: &quantum.GitEvidence{
			Repository: snapshot.Repository, Path: path, Commit: snapshot.Commit,
			Blob: blob, Deleted: blob == "",
		},
	}
}
