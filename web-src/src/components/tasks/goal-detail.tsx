import { lazy, Suspense, useEffect, useMemo, useState } from 'react'
import {
  ArrowUpRight,
  Check,
  ChevronDown,
  ChevronRight,
  Clock3,
  CornerDownRight,
  GitFork,
  Link2,
  LoaderCircle,
  Network,
  Play,
  Repeat,
  TriangleAlert,
} from 'lucide-react'
import { api, errorText } from '@/lib/api'
import { fail, notify } from '@/lib/store'
import { isOpen } from '@/lib/tasks'
import { ClearLine } from './task-clear'
import { BlockTime } from './block-time'
import { fmtDateTime, fmtTime } from '@/lib/format'
import { t, tp } from '@/lib/t'
import { cn } from '@/lib/utils'
import type { TaskRenderer } from './task-row'
import { normalizeTimeline, type TimelineData } from '@/lib/timeline'
import { eventLabel, eventText, parsePrefix } from '@/lib/workstream'
import {
  attention,
  closed,
  quiet,
  executionSummary,
  goalPath,
  goalStructure,
  goalType,
  phaseLabels,
  partBlocker,
  planPath,
  sourcePath,
  workTitle,
  type GoalType,
  type Phase,
  type WorkGoal,
  type WorkJob,
  type WorkLiveTurn,
  type WorkPart,
  type Workstream,
} from '@/lib/work-goals'
import { matchTaskExecution } from '@/lib/live-execution'
import { LiveExecutionStrip } from './live-execution'
import { reason } from '@/lib/swarm-reason'
import { AttachWorkstreamButton } from './workstream-dialog'
import {
  DeliverableInlineBar,
  DeliverablePreviewModal,
  DeliverablesPanel,
  mergeDeliverables,
  useTaskDeliverables,
  type TaskDeliverable,
} from './task-deliverables'
import { WorkstreamFlow } from './workstream-flow'
import { RecurringCycles } from './recurring-cycles'

const SwarmView = lazy(() => import('@/components/swarm/swarm-view').then((m) => ({ default: m.SwarmView })))

export function PhaseTag({ phase }: { phase: Phase }) {
  return (
    <span
      className={cn(
        'inline-flex max-w-full shrink-0 items-center gap-1.5 rounded-md px-2 py-0.5 text-[12px] font-medium leading-4',
        attention(phase) || phase === 'decision'
          ? 'bg-warning/10 text-mention-me'
          : phase === 'done'
            ? 'bg-success/10 text-success'
            : ['doing', 'delegated', 'review', 'rework'].includes(phase)
              ? 'bg-tag text-brand'
              : 'bg-muted text-muted-foreground',
      )}
    >
      <span className="size-1.5 shrink-0 rounded-full bg-current" />
      {t(phaseLabels[phase])}
    </span>
  )
}

export function kindLabel(g: WorkGoal) {
  return goalStructure(g) === 'line' ? t('主线') : t('独立任务')
}

export function StructBadge({ goal }: { goal: WorkGoal }) {
  const isLine = goalStructure(goal) === 'line'
  const count = goal.parts.length
  return (
    <span
      className={cn(
        'inline-flex shrink-0 items-center gap-1 rounded-sm px-1.5 py-0.5 text-[12px] font-medium leading-4 whitespace-nowrap',
        isLine ? 'bg-muted text-foreground' : 'border border-border text-muted-foreground',
      )}
    >
      {isLine && <GitFork className="size-3 shrink-0" />}
      {isLine ? (count > 1 ? t('主线 · {n} 项', { n: count }) : t('主线')) : t('独立任务')}
    </span>
  )
}

export function TypeBadge({ type }: { type: GoalType }) {
  if (type === 'recurring') {
    return (
      <span className="inline-flex shrink-0 items-center gap-1 rounded-sm bg-brand-light px-1.5 py-0.5 text-[12px] font-medium leading-4 whitespace-nowrap text-brand">
        <Repeat className="size-3 shrink-0" />
        {t('周期')}
      </span>
    )
  }
  if (type === 'swarm') {
    return (
      <span className="inline-flex shrink-0 items-center gap-1 rounded-sm bg-agent-light px-1.5 py-0.5 text-[12px] font-medium leading-4 whitespace-nowrap text-agent">
        <Network className="size-3 shrink-0" />
        {t('Swarm')}
      </span>
    )
  }
  return (
    <span className="inline-flex shrink-0 items-center rounded-sm bg-muted px-1.5 py-0.5 text-[12px] font-medium leading-4 whitespace-nowrap text-body">
      {t('普通')}
    </span>
  )
}
const link = 'inline-flex max-w-full items-center gap-1 font-medium text-brand hover:underline'
const muted = 'text-[12px] leading-5 text-muted-foreground'

function Part({ part, goal, render }: { part: WorkPart; goal: string; render: TaskRenderer }) {
  const { phase, step, task, child, person, depends, depth } = part
  const cause = step?.reason && reason(step.reason)
  const text =
    task?.freezeReason ||
    ((phase === 'blocked' || (task?.status === 'blocked' && !quiet(phase))) && partBlocker(part)) ||
    (depends.length ? t('等待 {items}', { items: depends.join(t('、')) }) : '') ||
    (cause && cause !== step?.reason && cause !== t(phaseLabels[phase]) ? cause : '') ||
    (['delegated', 'queued', 'pending', 'held', 'paused', 'cancelled', 'skipped'].includes(phase) ? '' : part.progress)
  const subtitle = [person || (step ? t('成员信息不可用') : t('未分配')), text && text !== part.title ? text : '']
    .filter(Boolean)
    .join(' · ')
  const prefix = task && !task.reading && parsePrefix(task.title)?.segs.slice(1).join(' · ')
  const Icon = child ? GitFork : attention(phase) ? TriangleAlert : phase === 'done' ? Check : phase === 'waiting' ? Clock3 : null
  return (
    <div className="relative" style={{ marginInlineStart: depth ? `min(${Math.min(depth, 3) * 18}px,10%)` : 0 }}>
      {depth > 0 && <CornerDownRight className="absolute top-4 -left-[17px] size-3.5 text-muted-foreground/60" />}
      <details className="group/part rounded-card border border-border bg-card open:shadow-hairline">
        <summary className="flex min-h-16 cursor-pointer list-none items-center gap-2 rounded-card px-3 py-2.5 hover:bg-accent/40 [&::-webkit-details-marker]:hidden">
          {Icon ? (
            <Icon className="hidden size-4 shrink-0 text-brand @min-[420px]:block" />
          ) : (
            <span className="hidden size-3.5 shrink-0 rounded-full border border-border @min-[420px]:block" />
          )}
          <span className="min-w-0 flex-1">
            <span className="block text-sm font-medium">
              {prefix && prefix !== part.title && <span className="mr-1.5 text-xs text-muted-foreground">{prefix}</span>}
              {part.title}
            </span>
            <span className={cn('mt-0.5 block group-not-open/part:line-clamp-2', muted)}>{subtitle}</span>
            {(phase === 'blocked' || (task?.status === 'blocked' && !quiet(phase))) && (
              <BlockTime since={task?.blockedAt} exact />
            )}
          </span>
          <PhaseTag phase={phase} />
          <ChevronDown className="size-3.5 shrink-0 text-muted-foreground group-open/part:rotate-180" />
        </summary>
        <div className="space-y-1.5 border-t border-border p-2 text-[13px]">
          {child && (
            <a className={cn(link, 'px-2')} href={planPath(child.id)}>
              {child.goal} <ArrowUpRight className="size-3.5" />
            </a>
          )}
          {part.plan && !child && !task && (
            <a className={cn(link, 'px-2')} href={planPath(part.plan.id)}>
              {t('协作详情')} <ArrowUpRight className="size-3.5" />
            </a>
          )}
          {task ? (
            <ul>{render(task, { text, personId: part.personId, goal })}</ul>
          ) : (
            <p className={cn(muted, 'px-2')}>
              {phase === 'scheduled' || phase === 'waiting' ? t('还没派出，暂不计入任务清单。') : t('暂无可查看的任务卡。')}
            </p>
          )}
        </div>
      </details>
    </div>
  )
}

function Records({ goal }: { goal: WorkGoal }) {
  const [data, setData] = useState<TimelineData>()
  const [error, setError] = useState('')
  const singleGroup = goal.groupIds.length === 1 ? goal.groupIds[0] : ''
  useEffect(() => {
    const controller = new AbortController()
    api<Record<string, unknown>>(
      'GET',
      '/timeline?days=30' + (singleGroup ? '&groupId=' + encodeURIComponent(singleGroup) : ''),
      undefined,
      { signal: controller.signal },
    ).then(
      (r) => {
        if (!controller.signal.aborted) {
          setData(normalizeTimeline(r))
          setError('')
        }
      },
      (e) => {
        if (!controller.signal.aborted) setError(errorText(e))
      },
    )
    return () => controller.abort()
  }, [goal.id, goal.updated, singleGroup])
  if (error) return <p className={muted}>{error}</p>
  if (!data) return <p className={muted}>{t('加载中')}</p>
  const tasks = new Map(goal.tasks.map((x) => [x.id, x]))
  const events = data.events.filter((e) => e.taskId && tasks.get(e.taskId)?.groupId === e.groupId).sort((a, b) => b.at - a.at)
  return (
    <section className="divide-y divide-border">
      <p className={cn('pb-3', muted)}>{events.length ? t('近 30 天的任务记录') : t('近 30 天没有可查看的记录。')}</p>
      {events.map((e, i) => {
        const title = workTitle(e.title)
        const detail = ['rejected', 'progress', 'answered'].includes(e.kind) && e.detail && eventText(e)
        return (
          <div key={i} className="space-y-1 py-3 text-[13px]">
            <div className="flex flex-wrap gap-x-2">
              <span className="font-medium">
                {data.people[e.actorId]?.name} · {eventLabel(e)}
              </span>
              <span className={cn(muted, 'ml-auto')}>{fmtTime(e.at)}</span>
            </div>
            <p>{title}</p>
            {detail && detail !== title && <p className="text-body">{detail}</p>}
            {!!e.seq && (
              <a className={link} href={sourcePath(e.groupId, e.seq)}>
                {t('查看原文')} #{e.seq}
              </a>
            )}
          </div>
        )
      })}
    </section>
  )
}

export function GoalDetail({
  goal: g,
  workstreams = [],
  jobs: allJobs = [],
  working = [],
  allTasks = [],
  render,
  onReload = () => {},
  onJump = () => {},
}: {
  goal: WorkGoal
  workstreams?: Workstream[]
  jobs?: WorkJob[]
  working?: WorkLiveTurn[]
  allTasks?: import('@/lib/tasks').Task[]
  render: TaskRenderer
  onReload?: () => void
  onJump?: (gid: string, seq: number) => void
}) {
  const isLine = goalStructure(g) === 'line'
  const gType = goalType(g)
  const primary = g.roots[0]
  const showSwarmTab = !__PICHAT_DEMO__ && !!primary
  const showCyclesTab = gType === 'recurring' && g.tasks.some((x) => !!x.recurrence)
  const recurringTask = g.tasks.find((x) => !!x.recurrence)
  const defaultTab = !isLine && showCyclesTab ? 'cycles' : 'parts'
  const [tab, select] = useState(defaultTab)
  const [preview, setPreview] = useState<TaskDeliverable | null>(null)
  const [resuming, setResuming] = useState(false)
  const [cycleBusy, setCycleBusy] = useState(false)
  const taskIds = useMemo(() => g.tasks.map((x) => x.id), [g.tasks])
  const { map: delivMap } = useTaskDeliverables(taskIds, g.updated)
  const allDeliverables = useMemo(() => mergeDeliverables(delivMap, taskIds), [delivMap, taskIds])
  useEffect(() => {
    select(defaultTab)
  }, [g.id, defaultTab])
  const pausedTasks = g.tasks.filter((x) => isOpen(x) && (x.dispatchState === 'legacy_paused' || x.dispatchState === 'escalated'))
  const handleResume = async () => {
    if (!pausedTasks.length || resuming) return
    setResuming(true)
    try {
      for (const task of pausedTasks) await api('POST', `/tasks/${encodeURIComponent(task.id)}/resume-dispatch`, {})
      notify(t('自动调度已恢复'))
      onReload()
    } catch (e) {
      fail(e)
    } finally {
      setResuming(false)
    }
  }
  const runCycleNow = async (taskId: string) => {
    if (cycleBusy) return
    setCycleBusy(true)
    try {
      await api('PATCH', `/tasks/${encodeURIComponent(taskId)}`, { notBefore: 0 })
      notify(t('已唤醒本轮执行'))
      onReload()
    } catch (e) {
      fail(e)
    } finally {
      setCycleBusy(false)
    }
  }
  const clearRecurrence = async (taskId: string) => {
    if (cycleBusy) return
    setCycleBusy(true)
    try {
      await api('PATCH', `/tasks/${encodeURIComponent(taskId)}`, { recurrence: '' })
      notify(t('已取消周期安排'))
      onReload()
    } catch (e) {
      fail(e)
    } finally {
      setCycleBusy(false)
    }
  }
  const jobs = executionSummary(g.plans)
  const lineTask = g.line && g.tasks.find((x) => parsePrefix(x.title)?.segs[0] === g.line)
  const single = g.parts.length === 1 && !g.plans.length
  const focusTask = g.parts.find((p) => p.task && !closed(p.phase))?.task || g.tasks[0]
  const focusReading = focusTask?.reading
  const focusExec = useMemo(
    () => matchTaskExecution(focusTask, allTasks.length ? allTasks : g.tasks, allJobs, working),
    [focusTask, allTasks, g.tasks, allJobs, working],
  )
  const focusHasNewerProgress = !!focusTask?.progress && (focusTask.progressAt || 0) > (focusTask.summaryAt || 0)
  const focusBackground = focusReading?.background || (!focusReading ? focusTask?.goal : '')
  const focusNext = !closed(g.phase) ? focusReading?.next : ''
  const focusPlainSummary = focusHasNewerProgress
    ? focusTask!.progress
    : !focusReading && focusTask?.summary && focusTask.summary !== g.summary
      ? focusTask.summary
      : ''
  // A one-task line can still have two different names, e.g. "Weekly
  // report" and "Check last week's expenses". Keep the action visible.
  const inline = single && (!g.line || g.title === g.parts[0].title)
  const Icon = attention(g.phase) || g.phase === 'decision' ? TriangleAlert : g.phase === 'done' ? Check : Clock3
  const source =
    primary?.origin && primary.sourceSeq
      ? sourcePath(primary.origin, primary.sourceSeq)
      : single && g.tasks[0].origin
        ? sourcePath(g.tasks[0].origin.groupId, g.tasks[0].origin.seq)
        : single && g.tasks[0].sourceSeq
          ? sourcePath(g.tasks[0].groupId, g.tasks[0].sourceSeq)
          : ''
  return (
    <article
      data-goal={g.id}
      className="@container mx-auto w-full max-w-4xl space-y-5 p-4 text-[13px] leading-relaxed [overflow-wrap:anywhere] sm:p-6 lg:p-8"
    >
      <div>
        <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <StructBadge goal={g} />
            <TypeBadge type={gType} />
            {g.lineCaption && g.lineCaption !== g.title && (
              <span className={cn(muted, 'truncate')}>{g.lineCaption}</span>
            )}
          </div>
          <div className="flex items-center gap-2">
            {!__PICHAT_DEMO__ && <AttachWorkstreamButton goal={g} workstreams={workstreams} onDone={onReload} />}
            {g.line && lineTask && <ClearLine line={g.line} groupId={lineTask.groupId} groupName={lineTask.groupName} />}
            <PhaseTag phase={g.phase} />
          </div>
        </div>
        <h2 className="text-[21px] leading-snug font-semibold tracking-tight @min-[460px]:text-[24px]">{g.title}</h2>
        <div className={cn(muted, 'mt-3 flex flex-wrap items-center gap-x-3 gap-y-1')}>
          {g.lead && <span>{t('{name} 负责', { name: g.lead })}</span>}
          {!!g.created && <span>{t('{time} 创建', { time: fmtDateTime(g.created) })}</span>}
          {!!g.updated && <span>{t('{time} 更新', { time: fmtDateTime(g.updated) })}</span>}
          {source && (
            <a className={link} href={source}>
              {t('原始指令')}
            </a>
          )}
          {primary && g.roots.length === 1 && (
            <a className={cn(link, 'ml-auto')} href={planPath(primary.id)}>
              {t('协作详情')}
              <ChevronRight className="size-4" />
            </a>
          )}
        </div>
      </div>
      <div className="flex items-start gap-3 rounded-card border border-border bg-muted/45 px-3.5 py-3.5">
        <Icon className={cn('mt-0.5 size-4.5 shrink-0', attention(g.phase) ? 'text-mention-me' : 'text-brand')} />
        <div className="min-w-0 space-y-1.5">
          <p className="text-sm leading-[1.55] font-medium">{g.summary}</p>
          {focusPlainSummary && <p className="text-[13px] leading-[1.55] text-body">{focusPlainSummary}</p>}
          {focusBackground && focusBackground !== g.summary && (
            <p className="text-[12px] leading-[1.55] text-muted-foreground">
              <span className="mr-1.5 font-medium text-body">{t('背景')}</span>
              {focusBackground}
            </p>
          )}
          {focusNext && focusNext !== g.summary && (
            <p className="text-[12px] leading-[1.55] text-muted-foreground">
              <span className="mr-1.5 font-medium text-body">{t('下一步')}</span>
              {focusNext}
            </p>
          )}
          {!!g.externalDeps?.length && (
            <div className="flex flex-wrap gap-1.5 pt-1">
              {g.externalDeps.map((ed) => (
                <a
                  key={ed.id}
                  href={goalPath(ed.goalId)}
                  className="inline-flex max-w-full items-center gap-1 rounded-chip border border-border bg-card px-2 py-1 text-[12px] text-body hover:bg-accent"
                >
                  <Link2 className="size-3 shrink-0 text-brand" />
                  <span className="truncate">{t('外部前置：等「{title}」完成', { title: ed.title })}</span>
                  <ArrowUpRight className="size-3 shrink-0 text-muted-foreground" />
                </a>
              ))}
            </div>
          )}
          {focusTask?.recurrence && (
            <div className="flex flex-wrap items-center gap-2 pt-1 text-[12px] text-muted-foreground">
              <span className="inline-flex items-center gap-1 rounded-chip border border-border bg-card px-2 py-0.5 text-body tabular-nums">
                <Repeat className="size-3.5 shrink-0 text-brand" />
                {t('周期 {rule}', { rule: focusTask.recurrence })}
                {(focusTask.cycleCount || 0) > 0 && <> · {tp('已完成 {n} 轮', focusTask.cycleCount || 0)}</>}
                {(focusTask.notBefore || 0) > Date.now() && <> · {t('下次 {time}', { time: fmtDateTime(focusTask.notBefore!) })}</>}
              </span>
              {(focusTask.notBefore || 0) > Date.now() && (
                <button
                  type="button"
                  disabled={cycleBusy}
                  onClick={() => runCycleNow(focusTask.id)}
                  className="inline-flex h-8 items-center gap-1 rounded-control border border-border bg-card px-2.5 text-[12px] font-medium text-foreground transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand motion-reduce:transition-none disabled:opacity-50"
                >
                  <Play className="size-3 text-brand" />
                  {t('立即跑一轮')}
                </button>
              )}
              <button
                type="button"
                disabled={cycleBusy}
                onClick={() => clearRecurrence(focusTask.id)}
                className="inline-flex h-8 items-center rounded-control border border-border bg-card px-2.5 text-[12px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand motion-reduce:transition-none disabled:opacity-50"
              >
                {t('取消周期')}
              </button>
            </div>
          )}
          {pausedTasks.length > 0 && (
            <div className="pt-1">
              <button
                type="button"
                disabled={resuming}
                onClick={handleResume}
                className="inline-flex h-8 items-center gap-1.5 rounded-control border border-border bg-card px-3 text-[12px] font-medium text-foreground transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand motion-reduce:transition-none disabled:opacity-50"
              >
                <Play className="size-3.5 text-brand" />
                {t('恢复自动调度')}
              </button>
            </div>
          )}
          {g.interruption && (
            <div>
              <BlockTime since={g.interruption.since} exact />
            </div>
          )}
          {!!g.check && !closed(g.phase) && <p className={muted}>{t('下次检查 {time}', { time: fmtTime(g.check) })}</p>}
          {(g.phase === 'paused' || g.phase === 'cancelled') && (
            <p className={muted}>{jobs || t('已开始的外部作业可能仍在运行。')}</p>
          )}
          {g.decisions.map((d) => (
            <a key={d.id} className={cn(link, 'block')} href={sourcePath(d.groupId, d.seq)}>
              {t('查看待决定事项')} #{d.seq} ↗
            </a>
          ))}
          {!(isLine || g.parts.length > 1) && (
            <LiveExecutionStrip exec={focusExec} person={focusTask?.assignee?.name} />
          )}
          {allDeliverables.some((d) => d.kind !== 'evidence') && (
            <div className="border-t border-border pt-2">
              <DeliverableInlineBar items={allDeliverables} label={t('交付物')} max={4} onPreview={setPreview} />
            </div>
          )}
        </div>
      </div>
      {(isLine || g.parts.length > 1) && (
        <WorkstreamFlow
          key={g.id}
          goal={g}
          allTasks={allTasks.length ? allTasks : g.tasks}
          jobs={allJobs}
          working={working}
          deliverablesByTask={delivMap}
          onPreview={setPreview}
          render={render}
          phaseTag={(phase) => <PhaseTag phase={phase} />}
        />
      )}
      <div className="flex gap-6 overflow-x-auto border-b border-border" role="group" aria-label={t('任务详情')}>
        {[
          ...(showCyclesTab ? [{ id: 'cycles', name: t('轮次记录') }] : []),
          { id: 'parts', name: isLine || !single ? t('分工') : t('进度') },
          {
            id: 'delivery',
            name: t('交付'),
            count: allDeliverables.filter((d) => d.kind !== 'evidence').length,
          },
          ...(showSwarmTab ? [{ id: 'swarm', name: t('Swarm 协作') }] : []),
          { id: 'records', name: t('任务记录') },
        ].map(({ id, name, count }) => (
          <button
            type="button"
            key={id}
            aria-pressed={tab === id}
            onClick={() => select(id)}
            className={cn(
              'inline-flex shrink-0 items-center gap-1.5 border-b-2 px-0.5 py-2 text-sm whitespace-nowrap',
              id === tab ? 'border-foreground font-medium' : 'border-transparent text-muted-foreground hover:text-foreground',
            )}
          >
            {name}
            {count ? <span className="text-[12px] font-normal text-muted-foreground tabular-nums">{count}</span> : null}
          </button>
        ))}
      </div>
      {tab === 'cycles' && recurringTask ? (
        <RecurringCycles taskId={recurringTask.id} groupId={recurringTask.groupId} version={g.updated} onPreview={setPreview} />
      ) : tab === 'swarm' && showSwarmTab && primary ? (
        <Suspense fallback={<LoaderCircle className="mx-auto my-6 size-5 animate-spin text-muted-foreground" aria-label={t('加载中')} />}>
          <SwarmView embedded runId={primary.id} onJump={onJump} />
        </Suspense>
      ) : tab === 'parts' ? (
        <div className="space-y-2">
          {(!single || primary) &&
            g.roots.map((p) =>
              g.roots.length > 1 || g.line ? (
                <a key={p.id} href={planPath(p.id)} className={cn(link, 'block')}>
                  {p.goal} ↗
                </a>
              ) : null,
            )}
          {inline ? (
            <ul>{render(g.tasks[0], { text: g.summary, personId: g.tasks[0].assignee?.id, goal: g.title })}</ul>
          ) : g.parts.length > 1 ? (
            (() => {
              const doneParts = g.parts.filter((p) => closed(p.phase))
              const waitingParts = g.parts.filter((p) => !closed(p.phase) && (p.phase === 'waiting' || p.phase === 'scheduled' || p.phase === 'prior'))
              const currentParts = g.parts.filter((p) => !closed(p.phase) && !waitingParts.includes(p))
              return (
                <div className="space-y-3">
                  {doneParts.length > 0 && (
                    <details className="rounded-card border border-border bg-muted/30">
                      <summary className="cursor-pointer list-none px-3 py-2 text-[12px] font-medium text-muted-foreground hover:text-foreground [&::-webkit-details-marker]:hidden">
                        {t('已完成前置（{n} 项）', { n: doneParts.length })}
                      </summary>
                      <div className="space-y-2 border-t border-border p-2">
                        {doneParts.map((part) => <Part key={part.key} part={part} goal={g.title} render={render} />)}
                      </div>
                    </details>
                  )}
                  {currentParts.length > 0 && (
                    <div className="space-y-2">
                      <h3 className="px-1 text-[12px] font-medium text-muted-foreground">{t('当前推进')}</h3>
                      {currentParts.map((part) => <Part key={part.key} part={part} goal={g.title} render={render} />)}
                    </div>
                  )}
                  {waitingParts.length > 0 && (
                    <div className="space-y-2">
                      <h3 className="px-1 text-[12px] font-medium text-muted-foreground">{t('后续待解锁')}</h3>
                      {waitingParts.map((part) => <Part key={part.key} part={part} goal={g.title} render={render} />)}
                    </div>
                  )}
                </div>
              )
            })()
          ) : (
            g.parts.map((part) => <Part key={part.key} part={part} goal={g.title} render={render} />)
          )}
        </div>
      ) : tab === 'records' ? (
        <Records goal={g} />
      ) : (
        <DeliverablesPanel goal={g} items={allDeliverables} onPreview={setPreview} />
      )}
      <DeliverablePreviewModal file={preview} onClose={() => setPreview(null)} />
    </article>
  )
}
