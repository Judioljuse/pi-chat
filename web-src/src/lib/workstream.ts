/**
 * The optional
 * 【line·item·step】 / [line · item · step] task-title convention. One segment is a workstream (a
 * main line of work), two an item under it, three a step of that item. Every page here works from
 * plain tasks + timeline events; a title without a valid prefix is left alone, and nothing in this
 * file knows about any team's roles or stage names.
 *
 * Pure functions only, so the grouping is unit-testable without a DOM.
 */
import { idleForWeek, quietHistory, type Task } from './tasks.ts'
import { isDone, type TimelineEvent, type TimelinePerson } from './timeline.ts'
import { t, tk } from './t.ts'

export type Health = 'ok' | 'risk' | 'blocked'
export type ActionKind = 'start' | 'submit' | 'fix' | 'review' | 'test' | 'approve' | 'merge' | 'blocked' | 'done'

const HEALTH_RANK: Record<Health, number> = { ok: 0, risk: 1, blocked: 2 }

/** Translation keys: show with t(). */
export const HEALTH_LABEL: Record<Health, string> = { ok: tk('正常'), risk: tk('有风险'), blocked: tk('卡住') }
/** Translation keys: show with t(). */
export const ACTION_LABEL: Record<ActionKind, string> = {
  start: tk('开工'),
  submit: tk('提交'),
  fix: tk('修复'),
  review: tk('审核'),
  test: tk('测试'),
  approve: tk('审批'),
  merge: tk('合入'),
  blocked: tk('卡住'),
  done: tk('完成'),
}

const worst = (a: Health, b: Health) => (HEALTH_RANK[b] > HEALTH_RANK[a] ? b : a)

const DAY = 86_400_000
/** A doing step with no new progress, update or event for this long is stalled. */
export const STALL_HOURS = 24
/** A step blocked this long in all (every stretch, every round) is flagged; twice as long, in red. */
export const BLOCKED_WARN_HOURS = 4
export const BLOCKED_BAD_HOURS = 12
/** A step that could start (everything before it is done) but has not, this long, is flagged. */
export const READY_WAIT_HOURS = 12
/** An ETA without a year is the next occurrence: a date more than this in the past rolls a year on. */
const ETA_YEAR_WINDOW = 180 * DAY
const MAX_SEG = 32
const MAX_SEGS = 3
/** A change of goal is "stale" when new items appear within this window and the line note is older. */
export const STALE_DAYS = 3

// ---- prefix ----

export interface Prefix {
  segs: string[]
  rest: string
}

/**
 * The optional prefix of a task title, or null when the title has none. Same rules as the server:
 * 【…】 or […], segments split on · ・ | ｜ / ／, trimmed, empty ones dropped, 1–3 segments of at
 * most 32 characters, brackets paired.
 */
export function parsePrefix(title: string): Prefix | null {
  const r = Array.from(title)
  if (r.length < 3) return null
  const close = r[0] === '【' ? '】' : r[0] === '[' ? ']' : '' // i18n-ignore: matched input
  if (!close) return null
  let end = -1
  for (let i = 1; i < r.length; i++) {
    if (r[i] === close) {
      end = i
      break
    }
    if ('【】[]'.includes(r[i])) return null // i18n-ignore: matched input (brackets do not pair)
  }
  if (end < 0) return null
  const segs = r
    .slice(1, end)
    .join('')
    .split(/[·・|｜/／]/)
    .map((s) => s.trim())
    .filter(Boolean)
  if (!segs.length || segs.length > MAX_SEGS) return null
  if (segs.some((s) => Array.from(s).length > MAX_SEG)) return null
  // i18n-ignore: metadata from task titles, see taskLabel in workstream.go
  if (/^(?:[高中低]{1,2}风险|加急|紧急|重要|最高优先级?|下一件|立即开工|(?:紧急)?只读(?:排查|核对|评估|盘点)?|已获.{0,24}授权(?:执行)?|重派|来源|背景|派活|待办|已完成|受阻|有风险|正常|卡住|(?:(?:今日|今天|明日|明天|今晚|[0-9]{1,2}-[0-9]{1,2})\s*)?[0-9]{1,2}:[0-9]{2}(?:\s*前)?|(?:low|medium|high)[ -]risk|urgent|priority|read[ -]only|source|background|on track|at risk|blocked)$/i.test(segs[0])) return null
  return { segs, rest: r.slice(end + 1).join('').trim() }
}

/** Canonical name of the first n segments: a·b. */
export const nameOf = (segs: string[], n: number) => segs.slice(0, n).join('·')

// ---- progress ----

export interface Progress {
  /** 【正常】/【有风险】/【卡住】 or [On track]/[At risk]/[Blocked]; null when there is no tag. */
  health: Health | null
  milestone: boolean
  goalChange: boolean
  /** Normalised action, or null when the text has no action from the vocabulary. */
  action: ActionKind | null
  /** The action word as written ('' when there is none). */
  label: string
  /** What is left: the text after "action:" , or the whole line without its tags. */
  text: string
}

const HEALTH_TAGS: [string, Health][] = [
  ['【正常】', 'ok'], // i18n-ignore: matched input
  ['【有风险】', 'risk'], // i18n-ignore: matched input
  ['【卡住】', 'blocked'], // i18n-ignore: matched input
  ['[On track]', 'ok'],
  ['[At risk]', 'risk'],
  ['[Blocked]', 'blocked'],
]

const ACTION_WORDS: Record<string, ActionKind> = {
  开工: 'start', // i18n-ignore: accepted input
  提交: 'submit', // i18n-ignore: accepted input
  修复: 'fix', // i18n-ignore: accepted input
  审核: 'review', // i18n-ignore: accepted input
  审计: 'review', // i18n-ignore: accepted input
  测试: 'test', // i18n-ignore: accepted input
  审批: 'approve', // i18n-ignore: accepted input
  合入: 'merge', // i18n-ignore: accepted input
  卡住: 'blocked', // i18n-ignore: accepted input
  完成: 'done', // i18n-ignore: accepted input
  start: 'start',
  started: 'start',
  submit: 'submit',
  submitted: 'submit',
  fix: 'fix',
  fixed: 'fix',
  review: 'review',
  reviewed: 'review',
  audit: 'review',
  test: 'test',
  tested: 'test',
  approve: 'approve',
  approved: 'approve',
  merge: 'merge',
  merged: 'merge',
  block: 'blocked',
  blocked: 'blocked',
  done: 'done',
  finish: 'done',
  finished: 'done',
  complete: 'done',
  completed: 'done',
}

/** The action of a progress line: "submit: …", "提交：…". */
export function parseAction(s: string): { action: ActionKind | null; label: string; text: string } {
  const m = s.match(/^([^\s:：]{1,12})\s*[:：]\s*([\s\S]*)$/)
  if (!m) return { action: null, label: '', text: s }
  const key = m[1].toLowerCase()
  return { action: ACTION_WORDS[key] ?? ACTION_WORDS[m[1]] ?? null, label: m[1], text: m[2].trim() }
}

/**
 * One progress line: optional health tag, optional ★ (milestone) or ◆ (goal changed), then
 * "action: text". Everything the convention does not recognise is kept in text, untranslated.
 */
export function parseProgress(input: string): Progress {
  let s = String(input ?? '').trim()
  const out: Progress = { health: null, milestone: false, goalChange: false, action: null, label: '', text: s }
  // Tags may come in any order, at the front only.
  for (let i = 0; i < 4; i++) {
    const tag = HEALTH_TAGS.find(([t]) => s.toLowerCase().startsWith(t.toLowerCase()))
    if (tag) {
      out.health ??= tag[1]
      s = s.slice(tag[0].length).trim()
      continue
    }
    if (s.startsWith('★')) {
      out.milestone = true
      s = s.slice(1).trim()
      continue
    }
    if (s.startsWith('◆')) {
      out.goalChange = true
      s = s.slice(1).trim()
      continue
    }
    break
  }
  const a = parseAction(s)
  out.action = a.action
  out.label = a.label
  out.text = a.text
  return out
}

/** Whether a progress line carries the milestone mark. */
export const isMilestone = (s: string) => String(s ?? '').includes('★')

// ---- note sections ----

export interface NoteSections {
  context: string
  summary: string
  highlights: string
  artifacts: string
  /** Everything that is not in one of the four sections. */
  records: string
}

const SECTION_WORDS: [RegExp, keyof NoteSections][] = [
  [/^说明\s*[:：]/, 'context'], // i18n-ignore: matched input
  [/^context\s*:/i, 'context'],
  [/^总结\s*[:：]/, 'summary'], // i18n-ignore: matched input
  [/^summary\s*:/i, 'summary'],
  [/^重点\s*[:：]/, 'highlights'], // i18n-ignore: matched input
  [/^highlights\s*:/i, 'highlights'],
  [/^产物\s*[:：]/, 'artifacts'], // i18n-ignore: matched input
  [/^artifacts\s*:/i, 'artifacts'],
]

/**
 * The four optional note sections (说明 / 总结 / 重点 / 产物, English Context / Summary /
 * Highlights / Artifacts). A section runs until the next section name; everything else is records.
 */
export function parseNoteSections(note: string): NoteSections {
  const out: NoteSections = { context: '', summary: '', highlights: '', artifacts: '', records: '' }
  const rest: string[] = []
  let cur: keyof NoteSections | '' = ''
  for (const line of String(note ?? '').split('\n')) {
    const hit = SECTION_WORDS.find(([re]) => re.test(line.trim()))
    if (hit) {
      cur = hit[1]
      const body = line.trim().replace(hit[0], '').trim()
      if (body) out[cur] = out[cur] ? out[cur] + '\n' + body : body
      continue
    }
    if (cur === '') rest.push(line)
    else out[cur] = out[cur] ? out[cur] + '\n' + line : line
  }
  out.records = rest.join('\n').trim()
  for (const k of ['context', 'summary', 'highlights', 'artifacts'] as const) out[k] = out[k].trim()
  return out
}

// task_update appends a note as "[YYYY-MM-DD HH:mm nick] text".
const DEPS_RE = /^[^\S\n]*(?:\[\d{4}-\d\d-\d\d \d\d:\d\d [^\n]+?\] +)?(?:依赖|depends?)[^\S\n]*[:：][^\S\n]*([^\n]*)/gim // i18n-ignore: matched input
/** One 依赖 item: a bracketed prefix keeps its spaces, a bare one is an id. */
const DEP_TOKEN = /【[^】\n]*】|\[[^\]\n]*\]|[^,，、\s]+/g

/**
 * One 依赖 entry: a task id (`t_xxx`) or a prefix reference (`【line·item·step】`, `【line·item】`,
 * `[line / item / step]`). Entries are separated by ，, 、 or spaces.
 */
export type Dep = { id?: string; segs?: string[] }

/** Everything a note depends on, ids and prefix references alike. */
export function parseDepRefs(note: string): Dep[] {
  const out: Dep[] = []
  const seen = new Set<string>()
  const add = (d: Dep) => {
    const key = d.id ?? (d.segs ?? []).join('·')
    if (!key || seen.has(key)) return
    seen.add(key)
    out.push(d)
  }
  for (const m of String(note ?? '').matchAll(DEPS_RE)) {
    for (const tok of m[1].match(DEP_TOKEN) ?? []) {
      const t = tok.trim()
      if (/^t_[\w-]+$/.test(t)) add({ id: t })
      else if (t.startsWith('【') || t.startsWith('[')) { // i18n-ignore: bracket
        const p = parsePrefix(t)
        if (p && p.segs.length >= 2) add({ segs: p.segs })
      }
    }
  }
  return out
}

/** The task ids a note depends on: `依赖：t_a, t_b` / `Depends: t_a`. */
export function parseDeps(note: string): string[] {
  return parseDepRefs(note)
    .map((d) => d.id)
    .filter((id): id is string => !!id)
}

const ETA_RE = /(?:预计|eta|due)\s*[:：]?\s*(\d{1,2})-(\d{1,2})(?:\s+(\d{1,2}):(\d{2}))?/i // i18n-ignore: matched input

/**
 * The time a progress line promises: `预计 12-12 18:00`, `预计：12-12`, `ETA 12-12 18:00`,
 * `due 12-12`. Month-day in local time; the year is now's, or the next one when that date is more
 * than ETA_YEAR_WINDOW in the past. A date without a time means the end of that day.
 */
export function parseEta(text: string, now = Date.now()): number | null {
  const m = String(text ?? '').match(ETA_RE)
  if (!m) return null
  const month = Number(m[1])
  const day = Number(m[2])
  if (month < 1 || month > 12 || day < 1 || day > 31) return null
  const at = (year: number) => new Date(year, month - 1, day, m[3] === undefined ? 23 : Number(m[3]), m[3] === undefined ? 59 : Number(m[4]), 0, 0).getTime()
  let ms = at(new Date(now).getFullYear())
  if (now - ms > ETA_YEAR_WINDOW) ms = at(new Date(now).getFullYear() + 1)
  return ms
}

/** Whole hours something is past due, or 0 while it is not (or has no ETA). */
export function overdueHours(eta: number | undefined, unfinished: boolean, now = Date.now()): number {
  return eta && unfinished && now > eta ? Math.max(1, Math.round((now - eta) / 3_600_000)) : 0
}

/** Whole hours a step has had no new activity, or 0 while it is not stalled. */
export function stalledHours(last: number, doing: boolean, now = Date.now()): number {
  return doing && now - last > STALL_HOURS * 3_600_000 ? Math.floor((now - last) / 3_600_000) : 0
}

// ---- grouping ----

export interface Step {
  name: string
  /** Stable key inside its item; equals name unless same-named explicit tasks stay separate. */
  key: string
  /** Every round of this step, oldest first (the same step name used again is another round). */
  rounds: Task[]
  current: Task
  round: number
  rejects: number
  /** Task ids this step depends on (`deps` of every round's note). */
  deps: string[]
  /** The same, including prefix references (a step of this item, or another item). */
  refs: Dep[]
  /** First round's createdAt. */
  start: number
  /** The current round's doneAt, while it is done. */
  end?: number
  /** When some round first finished: its doneAt, or a done / passed event (a round reopened later still counts). */
  firstDone?: number
  /** When the current round entered its current status (from its events; else its createdAt). */
  since: number
  /** The newest sign of work: events of any round, and the current round's own update, leaving out what people (not agents) did to it. */
  lastActivity: number
  /** Hours with nothing new while the current round is doing (0 = moving or not doing). */
  stalledHours: number
  /** When the current round's progress promises to be done, from its ETA line. */
  eta?: number
  /** Hours past that promise, while unfinished (0 = not due yet, or done). */
  overdueHours: number
  /** Time spent blocked, every stretch of every round (up to now for one blocked now). */
  blockedMs: number
  /** Something to point out about an unfinished step that is held up; set with the item's edges. */
  alert?: StepAlert
}

/** Why a step stands out: blocked long, or able to start for long without starting. */
export interface StepAlert {
  level: 'warn' | 'bad'
  kind: 'blocked' | 'ready'
  /** Hours: in all blocked (kind blocked), or since it could start (kind ready). */
  hours: number
}

/** A line in the item graph: `to` comes after `from`. */
export interface Edge {
  from: string
  to: string
  /** Written as 依赖 (else inferred: `from` had finished before `to` was created). */
  declared: boolean
  /** A written 依赖 that points back (a fix round waiting for the review of the round before). */
  back?: boolean
  /** A review/rework link: delivered work is enough, so it never waits for the source to be done. */
  relaxed?: boolean
}

/**
 * What a line says, from both ends: past (the later step is done too), handed (the earlier one is
 * done, the later one is open), waiting (the later one waits for open work), stuck (it waits for
 * work that is blocked, stalled or long held up).
 */
export type EdgeState = 'past' | 'handed' | 'waiting' | 'stuck' | 'sequence' | 'linked'

export function edgeState(from: Step, to: Step, declared = true, relaxed = false): EdgeState {
  if (!declared) return 'sequence'
  if (to.current.status === 'done') return 'past'
  const linked =
    relaxed ||
    (!!from.current.id && (to.current.reviewOf === from.current.id || to.current.reworkOf === from.current.id))
  if (linked) return from.current.status === 'done' ? 'handed' : 'linked'
  if (from.current.status === 'done') return 'handed'
  if (taskHealth(from.current) === 'blocked' || from.stalledHours > 0 || from.alert?.level === 'bad') return 'stuck'
  return 'waiting'
}

/** An item elsewhere in the tree that blocks this one, or that this one blocks. */
export interface ItemRef {
  line: string
  item: string
  step?: string
  /** Distinguishes same-named steps that stay separate because of explicit dependencies. */
  stepKey?: string
}

export interface Item {
  /** The line this item is under. */
  line: string
  name: string
  /** The 2-segment task, if the team made one. */
  task?: Task
  steps: Step[]
  /** Steps laid out by column: parallel steps share a column. */
  columns: Step[][]
  /** What comes after what, without the links implied by others (a→b→c drops an inferred a→c). */
  edges: Edge[]
  health: Health
  done: number
  total: number
  updatedAt: number
  /** The item task's own ETA, from its progress line. */
  eta?: number
  overdueHours: number
  /** Explicit inputs outside this item, including completed work. Not necessarily blockers. */
  externalInputs: { from: Task; to: Task }[]
  /** Items whose steps this item waits for (unfinished work elsewhere). */
  blockedBy: ItemRef[]
  /** Items whose steps wait for this one. */
  blocks: ItemRef[]
  /** True when there is no 2-segment item task; grouped automatically from its step tasks. */
  auto: boolean
  /** Every task that makes up this item: the item task (if any) and all step rounds, oldest first. */
  tasks: Task[]
}

export interface Milestone {
  at: number
  text: string
  taskId: string
}

/** A decision the timeline shows as asked and never answered, tied to a task of the line. */
export interface PendingDecision {
  groupId: string
  seq: number
  at: number
  title: string
  actorId: string
  taskId: string
}

export interface Line {
  key: string
  groupId: string
  name: string
  task?: Task
  /** The 1-segment title without its prefix. */
  rest: string
  items: Item[]
  health: Health
  summary: string
  goal: string
  lastMilestone?: Milestone
  /** The line task's own ETA, from its progress line. */
  eta?: number
  overdueHours: number
  counts: { items: Record<ItemState, number>; needsDecision: number; stalled: number }
  updatedAt: number
  /** New items appeared within STALE_DAYS while the line task's note is older (approximation: task.updatedAt). */
  staleGoal: boolean
  decisions: PendingDecision[]
  /** Every task whose prefix belongs to this line (1, 2 or 3 segments), oldest first. */
  tasks: Task[]
  /** True when there is no 1-segment line task; the line is grouped automatically from its items/steps. */
  auto: boolean
}

/** A task-to-task link that can be checked from stored task fields alone. */
export interface TaskEdge {
  from: string
  to: string
  /** dependency: a written 依赖 in the note. delivery: `to` was created from `from`'s delivery message. */
  kind: 'dependency' | 'delivery'
  /** Written dependencies are solid; delivery-message sources are inferred and dashed. */
  declared: boolean
}

/** Verifiable dispatch evidence: who created the task for whom (or a server-generated 派活 note). */
export interface DispatchEvidence {
  byId: string
  byName: string
  toId: string
  toName: string
  sourceSeq: number | null
  evidence: 'agent'
}

/** Tasks created from the same group message. This is shared origin, not a causal link. */
export interface SourceCluster {
  groupId: string
  seq: number
  taskIds: string[]
}

/** Ordinary (unprefixed) tasks of one group, shown side by side with no cross-group merging. */
export interface TaskGroup {
  groupId: string
  groupName: string
  /** Ordered by creation time, then id. */
  tasks: Task[]
  /** Verifiable links between tasks of this group only. */
  edges: TaskEdge[]
  externalInputs: Map<string, Item['externalInputs']>
  /** Tasks laid out by dependency depth: unrelated tasks in one column are parallel branches. */
  columns: Task[][]
  /** Same-source message clusters inside this group (informational only). */
  sources: SourceCluster[]
}

export interface Workstreams {
  lines: Line[]
  /** Tasks without a valid workstream prefix (and standalone [tag] tasks). */
  unclassified: Task[]
  /** Unclassified tasks grouped by group for the side-by-side ordinary task view. */
  groups: TaskGroup[]
  /** All verifiable task-to-task links across the visible tasks. */
  links: TaskEdge[]
}

const taskHealth = (t: Task): Health => {
  if (quietHistory(t.historyHint)) return 'ok'
  if (t.status === 'blocked') return 'blocked'
  return parseProgress(t.progress).health ?? 'ok'
}

const firstSentence = (s: string) => (s.trim().match(/^[^。！？.!?\n]*[。！？.!?]?/)?.[0] ?? '').trim()

interface ItemDraft {
  name: string
  task?: Task
  steps: Map<string, Task[]>
}

interface LineDraft {
  key: string
  groupId: string
  name: string
  task?: Task
  items: Map<string, ItemDraft>
  tasks: Task[]
}

const newer = (a?: Task, b?: Task) => (!a ? b : !b ? a : b.updatedAt > a.updatedAt ? b : a)

/** New tasks carry dependsOn (even []); historical tasks omit it and may use legacy inference. */
const taskExplicit = (t: Task): boolean => t.dependsOn !== undefined || !!t.reviewOf || !!t.reworkOf

/**
 * Declared task dependencies: explicit ids when present, else legacy written 依赖 references.
 * reviewOf/reworkOf are merged by the server into dependsOn, and also accepted defensively.
 */
function taskDependencyRefs(t: Task): Dep[] {
  const out: Dep[] = []
  const add = (d: Dep) => {
    const key = d.id ?? (d.segs ?? []).join('·')
    if (!key || out.some((x) => (x.id ?? (x.segs ?? []).join('·')) === key)) return
    out.push(d)
  }
  if (t.dependsOn !== undefined) for (const id of t.dependsOn) add({ id })
  else for (const d of parseDepRefs(t.note)) add(d)
  for (const id of [t.reviewOf, t.reworkOf]) if (id) add({ id })
  return out
}

/** Sources whose link to `t` comes from reviewOf/reworkOf: the delivery is enough, not a done task. */
function deliveryLinkedSources(t: Task, byId: ReadonlyMap<string, Task>): Set<string> {
  const out = new Set<string>()
  if (t.reviewOf) out.add(t.reviewOf)
  if (t.reworkOf) {
    out.add(t.reworkOf)
    const review = byId.get(t.reworkOf)
    if (review?.reviewOf) out.add(review.reviewOf)
  }
  return out
}

/**
 * Groups tasks into workstreams, the items under each and the steps of each item, with the health
 * rolled up, the columns laid out and the milestones / pending decisions picked out of the events.
 * `now` is injectable for tests.
 */
/**
 * `busy` (optional): "groupId/agentId" of agents running in that group right now. A step whose assignee is busy in its group is being worked on, so not stalled.
 */
export function buildWorkstreams(tasks: Task[], events: TimelineEvent[], now = Date.now(), busy?: Set<string>): Workstreams {
  const taskById = new Map(tasks.map((t) => [t.id, t]))
  // Unique delivery message per group: shared receipts are ambiguous.
  const deliveries = new Map<string, Task | null>()
  for (const t of tasks) {
    if (!t.deliverySeq) continue
    const key = `${t.groupId}\u0000${t.deliverySeq}`
    deliveries.set(key, deliveries.has(key) ? null : t)
  }
  const lines = new Map<string, LineDraft>()
  const unclassified: Task[] = []
  const lineOf = (groupId: string, name: string) => {
    const key = `${groupId}\u0000${name}`
    let l = lines.get(key)
    if (!l) lines.set(key, (l = { key, groupId, name, items: new Map(), tasks: [] }))
    return l
  }
  for (const t of tasks) {
    const p = parsePrefix(t.title)
    if (!p) {
      unclassified.push(t)
      continue
    }
    const l = lineOf(t.groupId, p.segs[0])
    l.tasks.push(t)
    if (p.segs.length === 1) {
      l.task = newer(l.task, t) ?? t
      continue
    }
    let item = l.items.get(p.segs[1])
    if (!item) l.items.set(p.segs[1], (item = { name: p.segs[1], steps: new Map() }))
    if (p.segs.length === 2) {
      item.task = newer(item.task, t) ?? t
      continue
    }
    item.steps.set(p.segs[2], [...(item.steps.get(p.segs[2]) ?? []), t])
  }

  // A single square-bracket tag is often just an issue label, e.g. [WIP]. Treat it as a
  // parent only when another title actually refers to it. Its tasks stay as ordinary tasks.
  for (const [name, line] of [...lines]) {
    if (!line.items.size) {
      const standalone = (task: Task) => task.title.startsWith('[')
      unclassified.push(...line.tasks.filter(standalone))
      line.tasks = line.tasks.filter((task) => !standalone(task))
      line.task = line.tasks.reduce<Task | undefined>((last, task) => newer(last, task), undefined)
      if (!line.tasks.length) lines.delete(name)
    }
  }

  // People (not agents) who touched the tasks: their edits are not a step's work.
  const humans = new Set<string>()
  for (const t of tasks) for (const p of [t.createdBy, t.updatedBy, t.assignee]) if (p?.kind === 'human') humans.add(p.id)
  const eventOf = new Map<string, TimelineEvent[]>()
  for (const e of events) {
    if (!e.taskId) continue
    const history = eventOf.get(e.taskId)
    if (history) history.push(e)
    else eventOf.set(e.taskId, [e])
  }
  const decisionKey = (e: TimelineEvent) => e.decisionId ?? `${e.taskId}|${e.laneId}|${e.title}`

  const buildStep = (name: string, list: Task[], key = name): Step => {
    const rounds = [...list].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id))
    const current = rounds[rounds.length - 1]
    // Current dependencies come from the latest round. Older notes stay in the history panel.
    const refs = taskDependencyRefs(current)
    const deps = refs.flatMap((ref) => ref.id ? [ref.id] : [])
    // The last sign of work: events of any round and the current row's own update, but not what a
    // person did to it (renaming or tidying tasks is not the step moving on).
    let last = rounds[0].createdAt
    if (current.updatedBy?.kind !== 'human') last = Math.max(last, current.progressAt || 0, current.updatedAt || 0)
    let firstDone = Math.min(...rounds.map((r) => r.doneAt ?? Infinity))
    for (const r of rounds)
      for (const e of eventOf.get(r.id) ?? []) {
        if (!humans.has(e.actorId)) last = Math.max(last, e.at)
        if (isDone(e)) firstDone = Math.min(firstDone, e.at)
      }
    // When the current round entered the status it is in now.
    let since = current.createdAt
    let prev: string | undefined
    for (const e of [...(eventOf.get(current.id) ?? [])].sort((a, b) => a.at - b.at)) {
      if (!e.status || e.status === prev) continue
      prev = e.status
      if (e.status === current.status) since = e.at
    }
    if (prev && prev !== current.status) since = Math.max(since, current.updatedAt || 0)
    if (current.status === 'blocked' && current.blockedAt) since = current.blockedAt
    // Time blocked, over every round: each blocked stretch runs to the next status change.
    let blockedMs = 0
    for (const [index, r] of rounds.entries()) {
      const until = rounds[index + 1]?.createdAt ?? now
      let from = 0
      for (const e of [...(eventOf.get(r.id) ?? [])].sort((a, b) => a.at - b.at)) {
        if (e.at > until) break
        if (!e.status) continue
        if (from && e.status !== 'blocked') {
          blockedMs += e.at - from
          from = 0
        } else if (!from && e.status === 'blocked') from = e.at
      }
      if (from || r.status === 'blocked') {
        // A legacy row can have no transition event. Do not treat its creation
        // time or an unrelated edit as the start of the block.
        const sinceBlocked = r.blockedAt || from
        if (sinceBlocked) blockedMs += Math.max(0, until - sinceBlocked)
      }
    }
    const quiet = quietHistory(current.historyHint)
    const eta = quiet ? undefined : parseEta(current.progress, now) ?? undefined
    return {
      name,
      key,
      rounds,
      current,
      round: rounds.length,
      rejects: rounds.reduce((n, r) => Math.max(n, r.reviewRounds || 0), 0),
      deps,
      refs,
      start: rounds[0].createdAt,
      ...(current.status === 'done' && current.doneAt ? { end: current.doneAt } : {}),
      ...(Number.isFinite(firstDone) ? { firstDone } : {}),
      since,
      lastActivity: last,
      stalledHours: quiet || busy?.has(`${current.groupId}/${current.assignee?.id ?? ''}`) ? 0 : stalledHours(last, current.status === 'doing', now),
      ...(eta ? { eta } : {}),
      overdueHours: overdueHours(eta, current.status !== 'done', now),
      blockedMs: Math.max(0, blockedMs),
    }
  }

  // Columns, from the order things happened (no stage names are assumed): step B comes after step A
  // when some round of A had finished before B's first round was created; otherwise they run side by
  // side. A step's column is one past the furthest step it comes after, so a long-running step that
  // never finishes does not pull later work into its column. 依赖 lines add more "after"s: task ids
  // and prefix references to a step of the same item alike.
  const layout = (steps: Step[], lineName: string, itemName: string): { columns: Step[][]; edges: Edge[] } => {
    const ordered = [...steps].sort((a, b) => a.start - b.start || a.name.localeCompare(b.name))
    const firstEnd = new Map(ordered.map((s) => [s, s.firstDone ?? Infinity]))
    const byTask = (id: string) => ordered.find((x) => x.rounds.some((r) => r.id === id))
    const byRef = (segs: string[]) =>
      segs.length === 3 && segs[0] === lineName && segs[1] === itemName ? ordered.find((x) => x.name === segs[2]) : undefined
    // "after"s: to → from → {declared, relaxed}. The inferred ones never loop (a finished before b began).
    const after = new Map<Step, Map<Step, { declared: boolean; relaxed: boolean }>>()
    const add = (a: Step, b: Step, declared: boolean, relaxed = false) => {
      if (a === b) return
      const m = after.get(b) ?? new Map<Step, { declared: boolean; relaxed: boolean }>()
      const prev = m.get(a)
      m.set(a, { declared: (prev?.declared ?? false) || declared, relaxed: (prev?.relaxed ?? false) || relaxed })
      after.set(b, m)
    }
    const relaxedByStep = new Map(ordered.map((s) => [s, deliveryLinkedSources(s.current, taskById)]))
    // Only keep immediate predecessors. If A finished before a more recent predecessor
    // began, the path through that predecessor already orders A before this step.
    // Explicit task dependencies are authoritative: timing never adds edges around them.
    for (const s of ordered) {
      if (taskExplicit(s.current)) continue
      let latestStart = -Infinity
      for (let i = ordered.length - 1; i >= 0; i--) {
        const a = ordered[i]
        if (taskExplicit(a.current)) continue
        const end = firstEnd.get(a) ?? Infinity
        if (a.start >= s.start || end > s.start || (a.start < latestStart && end <= latestStart)) continue
        add(a, s, false)
        latestStart = Math.max(latestStart, a.start)
      }
    }
    // Walk backwards from the target, optionally ignoring its direct link to the source.
    const reach = (from: Step, to: Step, skipDirect = false): boolean => {
      const seen = new Set<Step>()
      const stack = [...(after.get(to)?.keys() ?? [])].filter((x) => !skipDirect || x !== from)
      while (stack.length) {
        const x = stack.pop()!
        if (x === from) return true
        if (seen.has(x)) continue
        seen.add(x)
        for (const y of after.get(x)?.keys() ?? []) if (!seen.has(y)) stack.push(y)
      }
      return false
    }
    // Written 依赖. One that would close a loop (a fix round waiting for the review of the round
    // before: dev → review → dev) is a rework link: drawn back, and not used for columns.
    const back: Edge[] = []
    for (const s of ordered)
      for (const d of s.refs) {
        const a = d.id ? byTask(d.id) : d.segs ? byRef(d.segs) : undefined
        if (!a || a === s) continue
        const relaxed = !!d.id && relaxedByStep.get(s)?.has(d.id) === true
        if (reach(s, a)) back.push({ from: a.key, to: s.key, declared: true, back: true, ...(relaxed ? { relaxed: true } : {}) })
        else add(a, s, true, relaxed)
      }
    // Historical delivery follow-ups: a legacy task created from a unique delivery message in the
    // same group gets a dashed edge from the step whose task delivered it. Same source or close
    // timing is not causality here either, explicit declarations (even []) are authoritative, and
    // an implausible/late source or one that would close a loop is skipped rather than drawn back.
    for (const s of ordered) {
      if (taskExplicit(s.current) || !s.current.sourceSeq) continue
      const src = deliveries.get(`${s.current.groupId}\u0000${s.current.sourceSeq}`)
      if (!src || src.id === s.current.id || src.createdAt > s.current.createdAt) continue
      const a = byTask(src.id)
      if (!a || a === s || reach(s, a)) continue
      add(a, s, false)
    }
    // Column: one past the furthest step it comes after.
    const colOf = new Map<Step, number>()
    const col = (s: Step): number => {
      const known = colOf.get(s)
      if (known !== undefined) return known
      colOf.set(s, 0) // guards a loop the checks above missed
      let c = 0
      for (const a of after.get(s)?.keys() ?? []) c = Math.max(c, col(a) + 1)
      colOf.set(s, c)
      return c
    }
    const columns: Step[][] = []
    for (const s of ordered) (columns[col(s)] ??= []).push(s)
    const edges: Edge[] = []
    for (const b of ordered)
      for (const [a, info] of after.get(b) ?? [])
        if (info.declared || after.get(b)?.size === 1 || !reach(a, b, true))
          edges.push({ from: a.key, to: b.key, declared: info.declared, ...(info.relaxed ? { relaxed: true } : {}) })
    return { columns: columns.filter(Boolean), edges: [...edges, ...back] }
  }

  // Held-up steps: blocked long in all, or able to start (all before it done) and not started.
  const alertsOf = (item: Item, waitingSteps: Set<Step>, waitingItem: boolean) => {
    const byKey = new Map(item.steps.map((x) => [x.key, x]))
    for (const s of item.steps) {
      if (quietHistory(s.current.historyHint)) continue
      const st = s.current.status
      if (st === 'blocked') {
        const h = Math.floor(s.blockedMs / 3_600_000)
        if (h >= BLOCKED_WARN_HOURS) s.alert = { level: h >= BLOCKED_BAD_HOURS ? 'bad' : 'warn', kind: 'blocked', hours: h }
      } else if (st === 'todo' && !waitingItem && !waitingSteps.has(s)) {
        const before = item.edges.filter((e) => e.declared && !e.relaxed && e.to === s.key).map((e) => byKey.get(e.from))
        if (before.some((b) => !b || b.current.status !== 'done')) continue
        const ready = Math.max(s.since, ...before.map((b) => b!.end ?? b!.current.doneAt ?? 0))
        const h = Math.floor((now - ready) / 3_600_000)
        if (h >= READY_WAIT_HOURS) s.alert = { level: 'warn', kind: 'ready', hours: h }
      }
    }
  }

  const buildItem = (d: ItemDraft, lineName: string): Item => {
    const steps: Step[] = []
    const usedKeys = new Set<string>()
    for (const [name, list] of d.steps) {
      const sorted = [...list].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id))
      // Old rounds with one name collapse as before. Explicit dependency tasks keep their identity
      // even when they share a step name, so edges between them are not folded away.
      const split = sorted.length > 1 && sorted.some(taskExplicit)
      for (const rounds of split ? sorted.map((x) => [x]) : [sorted]) {
        const current = rounds[rounds.length - 1]
        let key = split ? current.id : name
        if (usedKeys.has(key)) key = `${name}#${current.id}`
        usedKeys.add(key)
        steps.push(buildStep(name, rounds, key))
      }
    }
    const { columns, edges } = layout(steps, lineName, d.name)
    let health: Health = d.task && d.task.status !== 'done' ? taskHealth(d.task) : 'ok'
    let done = 0
    for (const s of steps) {
      if (s.current.status === 'done') {
        done++
        continue
      }
      health = worst(health, taskHealth(s.current))
      // A step that has not moved for a day, or is past the time it promised, is at least at risk.
      if (s.stalledHours) health = worst(health, 'risk')
      if (s.overdueHours) health = worst(health, 'risk')
    }
    const total = steps.length || 1
    if (!steps.length && d.task?.status === 'done') done = 1
    const eta = d.task && !quietHistory(d.task.historyHint) ? (parseEta(d.task.progress, now) ?? undefined) : undefined
    const past = overdueHours(eta, done < total, now)
    if (past) health = worst(health, 'risk')
    const all = [...(d.task ? [d.task] : []), ...steps.flatMap((s) => s.rounds)].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id))
    return {
      line: lineName,
      name: d.name,
      ...(d.task ? { task: d.task } : {}),
      steps,
      columns,
      edges,
      health,
      done,
      total,
      updatedAt: Math.max(0, ...all.map((t) => t.updatedAt)),
      ...(eta ? { eta } : {}),
      overdueHours: past,
      externalInputs: [],
      blockedBy: [],
      blocks: [],
      auto: !d.task,
      tasks: all,
    }
  }

  const result: Workstreams = { lines: [], unclassified, groups: [], links: [] }
  const built = [...lines.values()].map((d) => ({ d, items: [...d.items.values()].map((it) => buildItem(it, d.name)).sort((a, b) => b.updatedAt - a.updatedAt) }))

  // Blocking across items: a 依赖 that points at unfinished work of another item blocks this one;
  // the other item knows what waits for it. Waiting is not a risk, so health is left alone.
  const byName = new Map<string, Item>()
  const stepOwner = new Map<string, { item: Item; step: Step }>()
  const itemTaskOwner = new Map<string, Item>()
  for (const b of built)
    for (const it of b.items) {
      byName.set(`${b.d.groupId}\u0000${it.line}\u0000${it.name}`, it)
      if (it.task) itemTaskOwner.set(it.task.id, it)
      for (const st of it.steps) for (const r of st.rounds) stepOwner.set(r.id, { item: it, step: st })
    }
  const sameRef = (a: ItemRef, b: ItemRef) => a.line === b.line && a.item === b.item && a.step === b.step
  const unfinished = (it: Item) => it.done < it.total || (it.task ? it.task.status !== 'done' : false)
  for (const b of built)
    for (const it of b.items) {
      // Draw only visible same-group inputs; never add them to local step counts or blocker logic.
      const local = new Set(it.tasks.map(t => t.id))
      for (const to of it.tasks) it.externalInputs.push(...outsideInputs(to, local, taskById))
      // A dependency may be written on the item task itself; its steps' notes count as well.
      const refs: { dep: Dep; source?: Step; relaxed?: boolean }[] = it.task && it.task.status !== 'done'
        ? taskDependencyRefs(it.task).map((dep) => ({ dep, relaxed: !!dep.id && deliveryLinkedSources(it.task!, taskById).has(dep.id) })) : []
      for (const st of it.steps) {
        if (st.current.status !== 'done') {
          const linked = deliveryLinkedSources(st.current, taskById)
          for (const dep of st.refs) refs.push({ dep, source: st, relaxed: !!dep.id && linked.has(dep.id) })
        }
      }
      const waitingSteps = new Set<Step>()
      let waitingItem = false
      for (const { dep, source, relaxed } of refs) {
        if (relaxed) continue // review/rework waits for a delivery, never for the source to be done
        let target: { item: Item; step?: Step } | undefined
        if (dep.id) {
          if (taskById.get(dep.id)?.groupId !== b.d.groupId) continue
          const own = stepOwner.get(dep.id)
          const item = itemTaskOwner.get(dep.id)
          if (own) target = own
          else if (item) target = { item }
        } else if (dep.segs && dep.segs.length >= 2) {
          const item = byName.get(`${b.d.groupId}\u0000${dep.segs[0]}\u0000${dep.segs[1]}`)
          const step = dep.segs[2] ? item?.steps.find((x) => x.name === dep.segs![2]) : undefined
          if (item && (!dep.segs[2] || step)) target = { item, step }
        }
        if (target?.item === it) continue // handled by the local graph
        const waiting = !target || (target.step ? target.step.current.status !== 'done' : unfinished(target.item))
        if (!waiting) continue
        if (source) waitingSteps.add(source)
        else waitingItem = true
        if (!target) continue
        const from: ItemRef = { line: target.item.line, item: target.item.name, ...(target.step ? { step: target.step.name, ...(target.step.key !== target.step.name ? { stepKey: target.step.key } : {}) } : {}) }
        const self: ItemRef = { line: it.line, item: it.name }
        if (!it.blockedBy.some((x) => sameRef(x, from))) it.blockedBy.push(from)
        if (!target.item.blocks.some((x) => sameRef(x, self))) target.item.blocks.push(self)
      }
      alertsOf(it, waitingSteps, waitingItem)
      if (it.steps.some((s) => s.alert)) it.health = worst(it.health, 'risk')
      // One entry per item waited for: a step of it says more than the item alone.
      it.blockedBy = it.blockedBy.filter((r) => r.step || !it.blockedBy.some((x) => x.step && x.line === r.line && x.item === r.item))
    }

  for (const { d, items } of built) {
    const all = [...d.tasks].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id))
    const history = all.flatMap((task) => eventOf.get(task.id) ?? [])
    let health = d.task && d.task.status !== 'done' ? taskHealth(d.task) : 'ok'
    const itemCounts: Record<ItemState, number> = { blocked: 0, risk: 0, waiting: 0, doing: 0, todo: 0, done: 0 }
    let stalled = 0
    for (const it of items) {
      const state = itemStatus(it)
      itemCounts[state]++
      stalled += it.steps.filter((st) => st.current.status !== 'done' && st.stalledHours > 0).length
      if (state !== 'done') health = worst(health, it.health)
    }
    // The line task's own progress may promise a time too.
    const lineEta = d.task && !quietHistory(d.task.historyHint) ? (parseEta(d.task.progress, now) ?? undefined) : undefined
    const linePast = lineEta && d.task ? overdueHours(lineEta, d.task.status !== 'done', now) : 0
    if (linePast) health = worst(health, 'risk')
    const notes = d.task ? parseNoteSections(d.task.note) : null
    const own = d.task ? parseProgress(d.task.progress) : null
    let summary = d.task?.reading?.progress || own?.text || (notes ? firstSentence(notes.summary) : '')
    // A line without its own task gets its progress line from its newest item progress.
    if (!summary && !d.task) {
      summary = items
        .map((it) => itemProgress(it))
        .filter((x) => x.text)
        .sort((a, b) => (b.at ?? 0) - (a.at ?? 0))[0]?.text ?? ''
    }
    // Milestones: the newest ★ progress event of any task of the line; without events, the task's own.
    let lastMilestone: Milestone | undefined
    for (const t of all) {
      for (const e of eventOf.get(t.id) ?? []) {
        if (e.kind === 'progress' && e.detail && isMilestone(e.detail)) {
          const text = parseProgress(e.detail).text
          if (!lastMilestone || e.at > lastMilestone.at) lastMilestone = { at: e.at, text, taskId: t.id }
        }
      }
    }
    if (!lastMilestone) {
      for (const t of all) {
        if (isMilestone(t.progress)) {
          const at = t.progressAt || t.updatedAt
          if (!lastMilestone || at > lastMilestone.at) lastMilestone = { at, text: parseProgress(t.progress).text, taskId: t.id }
        }
      }
    }
    // The same person may be asked the same question again in a later round.
    const answered = new Set(history.filter((e) => e.kind === 'answered').map(decisionKey))
    const open3 = history
      .filter((e) => e.kind === 'asked' && e.taskId && !answered.has(decisionKey(e)))
      .map((e) => ({ groupId: e.groupId, seq: e.seq ?? 0, at: e.at, title: e.title, actorId: e.actorId, taskId: e.taskId as string }))
    const fresh = items.some((it) => (it.task?.createdAt ?? it.steps[0]?.start ?? 0) >= now - STALE_DAYS * DAY)
    const line: Line = {
      key: d.key,
      groupId: d.groupId,
      name: d.name,
      ...(d.task ? { task: d.task } : {}),
      rest: d.task ? parsePrefix(d.task.title)?.rest ?? '' : '',
      items,
      health,
      summary,
      // The title says the goal in one line; the 说明 section is shown when the card is opened.
      goal: d.task ? parsePrefix(d.task.title)?.rest ?? '' : '',
      ...(lastMilestone ? { lastMilestone } : {}),
      counts: { items: itemCounts, needsDecision: open3.length, stalled },
      ...(lineEta ? { eta: lineEta } : {}),
      overdueHours: linePast,
      updatedAt: Math.max(0, ...all.map((t) => t.updatedAt)),
      staleGoal: Boolean(d.task && fresh && now - d.task.updatedAt > STALE_DAYS * DAY),
      decisions: open3.sort((a, b) => b.at - a.at),
      tasks: all,
      auto: !d.task,
    }
    result.lines.push(line)
  }
  // Pinned first: blocked, then at risk, then by the newest change.
  result.lines.sort((a, b) => HEALTH_RANK[b.health] - HEALTH_RANK[a.health] || b.updatedAt - a.updatedAt || a.name.localeCompare(b.name))
  result.unclassified.sort((a, b) => b.updatedAt - a.updatedAt)
  result.links = taskLinks(tasks)
  result.groups = buildTaskGroups(unclassified, result.links, taskById)
  return result
}

const DISPATCH_NOTE = /^(?:派活|delegated)\s*[:：]\s*#(\d+)(?:\D|$)/i // i18n-ignore: matched input

/** A matching source and delegation note suggest a handoff, not proof of the original assignee. */
export function dispatchOf(task: Task): DispatchEvidence | null {
  const by = task.createdBy
  const to = task.assignee
  if (!by || !to || by.id === to.id || !task.sourceSeq) return null
  // GET /tasks only supplies id and name for the creator.
  if (!(by.kind === 'agent' || (!by.kind && by.id.startsWith('a_')))) return null
  if (Number(DISPATCH_NOTE.exec(task.note)?.[1]) !== task.sourceSeq) return null
  return { byId: by.id, byName: by.name, toId: to.id, toName: to.name, sourceSeq: task.sourceSeq, evidence: 'agent' }
}

/** Tasks created from the same group message; shared origin only, never a causal edge. */
export function sourceClusters(tasks: Task[]): SourceCluster[] {
  const map = new Map<string, SourceCluster>()
  for (const t of tasks) {
    if (!t.sourceSeq) continue
    const key = `${t.groupId}\u0000${t.sourceSeq}`
    let c = map.get(key)
    if (!c) map.set(key, (c = { groupId: t.groupId, seq: t.sourceSeq, taskIds: [] }))
    c.taskIds.push(t.id)
  }
  const out = [...map.values()]
  for (const c of out) c.taskIds.sort((a, b) => a.localeCompare(b))
  return out.sort((a, b) => a.groupId.localeCompare(b.groupId) || a.seq - b.seq)
}

/**
 * Task links that are verifiable from stored fields: written 依赖 (solid) and a task created from
 * another task's delivery message (dashed follow-up). Same source messages and close times are not
 * links.
 */
export function taskLinks(tasks: Task[]): TaskEdge[] {
  const byId = new Map(tasks.map((t) => [t.id, t]))
  const out: TaskEdge[] = []
  const seen = new Set<string>()
  const next = new Map<string, Set<string>>()
  const add = (e: TaskEdge) => {
    const key = `${e.from}\u0000${e.to}\u0000${e.kind}`
    if (seen.has(key)) return
    seen.add(key)
    out.push(e)
    let set = next.get(e.from)
    if (!set) next.set(e.from, (set = new Set()))
    set.add(e.to)
  }
  const reaches = (from: string, to: string): boolean => {
    const visited = new Set<string>()
    const stack = [from]
    while (stack.length) {
      const x = stack.pop()!
      if (x === to) return true
      if (visited.has(x)) continue
      visited.add(x)
      for (const y of next.get(x) ?? []) if (!visited.has(y)) stack.push(y)
    }
    return false
  }
  for (const t of tasks) {
    for (const dep of taskDependencyRefs(t)) {
      if (!dep.id || dep.id === t.id || !byId.has(dep.id)) continue
      add({ from: dep.id, to: t.id, kind: 'dependency', declared: true })
    }
  }
  const deliveries = new Map<string, Task | null>()
  for (const t of tasks) {
    if (!t.deliverySeq) continue
    const key = `${t.groupId}\u0000${t.deliverySeq}`
    deliveries.set(key, deliveries.has(key) ? null : t)
  }
  for (const t of tasks) {
    if (!t.sourceSeq || taskExplicit(t)) continue
    const src = deliveries.get(`${t.groupId}\u0000${t.sourceSeq}`)
    if (!src || src.id === t.id || seen.has(`${src.id}\u0000${t.id}\u0000dependency`)) continue
    // Same guards as the step layout: a delivery source created later than its downstream task,
    // or one that would close a loop through existing links, is not a historical causal edge.
    if (src.createdAt > t.createdAt || reaches(t.id, src.id)) continue
    add({ from: src.id, to: t.id, kind: 'delivery', declared: false })
  }
  return out
}

/**
 * Lay tasks out by dependency depth. Every task appears once; tasks sharing a column with no edge
 * between them are parallel branches. Cyclic leftovers sit in the first column instead of looping.
 */
export function layoutTaskColumns(tasks: Task[], edges: Pick<TaskEdge, 'from' | 'to'>[]): Task[][] {
  const ids = new Set(tasks.map((t) => t.id))
  const adj = new Map<string, string[]>()
  const indeg = new Map(tasks.map((t) => [t.id, 0]))
  const seen = new Set<string>()
  for (const e of edges) {
    if (e.from === e.to || !ids.has(e.from) || !ids.has(e.to)) continue
    const k = `${e.from}\u0000${e.to}`
    if (seen.has(k)) continue
    seen.add(k)
    const list = adj.get(e.from) ?? []
    list.push(e.to)
    adj.set(e.from, list)
    indeg.set(e.to, (indeg.get(e.to) ?? 0) + 1)
  }
  const rank = new Map(tasks.map((t) => [t.id, 0]))
  const queue = tasks.filter((t) => !indeg.get(t.id)).map((t) => t.id)
  const order = new Map(tasks.map((t, i) => [t.id, i]))
  for (let qi = 0; qi < queue.length; qi++) {
    const u = queue[qi]
    for (const v of adj.get(u) ?? []) {
      rank.set(v, Math.max(rank.get(v) ?? 0, (rank.get(u) ?? 0) + 1))
      const n = (indeg.get(v) ?? 0) - 1
      indeg.set(v, n)
      if (n === 0) queue.push(v)
    }
  }
  const cols: Task[][] = []
  for (const t of tasks.slice().sort((a, b) => (rank.get(a.id) ?? 0) - (rank.get(b.id) ?? 0) || (order.get(a.id) ?? 0) - (order.get(b.id) ?? 0))) {
    const r = rank.get(t.id) ?? 0
    ;(cols[r] ??= []).push(t)
  }
  return cols.filter(Boolean)
}

function outsideInputs(to: Task, local: Set<string>, byId: ReadonlyMap<string, Task>): Item['externalInputs'] {
  return (to.dependsOn ?? []).flatMap((id) => {
    const from = byId.get(id)
    return from && from.groupId === to.groupId && !local.has(id) ? [{ from, to }] : []
  })
}

function buildTaskGroups(plain: Task[], links: TaskEdge[], byId: ReadonlyMap<string, Task>): TaskGroup[] {
  const map = new Map<string, TaskGroup>()
  for (const t of plain) {
    let g = map.get(t.groupId)
    if (!g) map.set(t.groupId, (g = { groupId: t.groupId, groupName: t.groupName, tasks: [], edges: [], columns: [], sources: [], externalInputs: new Map() }))
    g.tasks.push(t)
  }
  for (const g of map.values()) {
    g.tasks.sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id))
    // Keep tasks from the same source message next to each other; this is a shared origin
    // label only, never a causal edge.
    const bySource = new Map<string, Task[]>()
    const order: string[] = []
    for (const t of g.tasks) {
      const key = t.sourceSeq ? `s:${t.sourceSeq}` : `t:${t.id}`
      if (!bySource.has(key)) {
        bySource.set(key, [])
        order.push(key)
      }
      bySource.get(key)!.push(t)
    }
    g.tasks = order.flatMap((key) => bySource.get(key)!)
    const ids = new Set(g.tasks.map((t) => t.id))
    for (const to of g.tasks) {
      const inputs = outsideInputs(to, ids, byId)
      if (inputs.length) g.externalInputs.set(to.id, inputs)
    }
    g.edges = links.filter((e) => ids.has(e.from) && ids.has(e.to))
    g.columns = layoutTaskColumns(g.tasks, g.edges)
    g.sources = sourceClusters(g.tasks)
  }
  return [...map.values()].sort((a, b) => (a.groupName || a.groupId).localeCompare(b.groupName || b.groupId) || a.groupId.localeCompare(b.groupId))
}

/** Filter tasks to the groups the viewer still belongs to; null means membership is not loaded yet. */
export function visibleTasksForGroups(tasks: Task[], groups: ReadonlySet<string> | null): Task[] {
  return groups ? tasks.filter((t) => groups.has(t.groupId)) : tasks
}

/** Filter events the same way, so a retained page never mixes a left group's history in. */
export function visibleEventsForGroups(events: TimelineEvent[], groups: ReadonlySet<string> | null): TimelineEvent[] {
  return groups ? events.filter((e) => groups.has(e.groupId)) : events
}

/** The server caps GET /tasks at 500 rows and only marks truncation on some paths. */
export const TASK_LIMIT = 500
export function taskListTruncated(count: number, serverTruncated: boolean, snapshot = false): boolean {
  return serverTruncated || (!snapshot && count >= TASK_LIMIT)
}

/** Inline flowcharts per page by default; the remaining items stay visible as summary rows. */
export const INLINE_GRAPH_LIMIT = 24
export function splitFlowGraphs(items: Item[], all = false, limit = INLINE_GRAPH_LIMIT): { shown: Item[]; rest: Item[] } {
  const withSteps = items.filter((it) => it.steps.length > 0)
  if (all || withSteps.length <= limit) return { shown: withSteps, rest: [] }
  return { shown: withSteps.slice(0, limit), rest: withSteps.slice(limit) }
}

/** Unique assignee names of an item's own task and current step rounds, in display order. */
export function itemOwners(item: Pick<Item, 'task' | 'steps'>): string[] {
  const out: string[] = []
  const add = (p?: Task['assignee']) => {
    if (p?.name && !out.includes(p.name)) out.push(p.name)
  }
  add(item.task?.assignee)
  for (const s of item.steps) add(s.current.assignee)
  return out
}

/** Unique assignee names across a line's own task, items and steps. */
export function lineOwners(line: Pick<Line, 'task' | 'items'>): string[] {
  const out: string[] = []
  const add = (p?: Task['assignee']) => {
    if (p?.name && !out.includes(p.name)) out.push(p.name)
  }
  add(line.task?.assignee)
  for (const it of line.items) for (const name of itemOwners(it)) if (!out.includes(name)) out.push(name)
  return out
}

/** Never present an ordinary progress report as the reason work stopped. */
export function taskBlocker(task:Task) {
  if (task.status === 'done' || quietHistory(task.historyHint)) return ''
  const reason=task.reading?.blocker || task.blockedBy || ''
  // An old routing note or a maintenance log can contradict "blocked".
  // Keep the status and the original available, but do not pass the note
  // off as the current cause when we have an easier update to read.
  if (task.status === 'blocked' && !task.swarmId && !task.freezeReason && !task.reading?.blocker && task.reading?.progress &&
      (/非阻塞|^作废[（(:：]|^已取消[，,]|^routine watch \(not blocked\)/i.test(reason) || // i18n-ignore: historical source text
       /(?:\b(?:t|run|job|file|sw)_[\w-]{8,}|#\d+.{1,100}#\d+)/i.test(reason))) {
    return t('受阻原因待核实。{progress}', { progress: task.reading.progress })
  }
  // Machine tags and opaque task IDs belong in the original details only.
  if (task.status==='blocked' && reason && !/^(?:https?:\/\/\S+|\/\S+|[a-z]:\\\S+|[a-z0-9]+(?:[-_][a-z0-9]+)+|(?:#|item\s*)?\d+)$/i.test(reason)) return reason
  const p=parseProgress(task.progress)
  if(task.blockedAt && task.progressAt && task.progressAt + 1000 < task.blockedAt) return ''
  if (p.health==='blocked' || p.action==='blocked') return p.text
  return /^(?:阻塞原因|受阻原因|卡点|blocked by)\s*[:：]\s*(.+)$/i.exec(task.progress || '')?.[1] || '' // i18n-ignore: matched input
}

/** Unfinished blockers of a line, from its own task and its items (unique, in item order). */
export function lineBlockers(line: Pick<Line, 'task' | 'items'>): string[] {
  const out: string[] = []
  const task = line.task
  if (task && task.status !== 'done' && (task.status === 'blocked' || taskHealth(task) === 'blocked')) {
    const text = taskBlocker(task)
    if (text) out.push(text)
  }
  for (const item of line.items) {
    const text = itemBlocker(item)
    if (text && !out.includes(text)) out.push(text)
  }
  return out
}

/** Summarise current rounds only. A missing input is not evidence that work can start. */
export function lineFocus(line: Line, byId: ReadonlyMap<string, Task>, now = Date.now()) {
  const tasks = line.items.flatMap((item) => [
    ...item.steps.map((step) => step.current),
    ...(item.task ? [item.task] : []),
  ])
  tasks.push(...line.tasks.filter((task) => parsePrefix(task.title)?.segs.length === 1))
  const completed = tasks.filter((task) => task.status === 'done')
    .sort((a, b) => (b.doneAt ?? b.updatedAt) - (a.doneAt ?? a.updatedAt))[0]
  const pending = tasks.filter((task) => task.status !== 'done')
  const working = pending.filter((task) => !quietHistory(task.historyHint))
  const recent = working.filter((task) => task.freezeReason || task.swarmId || (task.nextCheckAt || 0) > now || !idleForWeek(task.updatedAt, now))
  const open = recent.length ? recent : working
  const waiting = (task: Task) => {
    const relaxed = deliveryLinkedSources(task, byId)
    return task.dependsOn?.some((id) => !relaxed.has(id) && byId.get(id)?.status !== 'done')
  }
  const current = open.find((task) => task.freezeReason || taskHealth(task) === 'blocked')
    ?? open.find((task) => task.status === 'doing')
    ?? open.find((task) => task.dependsOn && !waiting(task)) ?? open[0] ?? pending[0]
  if (!current) return { completed, action: 'done' as const }
  const action = current.freezeReason ? 'frozen'
    : quietHistory(current.historyHint) ? 'record'
    : current.deliverySeq && current.independentReview && !current.reviewedBy ? 'review'
    : taskHealth(current) === 'blocked' ? 'unblock'
    : current.status === 'doing' ? 'continue'
    : waiting(current) ? 'waiting'
    : current.dependsOn === undefined ? 'check' : 'ready'
  return { completed, current, action } as const
}

export function defaultGraphItem(lines: Line[]): Item | undefined {
  // Keep the board's priority order within each tier. A lone step is still worth showing.
  const items = lines.flatMap((line) => line.items)
  return items.find((item) => item.edges.length) ?? items.find((item) => item.steps.length)
}

/** The longest a step of this item has been stuck, over its unfinished steps (0 = moving). */
/** The open step that is held up the most (bad before warn, then longer first). */
export function alertOf(item: Item): { step: Step; alert: StepAlert } | undefined {
  let best: { step: Step; alert: StepAlert } | undefined
  for (const s of item.steps) {
    const a = s.alert
    if (!a || s.current.status === 'done') continue
    if (!best || (a.level === 'bad' && best.alert.level !== 'bad') || (a.level === best.alert.level && a.hours > best.alert.hours)) best = { step: s, alert: a }
  }
  return best
}

export const stalledOf = (item: Item) => Math.max(0, ...item.steps.filter((s) => s.current.status !== 'done').map((s) => s.stalledHours))

/** The step an item is stopped at: the first unfinished one in column order, else the last. */
export function currentStep(item: Item): Step | undefined {
  for (const col of item.columns) for (const s of col) if (s.current.status !== 'done') return s
  return item.columns.at(-1)?.at(-1)
}

/** "12-12 18:00" in local time, for a displayed ETA. */
export function etaLabel(ms: number): string {
  const d = new Date(ms)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getMonth() + 1}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

export type ItemState = 'doing' | 'waiting' | 'risk' | 'blocked' | 'todo' | 'done'
export const ITEM_STATUS_LABEL: Record<ItemState, string> = {
  blocked: HEALTH_LABEL.blocked,
  risk: HEALTH_LABEL.risk,
  waiting: tk('等待依赖'),
  doing: tk('进行中'),
  todo: tk('待办'),
  done: tk('已完成'),
}

/** Every row and its line's counters use the same mutually exclusive state. */
export function itemStatus(item: Item): ItemState {
  if (item.done === item.total && (!item.task || item.task.status === 'done')) return 'done'
  if (item.health === 'blocked') return 'blocked'
  if (item.health === 'risk') return 'risk'
  if (item.steps.some((step) => step.current.status === 'doing')) return 'doing'
  if (item.blockedBy.length) return 'waiting'
  if (item.steps.length && item.done < item.total) return 'todo'
  return item.task?.status === 'doing' ? 'doing' : 'todo'
}

export function itemBlocker(item: Item): string {
  if (itemStatus(item) !== 'blocked') return ''
  if (item.task && item.task.status !== 'done' && (item.task.status === 'blocked' || taskHealth(item.task) === 'blocked')) {
    const text = taskBlocker(item.task)
    if (text) return text
  }
  return item.steps
    .filter(({ current }) => current.status !== 'done' && (current.status === 'blocked' || taskHealth(current) === 'blocked'))
    .sort((a, b) => b.current.progressAt - a.current.progressAt)
    .map(({ current }) => taskBlocker(current))
    .find(Boolean) ?? ''
}

/** Latest written progress across the item and its current steps, independent of its health. */
export function itemProgress(item: Item): { text: string; at?: number; step?: string } {
  let latest: { text: string; at: number; step?: string } | undefined
  const take = (task: Task, step?: string) => {
    const text = task.reading?.progress || parseProgress(task.progress).text
    const at = task.progressAt || task.updatedAt
    if (text && (!latest || at > latest.at)) latest = step ? { text, at, step } : { text, at }
  }
  if (item.task) take(item.task)
  for (const step of item.steps) take(step.current, step.name)
  return latest ?? { text: item.task ? firstSentence(parseNoteSections(item.task.note).summary) : '' }
}

/** Hours (or days) a step has been running, from its first round to its current round's end or now. */
export function elapsed(step: Step, now = Date.now()): string {
  return span((step.end ?? now) - step.start)
}

/** 40m, 7h, 3d. */
export function span(ms: number): string {
  const m = Math.max(0, Math.round(ms / 60_000))
  if (m < 60) return `${m}m`
  const h = Math.round(m / 60)
  return h < 48 ? `${h}h` : `${Math.round(h / 24)}d`
}

/**
 * How long a step has been as it is now, worded by its status: a finished step took first round
 * to done; an open one counts from when its current round entered that status, so a step that
 * waited a day and started an hour ago reads "doing 1h", not 25h.
 */
export function stepAge(step: Step, now = Date.now()): { key: string; d: string } {
  const s = step.current.status
  if (s === 'done') return { key: tk('用时 {d}'), d: elapsed(step, now) }
  const d = span(now - step.since)
  if (s === 'todo') return { key: tk('已等 {d}'), d }
  if (s === 'blocked') return { key: tk('已卡 {d}'), d }
  return { key: tk('已做 {d}'), d }
}

/** The label of one timeline event, e.g. 新建 / 开工 / 打回第 2 轮 / ★里程碑. */
export function eventLabel(e: TimelineEvent, rejects = 0): string {
  switch (e.kind) {
    case 'delivered': return t('提交成果')
    case 'withdrawn': return t('撤回成果')
    case 'frozen': return t('已冻结')
    case 'unfrozen': return t('解除冻结')
    case 'scope': return t('调整任务范围')
    case 'dependencies': return t('更新前置依赖')
    case 'created':
      return t('新建')
    case 'status':
      if (e.status === 'done') return t('完成')
      if (e.status === 'doing') return t('开工')
      if (e.status === 'blocked') return t('卡住')
      return t('改状态')
    case 'assigned':
      return t('换负责人')
    case 'rejected':
      return rejects > 1 ? t('打回第 {n} 轮', { n: rejects }) : t('打回')
    case 'passed':
      return t('通过')
    case 'deleted':
      return t('已删除')
    case 'asked':
      return t('审批申请')
    case 'answered':
      return t('批复')
    case 'progress': {
      const p = parseProgress(e.detail ?? '')
      if (p.milestone) return t('★里程碑')
      if (p.goalChange) return t('◆目标变更')
      return p.action ? t(ACTION_LABEL[p.action]) : t('进展')
    }
    default:
      return e.kind
  }
}

const STATUS_KEYS: Record<string, string> = { todo: '待办', doing: '进行中', blocked: '受阻', done: '已完成' } // i18n-ignore: keys of lib/tasks

/** The body of one timeline event (progress lines lose their tags, which the label already shows). */
export function eventText(e: TimelineEvent): string {
  if (e.kind === 'progress') return parseProgress(e.detail ?? '').text
  if (e.kind === 'status') return e.status ? t(STATUS_KEYS[e.status] ?? e.status) : ''
  return e.detail ?? e.title
}

// ---- the /workstream answer ----

export interface WsJob {
  id: string
  agentId: string
  groupId: string
  label: string
  startedAt: number
  queued: boolean
  wait: string
}

export interface WsWorking {
  agentId: string
  groupId: string
  startedAt: number
  activity?: string | null
  activityAt?: number | null
}

export interface WorkstreamData {
  events: TimelineEvent[]
  people: Record<string, TimelinePerson>
  jobs: WsJob[]
  /** The snapshot the page starts from; the live store takes over from there. */
  working: WsWorking[]
}

const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : Number(v) || 0)
const str = (v: unknown) => (typeof v === 'string' ? v : '')

/** One answer of GET /workstream: the full history, who is in it, the jobs and who is working now. */
export function normalizeWorkstream(raw: Record<string, unknown> | undefined): WorkstreamData {
  const arr = (v: unknown) => (Array.isArray(v) ? (v as Record<string, unknown>[]) : [])
  const people: Record<string, TimelinePerson> = {}
  for (const [id, p] of Object.entries((raw?.people as Record<string, Record<string, unknown>>) ?? {}))
    people[id] = { id, name: str(p?.name) || id, kind: str(p?.kind) }
  return {
    people,
    events: arr(raw?.events).map((e) => ({
      at: num(e.at),
      day: num(e.day),
      kind: str(e.kind) as TimelineEvent['kind'],
      groupId: str(e.groupId),
      title: str(e.title),
      actorId: str(e.actorId),
      laneId: str(e.laneId),
      ...(e.taskId ? { taskId: str(e.taskId) } : {}),
      ...(e.decisionId ? { decisionId: str(e.decisionId) } : {}),
      ...(e.status ? { status: str(e.status) } : {}),
      ...(e.detail ? { detail: str(e.detail) } : {}),
      ...(e.seq ? { seq: num(e.seq) } : {}),
      ...(e.approx ? { approx: true } : {}),
    })),
    jobs: arr(raw?.jobs).map((j) => ({
      id: str(j.id),
      agentId: str(j.agentId),
      groupId: str(j.groupId),
      label: str(j.label),
      startedAt: num(j.startedAt),
      queued: j.queued === true,
      wait: str(j.wait),
    })),
    working: arr(raw?.working).map((w) => ({
      agentId: str(w.agentId),
      groupId: str(w.groupId),
      startedAt: num(w.startedAt),
      ...(w.activity ? { activity: str(w.activity) } : {}),
      ...(w.activityAt ? { activityAt: num(w.activityAt) } : {}),
    })),
  }
}

type Working = Record<string, Record<string, WsWorking>>

// Both a late heartbeat and a fetched snapshot can outlive membership. A live group
// with no runners is authoritative, even if its snapshot still has a runner.
export function visibleWorking(
  groups: ReadonlySet<string> | ReadonlyMap<string, string>,
  live: Record<string, Record<string, number>>,
  details: Record<string, Record<string, { viaBotId?: string; activity?: string | null }>>,
  snapshot: WsWorking[],
): Working {
  const working: Working = {}
  const snap = new Map(snapshot.map((w) => [`${w.groupId}/${w.agentId}`, w]))
  for (const gid of groups.keys()) {
    for (const [agentId, startedAt] of Object.entries(live[gid] ?? {})) {
      const info = details[gid]?.[agentId]
      if (info?.viaBotId) continue
      const s = snap.get(`${gid}/${agentId}`)
      ;(working[gid] ??= {})[agentId] = { agentId, groupId: gid, startedAt, activity: info?.activity ?? s?.activity ?? null }
    }
  }
  for (const w of snapshot) {
    if (groups.has(w.groupId) && !live[w.groupId]) (working[w.groupId] ??= {})[w.agentId] = w
  }
  return working
}

/**
 * "groupId/agentId" of agents with more than one step in progress in a group. What they run there
 * cannot be pinned on one of those steps, so it is shown for the person, not for a step.
 */
export function sharedDoing(tasks: Task[]): Set<string> {
  const n = new Map<string, number>()
  for (const x of tasks) {
    if (x.status !== 'doing' || !x.assignee || parsePrefix(x.title)?.segs.length !== 3) continue
    const k = `${x.groupId}/${x.assignee.id}`
    n.set(k, (n.get(k) ?? 0) + 1)
  }
  return new Set([...n].filter(([, c]) => c > 1).map(([k]) => k))
}

/**
 * The run that belongs to a step: its assignee runs in the step's own group, and this is the only
 * step they have in progress there. Anything less certain is not shown on the step (a run in
 * another group, or one of several steps, may well be for something else).
 */
export function stepRun(step: Step, working: Working, shared: Set<string>): { activity: string } | undefined {
  const a = step.current.assignee?.id
  const g = step.current.groupId
  if (!a || step.current.status !== 'doing' || shared.has(`${g}/${a}`)) return undefined
  const w = working[g]?.[a]
  return w ? { activity: w.activity ?? '' } : undefined
}

/** What one person on an item is doing now. */
export interface PersonNow {
  agentId: string
  name: string
  run?: { groupId: string; activity: string }
  jobs: { label: string; queued: boolean; minutes: number; groupId: string }[]
}

/**
 * Who works on an item's open steps and what they are doing right now: running somewhere, and
 * their background jobs. Said of the person, not of a step: a job does not say what task it is for.
 */
export function peopleNow(item: Item, working: Working, jobs: WsJob[], now = Date.now()): PersonNow[] {
  const out: PersonNow[] = []
  const home = item.task?.groupId ?? item.steps[0]?.current.groupId
  for (const st of item.steps) {
    const who = st.current.assignee
    if (st.current.status === 'done' || !who || out.some((p) => p.agentId === who.id)) continue
    let run: WsWorking | undefined
    for (const gid of Object.keys(working).sort()) {
      const w = working[gid]?.[who.id]
      if (!w) continue
      const hit = { ...w, groupId: w.groupId || gid }
      if (!run || (hit.groupId === home && run.groupId !== home)) run = hit
    }
    const mine = jobs
      .filter((j) => j.agentId === who.id)
      .sort((a, b) => Number(a.queued) - Number(b.queued) || a.startedAt - b.startedAt)
      .map((j) => ({ label: j.label, queued: j.queued, minutes: Math.max(0, Math.floor((now - j.startedAt) / 60_000)), groupId: j.groupId }))
    if (run || mine.length) out.push({ agentId: who.id, name: who.name, ...(run ? { run: { groupId: run.groupId, activity: run.activity ?? '' } } : {}), jobs: mine })
  }
  return out
}
