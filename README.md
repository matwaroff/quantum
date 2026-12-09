# quantum

Quantum is a prototype context runtime for coding agents. It answers a narrow question: after evidence changes, which decisions and plans still have current support?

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

## Build and run

Quantum builds with Go 1.22 or newer. From the repository root on Windows:

```powershell
go build -o bin/quantum.exe ./cmd/quantum
.\bin\quantum.exe demo
```

On macOS or Linux, build with `go build -o bin/quantum ./cmd/quantum` and run `./bin/quantum demo`. The executable runs independently of the Go toolchain.

The example records an authentication service's session store, a decision to use Redis TTLs, and a rollout plan based on that decision. Changing the store to PostgreSQL produces two review paths:

```text
Review expiry-policy@1 -> session-store@1 (now session-store@2)
Review rollout@1 -> expiry-policy@1 -> session-store@1 (now session-store@2)
```

The independent cookie policy stays current. An agent can follow either path and read the exact revision that supported the original decision.

## Persistent CLI

Run `record`, `read`, and `resolve` from the same directory to share the local `.quantum.db` store. Each command accepts `-db PATH` before positional arguments to use a different store. The database directory must already exist.

```powershell
$quantum = '.\bin\quantum.exe'
'{"id":"store","kind":"fact","scope":"auth","text":"Redis","source":"config@v1"}' | & $quantum record
'{"id":"expiry","kind":"decision","scope":"auth","text":"Use Redis TTLs","source":"ADR-12","depends_on":[{"id":"store","revision":1}]}' | & $quantum record
'{"id":"store","kind":"fact","scope":"auth","text":"PostgreSQL","source":"config@v2"}' | & $quantum record
& $quantum read -rev 1 store
& $quantum resolve -human auth
```

The exact read returns `Redis`. The human review shows `expiry@1 -> store@1 (now store@2)` and the previous and replacement sources and text. Run `go test ./cmd/quantum -run TestPersistentCLI` to replay the full migration walkthrough and exercise concurrent writers against one database.

| Command | Input | JSON output |
| --- | --- | --- |
| `record` | One object on stdin with `id`, `scope`, `kind`, `text`, and `source`. Decisions and plans also require `depends_on`, an array of `{"id":"…","revision":1}` references in the same scope. | The recorded `{"id":"…","revision":1}` reference. Repeating the latest entry with current dependencies returns its existing reference. |
| `read ID` | An ID and optional `-rev N` before the ID. Omitting `-rev` reads the latest revision, including one awaiting review. | The recorded entry with its `revision`. |
| `resolve SCOPE` | A scope and optional `-human` before the scope for text output. | `current` and `review` arrays, plus any `unclassified` Git additions. Each review has an `item` and a `changes` list with a dependency path and before-and-after revision, value, and source for each change. `path` and `replacement` still identify the nearest change. |

The CLI stores each revision and its dependency references together in an embedded bbolt transaction. It replays revisions in recording order through the runtime on each invocation. `source` is a caller-provided provenance string.

## Git evidence

Use `git track` to create a fact for a file at a commit. A decision or plan can cite the returned revision just like any other fact. Use `git refresh` to check all tracked files in the scope at a later commit.

```powershell
$quantum = '.\bin\quantum.exe'
$gitDb = Join-Path $env:TEMP "quantum-git-$([guid]::NewGuid()).db"
$before = git rev-parse HEAD~1
$after = git rev-parse HEAD
& $quantum git track -db $gitDb -commit $before docs readme README.md
'{"id":"docs-review","kind":"decision","scope":"docs","text":"Use the recorded README for the setup walkthrough.","source":"Docs review","depends_on":[{"id":"readme","revision":1}]}' | & $quantum record -db $gitDb
& $quantum git refresh -db $gitDb -commit $after docs
& $quantum resolve -db $gitDb -human docs
```

- Both commands default to the repository containing the current directory and to `HEAD`. Use `-repo DIR` and `-commit REV` to select another repository directory and commit. Paths passed to `git track` use their spelling relative to the repository root.
- Use `git track -absent SCOPE ID PATH` when a decision relies on an exact file path having no file at the selected commit. Cite the returned revision in `depends_on`. If the file appears in a later commit, refresh creates a new revision and queues affected decisions and plans for review.
- Use `git track -json-pointer /page SCOPE ID PATH` to cite a JSON field. The pointer can select nested values and array elements. Refresh preserves the revision when the selected value is equal and queues review if the value changes or becomes unavailable. An explicit JSON null counts as a value.
- Use `git track -event-route REGISTRY SCOPE ID CONSUMER` to cite a consumer's highest compatible published contract. The registry's `published` array lists paths relative to the registry file, and the consumer's `supports` array lists version numbers. Quantum tracks the selected `version`, `topic`, and `key`. The stored revision pins the commit and the source blobs checked when that value was recorded.
- A scope tracks one local repository. Track another file at the scope’s last checked commit, or refresh the scope to advance all files before adding it at the new commit. Refresh accepts the last checked commit or a descendant and returns `commit`, `changed`, and `unchanged` revision references.
- Refresh also reports `unclassified` additions that fall outside tracked files and sources read by active selectors. These paths appear in subsequent refreshes and in `resolve` until that scope tracks them, a selector reads them, or Git removes them. Inspect them for impact even when the recorded review queue is empty.
- Identical file bytes or continued absence keep the existing revision, even when the scope advances to a new commit. Git evidence uses `git.deleted: true` for snapshots with no file at the tracked path, including an initially absent file. For a rename, track the new path with a new ID and update the relevant decisions to cite it.
- `read -rev N ID` shows the original `git.repository`, `git.path`, `git.commit`, and `git.blob` for that revision. Review output includes short text previews for newly recorded text blobs up to 320 bytes. Full contents and older revisions can be inspected using the pinned blob and `git cat-file blob BLOB`.

## Runtime contract

Start with `var runtime quantum.Runtime`.

- `runtime.Record(entry)` returns a `quantum.Ref` and an error. Facts cite a source. Decisions and plans also cite the exact revisions they used. Replaying identical content, source and evidence returns the same revision.
- `runtime.Resolve(scope)` returns current entries and a review queue. Each flagged entry includes one shortest path to each superseded revision reachable through its original citations, with the cited value and its latest replacement. Review means the evidence changed. A reviewer decides whether the conclusion still holds.
- `runtime.Read(ref)` returns a specific revision. `runtime.Latest(id)` returns the newest revision. Re-record a decision against current evidence to acknowledge review, then recheck any plans that used its old revision.

IDs are unique across the runtime. Each belongs to one scope and dependencies stay within that scope. The prototype runs in memory, tracks explicitly declared dependencies, and treats a new source reference as a revision even when the text is identical.

## Development

```sh
go test ./...
go vet ./...
```

## Benchmark

After building the CLI, run the three starter scenarios across all six workflows:

```powershell
.\bin\quantum.exe bench > bin\benchmark-smoke.json
```

The smoke run checks the fixture repositories, review scoring, and paired comparisons without calling a model. For a live OpenRouter run, set `OPENROUTER_API_KEY` in the root `.env` or in your shell. Use `-opencode PATH` with OpenCode or `-openrouter` with Codex. See the [benchmark guide](BENCHMARK.md) for setup, the external runner protocol, and the results format.

Use `bench -scenarios stress` to try a regional worker rollout and a backward-compatible event migration. Both track whether the review found the right decisions and whether implementation preserved unaffected production behavior. The live comparison covers all eleven workflows. [Stress benchmark guide](BENCHMARK.md#stress-scenarios)

See the [project roadmap](ROADMAP.md) for the first usable release, the development sequence, and how we'll measure the value of tracking evidence.

## License

Quantum is released under the MIT License. [Project license](LICENSE)

Include both files when distributing Quantum binaries. [Project license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.txt)
