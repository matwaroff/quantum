import { readFileSync, writeFileSync } from "node:fs";

const directory = new URL("./", import.meta.url);
const read = (file) => JSON.parse(readFileSync(new URL(file, directory), "utf8").replace(/^\uFEFF/, ""));
const sources = ["full-stress-live.json", "full-starter-live.json"].map(read);
const workflows = new Set(sources[0].summaries.map((row) => row.workflow));
const trials = sources.flatMap((source) =>
  source.trials.map((trial) => ({ ...trial, suite: source.scenario_set ?? "starter" }))
);
const scenarios = [...new Set(trials.map((trial) => trial.scenario))];
const sum = (values) => values.reduce((total, value) => total + value, 0);
const ratio = (a, b) => b ? a / b : null;
const median = (values) => {
  if (!values.length) return null;
  const sorted = [...values].sort((a, b) => a - b);
  return (sorted[(sorted.length - 1) >> 1] + sorted[sorted.length >> 1]) / 2;
};

function assert(condition, message) {
  if (!condition) throw new Error(message);
}

assert(workflows.size === 11 && scenarios.length === 5 && trials.length === 55, "Incomplete suite");
for (const source of sources) {
  assert(source.mode === "opencode" && source.suite === "all" && source.repetitions === 1, "Unequal setup");
  assert(source.model === sources[0].model && source.trial_timeout === sources[0].trial_timeout, "Unequal model or timeout");
}
for (const scenario of scenarios) {
  const matched = trials.filter((trial) => trial.scenario === scenario);
  assert(matched.length === workflows.size && new Set(matched.map((trial) => trial.workflow)).size === workflows.size, `Unmatched ${scenario}`);
  for (const key of ["before_commit", "after_commit", "expected_review_ids", "critical_review_ids"]) {
    const applicable = key === "after_commit" ? matched.filter((trial) => trial.after_commit) : matched;
    assert(new Set(applicable.map((trial) => JSON.stringify(trial[key]))).size <= 1, `Unequal ${key} for ${scenario}`);
  }
}
for (const trial of trials) {
  assert(Number.isFinite(trial.elapsed_ms) && trial.elapsed_ms > 0, "Missing elapsed time");
  assert(sum(trial.phases.map((phase) => phase.elapsed_ms)) <= trial.elapsed_ms + 1, "Phase time exceeds trial time");
  for (const { usage } of trial.phases) {
    if (!usage) continue;
    assert(usage.priced_steps <= usage.model_steps, "More prices than model steps");
    assert(!usage.priced_steps || (Number.isFinite(usage.cost_usd) && usage.cost_usd >= 0), "Invalid model cost");
  }
}

function phaseTotals(phases) {
  return {
    tokens: sum(phases.map((p) => p.tokens ?? 0)),
    tokenPhases: phases.filter((p) => p.tokens != null).length,
    toolCalls: sum(phases.map((p) => p.tool_calls ?? 0)),
    steps: sum(phases.map((p) => p.usage?.model_steps ?? 0)),
    pricedSteps: sum(phases.map((p) => p.usage?.priced_steps ?? 0)),
    cost: sum(phases.map((p) => p.usage?.cost_usd ?? 0)),
    cached: sum(phases.map((p) => p.usage?.cache_read_tokens ?? 0)),
    prompt: sum(phases.map((p) => sum([
      p.usage?.input_tokens ?? 0, p.usage?.cache_read_tokens ?? 0, p.usage?.cache_write_tokens ?? 0,
    ]))),
    output: sum(phases.map((p) => sum([p.usage?.output_tokens ?? 0, p.usage?.reasoning_tokens ?? 0]))),
  };
}

function quality(rows, findings) {
  let tp = 0, fp = 0, fn = 0, critical = 0;
  for (const trial of rows) {
    const flagged = new Set(findings(trial));
    const expected = new Set(trial.expected_review_ids ?? []);
    for (const id of flagged) {
      if (expected.has(id)) tp++;
      else fp++;
    }
    for (const id of expected) if (!flagged.has(id)) fn++;
    for (const id of trial.critical_review_ids ?? []) if (!flagged.has(id)) critical++;
  }
  return { tp, fp, fn, critical, recall: ratio(tp, tp + fn), precision: ratio(tp, tp + fp) };
}

const reviewIDs = (trial) => (trial.review ?? []).map((row) => row.id);
const graphIDs = (trial) => Object.keys(trial.quantum_review_changes ?? {});
const trialCosts = new Map(trials.map((trial) => [trial, phaseTotals(trial.phases).cost]));

function metrics(rows) {
  const passed = rows.filter((trial) => trial.status === "passed");
  const phases = rows.flatMap((trial) => trial.phases);
  const usage = phaseTotals(phases);
  const seconds = passed.map((trial) => trial.elapsed_ms / 1000);
  return {
    n: rows.length, passed: passed.length, timeouts: rows.filter((trial) => trial.status === "timeout").length,
    ...quality(rows, reviewIDs), ...usage,
    costPerPass: ratio(usage.cost, passed.length), medianSeconds: median(seconds),
    fastestSeconds: seconds.length ? Math.min(...seconds) : null,
    slowestSeconds: seconds.length ? Math.max(...seconds) : null,
    medianReviewSeconds: median(phases.filter((phase) => phase.phase === "review").map((phase) => phase.elapsed_ms / 1000)),
    wallSeconds: sum(rows.map((trial) => trial.elapsed_ms / 1000)),
    phases: phases.length,
  };
}

const groups = [...workflows].map((workflow) => {
  const runs = trials.filter((trial) => trial.workflow === workflow);
  return { workflow, runs, ...metrics(runs) };
}).sort((a, b) => a.cost - b.cost);
const quantum = groups.find((group) => group.workflow === "quantum");
const handoff = groups.find((group) => group.workflow === "handoff");
const all = metrics(trials);
const failures = trials.filter((trial) => trial.status !== "passed");
const reviewExtras = trials.flatMap((trial) => {
  const expected = new Set(trial.expected_review_ids ?? []);
  return [...new Set(reviewIDs(trial))].filter((id) => !expected.has(id))
    .map(() => ({ workflow: trial.workflow, scenario: trial.scenario }));
});
const scenariosForQuantum = new Map(quantum.runs.map((trial) => [trial.scenario, trial]));

function pairs(baseline, filter = () => true) {
  const eligible = baseline.runs
    .filter(filter)
    .map((control) => ({ control, test: scenariosForQuantum.get(control.scenario) }))
    .filter(({ control, test }) => control.status === "passed" && test.status === "passed");
  return {
    n: eligible.length,
    cost: median(eligible.filter(({ control }) => trialCosts.get(control) > 0).map(({ control, test }) =>
      1 - trialCosts.get(test) / trialCosts.get(control))),
    time: median(eligible.map(({ control, test }) => 1 - test.elapsed_ms / control.elapsed_ms)),
    costWins: eligible.filter(({ control, test }) => trialCosts.get(test) < trialCosts.get(control)).length,
    timeWins: eligible.filter(({ control, test }) => test.elapsed_ms < control.elapsed_ms).length,
  };
}

for (const group of groups) {
  for (const source of sources) {
    const actual = metrics(group.runs.filter((trial) => trial.suite === (source.scenario_set ?? "starter")));
    const expected = source.summaries.find((row) => row.workflow === group.workflow);
    assert(expected && actual.n === expected.runs && actual.passed === expected.passed &&
      actual.tp === expected.true_positives && actual.fp === expected.false_positives &&
      actual.fn === expected.false_negatives && actual.critical === expected.critical_misses, `Summary disagreement for ${group.workflow}`);
  }
}

const graph = quality(quantum.runs, graphIDs);
const recovery = quantum.runs.flatMap((trial) => {
  const reported = new Set(reviewIDs(trial));
  const suggested = new Set(graphIDs(trial));
  return (trial.expected_review_ids ?? []).filter((id) => reported.has(id) && !suggested.has(id))
    .map((id) => ({ scenario: trial.scenario, id }));
});
const graphErrors = quantum.runs.flatMap((trial) => {
  const expected = new Set(trial.expected_review_ids ?? []);
  return graphIDs(trial).filter((id) => !expected.has(id)).map((id) => ({ scenario: trial.scenario, id }));
});
const plannedPhases = trials.length * 3;
const data = { groups, all, quantum, handoff, graph, recovery, graphErrors, failures, scenarios, plannedPhases };
if (process.argv.includes("--json")) {
  console.log(JSON.stringify(data, null, 2));
  process.exit();
}

const names = {
  quantum: "Quantum", handoff: "Markdown handoff", repomix: "Repomix", code2prompt: "code2prompt",
  qmd: "QMD", "context-mode": "Context Mode", rtk: "RTK", wiki: "Wiki",
  folders: "Folders", skills: "Skills", combined: "Combined",
};
const name = (id) => names[id] ?? id;
const money = (v) => v == null ? "—" : `$${v.toFixed(4)}`;
const pct = (v) => v == null ? "—" : `${(v * 100).toFixed(1)}%`;
const signed = (v) => v == null ? "—" : `${v < 0 ? "−" : v > 0 ? "+" : ""}${pct(Math.abs(v))}`;
const time = (s) => s == null ? "—" : `${s.toFixed(1)} s`;
const integer = (v) => v.toLocaleString("en-US");
const lines = [];
const line = (v = "") => lines.push(v);
const row = (...values) => line(`| ${values.join(" | ")} |`);
const groupByMedian = [...groups].filter((g) => g.medianSeconds != null).sort((a, b) => a.medianSeconds - b.medianSeconds);
const quickest = groupByMedian[0];
const cheapest = groups[0];
const cheapestRival = groups.find((g) => g.workflow !== "quantum");
const handoffPair = pairs(handoff);
const handoffCostReduction = 1 - quantum.cost / handoff.cost;
const handoffTokenReduction = 1 - quantum.tokens / handoff.tokens;
const removal = scenariosForQuantum.get("store-removed");
const handoffRemoval = handoff.runs.find((trial) => trial.scenario === removal.scenario);
const captureTime = (trial) => trial.phases.find((phase) => phase.phase === "capture").elapsed_ms / 1000;
const stressGroups = groups.map((group) => ({
  workflow: group.workflow, ...metrics(group.runs.filter((trial) => trial.suite === "stress")),
}));
const cheapestStress = [...stressGroups].sort((a, b) => a.cost - b.cost)[0];
const fastestStress = [...stressGroups].sort((a, b) => a.medianSeconds - b.medianSeconds)[0];
const fileChecks = trials.flatMap((trial) => trial.checks ?? []);
const fewestTokens = [...groups].sort((a, b) => a.tokens - b.tokens)[0];

line("# Quantum full benchmark");
line();
line(`Quantum passed **${quantum.passed}/${quantum.n}** tasks. Its five trials recorded **${money(quantum.cost)}** in model inference cost and **${time(quantum.medianSeconds)}** median completion time. ${name(fewestTokens.workflow)} used the fewest model tokens, ${name(cheapest.workflow)} had the lowest total cost at ${money(cheapest.cost)}, and ${name(quickest.workflow)} had the fastest median completion time at ${time(quickest.medianSeconds)}.`);
line();
line(`Across all five scenarios, Quantum spent **${pct(handoffCostReduction)} less** and used **${pct(handoffTokenReduction)} fewer tokens** than Markdown handoff. The median paired cost reduction was **${pct(handoffPair.cost)}**, with a **${pct(-handoffPair.time)} median paired latency increase**. Total observed model cost for all ${all.n} trials was **${money(all.cost)}**. [Stress run](full-stress-live.json) · [Starter run](full-starter-live.json)`);
line();
line("## What drove the result");
line();
line(`- **The session-store removal drove the gap between typical savings and total spend.** Quantum was cheaper than Markdown handoff in ${handoffPair.costWins}/${handoffPair.n} matched scenarios. On removal it cost ${money(trialCosts.get(removal))} versus ${money(trialCosts.get(handoffRemoval))} for handoff. Its capture took ${time(captureTime(removal))} versus ${time(captureTime(handoffRemoval))}. That one trial accounted for ${pct(trialCosts.get(removal) / quantum.cost)} of Quantum's observed spend.`);
line(`- **Quantum did better relative to Markdown on the stress fixtures.** It cost less and finished faster on both. ${name(cheapestStress.workflow)} was cheapest on the two stress fixtures at ${money(cheapestStress.cost)} total, and ${name(fastestStress.workflow)} had the fastest median at ${time(fastestStress.medianSeconds)}.`);
line(`- **The graph caught every required change and raised one extra flag.** In the migration, the warehouse citations followed fields at the old schema path and the registry list. The schema move and registry update triggered review. The live reviewer recognized that the warehouse contract was unchanged and cleared the flag.`);
line();
line("## Cost, latency, and accuracy by workflow");
line();
row("Workflow", "Passed", "Model cost", "Cost per pass", "Median passing time", "Tokens", "Review recall", "Extra flags", "Tool calls");
row("---", "---:", "---:", "---:", "---:", "---:", "---:", "---:", "---:");
for (const g of groups) {
  row(name(g.workflow), `${g.passed}/${g.n}`, money(g.cost), money(g.costPerPass), time(g.medianSeconds),
    integer(g.tokens), `${g.tp}/${g.tp + g.fn}`, g.fp, g.toolCalls);
}
line();
line("Model cost sums the prices emitted by OpenCode for completed model steps, including work on failed trials. Cost per pass divides all observed cost by passing trials. The median uses end-to-end wall time for passing trials and includes local work such as preparing handoffs, reading Git, running adjacent tools, and validating files. Tool calls count agent events. Local competitor commands contribute to elapsed time. Recall counts expected decisions found by the final reviewer. Extra flags count decisions outside the expected review set.");
line();
line("## Paired comparison with Quantum");
line();
line("Each row uses only the same scenarios that both workflows passed. Positive values mean Quantum used less cost or time. The small number of pairs makes the observed spread more informative than a high-percentile latency estimate.");
line();
row("Competitor", "Passing pairs", "Median cost reduction", "Median latency reduction", "Quantum cheaper", "Quantum faster");
row("---", "---:", "---:", "---:", "---:", "---:");
for (const g of groups.filter((group) => group.workflow !== "quantum")) {
  const matched = pairs(g);
  row(name(g.workflow), matched.n, signed(matched.cost), signed(matched.time),
    `${matched.costWins}/${matched.n}`, `${matched.timeWins}/${matched.n}`);
}
line();
row("Fixture set", "Quantum cost", "Handoff cost", "Passing pairs", "Median paired cost reduction", "Median paired latency reduction");
row("---", "---:", "---:", "---:", "---:", "---:");
for (const suite of ["starter", "stress"]) {
  const inSuite = (trial) => trial.suite === suite;
  const q = metrics(quantum.runs.filter(inSuite));
  const h = metrics(handoff.runs.filter(inSuite));
  const matched = pairs(handoff, inSuite);
  row(suite, money(q.cost), money(h.cost), matched.n, signed(matched.cost), signed(matched.time));
}
line();
line("## Where the time and cost went");
line();
row("Workflow", "Phase", "Observed cost", "Median phase time", "Model steps", "Tool calls", "Cache-read share of input");
row("---", "---", "---:", "---:", "---:", "---:", "---:");
for (const g of new Set([quantum, handoff, cheapestRival])) {
  for (const key of ["capture", "review", "implement"]) {
    const phases = g.runs.flatMap((trial) => trial.phases.filter((phase) => phase.phase === key));
    const u = phaseTotals(phases);
    row(name(g.workflow), key, money(u.cost), time(median(phases.map((phase) => phase.elapsed_ms / 1000))),
      u.steps, u.toolCalls, pct(ratio(u.cached, u.prompt)));
  }
}
line();
row("Quantum scenario", "Status", "Observed cost", "Trial time", "Graph flags", "Reviewer flags");
row("---", "---", "---:", "---:", "---", "---");
for (const t of quantum.runs) {
  row(t.scenario, t.status, money(trialCosts.get(t)), time(t.elapsed_ms / 1000),
    graphIDs(t).join(", ") || "—", reviewIDs(t).join(", ") || "—");
}
line();
line(`Quantum's graph found **${graph.tp}/${graph.tp + graph.fn}** expected decisions and emitted ${graph.fp} extra flag${graph.fp === 1 ? "" : "s"}. Its live reviewer found **${quantum.tp}/${quantum.tp + quantum.fn}**, with ${quantum.fp} extra flags and ${quantum.critical} critical misses.`);
if (recovery.length) line(`The reviewer recovered ${recovery.map(({ scenario, id }) => `${id} in ${scenario}`).join(", ")}.`);
line();
line("## Failures and coverage");
line();
if (failures.length) {
  for (const f of failures) {
    const detail = f.error ? f.error.replace(/\s+/g, " ").slice(0, 250)
      : (f.checks ?? []).filter((check) => !check.passed).map((check) => check.path).join(", ");
    line(`- **${name(f.workflow)}**, ${f.scenario}. ${f.status === "timeout" ? "Timed out" : "Failed"}. ${detail}`);
  }
} else {
  line(`All ${all.n} trials passed all ${fileChecks.length} file checks.`);
}
if (all.fn === 0) {
  line(`Every workflow reported all ${quantum.tp} expected review items. The ${reviewExtras.length} extra flags occurred across ${[...new Set(reviewExtras.map((entry) => entry.scenario))].join(", ") || "no scenarios"}. ${groups.filter((g) => g.fp > 0).map((g) => `${name(g.workflow)} flagged ${g.fp}`).join(", ")}.`);
}
line();
line(`The benchmark recorded ${all.phases}/${plannedPhases} planned phases, token counts for ${all.tokenPhases} phases, and prices for ${integer(all.pricedSteps)}/${integer(all.steps)} reported model steps. The model was DeepSeek V4.1 Flash 1017 via OpenRouter and OpenCode v2.4.5. Trials ran serially with a five-minute deadline and one repetition per scenario. OpenCode uses the provider's reported cost when available and can fall back to catalog pricing. The totals cover observed inference events. Provider usage outside those events, local compute, and credit purchase fees can affect a broader cost comparison. Routing, caching, and single-run variation can affect the ranking. [OpenCode cost accounting](https://github.com/anomalyco/opencode/pull/58562) · [OpenRouter usage accounting](https://openrouter.ai/docs/cookbook/administration/usage-accounting) · [Model pricing by provider](https://openrouter.ai/deepseek/deepseek-v4.1-flash-1017) · [Reproduce calculations](summarize-full.mjs)`);

const report = lines.join("\n") + "\n";
if (process.argv.includes("--write")) {
  writeFileSync(new URL("full-comparison.md", directory), report);
} else {
  process.stdout.write(report);
}
