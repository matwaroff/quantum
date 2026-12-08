# Quantum benchmark results — December 7, 2026

Quantum completed **2 of 3** live trials. The five workflows without Quantum completed **15 of 15**. Across the two scenarios both completed, Quantum used **52.5% fewer model tokens** and **38.4% less phase time** than the combined wiki, folders, and skills workflow. The run cleared the combined token and time targets on those pairs and missed the pilot targets for correctness, review recall, and critical misses. [Pilot targets](../../ROADMAP.md#pilot-targets)

A separate run tested Repomix, code2prompt, QMD, Context Mode, and RTK against a fresh Quantum run and a plain handoff. [Adjacent-project results](adjacent.md)

## Test setup

The live run used the existing Windows benchmark executable with OpenCode through OpenRouter and `deepseek/deepseek-v4.1-flash-1017`. The harness used one repetition, a five-minute deadline per trial, and a fresh Git fixture for each workflow and scenario. It measured capture, review, and implementation separately. The live suite finished in 20m 36s with zero timeouts. The deterministic smoke run passed all 18 trials and all 54 file checks. [Live report](live.json) · [Smoke report](smoke.json)

```powershell
.\bin\quantum.exe bench -opencode .\bin\opencode.exe
.\bin\quantum.exe bench
```

## Live comparison

Token and time figures are medians of relative changes within successful scenario pairs. Each comparison has two successful pairs out of three. Phase time sums capture, review, and implementation. Elapsed-time changes use negative values for less time with Quantum.

| Workflow | Trials passed | Review recall | Review precision | Quantum token reduction | Quantum elapsed-time change |
| --- | ---: | ---: | ---: | ---: | ---: |
| Plain Markdown handoff | 3/3 | 100% | 100% | 9.6% | +7.2% |
| Linked wiki | 3/3 | 100% | 100% | 44.3% | −38.0% |
| Organized folders | 3/3 | 100% | 100% | 44.9% | −44.6% |
| Handoff with skills | 3/3 | 100% | 80% | 39.4% | −23.1% |
| Wiki, folders, and skills combined | 3/3 | 100% | 100% | 52.5% | −38.4% |
| Quantum | 2/3 | 50% | 100% | — | — |

| Git scenario | Quantum review result | Quantum file checks | Workflows without Quantum |
| --- | --- | --- | --- |
| Session store changed | Flagged `expiry` and `rollout`, as expected. | 3/3 passed | 5/5 trials passed |
| Unrelated ownership edit | Correctly returned an empty review. | 3/3 passed | 5/5 trials passed. The skills workflow flagged one extra item. |
| Session store removed | Capture stopped before review. The harness counted `expiry` and `rollout` as critical misses. | All three checks were unavailable. | 5/5 trials passed |

Quantum's observed precision was 2 correct flags out of 2 returned. Recall was 2 out of 4 expected flags across the three scenarios. Each baseline verified all three critical files in the deletion fixture, so the report records three critical regressions in each baseline comparison. Those comparisons share the same failed Quantum trial. [Live report](live.json)

## Failure and improvement map

| Priority | Observed failure or gap | Proposed improvement | Verification |
| --- | --- | --- | --- |
| P0 | **Quantum capture rejected invalid JSON.** The decoder reported `invalid character 'L' looking for beginning of value`. The adapter stopped before the dependency graph could run. The report records the parser error and omits the raw response. | Strengthen the OpenCode capture and review response contract. Validate the required fields explicitly. Evaluate schema-constrained output with the benchmark model and allow one bounded correction attempt when the response is malformed. Count usage and elapsed time for both attempts. [OpenCode adapter](../../internal/bench/opencode.go) · [Response decoder](../../internal/bench/codex.go) | Replay a malformed capture followed by valid citations and verify that review and implementation run. Replay a second malformed response and verify that the trial records a capture failure with usage from both attempts. Repeat the live deletion scenario and verify flags for `expiry` and `rollout`, `manual-review` in `expiry-policy.txt`, `pause-rollout` in `rollout-check.txt`, and `secure` in `cookie-policy.txt`. |
| P1 | **Coverage was hard to infer from precision alone.** The summary reported 100% Quantum precision even though one of three trials stopped before review. The same missing file checks appear in five paired comparisons. | Display completed reviews alongside precision and recall. Break out critical review misses caused by skipped reviews and show unexecuted file checks alongside failed checks. Preserve the existing end-to-end pass and recall denominators. [Benchmark scoring](../../internal/bench/metrics.go) | Replay this run and verify that the report shows 2/3 reviews completed, two expected flags unavailable after capture failure, and all three critical file checks unexecuted in one Quantum trial. |
| P1 | **Quantum's advantage was smaller against plain Markdown.** It saved 9.6% in median paired tokens and took 7.2% longer across the two completed pairs. On the unrelated edit it took 64.8s versus 52.0s, with 25,446 review tokens versus 14,343. | Profile the review and implementation phases against the plain handoff. Test whether the review prompt can avoid redundant inspection when dependency tracking is complete and the graph finds no affected items. Retain evidence inspection for untracked items. [Review flow](../../internal/bench/run.go) | Repeat matched cases and check for fewer review tokens and lower total phase time on unrelated edits. Verify an empty review for unrelated edits and both critical flags for changes and deletions. Compare total paired token savings with the 20% target. |

The live evidence covers one model and one repetition of three starter fixtures. Repeat the matched run after the capture fix and check for zero critical misses and regressions, at least 95% recall, and a pass rate matching the strongest baseline. Report how many pairs complete alongside the efficiency figures. [Evaluation plan](../../ROADMAP.md#evaluation-plan)
