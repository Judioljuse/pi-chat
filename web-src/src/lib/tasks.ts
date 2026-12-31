/** Group tasks (v0.3.2): types and pure helpers shared by the chat task panel and the #/tasks board. */
import { locale, tk } from './t.ts'

export type TaskStatus = 'todo' | 'doing' | 'blocked' | 'done' | 'cancelled'

export interface TaskPerson {
  id: string
  name: string
  kind?: 'human' | 'agent'
}

/** Presentation for the current viewer only. Never submit this instead of raw fields. */
const comparisonKinds = ['checkReceipt', 'dependency', 'review', 'handoff', 'duplicate', 'superseded', 'conflict', 'followup'] as const
export type TaskComparison = {
  kind: (typeof comparisonKinds)[number]
  title: string
  summary?: string
  quote?: string
  verifiedLink?: boolean
}
export interface TaskReading {
  related?: TaskComparison
  topic?: string
  next?: string
  category?: HistoryHint
  title: string
  line?: string
  background?: string
  description?: string
  progress?: string
  blocker?: string
  delivery?: string
}

const historyHints = [
  'closedRecord', 'watch', 'historical', 'handoff', 'deferred', 'rework', 'review', 'prior', 'access', 'evidence', 'verify',
] as const
export type HistoryHint = (typeof historyHints)[number]
const hintOf = (x: unknown) => historyHints.find((h) => h === x)
export const quietHistory = (phase?: string) =>
  phase === 'watch' || phase === 'historical' || phase === 'handoff' || phase === 'deferred'
export const idleForWeek = (at: number | undefined, now: number) => !!at && now - at >= 7 * 86400000

export interface Task {
  historyHint?: HistoryHint
  reading?: TaskReading
  blockedAt?: number
  id: string
  swarmId?: string
  swarmStep?: string
  groupId: string
  groupName: string
  title: string
  note: string
  status: TaskStatus
  assignee: TaskPerson | null
  sourceSeq: number | null
  origin?: { groupId: string; seq: number }
  createdBy: TaskPerson | null
  updatedBy: TaskPerson | null
  createdAt: number
  updatedAt: number
  doneAt: number | null
  /** v0.9.5: '' when not set. */
  risk: '' | 'low' | 'medium' | 'high'
  /** Times a reviewer sent it back (the 3rd stops it). */
  reviewRounds: number
  /** v1.3.0: what the assignee is doing now (one line, replaced on each update); '' when unset. */
  progress: string
  progressAt: number
  /** v1.21.0: plain-language summary written for human owners, separate from technical progress/notes. */
  summary?: string
  summaryAt?: number
  blockedBy?: string
  blockCount?: number
  nextCheckAt?: number
  goal?: string
  deliverySeq?: number
  deliveredBy?: string
  deliveredName?: string
  independentReview?: boolean
  reviewerId?: string
  reviewedBy?: string
  leadId?: string
  freezeReason?: string
  scopeVersion?: number
  approvalId?: string
  /** Explicit same-group prerequisite task ids. Missing means historical; [] means no prerequisites. */
  dependsOn?: string[]
  /** Review/rework links accepted by the task API; the server merges their upstream into dependsOn. */
  reviewOf?: string
  reworkOf?: string
  /** v1.22 active work queue & safety governance fields */
  notBefore?: number
  recurrence?: string
  cycleCount?: number
  lastCycleDoneAt?: number
  authorizedBy?: string
  parentTaskId?: string
  workstreamId?: string
  lastActiveAt?: number
  blockerKind?: '' | 'decision' | 'upstream' | 'retry'
  cancelReason?: string
  supersededBy?: string
  dispatchState?: 'active' | 'legacy_paused' | 'escalated'
  dispatchAttempts?: number
  hasRunningJob?: boolean
}

/** Translation keys: show with t(). */
export const RISK_LABEL = { low: tk('低风险'), medium: tk('中风险'), high: tk('高风险') } as const

export const TASK_STATUSES: TaskStatus[] = ['doing', 'blocked', 'todo', 'done', 'cancelled']
/** Translation keys: show with t(). */
export const STATUS_LABEL: Record<TaskStatus, string> = {
  todo: tk('待办'),
  doing: tk('进行中'),
  blocked: tk('受阻'),
  done: tk('已完成'),
  cancelled: tk('已取消'),
}
export const TITLE_MAX = 200
export const NOTE_MAX = 4000
/** Server cap after merging reviewOf/reworkOf upstream into dependsOn. */
export const MAX_TASK_DEPENDENCIES = 32

const STATUS_RANK: Record<TaskStatus, number> = { doing: 0, blocked: 1, todo: 2, done: 3, cancelled: 4 }

export const isOpen = (t: Pick<Task, 'status'>) => t.status !== 'done' && t.status !== 'cancelled'

function person(raw: unknown): TaskPerson | null {
  if (!raw || typeof raw !== 'object') return null
  const r = raw as Record<string, unknown>
  const id = typeof r.id === 'string' ? r.id : ''
  if (!id) return null
  const name = [r.name, r.nick, r.displayName].find((x) => typeof x === 'string' && x) as string | undefined
  const kind = r.kind === 'agent' || r.kind === 'human' ? r.kind : undefined
  return { id, name: name || id, ...(kind && { kind }) }
}

const str = (v: unknown) => (typeof v === 'string' ? v : '')
const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : Number(v) || 0)

/** Explicit dependency list: keep [] distinct from a missing field (historical task). */
function dependsOn(raw: unknown): string[] | undefined {
  if (!Array.isArray(raw)) return undefined
  const out: string[] = []
  for (const v of raw) {
    if (typeof v !== 'string') continue
    const id = v.trim()
    if (id && !out.includes(id)) out.push(id)
  }
  return out
}

function comparison(v: unknown): TaskComparison | undefined {
  if (!v || typeof v !== 'object') return
  const raw = v as Record<string, unknown>
  const kind = comparisonKinds.find((x) => raw.kind === x)
  const title = str(raw.title)
  if (!kind || !title) return
  return { kind, title, summary: str(raw.summary), quote: str(raw.quote), verifiedLink: raw.verifiedLink === true }
}

/** Normalizes a task from the API or an SSE event; null when it has no id. */
export function normalizeTask(raw: unknown): Task | null {
  if (!raw || typeof raw !== 'object') return null
  const r = raw as Record<string, unknown>
  const id = str(r.id)
  if (!id) return null
  const status = (TASK_STATUSES as string[]).includes(str(r.status)) ? (r.status as TaskStatus) : 'todo'
  const seq = num(r.sourceSeq)
  const reading = r.reading as Record<string, unknown> | undefined
  const origin = r.origin as Record<string, unknown> | undefined
  const originGroup = str(origin?.groupId), originSeq = num(origin?.seq)
  return {
    id,
    ...(str(r.swarmId) ? { swarmId: str(r.swarmId), swarmStep: str(r.swarmStep) } : {}),
    groupId: str(r.groupId),
    groupName: str(r.groupName),
    title: str(r.title),
    note: str(r.note),
    status,
    assignee: person(r.assignee),
    ...(originGroup && Number.isSafeInteger(originSeq) && originSeq > 0 ? { origin: { groupId: originGroup, seq: originSeq } } : {}),
    sourceSeq: Number.isInteger(seq) && seq > 0 ? seq : null,
    createdBy: person(r.createdBy),
    updatedBy: person(r.updatedBy),
    createdAt: num(r.createdAt),
    updatedAt: num(r.updatedAt) || num(r.createdAt),
    doneAt: num(r.doneAt) || null,
    risk: r.risk === 'low' || r.risk === 'medium' || r.risk === 'high' ? r.risk : '',
    reviewRounds: num(r.reviewRounds),
    progress: str(r.progress),
    progressAt: num(r.progressAt),
    ...(str(r.summary) ? { summary: str(r.summary) } : {}),
    ...(num(r.summaryAt) ? { summaryAt: num(r.summaryAt) } : {}),
    blockedAt: status === 'blocked' ? num(r.blockedAt) : 0,
    ...(reading && str(reading.title)
      ? {
          reading: {
            topic: str(reading.topic),
            ...(reading.related ? { related: comparison(reading.related) } : {}),
            next: str(reading.next),
            category: hintOf(reading.category),
            title: str(reading.title),
            line: str(reading.line),
            background: str(reading.background),
            description: str(reading.description),
            progress: str(reading.progress),
            blocker: status === 'blocked' ? str(reading.blocker) : '',
            delivery: status === 'done' || num(r.deliverySeq) > 0 ? str(reading.delivery) : '',
          },
        }
      : {}),
    historyHint: hintOf(r.historyHint),
    blockedBy: str(r.blockedBy),
    blockCount: num(r.blockCount),
    nextCheckAt: num(r.nextCheckAt),
    goal: str(r.goal),
    deliverySeq: num(r.deliverySeq),
    deliveredBy: str(r.deliveredBy),
    deliveredName: str(r.deliveredName),
    independentReview: r.independentReview === true,
    reviewerId: str(r.reviewerId),
    reviewedBy: str(r.reviewedBy),
    leadId: str(r.leadId),
    freezeReason: str(r.freezeReason),
    scopeVersion: num(r.scopeVersion),
    approvalId: str(r.approvalId),
    ...(Array.isArray(r.dependsOn) ? { dependsOn: dependsOn(r.dependsOn)! } : {}),
    ...(str(r.reviewOf) ? { reviewOf: str(r.reviewOf) } : {}),
    ...(str(r.reworkOf) ? { reworkOf: str(r.reworkOf) } : {}),
    ...(num(r.notBefore) > 0 ? { notBefore: num(r.notBefore) } : {}),
    ...(str(r.recurrence) ? { recurrence: str(r.recurrence) } : {}),
    ...(num(r.cycleCount) > 0 ? { cycleCount: num(r.cycleCount) } : {}),
    ...(num(r.lastCycleDoneAt) > 0 ? { lastCycleDoneAt: num(r.lastCycleDoneAt) } : {}),
    ...(str(r.authorizedBy) ? { authorizedBy: str(r.authorizedBy) } : {}),
    ...(str(r.parentTaskId) ? { parentTaskId: str(r.parentTaskId) } : {}),
    ...(str(r.workstreamId) ? { workstreamId: str(r.workstreamId) } : {}),
    ...(num(r.lastActiveAt) > 0 ? { lastActiveAt: num(r.lastActiveAt) } : {}),
    ...(r.blockerKind === 'decision' || r.blockerKind === 'upstream' || r.blockerKind === 'retry'
      ? { blockerKind: r.blockerKind }
      : {}),
    ...(str(r.cancelReason) ? { cancelReason: str(r.cancelReason) } : {}),
    ...(str(r.supersededBy) ? { supersededBy: str(r.supersededBy) } : {}),
    ...(r.dispatchState === 'active' || r.dispatchState === 'legacy_paused' || r.dispatchState === 'escalated'
      ? { dispatchState: r.dispatchState }
      : {}),
    ...(num(r.dispatchAttempts) > 0 ? { dispatchAttempts: num(r.dispatchAttempts) } : {}),
    ...(r.hasRunningJob === true ? { hasRunningJob: true } : {}),
  }
}

export function normalizeTasks(list: unknown): Task[] {
  if (!Array.isArray(list)) return []
  return list.map(normalizeTask).filter((t): t is Task => !!t)
}

/** Keep quiet history below actionable work, including in a blocked-only list. */
export function sortTasks(list: Task[], now = Date.now()): Task[] {
  const actAt = (task: Task) => task.lastActiveAt || task.updatedAt
  const rank = (task: Task) => {
    if (task.status === 'done' || task.status === 'cancelled') return 3
    if (task.freezeReason || task.swarmId || task.hasRunningJob || task.dispatchState === 'escalated') return 0
    if (quietHistory(task.historyHint) || task.dispatchState === 'legacy_paused') return 2
    return (task.nextCheckAt || 0) <= now && (task.notBefore || 0) <= now && idleForWeek(actAt(task), now) ? 1 : 0
  }
  return [...list].sort(
    (a, b) =>
      rank(a) - rank(b) || STATUS_RANK[a.status] - STATUS_RANK[b.status] || actAt(b) - actAt(a) || a.id.localeCompare(b.id),
  )
}

/** Insert or replace by id, ignoring strictly older updates. */
export function upsertTask(list: Task[], t: Task): Task[] {
  const i = list.findIndex((x) => x.id === t.id)
  if (i < 0) return [...list, t]
  const prev = list[i]
  if (t.updatedAt && prev.updatedAt && t.updatedAt < prev.updatedAt) return list
  const next = list.slice()
  next[i] = t
  return next
}

export const removeTask = (list: Task[], id: string) => list.filter((x) => x.id !== id)

export const openCount = (list: Task[] | undefined) => (list ? list.filter(isOpen).length : 0)

export interface TaskSection {
  /** Assignee id, or '' for unassigned. */
  key: string
  assignee: TaskPerson | null
  open: Task[]
  done: Task[]
}

/**
 * One section per assignee: me first, then by name, unassigned last.
 * `nameOf` lets the caller show the current group nick instead of the stored name.
 */
export function sectionTasks(list: Task[], meId?: string, nameOf?: (id: string) => string | undefined): TaskSection[] {
  const by = new Map<string, TaskSection>()
  for (const t of sortTasks(list)) {
    const key = t.assignee?.id ?? ''
    let s = by.get(key)
    if (!s) {
      const a = t.assignee ? { ...t.assignee, name: nameOf?.(t.assignee.id) || t.assignee.name } : null
      s = { key, assignee: a, open: [], done: [] }
      by.set(key, s)
    }
    ;(isOpen(t) ? s.open : s.done).push(t)
  }
  return [...by.values()].sort((a, b) => {
    if (!a.key !== !b.key) return a.key ? -1 : 1
    if (meId && (a.key === meId) !== (b.key === meId)) return a.key === meId ? -1 : 1
    return (a.assignee?.name ?? '').localeCompare(b.assignee?.name ?? '', locale())
  })
}

/** Title for "转为任务": the message's first line-collapsed 80 characters. */
export function taskTitleFrom(text: string, max = 80): string {
  const s = text.replace(/\s+/g, ' ').trim()
  return Array.from(s).slice(0, max).join('')
}

/** Query string for GET /tasks. */
export function boardQuery(opts: { assignee?: string; status?: 'open' | 'all' }): string {
  const p = new URLSearchParams()
  if (opts.assignee) p.set('assignee', opts.assignee)
  p.set('status', opts.status ?? 'open')
  return p.toString()
}

/** Whether a task belongs on the board for the current filters. */
export function matchesBoard(t: Task, opts: { assignee?: string; status?: 'open' | 'all' }, meId?: string): boolean {
  if ((opts.status ?? 'open') === 'open' && !isOpen(t)) return false
  if (!opts.assignee) return true
  const want = opts.assignee === 'me' ? meId : opts.assignee
  return t.assignee?.id === want
}

/** Prerequisite candidates: tasks of the same group, excluding the task being edited. */
export function dependencyOptions(tasks: Task[] | undefined, groupId: string, excludeId?: string): Task[] {
  return (tasks ?? []).filter((t) => t.groupId === groupId && t.id !== excludeId)
}

export type DependencyChoice = 'none' | 'selected'

export function canEditDependencies(task: Task): boolean {
  return (task.scopeVersion ?? 0) > 0 && !task.freezeReason && !task.reviewOf && !task.reworkOf
}

export function dependencyChoice(ids?: string[]): DependencyChoice | null {
  return ids === undefined ? null : ids.length ? 'selected' : 'none'
}

/** Editing replaces the whole list. Never silently drop a missing input or write an unchanged list. */
export function dependencyEditValue(task: Task, choice: DependencyChoice | null, selected: string[], options: Task[]): string[] | null {
  if (!canEditDependencies(task) || task.dependsOn?.some(id => !options.some(o => o.id === id))) return null
  const ids = taskDependsOnValue(choice, selected, options)
  if (!ids || (choice === 'selected' && ids.length !== selected.length)) return null
  if (task.dependsOn?.length === ids.length && ids.every(id => task.dependsOn?.includes(id))) return null
  return ids
}

/**
 * The dependsOn value to send. null means the user has not made the required choice yet:
 * choose no prerequisites ([]) or pick at least one same-group task.
 */
export function taskDependsOnValue(choice: DependencyChoice | null, selected: readonly string[], options: readonly Task[]): string[] | null {
  if (choice === 'none') return []
  if (choice !== 'selected') return null
  const allowed = new Set(options.map((t) => t.id))
  const ids: string[] = []
  for (const id of selected) if (allowed.has(id) && !ids.includes(id)) ids.push(id)
  return ids.length && ids.length <= MAX_TASK_DEPENDENCIES ? ids : null
}
