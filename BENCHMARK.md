# Quantum benchmark

The benchmark runs six workflows against three starter Git scenarios. The session store changes, an unrelated ownership file changes, or the session store disappears. The workflows are `handoff`, `wiki`, `folders`, `skills`, `combined`, and `quantum`.

## Recorded runs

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
| `capture` | Use `workflow_instructions` to create untracked handoff material. For Quantum, cite supporting inputs or other items by ID. | Quantum uses `citations`, a map from item IDs to arrays of evidence IDs or repo-relative `inputs/` paths. Other workflows return `{}` if usage counters are unavailable. |
| `review` | Use `before_commit` and `after_commit` and the saved material to decide which prior items need review. Quantum also gets its dependency paths and any items it could not track. | `review` is an array of objects with `id` and `reason`. Return an empty array when all items can be reused. |
| `implement` | Use the review list and repository to complete `task`. | Return `{}` if usage counters are unavailable. The harness checks the files itself. |

Every response can include nonnegative `tokens` and `tool_calls` for that phase. Use the actual model usage. Omit unavailable counters. Keep diagnostics on standard error and return a nonzero exit code for failed invocations. The harness records the failure and any usage available in valid JSON on standard output. Keep tracked files and Git HEAD unchanged until implementation.

Example Quantum capture response:

```json
{"citations":{"expiry":["inputs/session-store.txt"],"rollout":["expiry"],"cookies":["inputs/cookie-policy.txt"]},"tokens":250,"tool_calls":2}
```

## Read the report

- `trials` includes commit IDs, phases, elapsed time, available token and tool-call counts, review findings, expected IDs, file checks, and failure status.
- `summaries` includes pass rate, review recall and precision, raw review counts, critical misses, and timeouts per workflow.
- `comparisons` pairs each workflow with Quantum by scenario and repetition. It reports median relative token savings and elapsed-time increase on successful pairs, plus differences in pass rate, recall, and precision as percentage points. Critical regressions count critical baseline checks that passed when the matching Quantum check failed or was unavailable.

Rates and relative changes are fractions, so `0.20` means 20%. A `null` score means the denominator or usage data was unavailable. Failed and timed-out runs count in the pass rate. The smoke runner applies deterministic fixture logic across all six modes. It verifies the machinery and leaves comparative efficiency unscored. Live runs are needed to measure differences between the workflows. The three starter cases cover the basic change types. The [pilot roadmap](ROADMAP.md#evaluation-plan) defines the larger evaluation and targets.
