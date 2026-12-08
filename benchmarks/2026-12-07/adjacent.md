# Adjacent-project benchmark — December 7, 2026

Quantum used the fewest model tokens in each of the three scenarios. It used **22.7% fewer tokens than QMD**, the closest tool on token use, and **48.7% fewer than Repomix**. Quantum was faster than three of the five tools. QMD and RTK were faster than Quantum in two of the three scenarios. All **21 trials** passed their file checks. [Raw report](adjacent-live.json)

## Setup

The run used OpenCode through OpenRouter with `deepseek/deepseek-v4.1-flash-1017`, one repetition of each workflow per scenario, and a five-minute trial deadline. The scenarios changed the session store, edited an unrelated ownership file, or removed the store. Each trial used a fresh Git fixture with the same task, commits, and acceptance checks for its scenario. The plain handoff and all five tools captured one Markdown note per prior item. The tool versions and review context supplied to the agent are recorded in the benchmark guide. The suite finished in 17m 44s with no timeouts. [Reproduction instructions](../../BENCHMARK.md#adjacent-projects-with-opencode)

## Quantum compared with each workflow

Each row uses three matched scenario pairs. Percentages are medians of the within-pair differences. Total phase time includes capture, review, implementation, and local tool preparation in review. Negative time changes mean Quantum took less time.

| Comparator | Comparator pass rate | Comparator review precision | Quantum token reduction | Quantum elapsed-time change |
| --- | ---: | ---: | ---: | ---: |
| Plain Markdown handoff | 3/3 | 100% | 36.1% | −9.9% |
| Repomix | 3/3 | 100% | 48.7% | −19.4% |
| code2prompt | 3/3 | 100% | 41.6% | −23.8% |
| QMD | 3/3 | 100% | 22.7% | +18.2% |
| Context Mode | 3/3 | 80% | 43.3% | −16.6% |
| RTK | 3/3 | 100% | 33.2% | +15.3% |

Quantum passed 3/3 with 100% review precision. Every workflow flagged all four expected items across the fixtures. Context Mode also flagged `rollout` when only the ownership file changed. Quantum passed the session-store deletion trial, including the two expected flags and all three file checks. The earlier malformed capture did not recur in this run. [Earlier failure record](README.md#failure-and-improvement-map)

## Each tool compared with the plain handoff

These comparisons use the plain handoff from this run. Negative values indicate fewer tokens or less time for the named workflow. Review includes the time to prepare tool context.

| Workflow | Total token change | Total phase-time change | Review token change | Review time change |
| --- | ---: | ---: | ---: | ---: |
| Repomix | +21.1% | +22.7% | +65.6% | +43.3% |
| code2prompt | +4.5% | −12.6% | −17.3% | −27.9% |
| QMD | −14.2% | −3.8% | −35.5% | −25.6% |
| Context Mode | +12.7% | +0.5% | +70.3% | +8.3% |
| RTK | −0.7% | −22.2% | −27.7% | −32.3% |
| Quantum | −36.1% | −9.9% | −21.3% | −19.1% |

QMD had the largest review-token reduction against the plain handoff. RTK had the largest total time reduction, with nearly flat total token use. Quantum's capture phase used fewer model tokens than QMD's on all three fixtures. On the deletion fixture, Quantum's capture still took 34.0s versus 23.8s for QMD and 20.3s for RTK. That capture delay outweighed Quantum's later time savings on that trial. [Raw report](adjacent-live.json)

The results describe the tested integrations on three small fixtures. The run used QMD's keyword search, Context Mode's index and search tools, and RTK's filtered diff. It included a single repetition, and local build checks overlapped the start of the run. Treat elapsed-time differences as preliminary. [Benchmark guide](../../BENCHMARK.md#adjacent-projects-with-opencode)
