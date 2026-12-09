// Package gitevidence reads repository evidence from committed Git objects.
package gitevidence

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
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

func (s Snapshot) ReadBlob(ctx context.Context, blob string) ([]byte, error) {
	return git(ctx, s.Repository, "cat-file", "blob", blob)
}

// PreviewBlob shows small text values inline. Larger and binary files retain their blob reference.
func (s Snapshot) PreviewBlob(ctx context.Context, blob string) (string, error) {
	size, err := git(ctx, s.Repository, "cat-file", "-s", blob)
	if err != nil {
		return "", err
	}
	length, err := strconv.ParseInt(strings.TrimSpace(string(size)), 10, 64)
	if err != nil {
		return "", fmt.Errorf("read size of Git blob %s: %w", blob, err)
	}
	if length > 320 {
		return "", nil
	}
	return s.preview(ctx, blob)
}

func (s Snapshot) preview(ctx context.Context, blob string) (string, error) {
	data, err := s.ReadBlob(ctx, blob)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) || bytes.ContainsRune(data, 0) {
		return "", nil
	}
	var compact bytes.Buffer
	if json.Compact(&compact, data) == nil {
		return compact.String(), nil
	}
	return strings.TrimSpace(string(data)), nil
}

type Candidate struct {
	Path    string `json:"path"`
	Preview string `json:"preview,omitempty"`
}

// Candidates lists committed files with inline previews for small text blobs.
func (s Snapshot) Candidates(ctx context.Context, prefix string) ([]Candidate, error) {
	args := []string{"--literal-pathspecs", "ls-tree", "-rlz", "--full-tree", s.Commit}
	if prefix != "" {
		args = append(args, "--", prefix)
	}
	output, err := git(ctx, s.Repository, args...)
	if err != nil {
		return nil, err
	}
	candidates := []Candidate{}
	previews := make(map[string]string)
	for _, entry := range bytes.Split(bytes.TrimSuffix(output, []byte{0}), []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		metadata, name, ok := bytes.Cut(entry, []byte{'\t'})
		fields := bytes.Fields(metadata)
		if !ok || len(fields) != 4 {
			return nil, fmt.Errorf("unexpected Git tree entry at %s", s.Commit)
		}
		if string(fields[1]) != "blob" {
			continue
		}
		length, err := strconv.ParseInt(string(fields[3]), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("read size of Git path %q: %w", name, err)
		}
		candidate := Candidate{Path: string(name)}
		if length <= 320 {
			blob := string(fields[2])
			preview, ok := previews[blob]
			if !ok {
				preview, err = s.preview(ctx, blob)
				if err != nil {
					return nil, err
				}
				previews[blob] = preview
			}
			candidate.Preview = preview
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

// ChangedPaths reports every changed path between two committed trees.
func (s Snapshot) ChangedPaths(ctx context.Context, previous string) (map[string]byte, error) {
	if previous == s.Commit {
		return nil, nil
	}
	output, err := git(ctx, s.Repository, "diff", "--name-status", "-z", "--no-renames", "--ignore-submodules=none", previous, s.Commit, "--")
	if err != nil || len(output) == 0 {
		return nil, err
	}
	fields := bytes.Split(output, []byte{0})
	if len(fields)%2 != 1 || len(fields[len(fields)-1]) != 0 {
		return nil, fmt.Errorf("unexpected Git path changes at %s", s.Commit)
	}
	changed := make(map[string]byte, len(fields)/2)
	for i := 0; i < len(fields)-1; i += 2 {
		switch string(fields[i]) {
		case "A", "D", "M", "T":
			changed[string(fields[i+1])] = fields[i][0]
		default:
			return nil, fmt.Errorf("unexpected Git path status %q", fields[i])
		}
	}
	return changed, nil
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
