import { ContextRuntime } from "../src/runtime.ts"

const runtime = new ContextRuntime()
const scope = "authentication"
const store = {
  id: "session-store", kind: "fact", scope,
  text: "The service stores sessions in Redis.", source: "config/sessions@v1",
} as const

const original = runtime.record(store)
const decision = runtime.record({
  id: "expiry-policy", kind: "decision", scope,
  text: "Use a Redis TTL to expire sessions.", source: "ADR-12", dependsOn: [original],
})
runtime.record({
  id: "rollout", kind: "plan", scope,
  text: "Verify that the TTL is set during rollout.", source: "release-8", dependsOn: [decision],
})
runtime.record({
  id: "cookie-policy", kind: "fact", scope,
  text: "Session cookies require HTTPS.", source: "config/cookies@v1",
})

console.log("Before migration:", runtime.resolve({ scope }).current.map(item => item.id).join(", "))
runtime.record({ ...store, text: "The service stores sessions in PostgreSQL.", source: "config/sessions@v2" })
const { current, review } = runtime.resolve({ scope })
console.log("Current after migration:", current.map(item => item.id).join(", "))
for (const { path, replacement } of review) {
  const chain = path.map(({ id, revision }) => `${id}@${revision}`).join(" -> ")
  console.log(`Review ${chain} (now ${replacement.id}@${replacement.revision})`)
}
