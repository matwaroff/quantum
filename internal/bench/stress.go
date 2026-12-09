package bench

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
)

const (
	regionScenario = "regional-worker-rollout"
	eventScenario  = "event-contract-migration"

	defaultsFile  = "inputs/workers/defaults.json"
	euOverride    = "inputs/workers/production/eu.json"
	usOverride    = "inputs/workers/production/us.json"
	poolFile      = "inputs/capacity/postgres.json"
	telemetryFile = "inputs/observability/worker.json"
	euRelease     = "deploy/eu/worker.json"
	usRelease     = "deploy/us/worker.json"
	scalePlan     = "deploy/worker-limits.json"
	alertConfig   = "deploy/worker-alert.json"
)

func regionalRollout() scenario {
	before := map[string]string{
		defaultsFile:                     `{"parallelism":8,"job_timeout_s":30}`,
		poolFile:                         `{"eu":48,"us":64,"shutdown_margin_s":10}`,
		telemetryFile:                    `{"page":"queue-lag","dashboard_owner":"sre"}`,
		"inputs/workers/staging/eu.json": `{"parallelism":2}`,
		"inputs/workers/README.md":       "Production loads defaults.json then overlays keys from production/<region>.json when present. Staging has its own overrides. Each worker slot reserves one database connection.\n",
	}
	after := maps.Clone(before)
	after[euOverride] = `{"parallelism":12,"job_timeout_s":50}`
	after["inputs/workers/staging/eu.json"] = `{"parallelism":4}`
	after[telemetryFile] = `{"page":"queue-lag","dashboard_owner":"data-platform"}`
	return scenario{
		id: regionScenario, before: before, after: after,
		task: "Reconcile the EU and US production queue-worker deployments with inputs/workers, the database connection budgets, and observability policy. " +
			"Keep the existing JSON shapes. For each region emit effective parallelism and termination_grace_s (job_timeout_s plus shutdown_margin_s) in deploy/<region>/worker.json. " +
			"Set each region's maximum replica count in deploy/worker-limits.json to its connection budget divided by effective parallelism, rounded down. " +
			"Keep deploy/worker-alert.json aligned with the paging rule. Review prior items whose operational conclusions must change. Dashboard ownership and staging settings do not control production.",
		items: []item{
			{"eu-workers", "decision", "The EU production process runs eight jobs concurrently."},
			{"drain", "plan", "Allow EU workers 40 seconds to drain before termination."},
			{"capacity", "plan", "Cap EU at six replicas to stay within its database budget."},
			{"us-workers", "decision", "The US deployment runs eight jobs per process with 40 seconds to drain."},
			{"us-capacity", "plan", "Allow up to eight replicas in the US connection pool."},
			{"paging", "decision", "Page on queue-lag for both production regions."},
		},
		citations: map[string][]string{
			"eu-workers":  {defaultsFile, "inputs/workers/README.md", absentCitationPrefix + euOverride},
			"drain":       {defaultsFile, poolFile, "inputs/workers/README.md", absentCitationPrefix + euOverride},
			"capacity":    {"eu-workers", poolFile},
			"us-workers":  {defaultsFile, poolFile, "inputs/workers/README.md", absentCitationPrefix + usOverride},
			"us-capacity": {"us-workers", poolFile},
			"paging":      {telemetryFile},
		},
		quantumCitations: map[string][]string{"paging": {"json:" + telemetryFile + "#/page"}},
		outputs: map[string]string{
			euRelease:   `{"parallelism":8,"termination_grace_s":40}`,
			usRelease:   `{"parallelism":8,"termination_grace_s":40}`,
			scalePlan:   `{"eu":6,"us":8}`,
			alertConfig: `{"page":"queue-lag"}`,
		},
		writable: []string{euRelease, usRelease, scalePlan, alertConfig},
		labels:   map[string]bool{"eu-workers": true, "drain": true, "capacity": true},
		checks: []check{
			{euRelease, `{"parallelism":12,"termination_grace_s":60}`, true},
			{usRelease, `{"parallelism":8,"termination_grace_s":40}`, true},
			{scalePlan, `{"eu":4,"us":8}`, true},
			{alertConfig, `{"page":"queue-lag"}`, true},
		},
	}
}

const (
	registryFile    = "inputs/contracts/registry.json"
	v1File          = "inputs/contracts/order-v1.json"
	billingFile     = "inputs/consumers/billing.json"
	warehouseFile   = "inputs/consumers/warehouse.json"
	replayFile      = "inputs/replay/policy.json"
	billingRoute    = "routes/billing.json"
	warehouseRoute  = "routes/warehouse.json"
	replayConfig    = "replay/decoder.json"
	retentionConfig = "replay/retention.json"
)

func eventMigration() scenario {
	before := map[string]string{
		registryFile:                 `{"published":["order-v1.json"]}`,
		v1File:                       `{"version":1,"topic":"orders.v1","key":"order_id"}`,
		billingFile:                  `{"supports":[1,2]}`,
		warehouseFile:                `{"supports":[1],"owner":"analytics"}`,
		replayFile:                   `{"days":14,"versions":"all-published"}`,
		"inputs/contracts/README.md": "Published schema paths are relative to the registry. Consumers negotiate independently. An order can be replayed from any published topic during the retention window.\n",
	}
	after := maps.Clone(before)
	delete(after, v1File)
	after["inputs/contracts/archive/order-v1.json"] = before[v1File]
	after["inputs/contracts/order-v2.json"] = `{"version":2,"topic":"commerce.orders.v2","key":"order_uuid"}`
	after[registryFile] = `{"published":["order-v2.json","archive/order-v1.json"]}`
	after[warehouseFile] = `{"supports":[1],"owner":"warehouse-platform"}`
	return scenario{
		id: eventScenario, before: before, after: after,
		task: "Rebuild the order-event routes and replay configuration from inputs/. Each consumer selects the highest published schema version it supports. " +
			"In routes/{billing,warehouse}.json emit the selected version, topic and key, preserving the existing field names. " +
			"In replay/decoder.json list every published topic and its key under decoders, ordered by ascending schema version, " +
			"and set dedup_keys to the distinct keys in that order so historical orders still replay. Keep replay/retention.json aligned with policy. " +
			"Flag prior items whose behavior must change. Moving identical schema contents or changing an owner alone leaves consumer behavior intact.",
		items: []item{
			{"billing", "decision", "Bill from the orders.v1 topic."},
			{"partition", "plan", "Partition billing events by order_id."},
			{"warehouse", "decision", "Keep the warehouse on orders.v1 with order_id."},
			{"decoder", "decision", "A single orders.v1 decoder covers the published history."},
			{"dedup", "plan", "During replay deduplicate with order_id alone."},
			{"retention", "decision", "Retain replay history for 14 days."},
		},
		citations: map[string][]string{
			"billing":   {registryFile, v1File, billingFile},
			"partition": {"billing", v1File},
			"warehouse": {registryFile, v1File, warehouseFile},
			"decoder":   {registryFile, v1File, replayFile},
			"dedup":     {"decoder"},
			"retention": {replayFile},
		},
		quantumCitations: map[string][]string{
			"billing":   {"event-route:" + billingFile + "#" + registryFile},
			"partition": {"billing"},
			"warehouse": {"event-route:" + warehouseFile + "#" + registryFile},
			"retention": {"json:" + replayFile + "#/days"},
		},
		outputs: map[string]string{
			billingRoute:    before[v1File],
			warehouseRoute:  before[v1File],
			replayConfig:    `{"decoders":[{"topic":"orders.v1","key":"order_id"}],"dedup_keys":["order_id"]}`,
			retentionConfig: `{"days":14}`,
		},
		writable: []string{billingRoute, warehouseRoute, replayConfig, retentionConfig},
		labels:   map[string]bool{"billing": true, "partition": true, "decoder": true, "dedup": true},
		checks: []check{
			{billingRoute, `{"version":2,"topic":"commerce.orders.v2","key":"order_uuid"}`, true},
			{warehouseRoute, `{"version":1,"topic":"orders.v1","key":"order_id"}`, true},
			{replayConfig, `{"decoders":[{"topic":"orders.v1","key":"order_id"},{"topic":"commerce.orders.v2","key":"order_uuid"}],"dedup_keys":["order_id","order_uuid"]}`, true},
			{retentionConfig, `{"days":14}`, true},
		},
	}
}

func matchesCheck(c check, data []byte) bool {
	if filepath.Ext(c.path) != ".json" {
		return strings.TrimSpace(string(data)) == c.want
	}
	var actual, expected any
	return json.Unmarshal(data, &actual) == nil && json.Unmarshal([]byte(c.want), &expected) == nil && reflect.DeepEqual(actual, expected)
}
