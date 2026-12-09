// Package quantum tracks decisions and plans against the evidence they used.
package quantum

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

type Kind string

const (
	Fact     Kind = "fact"
	Decision Kind = "decision"
	Plan     Kind = "plan"
)

// Ref identifies an immutable, one-based revision.
type Ref struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
}

func (r Ref) String() string { return fmt.Sprintf("%s@%d", r.ID, r.Revision) }

type Entry struct {
	ID        string       `json:"id"`
	Scope     string       `json:"scope"`
	Text      string       `json:"text"`
	Source    string       `json:"source"`
	Kind      Kind         `json:"kind"`
	DependsOn []Ref        `json:"depends_on,omitempty"`
	Git       *GitEvidence `json:"git,omitempty"`
}

// GitEvidence identifies a file or its absence in a committed snapshot.
type GitEvidence struct {
	Repository string        `json:"repository"`
	Path       string        `json:"path"`
	Commit     string        `json:"commit"`
	Blob       string        `json:"blob,omitempty"`
	Deleted    bool          `json:"deleted,omitempty"` // True when the snapshot has no file at Path.
	Selection  *GitSelection `json:"selection,omitempty"`
	Preview    string        `json:"preview,omitempty"`
}

// GitSelection specifies a value computed from the commit and records its JSON.
// An empty Value means the selection was unavailable at that commit.
type GitSelection struct {
	Kind     string     `json:"kind"`
	Argument string     `json:"argument"`
	Value    string     `json:"value,omitempty"`
	Inputs   []GitInput `json:"inputs,omitempty"`
}

// GitInput pins an additional source checked when evaluating a selection.
type GitInput struct {
	Path string `json:"path"`
	Blob string `json:"blob,omitempty"`
}

func (e Entry) clone() Entry {
	e.DependsOn = slices.Clone(e.DependsOn)
	if e.Git != nil {
		git := *e.Git
		if git.Selection != nil {
			selection := *git.Selection
			selection.Inputs = slices.Clone(selection.Inputs)
			git.Selection = &selection
		}
		e.Git = &git
	}
	return e
}

type Knowledge struct {
	Entry
	Revision int `json:"revision"`
}

func (k Knowledge) ref() Ref { return Ref{k.ID, k.Revision} }

func (k Knowledge) clone() Knowledge {
	k.Entry = k.Entry.clone()
	return k
}

type Review struct {
	Item        Knowledge        `json:"item"`
	Path        []Ref            `json:"path"`
	Replacement Ref              `json:"replacement"`
	Changes     []EvidenceChange `json:"changes"`
}

type EvidenceChange struct {
	Path   []Ref            `json:"path"`
	Before EvidenceRevision `json:"before"`
	After  EvidenceRevision `json:"after"`
}

type EvidenceRevision struct {
	Ref    Ref    `json:"ref"`
	Source string `json:"source"`
	Value  string `json:"value"`
	Blob   string `json:"blob,omitempty"`
}

func (k Knowledge) evidenceRevision() EvidenceRevision {
	v := EvidenceRevision{Ref: k.ref(), Source: k.Source, Value: k.Text}
	if k.Git != nil {
		v.Blob = k.Git.Blob
		switch {
		case k.Git.Selection != nil && k.Git.Selection.Value != "":
			v.Value = k.Git.Selection.Value
		case k.Git.Preview != "":
			v.Value = k.Git.Preview
		}
	}
	const maxBytes = 320
	if len(v.Value) > maxBytes {
		end := maxBytes
		for end > 0 && !utf8.RuneStart(v.Value[end]) {
			end--
		}
		v.Value = v.Value[:end] + "…"
	}
	return v
}

type Resolution struct {
	Current      []Knowledge         `json:"current"`
	Review       []Review            `json:"review"`
	Unclassified []string            `json:"unclassified,omitempty"`
	Unresolved   map[string][]string `json:"unresolved,omitempty"`
}

// Runtime holds an in-memory history. Its zero value is ready for use.
type Runtime struct {
	mu      sync.RWMutex
	history map[string][]Knowledge
	order   []string
}

// Read returns the exact revision an agent cited.
func (r *Runtime) Read(ref Ref) (Knowledge, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	history := r.history[ref.ID]
	if ref.Revision < 1 || ref.Revision > len(history) {
		return Knowledge{}, fmt.Errorf("unknown revision: %s", ref)
	}
	return history[ref.Revision-1].clone(), nil
}

// Latest returns the newest recorded revision, including entries awaiting review.
func (r *Runtime) Latest(id string) (Knowledge, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	history := r.history[id]
	if len(history) == 0 {
		return Knowledge{}, fmt.Errorf("unknown id: %s", id)
	}
	return history[len(history)-1].clone(), nil
}

// Record appends a revision only when content, source, or evidence changes.
func (r *Runtime) Record(entry Entry) (Ref, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch entry.Kind {
	case Fact:
		if len(entry.DependsOn) != 0 {
			return Ref{}, errors.New("facts must be independent")
		}
	case Decision, Plan:
		if len(entry.DependsOn) == 0 {
			return Ref{}, errors.New("conclusions must cite evidence")
		}
	default:
		return Ref{}, fmt.Errorf("unknown knowledge kind: %q", entry.Kind)
	}
	for _, field := range []string{entry.ID, entry.Scope, entry.Text, entry.Source} {
		if strings.TrimSpace(field) == "" {
			return Ref{}, errors.New("knowledge requires an id, scope, text and source")
		}
	}
	if git := entry.Git; git != nil {
		if entry.Kind != Fact || git.Repository == "" || git.Path == "" || git.Commit == "" || git.Deleted != (git.Blob == "") {
			return Ref{}, errors.New("invalid Git evidence")
		}
	}
	history := r.history[entry.ID]
	if len(history) > 0 && (history[0].Scope != entry.Scope || history[0].Kind != entry.Kind) {
		return Ref{}, fmt.Errorf("kind and scope are fixed for %s", entry.ID)
	}

	entry = entry.clone()
	slices.SortFunc(entry.DependsOn, func(a, b Ref) int { return strings.Compare(a.ID, b.ID) })
	for i, dep := range entry.DependsOn {
		if i > 0 && dep.ID == entry.DependsOn[i-1].ID {
			return Ref{}, fmt.Errorf("duplicate dependency: %s", dep.ID)
		}
		versions := r.history[dep.ID]
		if dep.Revision < 1 || dep.Revision > len(versions) {
			return Ref{}, fmt.Errorf("unknown revision: %s", dep)
		}
		if versions[dep.Revision-1].Scope != entry.Scope {
			return Ref{}, errors.New("dependencies must share a scope")
		}
		_, err := r.trace(dep, entry.ID)
		if err != nil {
			return Ref{}, err
		}
	}
	if len(history) > 0 {
		prev := history[len(history)-1]
		if prev.Text == entry.Text && prev.Source == entry.Source && slices.Equal(prev.DependsOn, entry.DependsOn) && sameGit(prev.Git, entry.Git) {
			return prev.ref(), nil
		}
	} else {
		r.order = append(r.order, entry.ID)
	}
	if r.history == nil {
		r.history = make(map[string][]Knowledge)
	}
	item := Knowledge{entry, len(history) + 1}
	r.history[entry.ID] = append(history, item)
	return item.ref(), nil
}

func sameGit(a, b *GitEvidence) bool {
	if a == nil || b == nil {
		return a == b
	}
	left, right := *a, *b
	left.Selection, right.Selection = nil, nil
	if left != right {
		return false
	}
	x, y := a.Selection, b.Selection
	if x == nil || y == nil {
		return x == y
	}
	return x.Kind == y.Kind && x.Argument == y.Argument && x.Value == y.Value && slices.Equal(x.Inputs, y.Inputs)
}

// Resolve returns a consistent snapshot in insertion order within each group.
func (r *Runtime) Resolve(scope string) Resolution {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var result Resolution
	for _, id := range r.order {
		history := r.history[id]
		item := history[len(history)-1]
		if item.Scope != scope {
			continue
		}
		changes, _ := r.trace(item.ref(), "")
		if len(changes) == 0 {
			result.Current = append(result.Current, item.clone())
		} else {
			result.Review = append(result.Review, Review{
				Item: item.clone(), Path: slices.Clone(changes[0].Path), Replacement: changes[0].After.Ref, Changes: changes,
			})
		}
	}
	return result
}

// GitFacts returns the latest Git evidence for a scope in recording order.
func (r *Runtime) GitFacts(scope string) []Knowledge {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var facts []Knowledge
	for _, id := range r.order {
		versions := r.history[id]
		item := versions[len(versions)-1]
		if item.Scope == scope && item.Git != nil {
			facts = append(facts, item.clone())
		}
	}
	return facts
}

// trace walks the cited versions breadth first. Resolve keeps the shortest path
// to each superseded revision. Record only needs to find the first blocker.
func (r *Runtime) trace(start Ref, forbidden string) ([]EvidenceChange, error) {
	type step struct {
		ref  Ref
		from int
	}
	queue := []step{{start, -1}}
	seen := make(map[Ref]bool)
	var changes []EvidenceChange
	for i := 0; i < len(queue); i++ {
		ref := queue[i].ref
		if ref.ID == forbidden {
			return nil, fmt.Errorf("dependency cycle through %s", forbidden)
		}
		if seen[ref] {
			continue
		}
		seen[ref] = true
		history := r.history[ref.ID]
		cited := history[ref.Revision-1]
		latest := history[len(history)-1]
		if latest.Revision != ref.Revision {
			if forbidden != "" {
				return nil, fmt.Errorf("stale evidence: %s", start)
			}
			var path []Ref
			for j := i; j >= 0; j = queue[j].from {
				path = append(path, queue[j].ref)
			}
			slices.Reverse(path)
			changes = append(changes, EvidenceChange{path, cited.evidenceRevision(), latest.evidenceRevision()})
		}
		for _, dep := range cited.DependsOn {
			queue = append(queue, step{dep, i})
		}
	}
	return changes, nil
}
