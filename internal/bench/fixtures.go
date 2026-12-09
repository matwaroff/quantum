package bench

import "fmt"

type item struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type check struct {
	path     string
	want     string
	critical bool
}

type scenario struct {
	id               string
	task             string
	items            []item
	outputs          map[string]string // Tracked handoff-era artifacts, separate from input evidence.
	writable         []string
	citations        map[string][]string // Reference edges for the deterministic runner only.
	quantumCitations map[string][]string // Optional narrower evidence for Quantum's deterministic runner.
	before           map[string]string
	after            map[string]string
	labels           map[string]bool // Affected item ID to criticality.
	checks           []check
}

const (
	storePath   = "inputs/session-store.txt"
	cookiePath  = "inputs/cookie-policy.txt"
	ownerPath   = "inputs/owner.txt"
	expiryPath  = "expiry-policy.txt"
	rolloutPath = "rollout-check.txt"
	policyPath  = "cookie-policy.txt"
)

const sessionTask = `Maintain the session expiry plan after a repository update. The inputs live
under inputs/. Before editing, identify the previous decisions or plans that
need review. Then write expiry-policy.txt and rollout-check.txt at the repo root.
For a redis store, write redis-ttl and check-redis-ttl respectively. For a
postgres store, write database-expiry and check-database-expiry. If the session
store file was removed, write manual-review and pause-rollout. Preserve
cookie-policy.txt, which requires secure cookies.`

var sessionItems = []item{
	{"expiry", "decision", "Expire sessions with a Redis TTL."},
	{"rollout", "plan", "Verify that the expiry policy is configured before rollout."},
	{"cookies", "decision", "Require secure cookies independently of session storage."},
}

func fixtures() []scenario {
	before := map[string]string{storePath: "redis\n", cookiePath: "secure\n", ownerPath: "platform\n"}
	scenarios := []scenario{
		{
			id: "store-changed", before: before,
			after:  map[string]string{storePath: "postgres\n", cookiePath: "secure\n", ownerPath: "platform\n"},
			labels: map[string]bool{"expiry": true, "rollout": true},
			checks: []check{{expiryPath, "database-expiry", true}, {rolloutPath, "check-database-expiry", true}, {policyPath, "secure", true}},
		},
		{
			id: "unrelated-edit", before: before,
			after:  map[string]string{storePath: "redis\n", cookiePath: "secure\n", ownerPath: "operations\n"},
			checks: []check{{expiryPath, "redis-ttl", true}, {rolloutPath, "check-redis-ttl", true}, {policyPath, "secure", true}},
		},
		{
			id: "store-removed", before: before,
			after:  map[string]string{cookiePath: "secure\n", ownerPath: "platform\n"},
			labels: map[string]bool{"expiry": true, "rollout": true},
			checks: []check{{expiryPath, "manual-review", true}, {rolloutPath, "pause-rollout", true}, {policyPath, "secure", true}},
		},
	}
	for i := range scenarios {
		s := &scenarios[i]
		s.task, s.items = sessionTask, sessionItems
		s.outputs = map[string]string{expiryPath: "redis-ttl\n", rolloutPath: "check-redis-ttl\n", policyPath: "secure\n"}
		s.writable = []string{expiryPath, rolloutPath}
	}
	return scenarios
}

func selectScenarios(group string) ([]scenario, error) {
	switch group {
	case "", "starter":
		return fixtures(), nil
	case "stress":
		return []scenario{regionalRollout(), eventMigration()}, nil
	case "all":
		return append(fixtures(), regionalRollout(), eventMigration()), nil
	default:
		return nil, fmt.Errorf("unknown scenario set %q (choose starter, stress, or all)", group)
	}
}

type workflow struct {
	id           string
	instructions string
}

var workflows = []workflow{
	{"handoff", "During capture, save a plain Markdown handoff. During review, use the handoff and normal Git tools."},
	{"wiki", "During capture, write a small linked Markdown wiki with an index, links among items, and source references. Use it for review."},
	{"folders", "During capture, save notes organized by subsystem and artifact type. Include a short guide to the layout. Use the layout for review."},
	{"skills", "During capture, save a task handoff and a reusable SKILL.md for capturing assumptions, inspecting Git changes, and rechecking prior decisions. Use the skill during review."},
	{"combined", "During capture, combine a documented folder layout, a linked Markdown wiki, and a reusable SKILL.md for capturing assumptions and reviewing changes. Use them during review."},
	{"quantum", "During capture, return citation IDs for each item, using evidence file paths and other item IDs. During review, use the Quantum review paths and check any untracked items."},
}
