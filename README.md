# Quantum

Quantum helps coding agents pick up where they left off after a repository changes. It keeps track of the decisions an agent made and the code or configuration it relied on.

## A simple example

You ask a coding agent to sign users out after seven days of inactivity. It plans to let Redis expire those sessions automatically and adds a check before rollout. The existing secure-cookie requirement still applies. Before you resume the task, a coworker switches session storage to PostgreSQL.

When you pick up the task again, the handoff would tell the agent which parts of the plan still hold.

> Session storage moved from Redis to PostgreSQL. Revisit how sessions expire and how the rollout verifies expiration. Keep the requirement for secure cookies.

The agent can pick up at the decision that needs attention and carry forward the rest of the plan.

## How it fits your workflow

The goal is for the coding agent to handle tracking in the background. As you work, it records decisions and the files or settings behind them. When you resume a task, it checks that evidence against the current Git commit and highlights what needs another look. Developers keep using their usual editor, coding agent, and Git workflow.

Quantum is a local prototype with evidence storage and Git change detection. Automatic capture and refresh during ordinary coding sessions is the next milestone. [Project roadmap](ROADMAP.md)

## Benchmark standings

The December 8, 2026 live benchmark ran five scenarios across 11 workflows using DeepSeek V4.1 Flash 1017 through OpenCode and OpenRouter. All **55 trials passed**, with 187 file checks satisfied. Costs are observed model inference costs in USD across five trials per workflow. Latency is median end-to-end trial time. Each workflow ran once per scenario.

| Workflow | Total model cost | Median latency | Total tokens | Extra review flags |
| --- | ---: | ---: | ---: | ---: |
| QMD | **$0.0369** | 72.4 s | 627,832 | 0 |
| Context Mode | $0.0384 | 75.8 s | 571,602 | 0 |
| **Quantum** | $0.0407 | 105.7 s | **471,470** | 0 |
| code2prompt | $0.0426 | 96.0 s | 564,037 | 0 |
| RTK | $0.0440 | **58.2 s** | 530,216 | 0 |
| Markdown handoff | $0.0450 | 67.7 s | 578,531 | 0 |
| Repomix | $0.0456 | 111.9 s | 632,618 | 1 |
| Combined | $0.0500 | 116.5 s | 763,037 | 3 |
| Skills | $0.0516 | 94.5 s | 741,508 | 3 |
| Folders | $0.0586 | 79.5 s | 647,348 | 0 |
| Wiki | $0.0590 | 94.7 s | 863,451 | 0 |

Quantum used **18.5% fewer tokens** and spent **9.6% less** than Markdown handoff across the five trials. Its median paired completion time was **5.9% slower**. Capture accounted for about **66%** of Quantum's total trial time. Every workflow's reviewer found all 11 required decisions. Quantum's graph surfaced one extra flag on a schema relocation, which the reviewer cleared. [Full comparison and raw results](benchmarks/2026-12-08/full-comparison.md)

## Try the prototype

The storage migration demo runs locally with Go 1.22 or newer.

```sh
go run ./cmd/quantum demo
```

The technical reference covers the CLI and contributor setup. The benchmark guide covers reproduction and scoring. [CLI reference](docs/cli.md) · [Benchmark guide](BENCHMARK.md)

## License

Quantum is released under the MIT License. [Project license](LICENSE)

Include both files when distributing Quantum binaries. [Project license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.txt)
