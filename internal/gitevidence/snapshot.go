// Package gitevidence reads repository evidence from committed Git objects.
package gitevidence

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
)

type Snapshot struct {
	Repository string
	Commit     string
}

// Open resolves a revision once so subsequent reads use an immutable snapshot.
func Open(ctx context.Context, dir, revision string) (Snapshot, error) {
	root, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Snapshot{}, err
	}
	repo, err := filepath.EvalSymlinks(string(bytes.TrimRight(root, "\r\n")))
	if err != nil {
		return Snapshot{}, fmt.Errorf("resolve repository path: %w", err)
	}
	commit, err := git(ctx, repo, "rev-parse", "--verify", "--end-of-options", revision+"^{commit}")
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Repository: repo, Commit: strings.TrimSpace(string(commit))}, nil
}

func FilePath(name string) (string, error) {
	path := filepath.ToSlash(name)
	if path == "." || !fs.ValidPath(path) || filepath.VolumeName(name) != "" || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("expected a file path relative to the repository root, got %q", name)
	}
	return path, nil
}

// Blob returns an empty object ID when the path has no file in the commit.
func (s Snapshot) Blob(ctx context.Context, path string) (string, error) {
	listing, err := git(ctx, s.Repository, "--literal-pathspecs", "ls-tree", "-z", "--full-tree", s.Commit, "--", path)
	if err != nil || len(listing) == 0 {
		return "", err
	}
	entry, rest, ok := bytes.Cut(listing, []byte{0})
	metadata, name, hasName := bytes.Cut(entry, []byte{'\t'})
	fields := bytes.Fields(metadata)
	if !ok || len(rest) != 0 || !hasName || string(name) != path || len(fields) != 3 {
		return "", fmt.Errorf("unexpected Git tree entry for %q at %s", path, s.Commit)
	}
	if string(fields[1]) != "blob" {
		return "", nil
	}
	return string(fields[2]), nil
}

func (s Snapshot) RequireDescendant(ctx context.Context, previous string) error {
	if previous == s.Commit {
		return nil
	}
	_, err := git(ctx, s.Repository, "merge-base", "--is-ancestor", previous, s.Commit)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return fmt.Errorf("commit %s does not descend from last checked commit %s", s.Commit, previous)
	}
	return err
}

func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-replace-objects", "-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return nil, fmt.Errorf("git %s: %w: %s", args[0], err, bytes.TrimSpace(exit.Stderr))
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}
