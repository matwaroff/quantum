export type Revision = { id: string; revision: number }

type Entry = {
  id: string
  scope: string
  text: string
  source: string
}

export type Observation = Entry & { kind: "fact"; dependsOn?: never }
export type Conclusion = Entry & { kind: "decision" | "plan"; dependsOn: Revision[] }
export type Knowledge = Entry & Revision & {
  kind: Observation["kind"] | Conclusion["kind"]
  dependsOn: Revision[]
}

export type Review = {
  item: Knowledge
  // One evidence chain from the item to the first superseded revision found.
  path: Revision[]
  replacement: Revision
}

function ref({ id, revision }: Revision): Revision {
  return { id, revision }
}

export class ContextRuntime {
  #history = new Map<string, Knowledge[]>()

  read(id: string, revision?: number): Knowledge {
    return structuredClone(this.#lookup(id, revision))
  }

  #lookup(id: string, revision?: number): Knowledge {
    const versions = this.#history.get(id)
    const item = revision === undefined ? versions?.at(-1) : versions?.[revision - 1]
    if (!item) throw new Error(`Unknown revision: ${id}@${revision ?? "latest"}`)
    return item
  }

  record(input: Observation | Conclusion): Revision {
    const { id, kind, scope, text, source } = input
    if (!["fact", "decision", "plan"].includes(kind)) throw new Error("Unknown knowledge kind")
    if (![id, scope, text, source].every(value => typeof value === "string" && value.trim())) {
      throw new Error("Knowledge requires an id, scope, text and source")
    }
    const history = this.#history.get(id) ?? []
    const previous = history.at(-1)
    if (previous && (previous.scope !== scope || previous.kind !== kind)) {
      throw new Error(`Kind and scope are fixed for ${id}`)
    }

    const dependsOn = (input.dependsOn ?? []).map(ref)
    if (kind === "fact" ? dependsOn.length > 0 : dependsOn.length === 0) {
      throw new Error("Facts must be independent and conclusions must cite evidence")
    }
    dependsOn.sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0)
    const seen = new Set<string>()
    for (const dependency of dependsOn) {
      if (seen.has(dependency.id)) throw new Error(`Duplicate dependency: ${dependency.id}`)
      seen.add(dependency.id)
      const evidence = this.#lookup(dependency.id, dependency.revision)
      if (evidence.scope !== scope) throw new Error("Dependencies must share a scope")
      if (this.#trace(dependency, id)) throw new Error(`Stale evidence: ${dependency.id}`)
    }
    if (previous && previous.text === text && previous.source === source &&
        JSON.stringify(previous.dependsOn) === JSON.stringify(dependsOn)) {
      return ref(previous)
    }

    const revision = history.length + 1
    history.push({ id, revision, kind, scope, text, source, dependsOn })
    this.#history.set(id, history)
    return { id, revision }
  }

  resolve({ scope }: { scope: string }): { current: Knowledge[]; review: Review[] } {
    const current: Knowledge[] = []
    const review: Review[] = []
    for (const history of this.#history.values()) {
      const item = history[history.length - 1]
      if (item.scope !== scope) continue
      const reason = this.#trace(ref(item))
      if (reason) review.push({ item: structuredClone(item), ...reason })
      else current.push(structuredClone(item))
    }
    return { current, review }
  }

  #trace(start: Revision, forbiddenId?: string): Omit<Review, "item"> | undefined {
    const queue = [{ edge: start, from: -1 }]
    const seen = new Set<string>()
    for (let i = 0; i < queue.length; i++) {
      const { edge } = queue[i]
      if (edge.id === forbiddenId) throw new Error(`Dependency cycle through ${edge.id}`)
      const latest = this.#lookup(edge.id)
      if (latest.revision !== edge.revision) {
        const path: Revision[] = []
        for (let j = i; j >= 0; j = queue[j].from) path.push(ref(queue[j].edge))
        return { path: path.reverse(), replacement: ref(latest) }
      }
      if (seen.has(edge.id)) continue
      seen.add(edge.id)
      for (const parent of latest.dependsOn) queue.push({ edge: parent, from: i })
    }
  }
}
