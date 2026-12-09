# Quantum benchmark

The default benchmark runs six workflows against three starter Git scenarios. The session store changes, an unrelated ownership file changes, or the session store disappears. The workflows are `handoff`, `wiki`, `folders`, `skills`, `combined`, and `quantum`. Use `-scenarios stress` to run two development handoffs with cross-file decisions and compatibility constraints.

## Recorded runs

- [December 8, 2026 full comparison of model cost, latency and review accuracy](benchmarks/2026-12-08/full-comparison.md)
- [December 8, 2026 development handoff stress comparison](benchmarks/2026-12-08/README.md)
- [December 7, 2026 live comparison and failure map](benchmarks/2026-12-07/README.md)
- [December 7, 2026 adjacent-project comparison](benchmarks/2026-12-07/adjacent.md)

## Run it

Build the CLI and run the smoke benchmark from the repository root. Git must be on PATH.

```powershell
go build -o bin/quantum.exe ./cmd/quantum
.\bin\quantum.exe bench > bin\benchmark-smoke.json
```

Progress appears on stderr while the JSON report goes to stdout. Each trial shows its scenario, workflow, phase status, timing, and available token and tool-call counts. A running phase prints a status update every 15 seconds. Trial failures show the adapter error or failed file checks, and the run ends with a score summary for each workflow.

Each workflow runs in a fresh temporary Git repository. A trial has three phases. Capture writes the first-session handoff. Review begins after the repository changes and records the items that need review. Implementation receives the review list and updates the fixture files. The harness applies the repository change, scores the review list against fixture labels, and reads the resulting files to check task completion.

## Stress scenarios

| Scenario | What changes between sessions | What earns a pass |
| --- | --- | --- |
| Regional worker rollout | A new EU production override changes concurrency and job timeout. A staging edit and a dashboard ownership transfer land in the same commit. | Configure the EU worker for 12 jobs, allow 60 seconds to drain, and cap the deployment at four replicas. Preserve the US deployment and queue-lag page. |
| Event contract migration | The registry publishes v2 and moves v1 to an archive. Billing supports both versions. The warehouse still supports only v1 and changes owners. | Route billing to v2 with the new partition key, keep the warehouse on v1, and configure replay to decode and deduplicate both versions in order. Preserve 14-day retention. |

Each fixture has six prior decisions or plans. Review labels identify conclusions whose operational behavior must change. Each implementation faces four JSON file checks. Object key order and whitespace can vary. Field names, value types and array order matter. Quantum trials record the runtime's paths in `quantum_review_paths`, the agent's final findings in `review`, and ground truth in `expected_review_ids`. Comparing these shows when an agent recovered a missed dependency from Git or dismissed a change that left behavior intact.

```powershell
.\bin\quantum.exe bench -scenarios stress > bin\stress-smoke.json
.\bin\quantum.exe bench -scenarios stress -all-workflows -opencode .\bin\opencode.exe -adjacent-tools .\bin\adjacent-tools > bin\stress-live.json
```

The first command exercises the fixtures locally. The second uses the adjacent tool installation below and runs 22 live trials per repetition, up to 66 model phases. It uses the adjacent suite's plain Markdown handoff and one Quantum trial per scenario so all ten baselines share the same paired Quantum result. QMD and Context Mode query all six prior item IDs. All adjacent reviews use the same 12 KiB context limit as the starter suite. One repetition supports a case study. Use `-repeat` for repeated measurements.

## Capture live measurements

### OpenCode

Use an OpenCode v2 executable to run the benchmark through OpenRouter. The benchmark uses the same key and default model as the Codex OpenRouter mode. OpenCode uses its provider's default reasoning settings. Each phase starts a standalone session with its own fixture tools. [OpenCode installation](https://opencode.ai/docs/)

```powershell
.\bin\quantum.exe bench -opencode .\bin\opencode.exe > bin\benchmark-opencode.json
```

Pass `-openrouter-model PROVIDER/MODEL` to choose a different model. Token totals include cached input and reasoning when OpenCode reports them. Tool counts include OpenCode's file reads and edits.

### Adjacent projects with OpenCode

Use `-adjacent-tools` to select seven workflows across the same three Git fixtures. The suite pairs Quantum with a plain Markdown handoff and five publicly available tools. The handoff and all five tool workflows capture one Markdown note per prior item. The benchmark prepares each tool's review context after applying the fixture change and includes that work in review time. All seven workflows use the same OpenCode model and acceptance checks.

| Workflow | What the reviewer receives |
| --- | --- |
| Repomix 1.19.0 | A Markdown bundle of the captured notes with a file index. [Repomix](https://github.com/yamadashy/repomix) |
| code2prompt 4.2.0 | A prompt containing the captured notes and their file tree. [code2prompt](https://github.com/mufeedvh/code2prompt) |
| QMD 2.9.0 | Deduplicated notes from local keyword search for `expiry`, `rollout`, and `cookies`. [QMD](https://github.com/tobi/qmd) |
| Context Mode 2.2.8 | Snippets returned by `ctx_index` and `ctx_search` for the same three terms. [Context Mode](https://github.com/mksglu/context-mode) |
| RTK 1.3.0 | The captured notes and an RTK-filtered diff of the input files between commits. [RTK](https://github.com/rtk-ai/rtk) |

Install the pinned packages into a local tools directory. On Windows, put `code2prompt.exe` and `rtk.exe` next to that directory's `node_modules`. Use the platform binaries named `code2prompt` and `rtk` on macOS or Linux. The RTK comparison uses the `rtk-oss` release asset. [code2prompt release](https://github.com/mufeedvh/code2prompt/releases/tag/v4.2.0) · [RTK release](https://github.com/rtk-ai/rtk/releases/tag/v1.3.0)

```powershell
npm install --prefix bin/adjacent-tools --no-audit --no-fund node@24.16.0 repomix@1.19.0 @tobilu/qmd@2.9.0 context-mode@2.2.8
go build -o bin/quantum.exe ./cmd/quantum
.\bin\quantum.exe bench -opencode .\bin\opencode.exe -adjacent-tools .\bin\adjacent-tools > bin\benchmark-adjacent.json
```

Each repetition runs 21 trials, using up to 63 model phases. Model-token counts include the supplied tool context, and tool-call counts cover OpenCode events. The starter suite allows up to 12 KiB of supplied context per review. These comparisons cover each tool's listed integration on short, three-note handoffs. QMD uses its lexical mode, Context Mode uses its index and search tools, and RTK filters the review diff. Larger repositories and longer sessions can change the tradeoffs.

### OpenRouter

The benchmark finds Codex on PATH or in the Windows desktop app installation. Save your key as `OPENROUTER_API_KEY=your_key` in the Git-ignored `.env` at the repository root. A key set in the launching shell takes precedence. [OpenRouter API keys](https://openrouter.ai/settings/keys)

```powershell
.\bin\quantum.exe bench -openrouter > bin\benchmark-openrouter.json
```

`-openrouter` uses DeepSeek V4.1 Flash 1017 at medium reasoning effort. The model combines low OpenRouter token rates with strong results among open-weight coding models. Pricing varies by upstream provider. [OpenRouter pricing](https://openrouter.ai/deepseek/deepseek-v4.1-flash-1017) · [Artificial Analysis results](https://artificialanalysis.ai/models/deepseek-v4-1-flash-1017/)

Use `-openrouter-model PROVIDER/MODEL` to select another OpenRouter model that supports tool calls and structured output through the Responses API. The OpenRouter run uses the same fixture phases as a Codex run, with its own temporary Codex home and a workspace-write sandbox. On Windows it uses the unelevated sandbox. One repetition runs 18 trials across up to 54 model-backed phases, and each phase can make multiple billable requests. The JSON report records the selected model ID and token totals.

### Codex

Use the installed, signed-in Codex CLI with a model available to your account. This uses model quota. A single repetition runs 18 trials and invokes Codex three times per trial. The three phases are separate invocations, with the review result passed to implementation as a handoff.

```powershell
.\bin\quantum.exe bench -codex-model YOUR_MODEL -timeout 5m > bin\benchmark-live.json
```

The Codex adapter uses input plus output token counts from the CLI's usage events. Tool calls count completed command, MCP, dynamic tool, web search, and collaboration events that appear in the stream. The benchmark records elapsed time for each phase. The trial deadline covers both sessions and the snapshot transition. Use `-repeat 3` for three repetitions per scenario. [Codex non-interactive documentation](https://learn.chatgpt.com/docs/non-interactive-mode)

### External runner

Use `-runner PATH_TO_EXECUTABLE` to benchmark another agent. Each invocation receives one JSON request on standard input and runs in the fixture repository. Emit one JSON response to standard output, using the following fields:

| Request phase | Runner action | Response fields |
| --- | --- | --- |
| `capture` | Use `workflow_instructions` to create untracked handoff material. For Quantum, cite supporting inputs or other items by ID. | Quantum uses `citations`, a map from item IDs to arrays of evidence IDs or repo-relative `inputs/` paths. Prefix a verified absent input path with `absent:` when the conclusion depends on that absence. Other workflows return `{}` if usage counters are unavailable. |
| `review` | Use `before_commit` and `after_commit` and the saved material to decide which prior items need review. Quantum reviewers get `quantum_review_changes` with before-and-after values grouped by item, `quantum_untracked` items, and `quantum_unclassified` added paths to inspect. External runners also receive `quantum_review_paths` for the nearest changes. | `review` is an array of objects with `id` and `reason`. Return an empty array when all items can be reused. |
| `implement` | Use the review list and repository to complete `task`. | Return `{}` if usage counters are unavailable. The harness checks the files itself. |

Every response can include nonnegative `tokens` and `tool_calls` for that phase. Use the actual model usage. Omit unavailable counters. Keep diagnostics on standard error and return a nonzero exit code for failed invocations. The harness records the failure and any usage available in valid JSON on standard output. Keep tracked files and Git HEAD unchanged until implementation.

Quantum capture can cite a JSON pointer as `json:inputs/file.json#/field` or a resolved event route as `event-route:inputs/consumer.json#inputs/registry.json`. Use the selector when its value supplies the relevant evidence for the conclusion.
Quantum capture requests include `source_candidates` with the committed input paths and previews of small text files. The harness validates and records the returned citations before advancing the fixture.

Example Quantum capture response:

```json
{"citations":{"expiry":["inputs/session-store.txt"],"rollout":["expiry"],"cookies":["inputs/cookie-policy.txt"]},"tokens":250,"tool_calls":2}
```

## Read the report

- `trials` includes commit IDs, phases, elapsed time, available token and tool-call counts, review findings, expected IDs, file checks, and failure status.
- Quantum's `capture` phase measures cold capture, from preparing source candidates through validating and recording the batch. The separate `warm_capture` measurement opens the same commit and reuses the same revisions with zero model steps and zero model cost. To benchmark just Quantum across all five fixtures, use `bench -scenarios all -workflow quantum`, with `-opencode PATH` for a live run.
- Each trial's `elapsed_ms` includes fixture setup, workflow phases, Git transitions, and checks. OpenCode phase `usage` includes token breakdown, model steps, priced steps, and the sum of costs emitted by OpenCode. Compare `priced_steps` with `model_steps` before treating the cost as complete.
- `summaries` includes pass rate, review recall and precision, raw review counts, critical misses, and timeouts per workflow.
- `comparisons` pairs each workflow with Quantum by scenario and repetition. It reports median relative token savings and elapsed-time increase on successful pairs, plus differences in pass rate, recall, and precision as percentage points. Critical regressions count critical baseline checks that passed when the matching Quantum check failed or was unavailable.

Rates and relative changes are fractions, so `0.20` means 20%. A `null` score means the denominator or usage data was unavailable. Failed and timed-out runs count in the pass rate. The smoke runner applies deterministic fixture logic across all six modes. It verifies the machinery and leaves comparative efficiency unscored. Live runs are needed to measure differences between the workflows. The three starter cases cover the basic change types. The [pilot roadmap](ROADMAP.md#evaluation-plan) defines the larger evaluation and targets.
