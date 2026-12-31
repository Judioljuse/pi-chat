// Swarm is an explicit plan in one workspace. Never derive a dependency,
// an assignment or an approval from free-form messages or presence.
export type SwarmState = 'running' | 'paused' | 'completed' | 'cancelled'
export type StepState = 'waiting' | 'queued' | 'doing' | 'ready_review' | 'review' | 'ready_rework' | 'blocked' | 'done' | 'stale' | 'frozen' | 'skipped' | 'cancelled'
export interface SwarmSpec {
  team?: boolean
  key: string
  title: string
  worker: string
  brief?: string
  workspace?: 'inherit' | 'worktree' | 'clone'
  fork?: string
  reviewer?: string
  outputs?: string[]
  needs: string[]
  stage: number
  checkMinutes: number
  risk?: 'low' | 'medium' | 'high' | ''
}
export interface SwarmStep extends SwarmSpec {
  imported?: boolean
  state: StepState
  child?: string
  children?: string[]
  taskId?: string
  reason?: string
  progress?: string
  progressAt?: number
  deliverySeq?: number
  scopeVersion?: number
  inputs?: { taskId: string; scopeVersion: number; deliverySeq: number }[]
  due?: number
  reminders?: number
  attempt: number
  updatedAt: number
  startedAt?: number
}
export interface SwarmSummary {
  id: string
  groupId: string
  origin?: string
  sourceSeq?: number
  lead: string
  state: SwarmState
  goal: string
  updatedAt: number
  revision: number
}
export interface SwarmTeam { groupId: string; lead: string; name: string; worker: string; workerName: string; online: boolean }
export interface PlanDecision {
  groupId: string; sourceSeq: number; lead: string; name: string; mode: string; transport: string
  urgent: boolean; outcome: string; runId?: string; updatedAt: number
}
export interface SwarmIndex { decisions?: PlanDecision[]; runs: SwarmSummary[]; teams: SwarmTeam[]; enabled: boolean; clipped: boolean }
export interface SwarmBranch {
  workers?: string[]
  doing?: number
  queued?: number
  review?: number
  id?: string; step: string; state: SwarmState; done: number; total: number; blocked: number; skipped: number; at: number
}
export interface SwarmModel {
  choices: string[]
  default: string
  used: number
  policy: { model?: string; allowed?: string[]; maxTurns?: number; hold?: string; awaiting?: boolean }
  last?: { state: string; model: string; at: number }
  branches?: Record<string, string>
}
export type HelperSpace = 'empty' | 'worktree' | 'clone'
export interface SwarmHelper {
  id: string; runId: string; agentId: string; step: string; name: string; brief?: string; taskId: string
  workspace: HelperSpace; branch?: string; result?: string; fork?: string; model?: string
  state: 'queued' | 'running' | 'done' | 'failed' | 'stopping' | 'unknown' | 'cancelled'
  startedAt?: number; createdAt: number; updatedAt: number
}
export interface SwarmRun extends SwarmSummary {
  urgent?: boolean
  workstreamId?: string
  parent?: { id: string; step: string; depth: number; groupId: string; taskId: string }
  heldByParent?: boolean
  narrator?: string
  narrative?: { by: string; at: number; through: number; text: string }
  pulse?: number
  pulseAt?: number
  stalled?: boolean
  channels?: Record<string, { topic?: string; members: Record<string, number>; archived?: boolean }>
  owner: string
  steps: SwarmStep[]
  createdAt: number
  maxParallel: number
  perHost: number
}
export interface SwarmMember {
  id: string
  name: string
  online: boolean
  disabled: boolean
  active: boolean
  host?: string
  activity?: string
  activityAt?: number
}
export interface SwarmEvent {
  id: number
  step?: string
  taskId?: string
  kind: string
  channel?: string
  ref?: number
  at: number
  from?: string
  to?: string
  text?: string
  seq?: number
  dispatch?: 'sent' | 'closed' | 'pending' | 'held' | 'cancelled'
  reason?: string
  due?: number
}
export interface SwarmJob {
  id: string; agentId: string; taskId: string; state: string; label: string
  startedAt: number; endedAt: number; exitCode?: number
}
export interface SwarmFile {
  id: string; name: string; version: number; size: number; seq: number; sha256: string; taskId: string
  receipts: { id: string; verifiedAt?: number; downloadedAt?: number; usedAt?: number }[]
}
export interface SwarmViewData {
  run: SwarmRun
  helpers?: SwarmHelper[]
  children?: SwarmBranch[] | null
  facts?: { gate: string; waitingOnGate: number; next: number; report?: { step: string; at: number; text: string } }
  models?: Record<string, SwarmModel>
  members: SwarmMember[]
  events: SwarmEvent[]
  notices: SwarmEvent[]
  files: SwarmFile[]
  jobs: SwarmJob[]
  total: number
  more: boolean
  directionPending: boolean
}
export interface SwarmAction {
  tasks?: { id: string; scopeVersion: number; updatedAt: number }[]
  urgent?: boolean
  action: string; step?: string; to?: string; text?: string; worker?: string; reviewer?: string
  lead?: string; goal?: string; steps?: SwarmSpec[]; maxParallel?: number; perHost?: number
  narrator?: string; taskId?: string; wake?: boolean; channel?: string; op?: string
  model?: string; allowed?: string[]; maxTurns?: number; workspace?: HelperSpace; fork?: string
  helper?: string; pieces?: { name: string; brief: string }[]
}
export type SwarmJump = (gid: string, seq: number) => void
export type SwarmControl = (req: SwarmAction) => Promise<boolean>
export const terminal = (state: SwarmState) => state === 'completed' || state === 'cancelled'
export const closedStep = (s: SwarmStep) => ['done', 'skipped', 'cancelled'].includes(s.state)
export const needsAttention = (s: SwarmStep) => ['blocked', 'stale', 'frozen'].includes(s.state) || ['authority', 'quota', 'approval_declined', 'approval_comment', 'approval_missing', 'approval_canceled'].includes(s.reason || '') || (s.reminders ?? 0) >= 2

export function stepOwner(v: SwarmStep) {
  return ['ready_review', 'review'].includes(v.state) && v.reviewer ? v.reviewer : v.worker
}

// A reviewer may simultaneously own another step. Show the role they have
// now rather than the worker's "doing" state on an upcoming review.
export function memberStep(v: SwarmStep, id: string) {
  if (v.reviewer === id && !closedStep(v) && stepOwner(v) !== id) return { ...v, state: 'waiting' as const }
  return v
}

// A queued step can still be waiting for the supervisor's wake window.
// Only the actual assignment event is evidence of a sent notification.
export function handoffStage(v: SwarmStep, notices: SwarmEvent[], child?: SwarmBranch): 'pending' | 'held' | 'supervisor' | 'delegated' | 'split' | 'returned' | 'reassign' | 'paused' | '' {
  if (v.state === 'queued') {
    const dispatch = notices.findLast(e => e.step === v.key && e.taskId === v.taskId && e.to === v.worker &&
      ['assign', 'continue'].includes(e.kind))?.dispatch
    if (dispatch === 'pending' || dispatch === 'held') return dispatch
    if (v.team) return 'supervisor'
  }
  if (v.state === 'doing' && !v.deliverySeq) {
    // A viewer may see aggregate receipts without access to the child ID.
    if (child?.state === 'completed') return 'returned'
    if (child?.state === 'cancelled') return 'reassign'
    if (child?.state === 'paused') return 'paused'
    if (child || v.child) return 'delegated'
    if (v.team) return 'split'
  }
  return ''
}

export function stepCounts(steps: SwarmStep[]) {
  const counts = { done: 0, doing: 0, queued: 0, review: 0, waiting: 0, blocked: 0, skipped: 0 }
  for (const v of steps) {
    if (needsAttention(v)) counts.blocked++
    else if (v.state === 'done') counts.done++
    else if (v.state === 'queued') counts.queued++
    else if (v.state === 'doing') counts.doing++
    else if (v.state === 'ready_review' && v.reason?.startsWith('approval')) counts.waiting++
    else if (v.state === 'review' || v.state === 'ready_review') counts.review++
    else if (closedStep(v)) counts.skipped++
    else counts.waiting++
  }
  return counts
}

// A skipped prerequisite removes only its explicit transitive consumers.
// Stage barriers affect timing but do not imply that data was consumed.
export function dependants(steps: SwarmStep[], key: string) {
  const keys = new Set([key])
  for (const s of steps) if (s.needs.some(k => keys.has(k))) keys.add(s.key)
  return steps.filter(s => keys.has(s.key) && s.key !== key)
}

export function inputFiles(data: SwarmViewData, v: SwarmStep): SwarmFile[] {
  return data.files.filter(f => v.inputs?.some(i => f.taskId === i.taskId && i.deliverySeq === f.seq &&
    data.run.steps.some(p => p.state === 'done' && p.taskId === i.taskId && p.deliverySeq === i.deliverySeq &&
      p.scopeVersion === i.scopeVersion && p.outputs?.includes(f.name))))
}

export function mergeHistory(previous: SwarmEvent[], current: SwarmEvent[]) {
  const events = new Map<number, SwarmEvent>()
  for (const e of previous) events.set(e.id, e)
  for (const e of current) events.set(e.id, e)
  return [...events.values()].sort((a, b) => a.id - b.id)
}

// Only a real addressed message or an explicit board post is an interaction.
// A broadcast is ONE post even when the diagram expands its recipients.
export function isInteraction(e: SwarmEvent) {
  // A directed post and the notification it caused are one interaction.
  // Never draw a channel-only post as a broadcast to the organisation.
  if (e.kind === 'peer' && e.ref || e.kind === 'post' && e.channel && !e.to) return false
  return !!e.from && (e.kind === 'post' || (!!e.to && e.to !== e.from && !!e.seq && (e.dispatch === 'sent' || e.dispatch === 'closed')))
}
export function mentionEdges(events: SwarmEvent[], ids: string[], expand: boolean) {
  const links = new Map<string, { from: string; to: string; count: number; broadcast: boolean; event: SwarmEvent }>()
  let broadcasts = 0
  const active = new Set<string>()
  for (const e of events) {
    if (!isInteraction(e) || !e.from) continue
    active.add(e.from)
    if (e.to) active.add(e.to)
    else broadcasts++
    for (const to of e.to ? [e.to] : expand ? ids : []) {
      if (e.from === to) continue
      const key = [e.from, to, !e.to].join('/')
      links.set(key, { from: e.from, to, count: (links.get(key)?.count || 0) + 1, broadcast: !e.to, event: e })
    }
  }
  return { links: [...links.values()], broadcasts, active }
}

// Critical layers are based exclusively on explicit keys. Each stage starts
// below the previous stage even when no data crosses the stage boundary.
export function stepLayers(steps: SwarmStep[]) {
  const levels = new Map<string, number>()
  const rows: SwarmStep[][] = []
  for (const stage of [...new Set(steps.map(s => s.stage))].sort((a, b) => a - b)) {
    const first = rows.length
    for (const s of steps.filter(x => x.stage === stage)) {
      const level = Math.max(first, ...s.needs.map(k => (levels.get(k) ?? -1) + 1))
      levels.set(s.key, level)
      ;(rows[level] ??= []).push(s)
    }
  }
  return rows
}

export function requestLead(leads: { id: string; nick: string; displayName: string }[], body: string, reply?: string) {
  const selected = leads.filter(m => m.id === reply || body.includes('@' + (m.nick || m.displayName)))
  return selected.length === 1 ? selected[0].id : leads.length === 1 ? leads[0].id : '*'
}
