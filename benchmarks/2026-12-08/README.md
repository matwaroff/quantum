# Development handoff stress benchmark

All eleven workflows passed both development tasks, found all seven affected decisions across the two reviews, and reported no extra items. Quantum used the fewest tokens and finished fastest on each fixture. Compared with the plain handoff, its median within-scenario reduction was 30.4% in tokens and 25.1% in elapsed time. [Raw live report](stress-live.json)

## Live comparison

Each workflow used OpenCode with `deepseek/deepseek-v4.1-flash-1017`, one repetition per scenario and a five-minute deadline per trial. All eleven received identical before and after commits within each scenario. The run completed 66 model phases in 34m 41s with zero timeouts. The table sums capture, review and implementation for each trial. Review time includes local tool preparation. The token counts include model-reported cache use and reasoning. [Reproduction commands](../../BENCHMARK.md#stress-scenarios)

| Workflow | Worker rollout tokens | Worker time | Event migration tokens | Migration time |
| --- | ---: | ---: | ---: | ---: |
| Quantum | 81,907 | 52 s | 93,090 | 65 s |
| Plain Markdown handoff | 128,489 | 66 s | 123,336 | 91 s |
| Context Mode | 145,297 | 103 s | 133,041 | 91 s |
| RTK | 149,427 | 94 s | 143,090 | 82 s |
| Repomix | 167,284 | 106 s | 128,422 | 80 s |
| QMD | 155,942 | 90 s | 162,938 | 71 s |
| code2prompt | 158,749 | 98 s | 207,054 | 118 s |
| Combined wiki, folders and skills | 164,255 | 75 s | 202,082 | 104 s |
| Linked wiki | 205,727 | 113 s | 197,326 | 108 s |
| Structured folders | 206,199 | 108 s | 209,686 | 128 s |
| Agent skills | 185,180 | 103 s | 247,611 | 119 s |

The worker rollout shows where Quantum's overall savings can hide extra work. Its review took 20,867 tokens and 17.2 seconds. The plain handoff produced the same three decisions with 15,284 tokens and 10.6 seconds. On the event migration, QMD used 10,094 review tokens to Quantum's 15,344. Quantum's lower capture cost helped it finish ahead overall. With one run per workflow per scenario, these measurements characterize this pair of tasks. [Phase measurements](stress-live.json)

## What the review queue caught

In the live worker trial, Quantum's graph flagged only paging. After inspecting the repository, its reviewer reported exactly EU concurrency, drain time and the replica cap. On the migration, the graph flagged all four required changes and also flagged the warehouse. The reviewer removed the warehouse from its final list. The live graph alone had 57.1% recall and 66.7% precision against the operational labels. The reviewer achieved 100% on both measures. [Runtime paths, submitted reviews and acceptance checks](stress-live.json)

The regional worker fixture introduces a production override after the handoff. At capture, EU concurrency and drain time both come from defaults. The replica cap depends on concurrency and a database budget. All those files retain the same contents when the new override arrives. With the fixture's reference citations, Quantum returned one review path, for the dashboard ownership edit. It missed all three changed operational conclusions and flagged a paging rule whose value stayed the same. [Deterministic trial data](stress-smoke.json)

On the event migration, the same reference-citation test surfaced all four affected items, including replay deduplication through the decoder dependency. It also flagged the warehouse route. The warehouse's owner changed, its supported version stayed at v1, and the archived v1 schema retained the same topic and partition key. Across the two fixtures, the raw queue found four of seven required changes and raised two extra flags. The smoke implementation passed all eight file checks by rebuilding the configurations from current inputs. [Deterministic trial data](stress-smoke.json)

These cases expose two different limits of file-level citations. A new higher-priority file can change a conclusion without touching any cited file. An edit to an unrelated field in a cited file can trigger downstream review. The live trials let the agent inspect Git and the current files before choosing which items to report. [Fixture definitions and reproduction commands](../../BENCHMARK.md#stress-scenarios)

## Rerun with absent-path tracking

Quantum can now cite a file's absence. With reference citations for the absent EU and US overrides, the deterministic rerun flagged EU concurrency and drain time directly and the replica cap through its dependency on concurrency. The US decisions stayed current. Across both scenarios, the graph's recall rose from four of seven required items to seven of seven. Paging and the warehouse route still generated extra flags. All 12 smoke trials passed their file checks. [Deterministic rerun](stress-absent-smoke.json)

The live rerun used the same model, fixture commits and 11 workflows. Quantum's capture cited both absent overrides. Its graph found all three required rollout changes, up from zero, and all four event migration changes. The graph still flagged paging and the warehouse route. Quantum's reviewer reported all seven required items with no extra flags, and both Quantum trials passed. Across the suite, 21 of 22 trials passed. The agent-skills workflow failed the event migration's replay retention check. No trial timed out. [Raw live rerun](stress-absent-live.json)

| Quantum review phase | Original tokens | Rerun tokens |
| --- | ---: | ---: |
| Regional worker rollout | 20,867 | 15,817 |
| Event contract migration | 15,344 | 21,235 |

The worker rollout used 24.2% fewer review tokens on the rerun. Review token use increased on the event migration. Each run used one repetition per scenario, so these token changes are individual observations. [Original live run](stress-live.json) · [Live rerun](stress-absent-live.json)

## Rerun with selected values

In the deterministic rerun, paging cited `/page` and the warehouse cited its highest compatible published route. Changing dashboard ownership and moving the warehouse's v1 schema left those cited values equal. Billing's selected route changed to v2 and its partition plan followed through the dependency graph. The graph flagged all seven required changes with zero extra flags. All 12 smoke trials passed. [Deterministic rerun](stress-value-smoke.json)

The full live rerun used the same 11 workflows, model, and repository snapshots. Quantum's graph dropped both false positives. Capture omitted evidence linking drain time and the replica cap to the EU override, leaving the graph with five of seven required changes. The reviewer recovered both from the repository, and Quantum passed both scenarios. Overall, 21 of 22 trials passed. RTK failed the replay retention file check. No trial timed out. [Full live rerun](stress-value-live.json)

In two focused live trials with explicit guidance on fallback files and derived decisions, Quantum captured both narrow citations and all the EU dependencies. Its graph flagged all seven required items with zero extra flags, and both trials passed all eight file checks. These trials overlapped the full comparison, so elapsed time can reflect shared load. [Focused live rerun and capture citations](stress-value-focused-live.json)

## Rerun with grouped review evidence

Quantum now gives reviewers the changed evidence for each item, with before-and-after values and revision paths. Unclassified additions appear even if the graph has an empty review queue. The 12 deterministic stress trials passed. [Deterministic rerun](stress-review-smoke.json)

In four live reviews, the same model reviewed each scenario once with nearest paths and once with grouped changes and unclassified additions. Both versions used identical scripted citations and Git snapshots within each scenario. The worker rollout deliberately omitted the absent EU override from capture to exercise the unclassified list. Each live reviewer found all required decisions with zero extra flags. Capture and implementation were scripted, so this comparison measures the review phase. [Focused live results](stress-review-focused-live.json)

| Scenario | Nearest paths | Grouped changes and additions |
| --- | ---: | ---: |
| Worker rollout | 22,721 tokens | 12,500 tokens |
| Event migration | 26,926 tokens | 14,789 tokens |

Grouped review used 45% fewer tokens across these four reviews. This is one paired observation per scenario.
