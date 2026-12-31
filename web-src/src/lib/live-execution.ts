import type { Task } from './tasks.ts'

export interface WorkJob {
  id: string
  agentId: string
  groupId: string
  taskId?: string
  swarmTask?: string
  label: string
  status: 'running' | 'done' | 'failed' | 'lost'
  exitCode?: number | null
  queued?: boolean
  waitNote?: string
  startedAt: number
  endedAt?: number
  heartbeatAt?: number
  lastOutputAt?: number
  tailOutput?: string
  timeoutMin?: number
}

export interface WorkLiveTurn {
  groupId: string
  agentId: string
  startedAt: number
  activity?: string | null
  activityAt?: number | null
}

export interface MatchedExecution {
  liveTurn?: WorkLiveTurn
  jobs: WorkJob[]
}

export type JobPhase = 'queued' | 'running' | 'stalled' | 'done' | 'failed'

export const STALL_THRESHOLD_MS = 30 * 60_000

export function classifyJob(job: WorkJob, now = Date.now()): JobPhase {
  if (job.status === 'running') {
    if (job.queued) return 'queued'
    const ref = job.lastOutputAt || job.startedAt || now
    if (now - ref >= STALL_THRESHOLD_MS) return 'stalled'
    return 'running'
  }
  if (job.status === 'done') return 'done'
  return 'failed'
}

export function matchTaskExecution(
  task: Pick<Task, 'id' | 'groupId' | 'status' | 'assignee'> | undefined,
  allTasks: readonly Pick<Task, 'id' | 'groupId' | 'status' | 'assignee'>[],
  jobs: readonly WorkJob[] = [],
  working: readonly WorkLiveTurn[] = [],
): MatchedExecution {
  if (!task) return { jobs: [] }
  const agentId = task.assignee?.id
  const liveTurn =
    agentId && (task.status === 'doing' || task.status === 'blocked')
      ? working.find((w) => w.groupId === task.groupId && w.agentId === agentId)
      : undefined

  // Allow inferring a legacy unbound running job ONLY when this agent has at most 1 doing task in the group.
  const canInfer =
    !!agentId &&
    task.status === 'doing' &&
    allTasks.filter((x) => x.groupId === task.groupId && x.assignee?.id === agentId && x.status === 'doing').length === 1

  const matched = jobs.filter((j) => {
    if (j.taskId === task.id || j.swarmTask === task.id) return true
    if (canInfer && !j.taskId && !j.swarmTask && j.status === 'running' && j.groupId === task.groupId && j.agentId === agentId) {
      return true
    }
    return false
  })

  matched.sort((a, b) => {
    const ar = a.status === 'running' ? 0 : 1
    const br = b.status === 'running' ? 0 : 1
    if (ar !== br) return ar - br
    const at = a.endedAt || a.startedAt || 0
    const bt = b.endedAt || b.startedAt || 0
    return bt - at || a.id.localeCompare(b.id)
  })

  return { liveTurn, jobs: matched }
}

export function fmtDurationShort(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '<1m'
  const totalMin = Math.floor(ms / 60_000)
  if (totalMin < 1) return '<1m'
  const h = Math.floor(totalMin / 60)
  const m = totalMin % 60
  if (h >= 24) {
    const d = Math.floor(h / 24)
    return `${d}d ${h % 24}h`
  }
  if (h > 0) return m > 0 ? `${h}h ${m}m` : `${h}h`
  return `${m}m`
}

export function fmtAgeShort(ts: number | undefined, now = Date.now()): string {
  if (!ts || ts <= 0) return ''
  const diff = Math.max(0, now - ts)
  if (diff < 60_000) return `${Math.max(1, Math.floor(diff / 1000))}s`
  return fmtDurationShort(diff)
}

export function lastOutputLine(tail: string | undefined): string {
  if (!tail) return ''
  const lines = tail.split('\n').map((s) => s.trim()).filter(Boolean)
  return lines[lines.length - 1] ?? ''
}
