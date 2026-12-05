import assert from "node:assert/strict"
import test from "node:test"
import { ContextRuntime } from "../src/runtime.ts"

const fact = { id: "store", kind: "fact", scope: "auth", text: "Redis", source: "config@1" }
const decision = { id: "expiry", kind: "decision", scope: "auth", text: "Use TTL", source: "ADR" }
const plan = { id: "rollout", kind: "plan", scope: "auth", text: "Check expiry", source: "ticket" }

test("a changed fact invalidates its downstream chain until each level is reviewed", () => {
  const runtime = new ContextRuntime()
  const original = runtime.record(fact)
  const expiry = runtime.record({ ...decision, dependsOn: [original] })
  const rollout = runtime.record({ ...plan, dependsOn: [expiry] })
  const cookie = runtime.record({ ...fact, id: "cookie" })
  const resolve = () => runtime.resolve({ scope: "auth" })
  assert.deepEqual(resolve().review, [])
  const replacement = runtime.record({ ...fact, text: "PostgreSQL" })
  assert.deepEqual(resolve().current.map(item => item.id), [fact.id, cookie.id])
  assert.deepEqual(resolve().review.map(row => [row.path, row.replacement]), [
    [[expiry, original], replacement],
    [[rollout, expiry, original], replacement],
  ])
  assert.equal(runtime.read(original.id, original.revision).text, "Redis")
  assert.throws(() => runtime.record({ ...decision, dependsOn: [original] }), /Stale evidence/)
  assert.throws(() => runtime.record({ ...plan, dependsOn: [expiry] }), /Stale evidence/)
  const fixed = runtime.record({ ...decision, text: "Check expiration on read", dependsOn: [replacement] })
  assert.deepEqual(resolve().review.map(row => row.path), [[rollout, expiry]])
  runtime.record({ ...plan, dependsOn: [fixed] })
  assert.equal(resolve().current.length, 4)
})

test("replaying equivalent evidence is idempotent and reads are isolated", () => {
  const runtime = new ContextRuntime()
  const first = runtime.record(fact)
  const second = runtime.record({ ...fact, id: "cookie" })
  const recorded = runtime.record({ ...decision, dependsOn: [first, second] })
  runtime.read(decision.id).dependsOn.length = 0
  runtime.resolve({ scope: "auth" }).current[0].text = "edited copy"
  assert.deepEqual(runtime.record(fact), first)
  assert.deepEqual(runtime.record({ ...decision, dependsOn: [second, first] }), recorded)
  assert.equal(runtime.read(fact.id).text, fact.text)
  assert.deepEqual(runtime.resolve({ scope: "other" }), { current: [], review: [] })
})

test("invalid dependencies leave the existing history intact", () => {
  const runtime = new ContextRuntime()
  const store = runtime.record(fact)
  const expiry = runtime.record({ ...decision, dependsOn: [store] })
  const rollout = runtime.record({ ...plan, dependsOn: [expiry] })
  const other = runtime.record({ ...fact, id: "other", scope: "billing" })
  for (const [dependsOn, message] of [
    [[], /cite evidence/], [[other], /scope/], [[rollout], /cycle/],
    [[store, store], /Duplicate/], [[{ ...store, revision: 9 }], /Unknown revision/],
  ]) {
    assert.throws(() => runtime.record({ ...decision, dependsOn }), message)
  }
  assert.equal(runtime.read(decision.id).revision, expiry.revision)
  assert.equal(runtime.resolve({ scope: "auth" }).review.length, 0)
})
