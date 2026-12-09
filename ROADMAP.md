# Quantum roadmap

Quantum helps a coding agent resume work after a repository changes. It records the exact evidence behind a decision, identifies decisions and plans that need review when that evidence changes, and shows the chain from each flagged item back to its source.

The first user is a developer running a local coding agent across multiple sessions on one Git repository. The first usable release should answer a question that comes up when that developer resumes work: **Which parts of the previous plan can I reuse, and what should I recheck before acting?**

## Starting point

The Go runtime handles versioned facts, decisions, and plans, with explicit dependencies and readable review paths. The CLI demonstrates the behavior with a simulated Redis-to-PostgreSQL migration. The `record`, `read`, and `resolve` commands persist evidence and dependencies across invocations. The `git track` and `git refresh` commands connect explicitly selected files to those revisions. The benchmark covers the starter Git scenarios using fixtures.

## Delivery sequence

| Milestone | Deliverable | Acceptance check |
| --- | --- | --- |
| **1. Persistent CLI** | Implemented. [Record evidence and conclusions from JSON, inspect revisions, and resolve a scope across separate CLI invocations.](docs/cli.md#persistent-cli) | The CLI integration test replays the storage-change demo across processes. Both downstream items need review, the cookie policy remains current, and the old evidence can still be read. |
| **2. Git evidence** | Implemented. [Track selected files at a commit and refresh them at a later commit.](docs/cli.md#git-evidence) | The CLI fixture verifies the review chain after a tracked change, keeps unrelated edits current, explains a deletion, and confirms that a repeated refresh preserves revisions. |
| **3. One agent pilot** | Integrate capture and refresh into a coding agent's normal workflow. The integration records decisions and their evidence during work and shows the review queue when a task resumes. | Complete one maintenance task across a Git change using the developer's usual workflow. Verify that capture and refresh run automatically and that the review links explain the changed premise. |
| **4. Measure impact** | Compare Quantum with a plain handoff, a linked wiki, structured folders, agent skills, and a combined workflow on the same tasks and starting snapshots. | Publish per-task results for correctness, review coverage, and reuse cost by workflow. Use the results to choose between better dependency capture, better context selection, or faster traversal. |

```mermaid
flowchart LR
    A["Persistent CLI"] --> B["Git source revisions"]
    B --> C["Two-session agent pilot"]
    C --> D["Comparison with existing workflows"]
    D --> E["Choose the next improvement"]
```

## First implementation milestone

1. **Define the CLI contract.** Start with `record` for a typed entry from standard input, `read` for an exact or latest revision, and `resolve` for the current entries and review queue in a named scope. Give agents a documented JSON response with revision references, review paths, and replacement references. Provide a human-readable review view that explains what changed in terms a developer can recognize.
2. **Persist the existing runtime semantics.** Use a local transactional store so a revision and its dependency edges commit together. Keep revision references immutable and validate writes against the same snapshot that is committed. Make identical writes safe to retry and exercise concurrent CLI invocations against a single store. Select the storage implementation after checking that it can ship in the standalone Go executable on the target platforms.
3. **Make the walkthrough reproducible.** Drive the existing storage-change scenario through the public CLI with a temporary database. Check behavior before and after restart, then re-record the expiry decision against the new fact and verify that the rollout still requires its own review. Keep the script and expected results available as a reference for the agent pilot.

Milestone 1 ships when the CLI can write a decision in one process, explain why it needs review in another, and show the original evidence after the replacement is recorded.

## Evidence and review semantics

- **Pin provenance.** For Git evidence, keep the repository, path, commit, and file content identity. A new commit with identical bytes at the watched path preserves the existing evidence revision. The first adapter reads committed snapshots in one repository with a linear history. A rename is treated as a deletion of the watched path until the developer links it to the new path.
- **Explain what changed.** Show the prior source, the replacement or deletion, and the dependent chain. A recorded dependency makes a source change grounds for review. The developer or agent checks whether the conclusion still holds and records the result with current evidence.
- **Show coverage.** The runtime's assessment is scoped to the dependencies it captured. Surface that coverage in results and make missing expected citations visible in the pilot. A file the agent read is a candidate for a citation. A file it relied on should become evidence for the specific decision.

## Measure the pilot

### Pilot targets

**Aim for at least 20% fewer total model tokens across both sessions against a combined wiki, folder, and skills workflow while preserving task correctness.** The targets below are provisional. Quantum has a deterministic demo and unit tests. Establish the workflow baselines during the pilot, then revisit the thresholds before a wider evaluation. The 20% goal sets a bar for paying back evidence capture during the first follow-up session.

| Metric | Initial target | How to score it |
| --- | --- | --- |
| **Total model tokens** | **≥20% median reduction** against the combined workflow. Apply the same target to each individual comparison and report which clear it. | For each pair, calculate `(baseline tokens − Quantum tokens) / baseline tokens`, then take the median. Sum input and output tokens from both sessions, including evidence capture, review, and retries. Use model usage records. |
| **Review recall** | **≥95%** of affected items flagged, **zero critical misses**, and recall at least equal to the combined workflow. | Divide flagged affected decisions and plans by all affected decisions and plans labeled before the run. Mark a miss as critical if reusing that item could produce an incorrect change or fail a required acceptance check. |
| **Review precision** | **≥80%** of flagged items actually need review. Show the difference from each baseline in percentage points. | Divide flagged affected decisions and plans by all flagged decisions and plans. Check against the same labels. |
| **Task correctness** | **Match or exceed the highest baseline pass rate**, with **zero critical regressions**. | A run passes when it meets all task acceptance checks and applicable tests within the run budget. A critical check that passes in any baseline and fails in its Quantum pair blocks expansion. |
| **Elapsed time** | **≤10% median increase** against the combined workflow. Show the paired difference against every baseline. | Compare elapsed time from task start to handoff plus follow-up start to completion. Include model waits, tool calls, review, and retries. Measure both runs under the same conditions. |

For the persistent CLI and Git adapter, require **100% of deterministic fixture expectations** before running the pilot. Cover restart, identical retries, direct and transitive evidence changes, unrelated edits, and source deletion. The fixture checks graph behavior with known edges. The pilot measures whether agents capture the edges they need.

### Baseline workflows

| Workflow | What the agent uses | What the comparison tests |
| --- | --- | --- |
| **Plain handoff** | The previous session's decision and plan summaries, plus normal Git and repository tools. | How much work the agent repeats with an ordinary handoff. |
| **Linked wiki** | Markdown pages with an index, cross-links between decisions and topics, and links to source files or commits. | Whether navigable links and provenance are enough to find downstream decisions after a change. |
| **Structured folders** | A documented layout by subsystem and artifact type, with conventions for finding decisions, plans, and tests. | How well a consistent hierarchy helps an agent locate and revisit its work. |
| **Agent skills** | A reusable skill that tells the agent how to record assumptions, inspect Git changes, and recheck earlier decisions. Task-specific facts stay in the handoff and source material. | How much an explicit review procedure improves coverage and reduces repeated exploration. |
| **Combined** | The folder layout and linked wiki, with the skill guiding the agent through capture and review. | Whether Quantum adds value when the agent already has organized knowledge, source links, and a review procedure. |

Use the combined workflow as the primary comparator. Give every workflow the same underlying project facts, prior decisions and plans, source versions, and ordinary repository tools. Let each express provenance in its natural format. Provide the earlier and later commit IDs to all runs. Keep the expected review labels private until scoring. Budget and record human setup or curation time per workflow separately from run time, so the results show how much maintenance each setup needs.

### Evaluation plan

The [benchmark harness](BENCHMARK.md) runs the initial three change types across all six workflows. The larger pilot below adds scenarios and evaluates live agent behavior.

1. Use 10 distinct repository-change scenarios and three repetitions per scenario for the first measurement batch. That gives 30 runs per workflow and 180 two-session runs across the six workflows. Include changed premises, unrelated edits, and removed sources. Label which prior decisions and plans need review, which are critical, and what constitutes a passing task before collecting results. Use a separate practice scenario to check setup and scoring before fixing the workflow instructions for the batch. Run the deliberately omitted dependency as a separate diagnostic.
2. Run each workflow once per scenario and repetition, pairing each baseline with Quantum in the same scenario and repetition. Hold the model, task, commits, run budget, and common tools constant. Start each follow-up in a fresh session. Count the first-session work to write each workflow's handoff. Before implementation, ask the agent in every workflow for the same list of decision and plan IDs it would recheck, with a brief reason for each. Score that list as the review queue.
3. Save per-run tokens, time, tool calls, acceptance results, and flagged IDs with the task and commit identifiers. Keep failed and timed-out runs in the pass-rate denominator and report their consumed resources. Compare efficiency on pairs where both runs pass and publish how many pairs qualify. Within each workflow, sum review counts across ordinary runs before computing recall and precision. A zero denominator yields an unscored rate. Flagged items in scenarios with zero expected affected items count as false positives.
4. Report per-workflow scores, paired differences from Quantum, raw counts, and per-scenario results. Highlight any individual workflow that beats the combined setup so the primary comparison does not hide it. Separate missed citations from failures to follow recorded edges. If quality passes and the token goal is missed, compare first-session capture cost with follow-up savings.

## After the pilot

- **If agents miss evidence**, improve the capture workflow and measure coverage again before relying on selective reuse.
- **If agents need help finding evidence**, add task-scoped, budgeted context resolution with source citations. Start with an explainable selection policy and evaluate it against the same tasks.
- **If traversal is a bottleneck**, benchmark a reverse dependency index against the current breadth-first implementation. Check both resolution speed and the cost of maintaining the index on writes.
- **If a second agent needs the same integration**, expose the tested contract through MCP over stdio and keep the CLI available for scripts and local debugging.

Predictive loading, learned context ranking, and shared multi-repository state belong after the local workflow demonstrates which of those problems users actually encounter.
