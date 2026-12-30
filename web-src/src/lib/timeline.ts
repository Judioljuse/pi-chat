/** v1.1.0 timelines: types and pure helpers for the group panel and the #/tasks timeline. */
import type { Task } from './tasks'
import { getLang, locale, t, tk } from './t.ts'

export type TimelineKind = 'dependencies' | 'cycle_done' | 'delivered' | 'withdrawn' | 'frozen' | 'unfrozen' | 'scope' | 'created' | 'status' | 'assigned' | 'rejected' | 'passed' | 'deleted' | 'asked' | 'answered' | 'progress'

export interface TimelineEvent {
  at: number
  day: number
  kind: TimelineKind
  groupId: string
  title: string
  actorId: string
  laneId: string
  taskId?: string
  decisionId?: string
  status?: string
  detail?: string
  seq?: number
  /** Tasks from before v1.1.0: only their creation and completion times are known. */
  approx?: boolean
}

export interface TimelinePerson {
  id: string
  name: string
  kind: string
}

export interface ChartAgent {
  id: string
  name: string
  orgId: string
  bossId: string
  title: string
  depth: number
}

export interface TimelineData {
  days: number
  dayStarts: number[]
  now: number
  events: TimelineEvent[]
  tasks: TaskSpan[]
  people: Record<string, TimelinePerson>
  groups: Record<string, string>
  orgs?: { id: string; name: string }[]
  chart?: ChartAgent[]
}

/** v1.1.1: one task's life in the window: created → done (or deleted); end is absent while open. */
export interface TaskSpan {
  id: string
  groupId: string
  title: string
  status: string
  assigneeId: string
  start: number
  end?: number
  seq?: number
  risk?: string
  rejects: number
}

export const TIMELINE_DAYS = [3, 7, 14, 30] as const

/** Translation keys: show with t(). */
export const KIND_LABEL: Record<TimelineKind, string> = {
  created: tk('新建'),
  status: tk('改状态'),
  assigned: tk('换负责人'),
  delivered: tk('提交成果'),
  withdrawn: tk('撤回成果'),
  frozen: tk('已冻结'),
  unfrozen: tk('解除冻结'),
  scope: tk('调整任务范围'),
  dependencies: tk('更新前置依赖'),
  cycle_done: tk('完成本轮'),
  rejected: tk('打回'),
  passed: tk('审核通过'),
  deleted: tk('删除'),
  asked: tk('请人决定'),
  answered: tk('已决定'),
  progress: tk('进展'),
}

export const isDone = (e: TimelineEvent) => e.kind === 'passed' || (e.kind === 'status' && e.status === 'done')

const str = (v: unknown) => (typeof v === 'string' ? v : '')
const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : Number(v) || 0)

export function normalizeTimeline(raw: Record<string, unknown>): TimelineData {
  const arr = (v: unknown) => (Array.isArray(v) ? (v as Record<string, unknown>[]) : [])
  const people: Record<string, TimelinePerson> = {}
  for (const [id, p] of Object.entries((raw.people as Record<string, Record<string, unknown>>) ?? {})) people[id] = { id, name: str(p?.name) || id, kind: str(p?.kind) }
  return {
    days: num(raw.days) || 7,
    dayStarts: arr(raw.dayStarts).map(num),
    now: num(raw.now),
    events: arr(raw.events).map((e) => ({
      at: num(e.at),
      day: num(e.day),
      kind: str(e.kind) as TimelineKind,
      groupId: str(e.groupId),
      title: str(e.title),
      actorId: str(e.actorId),
      laneId: str(e.laneId),
      ...(e.taskId ? { taskId: str(e.taskId) } : {}),
      ...(e.status ? { status: str(e.status) } : {}),
      ...(e.detail ? { detail: str(e.detail) } : {}),
      ...(e.seq ? { seq: num(e.seq) } : {}),
      ...(e.approx ? { approx: true } : {}),
    })),
    tasks: arr(raw.tasks).map((t) => ({
      id: str(t.id),
      groupId: str(t.groupId),
      title: str(t.title),
      status: str(t.status),
      assigneeId: str(t.assigneeId),
      start: num(t.start),
      ...(t.end ? { end: num(t.end) } : {}),
      ...(t.seq ? { seq: num(t.seq) } : {}),
      ...(t.risk ? { risk: str(t.risk) } : {}),
      rejects: num(t.rejects),
    })),
    people,
    groups: (raw.groups as Record<string, string>) ?? {},
    ...(raw.chart
      ? {
          orgs: arr(raw.orgs).map((o) => ({ id: str(o.id), name: str(o.name) })),
          chart: arr(raw.chart).map((a) => ({ id: str(a.id), name: str(a.name), orgId: str(a.orgId), bossId: str(a.bossId), title: str(a.title), depth: num(a.depth) })),
        }
      : {}),
  }
}

/** "12/5 周五" for a day start ("12/5 Fri" in English). */
export function dayLabel(ms: number): { date: string; week: string } {
  const d = new Date(ms)
  if (getLang() === 'en') {
    return {
      date: new Intl.DateTimeFormat(locale(), { month: 'numeric', day: 'numeric' }).format(d),
      week: new Intl.DateTimeFormat(locale(), { weekday: 'short' }).format(d),
    }
  }
  return { date: `${d.getMonth() + 1}/${d.getDate()}`, week: '周' + '日一二三四五六'[d.getDay()] } // i18n-ignore: Chinese rendering
}

/** Column heads for the month grid, Sunday first: 日 一 … 六 (Sun Mon … Sat in English). */
export function weekHeads(): string[] {
  if (getLang() === 'en') {
    const f = new Intl.DateTimeFormat(locale(), { weekday: 'short' })
    return Array.from({ length: 7 }, (_, i) => f.format(new Date(2024, 0, 7 + i))) // 2024-01-07 is a Sunday
  }
  return '日一二三四五六'.split('') // i18n-ignore: Chinese rendering
}

export interface OrgPeople {
  key: string
  name: string
  depth: number
  title?: string
  tasks: Task[]
}

export interface OrgSection {
  key: string
  name: string
  count: number
  people: OrgPeople[]
}

/**
 * The #/tasks page "按组织": one section per organisation with its agents in reporting order
 * (boss first, each with its tasks), then everyone else (people, agents outside organisations,
 * unassigned). People without tasks are left out.
 */
export function orgSections(tasks: Task[], orgs: { id: string; name: string }[], chart: ChartAgent[], meId?: string): OrgSection[] {
  const by = new Map<string, Task[]>()
  for (const t of tasks) {
    const k = t.assignee?.id ?? ''
    by.set(k, [...(by.get(k) ?? []), t])
  }
  const out: OrgSection[] = []
  const placed = new Set<string>()
  for (const o of orgs) {
    const people = chart
      .filter((a) => a.orgId === o.id && by.has(a.id))
      .map((a) => ({ key: a.id, name: a.name, depth: a.depth, title: a.title || undefined, tasks: by.get(a.id)! }))
    people.forEach((p) => placed.add(p.key))
    if (people.length) out.push({ key: o.id, name: o.name, count: people.reduce((n, p) => n + p.tasks.length, 0), people })
  }
  const rest = [...by.entries()]
    .filter(([k]) => !placed.has(k))
    .map(([k, ts]) => ({ key: k || '-', name: k ? ts[0].assignee!.name + (k === meId ? t('（我）') : '') : t('未指派'), depth: 0, tasks: ts }))
    .sort((a, b) => (a.key === '-' ? 1 : b.key === '-' ? -1 : a.key === meId ? -1 : b.key === meId ? 1 : a.name.localeCompare(b.name, locale())))
  if (rest.length) out.push({ key: 'other', name: out.length ? t('组织之外') : t('全部'), count: rest.reduce((n, p) => n + p.tasks.length, 0), people: rest })
  return out
}

const DAY_MS = 86_400_000

/** Index of the day (in dayStarts) that holds t; -1 before the window. */
export function dayOf(dayStarts: number[], t: number): number {
  let d = -1
  for (let i = 0; i < dayStarts.length; i++) if (t >= dayStarts[i]) d = i
  return d
}

export interface DayBar {
  task: TaskSpan
  from: number
  to: number
  row: number
}

export interface TimedBlock {
  task: TaskSpan
  /** Minutes since the day's midnight. */
  startMin: number
  endMin: number
  col: number
  cols: number
}

/** Shortest block drawn, in minutes, so a task done in a minute is still something to click. */
export const MIN_BLOCK_MIN = 30

const endOf = (t: TaskSpan, now: number) => t.end ?? now

/**
 * The day view (v1.1.1, like a calendar's month view): every task is one bar from the day it
 * started to the day it ended (open ones to today), stacked in the first row where its days are
 * free. Bars are placed by start, longer first, so a row reads left to right.
 */
export function layoutBars(tasks: TaskSpan[], dayStarts: number[], now: number): { bars: DayBar[]; rows: number } {
  const windowEnd = dayStarts[dayStarts.length - 1] + DAY_MS
  const bars: DayBar[] = []
  for (const t of tasks) {
    const end = Math.min(endOf(t, now), windowEnd - 1)
    if (end < dayStarts[0] || t.start >= windowEnd) continue
    bars.push({ task: t, from: Math.max(0, dayOf(dayStarts, t.start)), to: dayOf(dayStarts, end), row: 0 })
  }
  bars.sort((a, b) => a.from - b.from || b.to - b.from - (a.to - a.from) || a.task.start - b.task.start)
  const used: boolean[][] = []
  for (const b of bars) {
    let r = 0
    while (used[r]?.slice(b.from, b.to + 1).some(Boolean)) r++
    used[r] ??= []
    for (let d = b.from; d <= b.to; d++) used[r][d] = true
    b.row = r
  }
  return { bars, rows: used.length }
}

/**
 * One day opened up by the hour: the tasks alive that day, each a block from its start (or
 * midnight) to its end (or the end of the day, or now). Overlapping blocks share the width.
 * Tasks that cover the whole day (started before it and still going at its end, or open on
 * today) go to allDay, like a calendar's all-day strip, instead of filling a column.
 */
export function dayBlocks(tasks: TaskSpan[], dayStart: number, now: number): { allDay: TaskSpan[]; blocks: TimedBlock[] } {
  const dayEnd = dayStart + DAY_MS
  const list: TimedBlock[] = []
  const allDay: TaskSpan[] = []
  for (const t of tasks) {
    const end = Math.min(endOf(t, now), dayEnd)
    if (t.start >= dayEnd || end < dayStart) continue
    if (t.start < dayStart && (endOf(t, now) >= dayEnd || (!t.end && now < dayEnd))) {
      allDay.push(t)
      continue
    }
    const startMin = (Math.max(t.start, dayStart) - dayStart) / 60_000
    const endMin = Math.min(24 * 60, Math.max(startMin + MIN_BLOCK_MIN, (end - dayStart) / 60_000))
    list.push({ task: t, startMin, endMin, col: 0, cols: 1 })
  }
  list.sort((a, b) => a.startMin - b.startMin || b.endMin - a.endMin)
  const out: TimedBlock[] = []
  let cluster: TimedBlock[] = []
  let colEnds: number[] = []
  let clusterEnd = -1
  const flush = () => {
    for (const b of cluster) b.cols = colEnds.length
    out.push(...cluster)
    cluster = []
    colEnds = []
  }
  for (const b of list) {
    if (b.startMin >= clusterEnd) flush()
    let c = colEnds.findIndex((e) => e <= b.startMin)
    if (c < 0) c = colEnds.push(0) - 1
    colEnds[c] = b.endMin
    b.col = c
    cluster.push(b)
    clusterEnd = Math.max(clusterEnd, b.endMin)
  }
  flush()
  return { allDay, blocks: out }
}

/** The hours worth drawing: from the earliest block's hour to the latest one's end, at least 4 hours. */
export function hourRange(timed: TimedBlock[]): [number, number] {
  if (!timed.length) return [9, 18]
  let lo = 24,
    hi = 0
  for (const b of timed) {
    lo = Math.min(lo, Math.floor(b.startMin / 60))
    hi = Math.max(hi, Math.ceil(b.endMin / 60))
  }
  if (hi - lo < 4) hi = Math.min(24, lo + 4)
  if (hi - lo < 4) lo = Math.max(0, hi - 4)
  return [lo, hi]
}

/** Distinct colours per assignee, in the order given (chart order first, so they stay stable). */
export const AGENT_COLORS = ['#2f6f9f', '#c2410c', '#15803d', '#7c3aed', '#b45309', '#be185d', '#0f766e', '#4d7c0f', '#1d4ed8', '#9f1239', '#57534e', '#0e7490']

export function colorMap(ids: string[]): Map<string, string> {
  const m = new Map<string, string>()
  for (const id of ids) if (!m.has(id)) m.set(id, AGENT_COLORS[m.size % AGENT_COLORS.length])
  return m
}

export interface MonthWeek {
  /** dayStarts index for each column (Sunday first); -1 outside the window. */
  days: number[]
  bars: DayBar[]
  rows: number
}

/**
 * The 30-day view as a month calendar (v1.1.1): one row per week, Sunday to Saturday; a task is a
 * bar inside each week it touches, so one that crosses a weekend continues on the next row.
 */
export function layoutMonth(tasks: TaskSpan[], dayStarts: number[], now: number): MonthWeek[] {
  const first = new Date(dayStarts[0]).getDay()
  const cells = [...Array(first).fill(-1), ...dayStarts.map((_, i) => i)]
  while (cells.length % 7) cells.push(-1)
  const { bars } = layoutBars(tasks, dayStarts, now)
  const weeks: MonthWeek[] = []
  for (let w = 0; w < cells.length / 7; w++) {
    const days = cells.slice(w * 7, w * 7 + 7)
    const inWeek = days.filter((d) => d >= 0)
    const lo = inWeek[0], hi = inWeek[inWeek.length - 1]
    const wb: DayBar[] = []
    for (const b of bars) {
      if (b.to < lo || b.from > hi) continue
      wb.push({ task: b.task, from: days.indexOf(Math.max(b.from, lo)), to: days.indexOf(Math.min(b.to, hi)), row: 0 })
    }
    wb.sort((a, b) => a.from - b.from || b.to - b.from - (a.to - a.from) || a.task.start - b.task.start)
    const used: boolean[][] = []
    for (const b of wb) {
      let r = 0
      while (used[r]?.slice(b.from, b.to + 1).some(Boolean)) r++
      used[r] ??= []
      for (let d = b.from; d <= b.to; d++) used[r][d] = true
      b.row = r
    }
    weeks.push({ days, bars: wb, rows: used.length })
  }
  return weeks
}
