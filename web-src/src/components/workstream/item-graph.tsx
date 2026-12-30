import { useMemo, useState } from 'react'
import { ChevronLeft, Copy } from 'lucide-react'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { activityText } from '@/lib/activity'
import { copy } from '@/lib/format'
import { dayLabel, type TimelineEvent, type TimelinePerson } from '@/lib/timeline'
import { displayStatus } from '@/lib/work-goals'
import { ReadingDetails } from '@/components/tasks/task-reading'
import { quietHistory, STATUS_LABEL, type TaskStatus } from '@/lib/tasks'
import {
  currentStep,
  dispatchOf,
  itemBlocker,
  itemProgress,
  itemStatus,
  ITEM_STATUS_LABEL,
  HEALTH_LABEL,
  span,
  stepAge,
  eventLabel,
  eventText,
  etaLabel,
  isMilestone,
  parseNoteSections,
  parsePrefix,
  parseProgress,
  peopleNow,
  stepRun,
  type Item,
  type ItemRef,
  type ItemState,
  type Line,
  type Step,
  type WsJob,
  type WsWorking,
} from '@/lib/workstream'
import { cn } from '@/lib/utils'
import { EDGE_STYLE, itemEdges, StepGraph } from './step-graph'
import { t } from '@/lib/t'

// One item of a workstream opened up: its steps as columns, and one step's detail.

const DOT: Record<TaskStatus, string> = { doing: 'bg-brand', blocked: 'bg-warning', todo: 'bg-muted-foreground/50', done: 'bg-success', cancelled: 'bg-muted-foreground/40' }

const hhmm = (ms: number) => new Date(ms).toTimeString().slice(0, 5)
const when = (ms: number) => `${dayLabel(ms).date} ${hhmm(ms)}`

/** What the page knows about agents working and jobs running right now. */
export interface WorkstreamContext {
  working: Record<string, Record<string, WsWorking>>
  jobs: WsJob[]
  /** "groupId/agentId" with several steps in progress there (see sharedDoing). */
  shared: Set<string>
  groupName: (gid: string) => string
}

/** item·step for a reference inside the same line, line·item·step for one in another line. */
export const refName = (r: ItemRef, fromLine?: string) => [r.line === fromLine ? '' : r.line, r.item, r.step].filter(Boolean).join('·')

const runText = (run: { groupId: string; activity: string }, groupId: string, groupName: (g: string) => string) => {
  const act = activityText(run.activity)
  const where = run.groupId !== groupId ? groupName(run.groupId) : ''
  if (act) return where ? t('运行中 · {activity}（在 {group}）', { activity: act, group: where }) : t('运行中 · {activity}', { activity: act })
  return where ? t('运行中（在 {group}）', { group: where }) : t('运行中')
}

const jobText = (job: { label: string; queued: boolean; minutes: number }) =>
  job.queued
    ? t('后台任务：{label}（排队 {d}）', { label: job.label, d: span(job.minutes * 60_000) })
    : t('后台任务：{label}（已跑 {d}）', { label: job.label, d: span(job.minutes * 60_000) })

/** Stalled / ETA / running, for a step that is not finished yet. Background jobs are not shown on
 *  steps (a job does not say what task it is for); the item header lists them per person. */
function StepStatus({ step, groupId, ctx }: { step: Step; groupId: string; ctx: WorkstreamContext }) {
  if (step.current.status === 'done') return null
  const run = stepRun(step, ctx.working, ctx.shared)
  const a = step.alert
  return (
    <>
      {a && (
        <span className={cn('min-w-0 truncate text-[11px] font-medium', a.level === 'bad' ? 'text-destructive' : 'text-warning')}>
          {a.kind === 'blocked' ? t('累计受阻 {n} 小时', { n: a.hours }) : t('前面都完成了，已等 {n} 小时没开工', { n: a.hours })}
        </span>
      )}
      {step.stalledHours > 0 && <span className="min-w-0 truncate text-[11px] text-warning">{t('停滞 {n} 小时', { n: step.stalledHours })}</span>}
      {step.overdueHours > 0 ? (
        <span className="min-w-0 truncate text-[11px] text-destructive">{t('已超期 {n} 小时', { n: step.overdueHours })}</span>
      ) : step.eta ? (
        <span className="min-w-0 truncate text-[11px] text-muted-foreground">{t('预计 {time}', { time: etaLabel(step.eta) })}</span>
      ) : null}
      {run && <span className="min-w-0 truncate text-[11px] text-brand">{runText({ groupId, activity: run.activity }, groupId, ctx.groupName)}</span>}
    </>
  )
}

/** The people on the item's open steps, and what each is running or has in the background now. */
function PeopleNow({ item, ctx }: { item: Item; ctx: WorkstreamContext }) {
  const list = peopleNow(item, ctx.working, ctx.jobs)
  if (!list.length) return null
  const home = item.task?.groupId ?? item.steps[0]?.current.groupId ?? ''
  return (
    <ul className="flex flex-col gap-0.5 text-[11.5px] text-muted-foreground">
      {list.map((p) => (
        <li key={p.agentId} className="flex min-w-0 flex-wrap gap-x-2">
          <span className="shrink-0 text-foreground">{p.name}</span>
          {p.run && <span className="min-w-0 truncate text-brand">{runText(p.run, home, ctx.groupName)}</span>}
          {p.jobs.map((j, i) => (
            <span key={i} className="min-w-0 truncate">
              {jobText(j)}
              {j.groupId !== home && ctx.groupName(j.groupId) ? t('（在 {group}）', { group: ctx.groupName(j.groupId) }) : ''}
            </span>
          ))}
        </li>
      ))}
    </ul>
  )
}

/** Phone: the steps this one comes after, coloured like the graph's lines. */
function After({ item, step }: { item: Item; step: Step }) {
  const before = itemEdges(item).filter((e) => e.to === step)
  if (!before.length) return null
  return (
    <span className="flex min-w-0 flex-wrap gap-x-2 text-[11px]">
      {before.map((e) => (
        <span key={e.from.key} className={cn('min-w-0 truncate', EDGE_STYLE[e.state].text)}>
          ↳ {t('接在 {step} 之后（{state}）', { step: e.from.name, state: t(EDGE_STYLE[e.state].label) })}
        </span>
      ))}
    </span>
  )
}

/** Items this one waits for, or that wait for it; each opens the other item. */
function RefLinks({ items, line, label, onOpen }: { items: ItemRef[]; line: string; label: (name: string) => string; onOpen?: (r: ItemRef) => void }) {
  if (!items.length) return null
  return (
    <span className="flex min-w-0 flex-wrap gap-x-2 text-[11.5px] text-muted-foreground">
      {items.map((r) => (
        <button key={refName(r)} type="button" disabled={!onOpen} onClick={() => onOpen?.(r)} className="min-w-0 truncate text-left hover:text-foreground hover:underline disabled:no-underline">
          {label(refName(r, line))}
        </button>
      ))}
    </span>
  )
}

/** Every event of these tasks, newest first. */
function eventsOf(events: TimelineEvent[], ids: Set<string>): TimelineEvent[] {
  return events.filter((e) => e.taskId && ids.has(e.taskId)).sort((a, b) => b.at - a.at)
}

/** ★ milestones of an item, oldest first: from the progress events, else from the tasks themselves. */
function milestonesOf(item: Item, events: TimelineEvent[]): { at: number; text: string; id: string }[] {
  const tasks = [...(item.task ? [item.task] : []), ...item.steps.flatMap((s) => s.rounds)]
  const ids = new Set(tasks.map((x) => x.id))
  const out = events
    .filter((e) => e.kind === 'progress' && e.taskId && ids.has(e.taskId) && isMilestone(e.detail ?? ''))
    .map((e) => ({ at: e.at, text: parseProgress(e.detail ?? '').text, id: `${e.taskId}-${e.at}` }))
  if (!out.length) {
    for (const x of tasks) if (isMilestone(x.progress)) out.push({ at: x.progressAt || x.updatedAt, text: parseProgress(x.progress).text, id: x.id })
  }
  return out.sort((a, b) => a.at - b.at)
}

export function StepNode({ step, selected, onSelect, ctx }: { step: Step; selected: boolean; onSelect: (s: Step) => void; ctx: WorkstreamContext }) {
  const status = step.current.status
  const rejected = step.rejects > 0 || step.round > 1
  return (
    <button
      type="button"
      onClick={() => onSelect(step)}
      aria-pressed={selected}
      className={cn(
        'relative flex w-full min-w-0 flex-col gap-0.5 rounded-control border border-border bg-background px-2 py-1.5 text-left transition-shadow hover:shadow-hairline',
        // Faded content, opaque card: the graph's lines run under the cards.
        status === 'done' && '[&>*]:opacity-70',
        // Held up (blocked long, ready and not started), stalled or past its ETA: the card says so.
        status !== 'done' && (step.alert?.level === 'warn' || step.stalledHours > 0) && 'border-warning bg-warning/5',
        status !== 'done' && (step.alert?.level === 'bad' || step.overdueHours > 0) && 'border-destructive bg-destructive/5',
        selected && 'ring-2 ring-foreground/60',
      )}
    >
      {rejected && (
        <span className="absolute -top-2 right-1 rounded-chip bg-destructive/10 px-1 text-[10.5px] leading-4 text-destructive">
          ↺ {t('第 {n} 轮', { n: step.round })}
        </span>
      )}
      <span className="flex min-w-0 items-center gap-1.5">
        <span className={cn('size-1.5 shrink-0 rounded-full', DOT[quietHistory(step.current.historyHint) ? 'todo' : status])} aria-hidden="true" />
        <span className="min-w-0 truncate text-[12.5px] font-medium text-foreground">{step.current.reading?.title || step.name}</span>
      </span>
      <span className="flex min-w-0 flex-wrap gap-x-1.5 text-[11.5px] text-muted-foreground">
        <span className="truncate">{step.current.assignee?.name ?? t('未指派')}</span>
        <span>· {displayStatus(step.current)}</span>
        <span className="tabular-nums">· {(({ key, d }) => t(key, { d }))(stepAge(step))}</span>
      </span>
      <span className="flex min-w-0 flex-col gap-0.5">
        {!step.refs.length && <span className="text-[11px] text-muted-foreground">
          {step.current.dependsOn === undefined ? t('尚未声明前置任务') : t('无前置')}
        </span>}
        <StepStatus step={step} groupId={step.current.groupId} ctx={ctx} />
      </span>
    </button>
  )
}

/** One step opened: what it is, where it is, its four note sections and its rounds. */
function StepDetail({
  step,
  events,
  people,
  ctx,
  onJump,
}: {
  step: Step
  events: TimelineEvent[]
  people: Record<string, TimelinePerson>
  ctx: WorkstreamContext
  onJump: (gid: string, seq: number) => void
}) {
  const cur = step.current
  const rest = cur.reading?.title || parsePrefix(cur.title)?.rest || cur.title
  const progress = parseProgress(cur.progress)
  const notes = parseNoteSections(cur.note)
  const dispatch = dispatchOf(cur)
  const [all, setAll] = useState(false)
  const [records, setRecords] = useState(false)
  const ids = new Set(step.rounds.map((r) => r.id))
  const evs = eventsOf(events, ids)
  const rejectsBefore = (e: TimelineEvent) => evs.filter((x) => x.at <= e.at && x.kind === 'rejected').length
  const sections: [string, string, boolean][] = [
    [t('说明'), notes.context, false],
    [t('总结'), notes.summary, false],
    [t('重点'), notes.highlights, false],
    [t('产物'), notes.artifacts, true],
  ]
  return (
    <div className="flex flex-col gap-2 rounded-control border border-border bg-card p-2.5">
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="text-[13px] font-medium break-words text-foreground">{rest}</span>
        <span className="flex flex-wrap gap-x-2 text-[11.5px] text-muted-foreground">
          <span>{cur.assignee?.name ?? t('未指派')}</span>
          <span>· {displayStatus(cur)}</span>
          {step.round > 1 && <span>· {t('第 {n} 轮', { n: step.round })}</span>}
          {step.rejects > 0 && <span>· {t('打回 {n}', { n: step.rejects })}</span>}
          <span className="tabular-nums">
            · {when(step.start)} → {step.end ? when(step.end) : t('现在')}
            {step.blockedMs >= 3_600_000 && <> · {t('累计受阻 {d}', { d: span(step.blockedMs) })}</>}
          </span>
        </span>
        {dispatch && (
          <span className="text-[11.5px] text-muted-foreground">
            {t('派工线索：{from} → {to}', { from: dispatch.byName, to: dispatch.toName })}
          </span>
        )}
      </div>
      <span className="flex flex-wrap gap-x-2 gap-y-0.5">
        <StepStatus step={step} groupId={cur.groupId} ctx={ctx} />
      </span>
      {cur.goal && <p className="text-[13px] break-words text-body">{t('目标 · {goal}', { goal: cur.goal })}</p>}
      {cur.freezeReason && <p className="text-xs break-words text-destructive">{t('已冻结 · {reason}', { reason: cur.freezeReason })}</p>}
      {!!cur.deliverySeq && <button type="button" className="text-left text-xs text-brand hover:underline" onClick={() => onJump(cur.groupId, cur.deliverySeq!)}>
        {t('交付 #{n} · {name}', { n: cur.deliverySeq, name: cur.deliveredName || cur.deliveredBy || '' })}
      </button>}
      {cur.reading && <ReadingDetails reading={cur.reading} submitted={cur.status !== 'done'} />}
      <details open={cur.reading ? undefined : true}>
        <summary className={cn('cursor-pointer text-xs text-muted-foreground', !cur.reading && 'hidden')}>{t('原始说明')}</summary>
        {cur.reading && <p className="text-xs text-muted-foreground [overflow-wrap:anywhere]">{cur.title}</p>}
        <p className="text-[12.5px] whitespace-pre-wrap text-body">
          {progress.health && <span className="mr-1 text-muted-foreground">{t(HEALTH_LABEL[progress.health])}</span>}
          {progress.text || t('没有写进展')}
        </p>
        {sections.map(([label, body, mono]) =>
          body ? (
            <div key={label} className="flex flex-col gap-0.5 border-t border-border pt-1.5">
              <span className="flex items-center gap-1 text-[11.5px] font-medium text-muted-foreground">
                {label}
                {mono && (
                  <button type="button" onClick={() => copy(body)} className="text-brand hover:underline" aria-label={t('复制')}>
                    <Copy className="size-3" />
                  </button>
                )}
              </span>
              <span className={cn('text-[12.5px] break-words whitespace-pre-wrap text-body', mono && 'font-mono text-[12px]')}>{body}</span>
            </div>
          ) : null,
        )}
      </details>
      {notes.records && (
        <Collapsible open={records} onOpenChange={setRecords}>
          <CollapsibleTrigger className="flex items-center gap-1 text-[11.5px] font-medium text-muted-foreground hover:text-foreground">
            {t('记录')}
          </CollapsibleTrigger>
          <CollapsibleContent>
            <p className="text-[12.5px] break-words whitespace-pre-wrap text-body">{notes.records}</p>
          </CollapsibleContent>
        </Collapsible>
      )}
      {cur.sourceSeq ? (
        <button type="button" onClick={() => onJump(cur.groupId, cur.sourceSeq!)} className="w-fit text-[12px] text-brand hover:underline">
          {t('在群里打开 #{seq}', { seq: cur.sourceSeq })}
        </button>
      ) : null}
      <div className="border-t border-border pt-1.5">
        <span className="text-[11.5px] font-medium text-muted-foreground">{t('这个步骤的经历')}</span>
        <ul className="mt-1 flex flex-col gap-0.5">
          {(all ? evs : evs.slice(0, 6)).map((e, i) => (
            <li key={i} className="flex min-w-0 items-baseline gap-2 text-[12px]">
              <span className="shrink-0 text-muted-foreground tabular-nums">{when(e.at)}</span>
              <span className={cn('shrink-0 font-medium', e.kind === 'rejected' ? 'text-destructive' : 'text-brand')}>{eventLabel(e, rejectsBefore(e))}</span>
              <span className="min-w-0 break-words text-body">{eventText(e)}</span>
              <span className="ml-auto shrink-0 text-muted-foreground">{people[e.actorId]?.name ?? ''}</span>
            </li>
          ))}
          {!evs.length && <li className="text-[12px] text-muted-foreground">{t('还没有事件。')}</li>}
        </ul>
        {evs.length > 6 && (
          <button type="button" onClick={() => setAll((v) => !v)} className="mt-1 text-[11.5px] text-muted-foreground hover:text-foreground">
            {all ? t('收起') : t('看全部 {n} 条', { n: evs.length })}
          </button>
        )}
      </div>
    </div>
  )
}

const ITEM_STATUS_STYLE: Record<ItemState, string> = {
  doing: 'border-brand/35 bg-brand/10 text-brand',
  waiting: 'border-border bg-muted text-foreground',
  risk: 'border-warning/45 bg-warning/15 text-warning',
  blocked: 'border-destructive/45 bg-destructive/15 text-destructive',
  todo: 'border-border text-muted-foreground',
  done: 'border-success/35 bg-success/10 text-success',
}

export function ItemStatus({ item }: { item: Item }) {
  const state = itemStatus(item)
  return (
    <span className={cn('shrink-0 rounded-chip border px-2 py-0.5 text-[11.5px] leading-none font-semibold', ITEM_STATUS_STYLE[state])}>
      {t(ITEM_STATUS_LABEL[state])}
    </span>
  )
}

export function ExternalInputs({ inputs }: { inputs?: Item['externalInputs'] }) {
  if (!inputs?.length) return null
  return (
    <div className="min-w-0 text-xs">
      <p className="mb-1 text-muted-foreground">{t('上游任务 → 当前任务')}</p>
      <ul className="flex max-h-48 flex-col gap-1 overflow-y-auto">
        {inputs.map(({ from, to }) => (
          <li key={`${from.id}:${to.id}`} className="grid grid-cols-[minmax(0,1fr)_2rem_minmax(0,1fr)] items-center text-body">
            <span className="min-w-0 rounded-control border border-border px-2 py-1 break-words" title={`${from.title} · ${from.id}`}>
              <span className="line-clamp-2">{from.title}</span>
              <span className="text-muted-foreground">{t(STATUS_LABEL[from.status])}</span>
            </span>
            <svg aria-hidden="true" viewBox="0 0 32 12" className="w-8 text-muted-foreground">
              <path d="M0 6H30 M24 1L30 6L24 11" fill="none" stroke="currentColor" strokeWidth="2" />
            </svg>
            <span className="min-w-0 rounded-control border border-border px-2 py-1 break-words" title={`${to.title} · ${to.id}`}><span className="line-clamp-2">{to.title}</span></span>
          </li>
        ))}
      </ul>
    </div>
  )
}

export function ItemProgress({ item }: { item: Item }) {
  const { text, at, step } = itemProgress(item)
  const blocker = itemBlocker(item)
  const showProgress = !!text && text !== blocker
  return (
    <>
      {blocker && <span className="block min-w-0 break-words text-[12px] text-destructive">{t('卡点 · {text}', { text: blocker })}</span>}
      {showProgress && (
        <span className="block min-w-0 break-words text-[12px] text-muted-foreground">
          {[t('最近进展'), at ? when(at) : '', step, text].filter(Boolean).join(' · ')}
        </span>
      )}
    </>
  )
}

/**
 * One work item: its steps laid out by column with the steps a step depends on to its left, the
 * item's milestones above, and the selected step's detail beside (desktop) or instead (mobile).
 */
export function ItemGraph({
  line,
  item,
  initialStep,
  initialStepKey,
  events,
  people,
  ctx,
  onOpenItem,
  onClose,
  onJump,
}: {
  line: Line
  item: Item
  initialStep?: string
  initialStepKey?: string
  events: TimelineEvent[]
  people: Record<string, TimelinePerson>
  ctx: WorkstreamContext
  /** Open another item (from a "waits for" / "holds up" link). */
  onOpenItem?: (r: ItemRef) => void
  onClose: () => void
  onJump: (gid: string, seq: number) => void
}) {
  // Desktop opens on the step the item is at; a phone opens on the list and shows a step when tapped.
  const [selKey, setSelKey] = useState(() => initialStepKey ?? (initialStep ? item.steps.find((s) => s.name === initialStep)?.key : undefined) ?? (globalThis.matchMedia?.('(min-width: 768px)').matches ? currentStep(item)?.key : undefined))
  const sel = item.steps.find((step) => step.key === selKey)
  const selectStep = (step: Step) => setSelKey(step.key)
  const milestones = useMemo(() => milestonesOf(item, events), [item, events])
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()}>
      <SheetContent side="right" className="w-full gap-0 data-[side=right]:w-full data-[side=right]:sm:max-w-[1100px]">
        <SheetHeader className="gap-1 border-b border-border">
          <SheetTitle className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1">
            <span className="min-w-0 truncate">{item.name}</span>
            {item.auto && (
              <span title={t('缺少事项任务，按步骤自动归组')} className="shrink-0 rounded-chip border border-dashed border-muted-foreground/50 px-1.5 text-[10.5px] leading-4 font-normal text-muted-foreground">
                {t('自动分组')}
              </span>
            )}
            <ItemStatus item={item} />
            <span className="shrink-0 text-[12px] font-normal text-muted-foreground tabular-nums">
              {ctx.groupName(line.groupId) || line.groupId} · {line.name} · {item.done}/{item.total}
            </span>
          </SheetTitle>
          <ItemProgress item={item} />
          <ExternalInputs inputs={item.externalInputs} />
          <RefLinks items={item.blockedBy} line={item.line} label={(name) => t('被 {ref} 卡住', { ref: name })} onOpen={onOpenItem} />
          <RefLinks items={item.blocks} line={item.line} label={(name) => t('卡住了 {ref}', { ref: name })} onOpen={onOpenItem} />
          <PeopleNow item={item} ctx={ctx} />
          {milestones.length > 0 && (
            <ul className="flex flex-wrap gap-x-3 gap-y-0.5 text-[11.5px] text-muted-foreground">
              {milestones.map((m) => (
                <li key={m.id} className="min-w-0 truncate">
                  ★ {dayLabel(m.at).date} {m.text}
                </li>
              ))}
            </ul>
          )}
        </SheetHeader>
        <div className="min-h-0 flex-1 overflow-y-auto p-3">
          {/* Mobile: the columns as a vertical list; a selected step replaces it. */}
          {sel ? (
            <div className="md:hidden">
              <button type="button" onClick={() => setSelKey(undefined)} className="mb-2 flex items-center gap-1 text-[12px] text-muted-foreground hover:text-foreground">
                <ChevronLeft className="size-3.5" />
                {t('返回')}
              </button>
              <StepDetail step={sel} events={events} people={people} ctx={ctx} onJump={onJump} />
            </div>
          ) : (
            <ul className="flex flex-col gap-2 pt-1 md:hidden">
              {item.columns.map((col, ci) => (
                <li key={ci} className="flex flex-col gap-1">
                  <span className="text-[11px] text-muted-foreground">{t('第 {n} 列', { n: ci + 1 })}{col.length > 1 ? ` · ${t('同列展示')}` : ''}</span>
                  <div className="flex flex-col gap-1.5 pl-2">
                    {col.map((s) => (
                      <div key={s.key} className="flex flex-col gap-0.5">
                        <After item={item} step={s} />
                        <StepNode step={s} selected={selKey === s.key} onSelect={selectStep} ctx={ctx} />
                      </div>
                    ))}
                  </div>
                </li>
              ))}
            </ul>
          )}
          {/* Desktop: columns left to right, the selected step's detail on the right. */}
          <div className="hidden gap-3 md:flex">
            <StepGraph item={item} selected={selKey} node={(s) => <StepNode step={s} selected={selKey === s.key} onSelect={selectStep} ctx={ctx} />} />
            <div className="w-80 shrink-0">
              {sel ? (
                <StepDetail step={sel} events={events} people={people} ctx={ctx} onJump={onJump} />
              ) : (
                <p className="text-[12px] text-muted-foreground">{t('点一个步骤看它的详情。')}</p>
              )}
            </div>
          </div>
        </div>
      </SheetContent>
    </Sheet>
  )
}
