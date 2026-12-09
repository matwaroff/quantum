# Quantum full benchmark

Quantum passed **5/5** tasks. Its five trials recorded **$0.0407** in model inference cost and **105.7 s** median completion time. Quantum used the fewest model tokens, QMD had the lowest total cost at $0.0369, and RTK had the fastest median completion time at 58.2 s.

Across all five scenarios, Quantum spent **9.6% less** and used **18.5% fewer tokens** than Markdown handoff. The median paired cost reduction was **32.6%**, with a **5.9% median paired latency increase**. Total observed model cost for all 55 trials was **$0.5124**. [Stress run](full-stress-live.json) · [Starter run](full-starter-live.json)

## What drove the result

- **The session-store removal drove the gap between typical savings and total spend.** Quantum was cheaper than Markdown handoff in 4/5 matched scenarios. On removal it cost $0.0120 versus $0.0037 for handoff. Its capture took 128.8 s versus 37.0 s. That one trial accounted for 29.6% of Quantum's observed spend.
- **Quantum did better relative to Markdown on the stress fixtures.** It cost less and finished faster on both. code2prompt was cheapest on the two stress fixtures at $0.0143 total, and Context Mode had the fastest median at 81.8 s.
- **The graph caught every required change and raised one extra flag.** In the migration, the warehouse citations followed fields at the old schema path and the registry list. The schema move and registry update triggered review. The live reviewer recognized that the warehouse contract was unchanged and cleared the flag.

## Cost, latency, and accuracy by workflow

| Workflow | Passed | Model cost | Cost per pass | Median passing time | Tokens | Review recall | Extra flags | Tool calls |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| QMD | 5/5 | $0.0369 | $0.0074 | 72.4 s | 627,832 | 11/11 | 0 | 309 |
| Context Mode | 5/5 | $0.0384 | $0.0077 | 75.8 s | 571,602 | 11/11 | 0 | 301 |
| Quantum | 5/5 | $0.0407 | $0.0081 | 105.7 s | 471,470 | 11/11 | 0 | 247 |
| code2prompt | 5/5 | $0.0426 | $0.0085 | 96.0 s | 564,037 | 11/11 | 0 | 282 |
| RTK | 5/5 | $0.0440 | $0.0088 | 58.2 s | 530,216 | 11/11 | 0 | 306 |
| Markdown handoff | 5/5 | $0.0450 | $0.0090 | 67.7 s | 578,531 | 11/11 | 0 | 310 |
| Repomix | 5/5 | $0.0456 | $0.0091 | 111.9 s | 632,618 | 11/11 | 1 | 294 |
| Combined | 5/5 | $0.0500 | $0.0100 | 116.5 s | 763,037 | 11/11 | 3 | 360 |
| Skills | 5/5 | $0.0516 | $0.0103 | 94.5 s | 741,508 | 11/11 | 3 | 321 |
| Folders | 5/5 | $0.0586 | $0.0117 | 79.5 s | 647,348 | 11/11 | 0 | 383 |
| Wiki | 5/5 | $0.0590 | $0.0118 | 94.7 s | 863,451 | 11/11 | 0 | 364 |

Model cost sums the prices emitted by OpenCode for completed model steps, including work on failed trials. Cost per pass divides all observed cost by passing trials. The median uses end-to-end wall time for passing trials and includes local work such as preparing handoffs, reading Git, running adjacent tools, and validating files. Tool calls count agent events. Local competitor commands contribute to elapsed time. Recall counts expected decisions found by the final reviewer. Extra flags count decisions outside the expected review set.

## Paired comparison with Quantum

Each row uses only the same scenarios that both workflows passed. Positive values mean Quantum used less cost or time. The small number of pairs makes the observed spread more informative than a high-percentile latency estimate.

| Competitor | Passing pairs | Median cost reduction | Median latency reduction | Quantum cheaper | Quantum faster |
| --- | ---: | ---: | ---: | ---: | ---: |
| QMD | 5 | −12.3% | −6.6% | 2/5 | 1/5 |
| Context Mode | 5 | −17.5% | −29.4% | 2/5 | 1/5 |
| code2prompt | 5 | +9.4% | −7.8% | 3/5 | 2/5 |
| RTK | 5 | +20.8% | −30.6% | 4/5 | 1/5 |
| Markdown handoff | 5 | +32.6% | −5.9% | 4/5 | 2/5 |
| Repomix | 5 | +11.4% | +1.4% | 3/5 | 3/5 |
| Combined | 5 | +19.2% | +9.3% | 3/5 | 4/5 |
| Skills | 5 | +20.6% | +21.1% | 4/5 | 3/5 |
| Folders | 5 | +35.9% | −16.6% | 4/5 | 1/5 |
| Wiki | 5 | +23.5% | −4.1% | 5/5 | 2/5 |

| Fixture set | Quantum cost | Handoff cost | Passing pairs | Median paired cost reduction | Median paired latency reduction |
| --- | ---: | ---: | ---: | ---: | ---: |
| starter | $0.0198 | $0.0181 | 3 | +36.2% | −38.4% |
| stress | $0.0209 | $0.0268 | 2 | +17.1% | +14.1% |

## Where the time and cost went

| Workflow | Phase | Observed cost | Median phase time | Model steps | Tool calls | Cache-read share of input |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Quantum | capture | $0.0198 | 57.3 s | 38 | 98 | 77.8% |
| Quantum | review | $0.0109 | 20.7 s | 21 | 66 | 51.0% |
| Quantum | implement | $0.0099 | 12.2 s | 31 | 83 | 70.0% |
| Markdown handoff | capture | $0.0191 | 34.1 s | 40 | 116 | 70.4% |
| Markdown handoff | review | $0.0083 | 14.0 s | 21 | 69 | 49.2% |
| Markdown handoff | implement | $0.0176 | 17.4 s | 40 | 125 | 75.4% |
| QMD | capture | $0.0140 | 44.0 s | 41 | 123 | 77.3% |
| QMD | review | $0.0087 | 14.4 s | 21 | 56 | 58.2% |
| QMD | implement | $0.0143 | 17.9 s | 40 | 130 | 84.1% |

| Quantum scenario | Status | Observed cost | Trial time | Graph flags | Reviewer flags |
| --- | --- | ---: | ---: | --- | --- |
| regional-worker-rollout | passed | $0.0089 | 105.7 s | capacity, drain, eu-workers | eu-workers, drain, capacity |
| event-contract-migration | passed | $0.0120 | 113.7 s | billing, decoder, dedup, partition, warehouse | billing, partition, decoder, dedup |
| store-changed | passed | $0.0035 | 45.7 s | expiry, rollout | expiry, rollout |
| unrelated-edit | passed | $0.0043 | 76.0 s | — | — |
| store-removed | passed | $0.0120 | 151.7 s | expiry, rollout | expiry, rollout |

Quantum's graph found **11/11** expected decisions and emitted 1 extra flag. Its live reviewer found **11/11**, with 0 extra flags and 0 critical misses.

## Failures and coverage

All 55 trials passed all 187 file checks.
Every workflow reported all 11 expected review items. The 7 extra flags occurred across unrelated-edit. Repomix flagged 1, Combined flagged 3, Skills flagged 3.

The benchmark recorded 165/165 planned phases, token counts for 165 phases, and prices for 1,115/1,115 reported model steps. The model was DeepSeek V4.1 Flash 1017 via OpenRouter and OpenCode v2.4.5. Trials ran serially with a five-minute deadline and one repetition per scenario. OpenCode uses the provider's reported cost when available and can fall back to catalog pricing. The totals cover observed inference events. Provider usage outside those events, local compute, and credit purchase fees can affect a broader cost comparison. Routing, caching, and single-run variation can affect the ranking. [OpenCode cost accounting](https://github.com/anomalyco/opencode/pull/58562) · [OpenRouter usage accounting](https://openrouter.ai/docs/cookbook/administration/usage-accounting) · [Model pricing by provider](https://openrouter.ai/deepseek/deepseek-v4.1-flash-1017) · [Reproduce calculations](summarize-full.mjs)
