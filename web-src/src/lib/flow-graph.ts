import type { WorkPart } from './work-goals.ts'

export type FlowEdgeKind = 'dep' | 'hierarchy' | 'seq'
export type FlowEdgeState = 'past' | 'handed' | 'waiting' | 'stuck'

export interface FlowEdge {
  from: string
  to: string
  kind: FlowEdgeKind
  state: FlowEdgeState
}

export interface FlowNodePos {
  x: number
  y: number
}

export interface FlowGraph {
  columns: WorkPart[][]
  edges: FlowEdge[]
  positions: Record<string, FlowNodePos>
}

export const FLOW_NODE_W = 204
export const FLOW_NODE_H = 128
export const FLOW_COL_GAP = 64
export const FLOW_ROW_GAP = 20
export const FLOW_PAD = 24

function isDone(part: WorkPart) {
  return part.phase === 'done' || part.phase === 'closedRecord' || part.phase === 'cancelled' || part.phase === 'skipped'
}

function isAttention(part: WorkPart) {
  return ['blocked', 'stale', 'held', 'access', 'evidence', 'verify'].includes(part.phase)
}

/**
 * Derive a readable left-to-right DAG for a workstream:
 * 1. Explicit prerequisite / review / rework / step.needs edges (`dep`, solid).
 * 2. Parent Swarm step -> child Swarm entry tasks (`hierarchy`, subtle dashed).
 * 3. Manually attached follow-up tasks with no declared predecessor link to the
 *    latest completed gate node (a sink of finished prior tasks) that closed
 *    before the task was created (`seq`, dashed).
 * 4. Pure chronological fallback only when no dep/hierarchy links exist at all.
 *
 * Never fabricates arbitrary `columns[ci-1][0]` arrows between unrelated nodes.
 */
export function buildFlowGraph(parts: WorkPart[]): FlowGraph {
  const byKey = new Map<string, WorkPart>()
  const byTaskId = new Map<string, string>()
  const byPlanStep = new Map<string, string>()
  for (const p of parts) {
    byKey.set(p.key, p)
    if (p.task?.id) byTaskId.set(p.task.id, p.key)
    if (p.plan && p.step) byPlanStep.set(`${p.plan.id}/${p.step.key}`, p.key)
  }

  const edges: FlowEdge[] = []
  const edgeSet = new Set<string>()
  const incoming = new Map<string, string[]>()
  const outgoing = new Map<string, string[]>()
  const incomingDepSamePlan = new Set<string>()

  const pushEdge = (from: string, to: string, kind: FlowEdgeKind) => {
    if (!from || !to || from === to || !byKey.has(from) || !byKey.has(to)) return
    const sig = `${from}>${to}`
    if (edgeSet.has(sig)) return
    edgeSet.add(sig)
    const src = byKey.get(from)!
    const dst = byKey.get(to)!
    const state: FlowEdgeState = isDone(dst)
      ? 'past'
      : isAttention(src)
        ? 'stuck'
        : isDone(src)
          ? 'handed'
          : 'waiting'
    edges.push({ from, to, kind, state })
    const inc = incoming.get(to) ?? []
    inc.push(from)
    incoming.set(to, inc)
    const out = outgoing.get(from) ?? []
    out.push(to)
    outgoing.set(from, out)
    if (kind === 'dep' && src.plan?.id && src.plan.id === dst.plan?.id) {
      incomingDepSamePlan.add(to)
    }
  }

  // 1. Explicit dependency / review / rework / parentTaskId / Swarm step.needs edges.
  for (const p of parts) {
    if (p.task?.dependsOn?.length) {
      for (const depId of p.task.dependsOn) {
        const from = byTaskId.get(depId)
        if (from) pushEdge(from, p.key, 'dep')
      }
    }
    if (p.task?.reviewOf) {
      const from = byTaskId.get(p.task.reviewOf)
      if (from) pushEdge(from, p.key, 'dep')
    }
    if (p.task?.reworkOf) {
      const from = byTaskId.get(p.task.reworkOf)
      if (from) pushEdge(from, p.key, 'dep')
    }
    if (p.task?.parentTaskId) {
      const from = byTaskId.get(p.task.parentTaskId)
      if (from) pushEdge(from, p.key, 'hierarchy')
    }
    if (p.plan && p.step?.needs?.length) {
      for (const need of p.step.needs) {
        const from = byPlanStep.get(`${p.plan.id}/${need}`)
        if (from) pushEdge(from, p.key, 'dep')
      }
    }
  }

  // 2. Connect parent Swarm step -> entry nodes (no same-plan dep) of its child Swarm.
  for (const p of parts) {
    const parent = p.plan?.parent
    if (!parent) continue
    if (incomingDepSamePlan.has(p.key)) continue
    const parentKey =
      byPlanStep.get(`${parent.id}/${parent.step}`) || (parent.taskId ? byTaskId.get(parent.taskId) : undefined)
    if (parentKey && parentKey !== p.key) {
      pushEdge(parentKey, p.key, 'hierarchy')
    }
  }

  const ordered = [...parts].sort(
    (a, b) => (a.task?.createdAt || 0) - (b.task?.createdAt || 0) || a.title.localeCompare(b.title) || a.key.localeCompare(b.key),
  )

  // 3. Connect manually attached orphan follow-up tasks (e.g. Phase 2 delegates with no dependsOn)
  //    to the latest closed milestone/gate node(s) finished before this task started.
  if (edges.length > 0) {
    const depOut = new Map<string, Set<string>>()
    const depInCount = new Map<string, number>()
    for (const e of edges) {
      if (e.kind !== 'dep') continue
      let s = depOut.get(e.from)
      if (!s) {
        s = new Set()
        depOut.set(e.from, s)
      }
      s.add(e.to)
      depInCount.set(e.to, (depInCount.get(e.to) ?? 0) + 1)
    }
    const firstKey = ordered[0]?.key
    for (const p of ordered) {
      if (p.key === firstKey) continue
      if (p.plan?.parent) continue
      if ((incoming.get(p.key) ?? []).length > 0) continue
      const createdAt = p.task?.createdAt || 0
      if (!createdAt) continue
      const finishedBefore = ordered.filter(
        (c) =>
          c.key !== p.key &&
          isDone(c) &&
          (c.task?.doneAt || 0) > 0 &&
          (c.task?.doneAt || 0) <= createdAt,
      )
      if (!finishedBefore.length) continue
      const finishedSet = new Set(finishedBefore.map((c) => c.key))
      // Prefer terminal gates: finished nodes with no outgoing `dep` edge to another finished node.
      const sinks = finishedBefore.filter((c) => {
        const outs = depOut.get(c.key)
        if (!outs) return true
        for (const t of outs) if (finishedSet.has(t)) return false
        return true
      })
      const mergeGates = sinks.filter((c) => (depInCount.get(c.key) ?? 0) > 0)
      const targets = mergeGates.length > 0 ? mergeGates : sinks
      if (targets.length === 1) {
        pushEdge(targets[0].key, p.key, 'seq')
      } else if (targets.length > 1) {
        const latest = [...targets].sort((a, b) => (b.task?.doneAt || 0) - (a.task?.doneAt || 0))[0]
        pushEdge(latest.key, p.key, 'seq')
      }
    }
  } else {
    // Pure chronological fallback when no explicit dependency or hierarchy links exist yet.
    for (let i = 1; i < ordered.length; i++) {
      pushEdge(ordered[i - 1].key, ordered[i].key, 'seq')
    }
  }

  // Topological level assignment with cycle safety.
  const level = new Map<string, number>()
  const visiting = new Set<string>()
  const getLevel = (key: string): number => {
    if (level.has(key)) return level.get(key)!
    if (visiting.has(key)) return 0
    visiting.add(key)
    let best = 0
    for (const from of incoming.get(key) ?? []) {
      best = Math.max(best, getLevel(from) + 1)
    }
    visiting.delete(key)
    level.set(key, best)
    return best
  }

  for (const p of ordered) getLevel(p.key)
  const maxCol = Math.max(0, ...level.values())
  const columns: WorkPart[][] = Array.from({ length: maxCol + 1 }, () => [])
  for (const p of ordered) columns[level.get(p.key) ?? 0].push(p)

  // Order nodes within each column by predecessor barycenter, then title/createdAt.
  const rowIndex = new Map<string, number>()
  const stageTag = (title: string) => {
    const m = title.match(/[（(]([0-9]+[A-Za-z]?)[）)]|子线\s*([0-9]+[A-Za-z]?)/)
    return m ? (m[1] || m[2]).toUpperCase() : ''
  }
  for (let ci = 0; ci < columns.length; ci++) {
    const col = columns[ci]
    if (ci > 0) {
      col.sort((a, b) => {
        const avg = (k: string) => {
          const ps = (incoming.get(k) ?? []).filter((f) => rowIndex.has(f))
          return ps.length ? ps.reduce((s, f) => s + rowIndex.get(f)!, 0) / ps.length : Number.MAX_SAFE_INTEGER
        }
        const da = avg(a.key)
        const db = avg(b.key)
        if (da !== db) return da - db
        const ta = stageTag(a.title)
        const tb = stageTag(b.title)
        if (ta && tb && ta !== tb) return ta.localeCompare(tb)
        return (a.task?.createdAt || 0) - (b.task?.createdAt || 0) || a.title.localeCompare(b.title)
      })
    } else {
      col.sort((a, b) => (a.task?.createdAt || 0) - (b.task?.createdAt || 0) || a.title.localeCompare(b.title))
    }
    col.forEach((p, idx) => rowIndex.set(p.key, idx))
  }

  // Center each column vertically around the tallest column.
  const maxRows = Math.max(1, ...columns.map((c) => c.length))
  const totalH = maxRows * FLOW_NODE_H + (maxRows - 1) * FLOW_ROW_GAP
  const positions: Record<string, FlowNodePos> = {}
  columns.forEach((col, ci) => {
    const colH = col.length * FLOW_NODE_H + (col.length - 1) * FLOW_ROW_GAP
    const startY = FLOW_PAD + (totalH - colH) / 2
    const x = FLOW_PAD + ci * (FLOW_NODE_W + FLOW_COL_GAP)
    col.forEach((p, ri) => {
      positions[p.key] = { x, y: startY + ri * (FLOW_NODE_H + FLOW_ROW_GAP) }
    })
  })

  return { columns: columns.filter((c) => c.length > 0), edges, positions }
}
