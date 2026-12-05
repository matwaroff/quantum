# quantum

Quantum is a prototype context runtime for coding agents. It answers a narrow question: after evidence changes, which decisions and plans still have current support?

## Run the example

From the repository root with Node.js 24 or newer:

```sh
npm run demo
```

The example records an authentication service's session store, a decision to use Redis TTLs, and a rollout plan based on that decision. Changing the store to PostgreSQL produces two review paths:

```text
Review expiry-policy@1 -> session-store@1 (now session-store@2)
Review rollout@1 -> expiry-policy@1 -> session-store@1 (now session-store@2)
```

The independent cookie policy stays current. An agent can follow either path and read the exact revision that supported the original decision.

## Runtime contract

- `record(input)` returns an `{ id, revision }` reference. Facts cite a source. Decisions and plans also cite the exact revisions they used. Replaying identical content, source and evidence returns the same revision.
- `resolve({ scope })` returns current entries and a review queue. Each flagged entry carries one path to superseded evidence and a reference to its replacement. Review means the evidence changed. A reviewer decides whether the conclusion still holds.
- `read(id, revision?)` returns the requested version or the latest version if omitted. Re-record a decision against current evidence to acknowledge review, then recheck any plans that used its old revision.

IDs are unique across the runtime. Each belongs to one scope and dependencies stay within that scope. The prototype runs in memory, tracks explicitly declared dependencies, and treats a new source reference as a revision even when the text is identical.

## Development

```sh
npm ci
npm run typecheck
npm test
```

The next experiment is to capture evidence references during a real coding task, change one source, and compare the review queue against a human-labeled set of affected decisions. Missed dependencies and unnecessary reviews will indicate how much the runtime can safely reuse.
