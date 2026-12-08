# quantum

Quantum is a prototype context runtime for coding agents. It answers a narrow question: after evidence changes, which decisions and plans still have current support?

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
| `resolve SCOPE` | A scope and optional `-human` before the scope for text output. | `current` and `review` arrays. Each review has an `item`, a `path` of revision references from the item to changed evidence, and a `replacement` reference. |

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
- A scope tracks one local repository. Track another file at the scope’s last checked commit, or refresh the scope to advance all files before adding it at the new commit. Refresh accepts the last checked commit or a descendant and returns `commit`, `changed`, and `unchanged` revision references.
- Identical file bytes keep the existing revision, even when the scope advances to a new commit. A deletion creates a revision with `git.deleted` set to `true`. For a rename, track the new path with a new ID and update the relevant decisions to cite it.
- `read -rev N ID` shows the original `git.repository`, `git.path`, `git.commit`, and `git.blob` for that revision. Use `git cat-file blob BLOB` in the repository to read the exact bytes. The `-human` review shows the previous and replacement provenance, including deletions.

## Runtime contract

Start with `var runtime quantum.Runtime`.

- `runtime.Record(entry)` returns a `quantum.Ref` and an error. Facts cite a source. Decisions and plans also cite the exact revisions they used. Replaying identical content, source and evidence returns the same revision.
- `runtime.Resolve(scope)` returns current entries and a review queue. Each flagged entry carries one path to superseded evidence and a reference to its replacement. Review means the evidence changed. A reviewer decides whether the conclusion still holds.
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

See the [project roadmap](ROADMAP.md) for the first usable release, the development sequence, and how we'll measure the value of tracking evidence.
