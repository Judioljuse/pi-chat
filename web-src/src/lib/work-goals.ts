import { decisionHeadline } from './decision-brief.ts'
import { t, tk, tp } from './t.ts'
import { idleForWeek, quietHistory, STATUS_LABEL, type Task } from './tasks.ts'
import type { Decision } from './types.ts'
import type { SwarmRun, SwarmStep } from './swarm.ts'
import { parsePrefix, parseProgress, taskBlocker } from './workstream.ts'
import { reason as stepReason } from './swarm-reason.ts'
import type { WorkJob, WorkLiveTurn } from './live-execution.ts'

export type { WorkJob, WorkLiveTurn }

export interface Workstream {
  id: string
  ownerId: string
  title: string
  summary: string
  status: 'active' | 'done' | 'archived'
  createdBy: string
  createdAt: number
  updatedAt: number
}
export type WorkPlan = Pick<
  SwarmRun,
  | 'id'
  | 'groupId'
  | 'goal'
  | 'workstreamId'
  | 'lead'
  | 'state'
  | 'parent'
  | 'steps'
  | 'heldByParent'
  | 'createdAt'
  | 'updatedAt'
  | 'origin'
  | 'sourceSeq'
> & { names: Record<string, string>; execution?: Partial<Record<'running' | 'stopping' | 'unknown' | 'ended', number>> }
export interface WorkSnapshot {
  plans: WorkPlan[]
  tasks: Task[]
  workstreams?: Workstream[]
  jobs?: WorkJob[]
  working?: WorkLiveTurn[]
  dispatch: Record<string, string>
  clipped?: boolean
  agents?: Record<string, { online: boolean; lastSeenAt: number }>
}

export interface ExternalDep {
  id: string
  title: string
  status: Task['status']
  goalId: string
}

export type GoalSection = 'attention' | 'active' | 'trouble' | 'recentClosed' | 'history'
export type GoalStructure = 'line' | 'single'
export type GoalType = 'recurring' | 'swarm' | 'normal'

export const RECENT_CLOSED_MS = 3 * 86_400_000

export function goalStructure(g: Pick<WorkGoal, 'kind' | 'line' | 'workstreamId'>): GoalStructure {
  return g.kind === 'line' || !!g.line || !!g.workstreamId ? 'line' : 'single'
}

export function goalType(g: Pick<WorkGoal, 'tasks' | 'plans'>): GoalType {
  if (g.tasks.some((x) => !!x.recurrence)) return 'recurring'
  if (g.plans.length > 0 || g.tasks.some((x) => !!x.swarmId)) return 'swarm'
  return 'normal'
}

export interface GoalBrief {
  done: string
  now: string
  blocker?: string
  next: string
}

// i18n-ignore: matching Chinese department bucket prefixes in task titles
const PERMANENT_BUCKETS = new Set(['运行保障', '研究支持', '日常运维', '工程基建', '平台开发', '常规保障', '日常维护'])

export const phaseLabels = {
  decision: tk('等你决定'),
  historical: tk('旧卡留档'),
  closedRecord: tk('已关闭'),
  watch: tk('例行值守'),
  handoff: tk('已移交'),
  deferred: tk('暂缓'),
  prior: tk('等上游'),
  access: tk('等权限'),
  evidence: tk('待补证据'),
  verify: tk('待核实'),
  blocked: tk('受阻'),
  stale: tk('待重新核对'),
  paused: tk('已暂停'),
  held: tk('未通知'),
  pending: tk('待通知'),
  queued: tk('待接单'),
  doing: tk('进行中'),
  splitting: tk('待分工'),
  delegated: tk('已向下派工'),
  returned: tk('待汇总'),
  rework: tk('退回修改'),
  approval: tk('待批准'),
  review: tk('待审核'),
  waiting: tk('等前置结果'),
  scheduled: tk('待派工'),
  recurring: tk('待下轮'),
  todo: tk('待办'),
  done: tk('已完成'),
  cancelled: tk('已取消'),
  skipped: tk('已跳过'),
}
export type Phase = keyof typeof phaseLabels
export const quiet = (p: Phase) => quietHistory(p)
export function displayStatus(task: Task) {
  const hint = task.historyHint || task.reading?.category
  return hint ? t(phaseLabels[hint]) : t(STATUS_LABEL[task.status])
}
export const attention = (p: Phase) => ['blocked', 'stale', 'held', 'access', 'evidence', 'verify'].includes(p)
export const closed = (p: Phase) => p === 'done' || p === 'closedRecord' || p === 'cancelled' || p === 'skipped'
export type WorkPart = {
  key: string
  title: string
  person: string
  personId: string
  task?: Task
  step?: SwarmStep
  plan?: WorkPlan
  child?: WorkPlan
  phase: Phase
  progress: string
  progressAt?: number
  depends: string[]
  externalDeps?: ExternalDep[]
  resolvedPrior?: string
  depth: number
  check: number
}
export type WorkGoal = {
  id: string
  title: string
  workstreamId?: string
  line?: string
  /** Optional personal label. Never used as an identifier or to clear tasks. */
  lineCaption?: string
  lead: string
  roots: WorkPlan[]
  plans: WorkPlan[]
  tasks: Task[]
  parts: WorkPart[]
  phase: Phase
  summary: string
  brief?: GoalBrief
  externalDeps?: ExternalDep[]
  legacyPaused?: boolean
  breakerPaused?: boolean
  section?: GoalSection
  check: number
  updated: number
  created: number
  inactive?: boolean
  interruption?: { since: number; count: number; item: string }
  decisions: Decision[]
  groupIds: string[]
  kind: 'line' | 'team' | 'task'
}

export function workTitle(title: string) {
  const prefix = parsePrefix(title)
  return prefix?.rest || prefix?.segs.at(-1) || title
}

function phaseOf(task?: Task, plan?: WorkPlan, step?: SwarmStep, child?: WorkPlan, notice?: string, now = Date.now()): Phase {
  if (step?.state === 'cancelled' || (!step && task?.status === 'cancelled')) return 'cancelled'
  if (step?.state === 'skipped') return 'skipped'
  if (task?.freezeReason || step?.state === 'frozen' || step?.state === 'stale') return 'stale'
  if (!step && task?.status === 'done' && task.historyHint === 'closedRecord') return 'closedRecord'
  if (step?.state === 'done' || (!step && task?.status === 'done')) return 'done'
  if (plan?.state === 'cancelled') return 'cancelled'
  if (plan?.state === 'paused' || plan?.heldByParent) return 'paused'
  if (!step && task?.recurrence && task.status === 'todo' && (task.notBefore || 0) > now) return 'recurring'
  if (!step && task?.risk === 'high' && task.deliverySeq && task.reviewedBy && task.status !== 'done' && task.status !== 'cancelled') return 'approval'
  if (!step && task?.historyHint) return task.historyHint
  if (!step && task?.status === 'blocked' && task.reading?.category) return task.reading.category
  if (step?.state === 'blocked' || task?.status === 'blocked') return 'blocked'
  if (step?.reason?.startsWith('approval')) return ['approval', 'approval_pending'].includes(step.reason) ? 'approval' : 'blocked'
  if (['quota', 'authority', 'turns', 'unavailable'].includes(step?.reason || '')) return 'blocked'
  if (step?.state === 'waiting')
    return step.needs?.some((k) => plan?.steps.some((v) => v.key === k && v.state !== 'done' && v.state !== 'skipped'))
      ? 'waiting'
      : 'scheduled'
  if (step?.state === 'ready_rework') return 'rework'
  if (
    step?.state === 'review' ||
    step?.state === 'ready_review' ||
    (!step && task?.deliverySeq && task.independentReview && !task.reviewedBy)
  )
    return 'review'
  if (step?.state === 'queued') return notice === 'held' ? 'held' : notice === 'sent' ? 'queued' : 'pending'
  if (step?.state === 'doing' && !step.deliverySeq) {
    if (child?.state === 'completed') return 'returned'
    if (child?.state === 'cancelled') return 'blocked'
    if (child?.state === 'paused') return 'paused'
    if (child) return 'delegated'
    if (step.team) return 'splitting'
  }
  if (step?.state === 'doing' || task?.status === 'doing') return task?.reviewRounds && !task.deliverySeq ? 'rework' : 'doing'
  return 'todo'
}

const priority: Phase[] = [
  'blocked',
  'access',
  'evidence',
  'verify',
  'held',
  'stale',
  'rework',
  'doing',
  'splitting',
  'review',
  'approval',
  'returned',
  'queued',
  'pending',
  'paused',
  'delegated',
  'prior',
  'waiting',
  'scheduled',
  'todo',
  'recurring',
  'deferred',
  'handoff',
  'watch',
  'historical',
  'done',
  'skipped',
  'cancelled',
]

export function partBlocker(p: WorkPart) {
  const cause = stepReason(p.step?.reason)
  // A legacy blockedBy may point to another card. Never display the id as a reason.
  const related = !p.step && p.task?.reading?.related
  if (related && related.kind === 'conflict') return related.summary || t('两处记录不一致')
  if (related && related.kind === 'checkReceipt') {
    return p.task?.reading?.blocker || t('「{item}」已标记完成，请确认是否收到了需要的结果。', { item: related.title })
  }
  if (p.resolvedPrior) return t('前置任务「{item}」已结束，请核实当前还缺什么。', { item: p.resolvedPrior })
  if (p.task?.reading?.blocker && !p.step) return p.task.reading.blocker
  const prerequisite = p.phase === 'prior' && p.depends[0]
  if (prerequisite) return t('等「{item}」的结果', { item: prerequisite })
  if (p.phase === 'verify' && p.task?.reading?.category === 'verify')
    return p.task.reading.next || p.task.reading.progress || t('现有记录无法确定原因，请核对最近的进展。')
  if (p.phase === 'verify' && p.task?.historyHint === 'verify')
    return p.task?.reading?.next || t('旧记录提到等待批准，未找到仍待答复的关联决定。请核对后续结果。')
  return (
    (cause && cause !== p.step?.reason ? cause : '') ||
    (p.child?.state === 'cancelled' ? t('下属的协作已取消，需重新安排') : '') ||
    (p.task && readableProgress(taskBlocker(p.step?.state === 'blocked' ? { ...p.task, status: 'blocked' } : p.task))) ||
    (p.phase === 'access' && t('当前没有所需的访问权限')) ||
    (p.phase === 'prior' && t('前置结果需要核实')) ||
    (p.task?.reviewRounds && p.phase === 'rework' && t('审核未通过，需核对退回意见')) ||
    (p.progress && t('未写明原因。最近记录为“{progress}”', { progress: p.progress })) ||
    t('未记录受阻原因')
  )
}

function workSummary(g: WorkGoal, now: number) {
  const open = g.parts.filter((p) => !closed(p.phase) && p.phase !== 'delegated')
  const rank = (p: WorkPart) => (quiet(p.phase) ? 2 : !p.plan && p.check <= now && idleForWeek(p.task?.updatedAt, now) ? 1 : 0)
  const focus = [...open].sort(
    (a, b) =>
      rank(a) - rank(b) ||
      priority.indexOf(a.phase) - priority.indexOf(b.phase) ||
      (b.task?.updatedAt || b.step?.progressAt || 0) - (a.task?.updatedAt || a.step?.progressAt || 0),
  )[0]
  if (g.decisions.length) {
    const d = g.decisions[0]
    return { phase: 'decision' as const, summary: decisionHeadline({ ...d, options: d.options ?? [] }) }
  }
  if (!focus) {
    if ((g.roots.length && g.roots.every((r) => r.state === 'cancelled')) || (g.parts.length && g.parts.every((p) => p.phase === 'cancelled')))
      return { phase: 'cancelled' as const, summary: t('已取消后续派工') }
    if (g.roots.some((r) => r.state === 'running')) return { phase: 'returned' as const, summary: t('等主管汇总并验收') }
    if (g.roots.some((r) => r.state === 'paused')) return { phase: 'paused' as const, summary: t('已暂停派工和验收') }
    const only = g.tasks.length === 1 && g.tasks[0]
    if (only && g.line && !g.plans.length && only.reading?.title && !only.reading.line) g.title = only.reading.title
    if (g.parts.length && g.parts.every((p) => p.phase === 'closedRecord'))
      return {
        phase: 'closedRecord' as const,
        summary: (g.tasks.length === 1 && g.tasks[0].reading?.progress) || t('原任务已关闭，未找到关联交付。'),
      }
    if (g.tasks.length > 1 && !g.plans.length && g.tasks.every((x) => x.status === 'done')) {
      const linked = g.tasks.filter((x) => x.deliverySeq).length
      return {
        phase: 'done' as const,
        summary: linked
          ? tp('共 {n} 项已结束，其中 {linked} 项有关联交付', g.tasks.length, { linked })
          : tp('共 {n} 项已结束，未找到关联交付', g.tasks.length),
      }
    }
    return {
      phase: 'done' as const,
      summary:
        (only &&
          only.reading &&
          (only.reading.delivery || only.reading.progress || (!only.deliverySeq && t('已标记完成，缺少可核实的结果。')))) ||
        (g.tasks.some((x) => x.deliverySeq) ? t('已完成，可查看交付原文') : t('已标记完成')),
    }
  }
  // Use the actual subject even when a legacy line is named after
  // a tool, an old message, a risk level or an instruction.
  if (g.line && !g.plans.length && focus.task?.reading && (g.tasks.length > 1 || !focus.task.reading.line)) {
    g.title = focus.title
  }
  const phase = focus.phase
  const same = open.filter((x) => x.phase === phase)
  const owners = [...new Set(same.map((x) => x.person).filter(Boolean))]
  const who = focus.person || focus.title
  const what = focus.title
  const why = stepReason(focus.step?.reason)
  const cause = why && why !== focus.step?.reason ? why : ''
  const counts = (p: Phase) => open.filter((x) => x.phase === p).length
  const sentence = () => {
    switch (phase) {
      case 'stale':
        return focus.task?.freezeReason || t('交付依据有变化，等 {who} 重新核对', { who })
      case 'held':
        return t('未能通知 {who}，还没有接单确认', { who })
      case 'watch':
        return focus.task?.reading?.progress || t('按计划巡检，最近一次记录不代表当前状态')
      case 'deferred':
        return focus.task?.reading?.next || t('记录要求暂缓，等待重新安排')
      case 'handoff':
        return focus.task?.reading?.progress || t('工作已转交，结果以接手方的记录为准')
      case 'historical':
        return focus.task?.reading?.progress || t('原安排已停止，记录保留备查')
      case 'access':
      case 'evidence':
      case 'verify':
      case 'prior':
      case 'blocked': {
        const reason = partBlocker(focus)
        const subject = [focus.person, what !== g.title && what].filter(Boolean).join(' · ')
        const detail = subject ? t('{item}，{reason}', { item: subject, reason }) : reason
        return same.length > 1 ? tp('{n} 项受阻。{detail}', same.length, { detail }) : detail
      }
      case 'doing': {
        const status = focus.progress
          ? focus.person
            ? t('{who} · {progress}', { who, progress: focus.progress })
            : focus.progress
          : focus.step && focus.person
            ? t('{who} 已接手「{what}」，还没有进度说明', { who, what })
            : t('「{what}」已标为进行中，尚无进度说明', { what })
        if (same.length > 1) return t('{doing} 项进行中，{status}', { doing: same.length, status })
        if (counts('queued')) return t('{status}，另有 {n} 项待接单', { status, n: counts('queued') })
        return status
      }
      case 'pending':
        return t('等待通知 {who}，尚未接单', { who })
      case 'queued':
        if (!owners.length || owners.length > 3) return t('已派出 {n} 项，执行人尚未确认接单', { n: same.length })
        return t('已派给{names}，等待接单', { names: owners.join(t('、')) })
      case 'review':
        if (!focus.step && focus.task?.reading?.next) return focus.task.reading.next
        return focus.person ? t('已提交「{what}」，等 {who} 审核', { what, who }) : t('已提交，等独立审核')
      case 'approval':
        return t('「{what}」还在等批准', { what })
      case 'splitting':
        return t('{who} 已接单，等待安排下属', { who })
      case 'returned':
        return t('下属已交付，等 {who} 汇总', { who })
      case 'rework':
        if (focus.task?.status === 'blocked') return partBlocker(focus)
        return t('「{what}」被退回，等 {who} 修改', { what, who })
      case 'paused':
        return t('已暂停派工和验收')
      case 'waiting':
        return focus.depends.length
          ? t('等「{item}」完成后再做「{what}」', { item: focus.depends[0], what })
          : t('等前置任务完成')
      case 'scheduled':
        return cause ? t('「{what}」还没派出，{cause}', { what, cause }) : t('「{what}」还没派出', { what })
      case 'recurring': {
        const next = focus.task?.notBefore || 0
        const cc = focus.task?.cycleCount || 0
        const when = next > now ? new Date(next).toLocaleString(undefined, { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }) : ''
        if (when && cc > 0) return tp('已完成 {n} 轮，下次 {time} 自动执行', cc, { time: when })
        if (when) return t('等待下次执行（{time}）', { time: when })
        return t('等待下次执行')
      }
      default:
        return (
          focus.progress ||
          focus.task?.reading?.description ||
          (focus.person ? t('{who} 负责，尚未开始', { who }) : t('还没有负责人'))
        )
    }
  }
  return {
    phase,
    summary: sentence(),
    interruption:
      phase === 'blocked' || (focus.task?.status === 'blocked' && !quiet(phase))
        ? { since: focus.task?.blockedAt || 0, count: same.length, item: what }
        : undefined,
  }
}

// Never remove a qualifier such as “未通过” or a time like 12:30. Old
// progress reports sometimes start with internal references only. Keep
// those on the task itself and prefer a factual status in the overview.
export function readableProgress(raw: string): string {
  const original = raw.trim()
  if (!original) return ''
  const parsed = parseProgress(original)
  const text = parsed.label || parsed.health === 'blocked' || parsed.health === 'risk' ? original : parsed.text
  const clean = text
    .replace(/^(?:(?:`?(?:sw|tsk|tk|job|t|msg|d)_[a-z0-9]{10,}`?|#\d+)\s*[·|,，:]?\s*)+/i, '')
    .replace(/^\s*(?:[-*]\s+|#{1,6} )/, '')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .trim()
  if (/^[{\[]\s*"[\w-]+"\s*[:,]/.test(clean) || /^(?:(?:[a-z_]+)=[^\s]+\s*){2,}$/i.test(clean)) return ''
  return clean
}

// Connect a card to its plan exactly once. Only a valid same-group prefix
// or an explicit plan / parent link can merge goals. Never use similar names,
// timestamps, a shared person or a source message as evidence of identity.
export function buildGoals(data: WorkSnapshot, decisions: Decision[] = [], now = Date.now(), forMessages = false): WorkGoal[] {
  const tasks = new Map(data.tasks.map((x) => [x.id, x]))
  const plans = new Map(data.plans.map((x) => [x.id, x]))
  const wsMap = new Map((data.workstreams ?? []).map((w) => [w.id, w]))
  const parents = new Map<string, string>()
  function find(key: string) {
    let root = key
    while (parents.has(root)) root = parents.get(root)!
    if (key !== root) parents.set(key, root)
    return root
  }
  function link(a: string, b: string) {
    const left = find(a),
      right = find(b)
    if (left !== right) parents.set(left, right)
  }
  const lines = new Map<string, string>()
  // A standalone [tag] without a child in this group is not a workstream.
  const parentsWithChildren = new Set<string>()
  for (const x of tasks.values()) {
    const segments = parsePrefix(x.title)?.segs
    if (!segments) continue
    lines.set(x.id, segments[0])
    if (segments.length > 1) parentsWithChildren.add(JSON.stringify([x.groupId, segments[0]]))
  }
  for (const x of tasks.values()) {
    const line = lines.get(x.id)
    if (line && PERMANENT_BUCKETS.has(line)) {
      lines.delete(x.id)
    } else if (line && x.title.startsWith('[') && !parentsWithChildren.has(JSON.stringify([x.groupId, line]))) {
      lines.delete(x.id)
    } else if (line) {
      // Two commands about the same workstream can have different outcomes.
      // Only explicit plan links carry progress across commands in chat.
      if (!forMessages) link(x.id, JSON.stringify([x.groupId, line]))
    }
    if (x.workstreamId) link(x.id, 'ws:' + x.workstreamId)
    if (x.swarmId && plans.get(x.swarmId)?.groupId === x.groupId) link(x.id, x.swarmId)
    if (x.parentTaskId && tasks.has(x.parentTaskId)) link(x.id, x.parentTaskId)
    if (x.reviewOf && tasks.has(x.reviewOf)) link(x.id, x.reviewOf)
    if (x.reworkOf && tasks.has(x.reworkOf)) link(x.id, x.reworkOf)
  }
  const childIDs = new Set<string>()
  for (const p of plans.values()) {
    if (p.workstreamId) link(p.id, 'ws:' + p.workstreamId)
    for (const step of p.steps) {
      const task = tasks.get(step.taskId || '')
      if (task?.groupId === p.groupId && (!task.swarmId || task.swarmId === p.id)) link(task.id, p.id)
      const cids = [...new Set([...(step.children ?? []), ...(step.child ? [step.child] : [])])]
      for (const cid of cids) {
        const child = plans.get(cid)
        if (
          child?.parent?.id === p.id &&
          child.parent.groupId === p.groupId &&
          child.parent.step === step.key &&
          child.parent.taskId === step.taskId &&
          child.lead === step.worker
        ) {
          link(child.id, p.id)
          childIDs.add(child.id)
        }
      }
    }
  }
  const groups = new Map<string, WorkGoal>()
  function group(id: string) {
    const key = find(id)
    let g = groups.get(key)
    if (!g) {
      g = {
        id,
        title: '',
        lead: '',
        phase: 'todo',
        kind: 'task',
        summary: '',
        tasks: [],
        parts: [],
        plans: [],
        roots: [],
        groupIds: [],
        decisions: [],
        check: 0,
        updated: 0,
        created: 0,
      }
      groups.set(key, g)
    }
    return g
  }
  for (const x of tasks.values()) group(x.id).tasks.push(x)
  for (const p of plans.values()) {
    const g = group(p.id)
    g.plans.push(p)
    if (!childIDs.has(p.id)) g.roots.push(p)
  }
  for (const d of decisions)
    if (d.status === 'open' && d.taskId && tasks.get(d.taskId)?.groupId === d.groupId) group(d.taskId).decisions.push(d)
  for (const g of groups.values()) {
    const seen = new Set<string>()
    const visited = new Set<string>()
    const add = (depth: number, task?: Task, plan?: WorkPlan, step?: SwarmStep) => {
      if (task && seen.has(task.id)) return
      if (task) seen.add(task.id)
      const child = step?.child && childIDs.has(step.child) ? plans.get(step.child) : undefined
      let phase = phaseOf(task, plan, step, child, data.dispatch[step?.taskId || task?.id || ''], now)
      const reviewing = phase === 'review'
      const personId = reviewing ? step?.reviewer || task?.reviewerId || '' : step?.worker || task?.assignee?.id || ''
      const person = plan?.names[personId] || (!reviewing && task?.assignee?.name) || ''
      const depends = step
        ? (step.needs || []).flatMap((key) => {
            const prior = plan?.steps.find((x) => x.key === key)
            return prior && prior.state !== 'done' && prior.state !== 'skipped'
              ? [tasks.get(prior.taskId || '')?.reading?.title || workTitle(prior.title)]
              : []
          })
        : (task?.dependsOn || []).flatMap((id) => {
            const prior = tasks.get(id)
            return prior && prior.status !== 'done' && prior.groupId === task?.groupId
              ? [prior.reading?.title || workTitle(prior.title)]
              : []
          })
      let resolvedPrior: string | undefined
      if (!step && phase === 'prior' && task?.blockedBy) {
        const parent = tasks.get(task.blockedBy)
        const name =
          parent?.groupId === task.groupId && parent.status !== 'done' ? parent.reading?.title || workTitle(parent.title) : ''
        if (name && !depends.includes(name)) depends.unshift(name)
        if (parent?.groupId === task.groupId && parent.status === 'done' && !depends.length) {
          phase = 'verify'
          resolvedPrior = parent.reading?.title || workTitle(parent.title)
        }
      }
      const taskHasNewerProgress = !!task?.progress && (task.progressAt || 0) > (task.summaryAt || 0)
      const freshTaskText = taskHasNewerProgress ? task!.progress : task?.summary || task?.progress || ''
      const progress = readableProgress(
        step?.progress && (step.progressAt || 0) >= (task?.progressAt || 0) && step.progress !== task?.progress
          ? step.progress
          : taskHasNewerProgress
            ? freshTaskText
            : task?.reading?.progress || freshTaskText,
      )
      const progressAt =
        step?.progress && (step.progressAt || 0) >= (task?.progressAt || 0)
          ? step.progressAt || 0
          : taskHasNewerProgress
            ? task?.progressAt || 0
            : Math.max(task?.progressAt || 0, task?.summaryAt || 0)
      const check = step?.due || task?.nextCheckAt || 0
      if (!closed(phase) && phase !== 'paused' && phase !== 'delegated' && check > now && (!g.check || check < g.check))
        g.check = check
      g.parts.push({
        key: task?.id || plan!.id + '/' + step!.key,
        depth,
        step,
        task,
        plan,
        child,
        phase: phase === 'todo' && depends.length ? 'waiting' : phase,
        title: task?.reading?.title || workTitle(task?.title || step!.title),
        person,
        personId,
        depends,
        resolvedPrior,
        progress,
        progressAt,
        check,
      })
      if (child) visit(child, depth + 1)
    }
    function visit(plan: WorkPlan, depth: number) {
      if (visited.has(plan.id)) return
      visited.add(plan.id)
      for (const step of plan.steps) {
        const card = tasks.get(step.taskId || '')
        add(depth, card?.groupId === plan.groupId && (!card.swarmId || card.swarmId === plan.id) ? card : undefined, plan, step)
      }
    }
    for (const p of [...g.roots, ...g.plans]) visit(p, 0)
    for (const task of g.tasks) add(0, task)
    // Anchor on the original card, never the most recently updated sibling.
    // List sorting may change when people report, but the detail should stay put.
    const byAge = [...g.tasks].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id))
    const first = byAge.find((x) => parsePrefix(x.title)?.segs.length === 1) || byAge[0]
    g.roots.sort((a, b) => Number(b.state === 'running') - Number(a.state === 'running') || a.id.localeCompare(b.id))
    const primary = g.roots[0]
    g.line = byAge.map((x) => lines.get(x.id)).find(Boolean)
    const wsId =
      g.tasks.find((x) => !!x.workstreamId)?.workstreamId || g.plans.find((p) => !!p.workstreamId)?.workstreamId || ''
    const wsObj = wsId ? wsMap.get(wsId) : undefined
    if (wsId) g.workstreamId = wsId
    g.id = wsId || (g.line && first ? first.id : primary?.id || first?.id || g.id)
    g.kind = wsId || g.line ? 'line' : primary ? 'team' : 'task'
    const lineTitle = g.line && byAge.find((x) => lines.get(x.id) === g.line && x.reading?.line)?.reading?.line
    g.lineCaption = wsObj?.title || (g.line && (lineTitle || (g.tasks.length === 1 && first?.reading?.topic) || g.line))
    g.title =
      wsObj?.title ||
      (forMessages && !primary && first ? first.reading?.title || workTitle(first.title) : undefined) ||
      lineTitle ||
      g.line ||
      primary?.goal ||
      first?.reading?.title ||
      first?.title ||
      ''
    const samePerson = first?.assignee && g.tasks.every((x) => x.assignee?.id === first.assignee?.id)
    g.lead =
      primary && g.roots.every((x) => x.lead === primary.lead)
        ? primary.names[primary.lead] || ''
        : samePerson
          ? first.assignee?.name || ''
          : ''
    const starts = [...g.tasks.map((x) => x.createdAt), ...g.plans.map((p) => p.createdAt)].filter((x) => x > 0)
    g.created = starts.length ? Math.min(...starts) : 0
    g.updated = Math.max(0, ...g.tasks.map((x) => x.lastActiveAt || x.updatedAt), ...g.plans.map((x) => x.updatedAt))
    g.groupIds = [
      ...new Set([...g.tasks.map((x) => x.groupId), ...g.plans.flatMap((p) => (p.origin ? [p.groupId, p.origin] : [p.groupId]))]),
    ]
    // A comment on a closed or reassigned sibling does not make an
    // unrelated, long-idle blocker recent. The detail retains every time.
    if (!g.plans.length && !g.decisions.length) {
      const open = g.parts.filter((p) => !quiet(p.phase) && !closed(p.phase))
      if (open.length) g.updated = Math.max(...open.map((p) => p.task?.lastActiveAt || p.task?.updatedAt || 0))
      if (g.parts.length > 1) {
        const rank = (p: WorkPart) =>
          closed(p.phase) ? 3 : quiet(p.phase) ? 2 : p.check <= now && idleForWeek(p.task?.lastActiveAt || p.task?.updatedAt, now) ? 1 : 0
        g.parts.sort((a, b) => rank(a) - rank(b))
      }
    }
    Object.assign(g, workSummary(g, now))
    const hasRunning = g.tasks.some((x) => x.hasRunningJob) || g.plans.some((p) => p.execution?.running || p.execution?.stopping || p.execution?.unknown)
    const hasFuture = g.tasks.some((x) => !closed(phaseOf(x, undefined, undefined, undefined, undefined, now)) && (x.notBefore || 0) > now)
    g.legacyPaused = g.tasks.length > 0 && g.tasks.every((x) => closed(phaseOf(x, undefined, undefined, undefined, undefined, now)) || x.dispatchState === 'legacy_paused') && g.tasks.some((x) => !closed(phaseOf(x, undefined, undefined, undefined, undefined, now)) && x.dispatchState === 'legacy_paused')
    g.breakerPaused = g.tasks.some((x) => !closed(phaseOf(x, undefined, undefined, undefined, undefined, now)) && x.dispatchState === 'escalated')
    // Age changes display order only. An outstanding decision, future start or running job stays prominent.
    g.inactive = !!(
      idleForWeek(g.updated, now) &&
      !g.decisions.length &&
      !closed(g.phase) &&
      !g.check &&
      !hasRunning &&
      !hasFuture
    )
    const doneParts = g.parts.filter((p) => closed(p.phase)).length
    const openParts = g.parts.filter((p) => !closed(p.phase))
    const firstOpen = openParts[0]
    g.brief = {
      done: doneParts > 0 ? tp('已完成 {n} 项', doneParts) : t('尚未产出交付'),
      now: g.summary,
      ...(g.interruption && firstOpen ? { blocker: partBlocker(firstOpen) } : {}),
      next:
        g.decisions.length > 0
          ? t('等你决定后继续推进')
          : g.breakerPaused
            ? t('自动调度已暂停，请确认改派或恢复')
            : g.legacyPaused
              ? t('历史遗留任务，可一键清理或恢复调度')
              : g.phase === 'recurring'
                ? g.summary
                : closed(g.phase)
                ? t('无需进一步操作')
                : firstOpen?.task?.reading?.next || (firstOpen?.person ? t('由 {who} 继续推进', { who: firstOpen.person }) : t('等待分配负责人')),
    }
    const closedAt = Math.max(0, ...g.tasks.map((x) => x.doneAt || x.updatedAt), g.updated)
    const isRecentClosed = closed(g.phase) && closedAt > 0 && now - closedAt <= RECENT_CLOSED_MS
    g.section =
      g.phase === 'decision' || g.phase === 'stale' || g.breakerPaused
        ? 'attention'
        : isRecentClosed
          ? 'recentClosed'
          : closed(g.phase) || g.inactive || quiet(g.phase) || g.legacyPaused
            ? 'history'
            : attention(g.phase)
              ? 'trouble'
              : 'active'
  }
  // Map every task to its final goal id so cross-goal dependsOn become clickable externalDeps tags.
  const taskGoal = new Map<string, string>()
  for (const g of groups.values()) for (const x of g.tasks) taskGoal.set(x.id, g.id)
  for (const g of groups.values()) {
    const extMap = new Map<string, ExternalDep>()
    for (const p of g.parts) {
      if (!p.task?.dependsOn?.length) continue
      const partExt: ExternalDep[] = []
      for (const depId of p.task.dependsOn) {
        const gid = taskGoal.get(depId)
        if (!gid || gid === g.id) continue
        const dep = tasks.get(depId)
        if (!dep) continue
        const ed: ExternalDep = { id: dep.id, title: dep.reading?.title || workTitle(dep.title), status: dep.status, goalId: gid }
        partExt.push(ed)
        extMap.set(ed.id, ed)
      }
      if (partExt.length) p.externalDeps = partExt
    }
    if (extMap.size) g.externalDeps = [...extMap.values()]
  }
  return [...groups.values()].sort((a, b) => goalRank(a) - goalRank(b) || b.updated - a.updated || a.id.localeCompare(b.id))
}

// Count only explicit runner states. No assumption about untracked work
// or about undoing an operation after a process has exited.
export function executionSummary(plans: WorkPlan[]) {
  const counts = { running: 0, stopping: 0, unknown: 0, ended: 0 }
  for (const p of plans) {
    for (const key of ['running', 'stopping', 'unknown', 'ended'] as const) counts[key] += p.execution?.[key] || 0
  }
  return [
    counts.running && tp('有 {n} 项外部作业仍记录为运行中。', counts.running),
    counts.stopping && tp('已请求停止 {n} 项，正在等退出回执。', counts.stopping),
    counts.unknown && tp('有 {n} 项未收到退出回执，是否停止仍待核实。', counts.unknown),
    counts.ended && tp('已收到 {n} 项作业的结束回执。', counts.ended),
  ]
    .filter(Boolean)
    .join(' ')
}

export function goalRank(g: WorkGoal) {
  return g.phase === 'decision'
    ? 0
    : quiet(g.phase)
      ? 5
      : g.inactive
        ? 4
        : attention(g.phase)
          ? 1
          : closed(g.phase)
            ? 6
            : g.phase === 'recurring'
              ? 3.5
              : g.kind === 'task'
              ? 3
              : 2
}

export function anchored(g: WorkGoal, id: string) {
  return g.id === id || g.tasks.some((x) => x.id === id) || g.plans.some((x) => x.id === id)
}

export const goalPath = (id: string) => '#/tasks/goal/' + encodeURIComponent(id)
export const planPath = (id: string) => '#/tasks/swarm/' + encodeURIComponent(id)
export const sourcePath = (gid: string, seq: number) => '#/g/' + encodeURIComponent(gid) + '?seq=' + seq
