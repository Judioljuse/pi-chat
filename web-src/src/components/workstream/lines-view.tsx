import { ClearLine } from '@/components/tasks/task-clear'
import { BlockTime } from '@/components/tasks/block-time'
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { ChevronDown, GitBranch, LoaderCircle } from 'lucide-react'
import { Empty } from '@/components/pichat/page'
import { Segmented } from '@/components/pichat/segmented'
import { ExternalInputs, ItemGraph, ItemProgress, ItemStatus, StepNode, refName, type WorkstreamContext } from '@/components/workstream/item-graph'
import { StepGraph } from '@/components/workstream/step-graph'
import { api, errorText } from '@/lib/api'
import { routeGraphEdges, type GraphRect, type GraphRoute } from '@/lib/graph-route'
import { useSettled } from '@/lib/settled'
import { useStore } from '@/lib/store'
import { displayStatus } from '@/lib/work-goals'
import { normalizeTasks, quietHistory, type Task, type TaskStatus } from '@/lib/tasks'
import { dayLabel, type TimelineEvent, type TimelinePerson } from '@/lib/timeline'
import {
  buildWorkstreams,
  dispatchOf,
  eventLabel,
  etaLabel,
  eventText,
  normalizeWorkstream,
  overdueHours,
  parseNoteSections,
  parsePrefix,
  parseProgress,
  sharedDoing,
  visibleWorking,
  visibleTasksForGroups,
  visibleEventsForGroups,
  taskListTruncated,
  splitFlowGraphs,
  itemOwners,
  lineFocus,
  itemStatus,
  stalledOf,
  alertOf,
  HEALTH_LABEL,
  type Health,
  type Item,
  type ItemRef,
  type Line,
  type TaskEdge,
  type TaskGroup,
  type WsJob,
  type WsWorking,
  taskBlocker,
} from '@/lib/workstream'
import { cn } from '@/lib/utils'
import { t, tp } from '@/lib/t'

// The workstreams view of the tasks page. Lines (tasks titled 【line】) and their items are shown
// globally by default, including lines / items grouped automatically when a parent task is
// missing. Ordinary tasks without a workstream prefix are shown side by side per group. Nothing
// here knows about a team's roles or stages, and nothing infers causality from same source or
// close timing: solid links are written dependencies, dashed links are inferred.

const HEALTH_DOT: Record<Health, string> = { ok: 'bg-success', risk: 'bg-warning', blocked: 'bg-destructive' }
const STATUS_DOT: Record<TaskStatus, string> = { doing: 'bg-brand', blocked: 'bg-warning', todo: 'bg-muted-foreground/50', done: 'bg-success' }

const hhmm = (ms: number) => new Date(ms).toTimeString().slice(0, 5)
/** The one-line summary: at most 40 characters; the full text stays in the tooltip. */
const shortText = (s: string) => (Array.from(s).length > 40 ? Array.from(s).slice(0, 40).join('') + '…' : s) // i18n-ignore: ellipsis
const taskTitle = (task: Task) => task.reading?.title || parsePrefix(task.title)?.rest || task.title

function Dot({ health }: { health: Health }) {
  return <span className={cn('size-2 shrink-0 rounded-full', HEALTH_DOT[health])} title={t(HEALTH_LABEL[health])} aria-label={t(HEALTH_LABEL[health])} />
}

function AutoBadge({ title }: { title?: string }) {
  return (
    <span title={title} className="shrink-0 rounded-chip border border-dashed border-muted-foreground/50 px-1.5 text-[10.5px] leading-4 text-muted-foreground">
      {t('自动分组')}
    </span>
  )
}

/** Where an automatically grouped line / item came from: the tasks that were grouped. */
function Provenance({ kind, tasks }: { kind: 'line' | 'item'; tasks: Task[] }) {
  const titles = tasks.map(taskTitle)
  const names = titles.slice(0, 3).join(t('、'))
  const preview = titles.length > 3 ? t('{names} 等 {n} 个', { names, n: titles.length }) : names
  const text =
    kind === 'line'
      ? t('自动分组：缺少主线任务，由 {n} 个已有任务按标题前缀归组 · 来源：{titles}', { n: tasks.length, titles: preview })
      : t('自动分组：缺少事项任务，由 {n} 个步骤任务归组 · 来源：{titles}', { n: tasks.length, titles: preview })
  return (
    <p className="rounded-control border border-dashed border-border px-2 py-1 text-[11.5px] break-words text-muted-foreground" title={titles.join('\n')}>
      {text}
    </p>
  )
}

/** A plain task row, also used for 1-segment line tasks and items without steps. */
function CompactTask({ task }: { task: Task }) {
  const progress = parseProgress(task.progress)
  const blocker =
    !quietHistory(task.historyHint) && (task.status === 'blocked' || progress.health === 'blocked')
      ? taskBlocker(task) || t('未记录受阻原因')
      : ''
  return (
    <li className="flex min-w-0 flex-col gap-0.5 rounded-[6px] px-1.5 py-1 text-[12px] [content-visibility:auto]">
      <span className="flex min-w-0 items-baseline gap-2">
        <span className={cn('size-1.5 shrink-0 rounded-full', STATUS_DOT[quietHistory(task.historyHint) ? 'todo' : task.status])} aria-hidden="true" />
        <span className="min-w-0 truncate text-foreground">{taskTitle(task)}</span>
        <span className="ml-auto shrink-0 text-[11px] text-muted-foreground">
          {task.assignee?.name ?? t('未指派')} · {displayStatus(task)} · {dayLabel(task.updatedAt).date}
        </span>
      </span>
      {blocker ? (
        <span className="pl-3.5 text-[11.5px] text-destructive">{t('卡点 · {text}', { text: blocker })}</span>
      ) : task.reading?.progress || progress.text ? (
        <span className="pl-3.5 text-[11.5px] text-muted-foreground">{t('最近进展 · {text}', { text: task.reading?.progress || progress.text })}</span>
      ) : null}
    </li>
  )
}

/** Small flags on an item row: stalled, ETA / overdue, something running for it right now. */
function ItemFlags({ item }: { item: Item }) {
  const stalled = stalledOf(item)
  const held = alertOf(item)
  const late = item.eta ? overdueHours(item.eta, item.done < item.total) : 0
  return (
    <>
      {stalled > 0 && <span className="shrink-0 text-[11.5px] text-warning">{t('停滞 {n} 小时', { n: stalled })}</span>}
      {held && (
        <span className={cn('min-w-0 truncate rounded-chip px-1.5 text-[11px]', held.alert.level === 'bad' ? 'bg-destructive/10 text-destructive' : 'bg-warning/10 text-warning')}>
          {held.alert.kind === 'blocked'
            ? t('{step} 累计受阻 {n} 小时', { step: held.step.name, n: held.alert.hours })
            : t('{step} 可开工，已等 {n} 小时', { step: held.step.name, n: held.alert.hours })}
        </span>
      )}
      {late > 0 ? (
        <span className="shrink-0 text-[11.5px] text-destructive">{t('已超期 {n} 小时', { n: late })}</span>
      ) : item.eta && item.done < item.total ? (
        <span className="shrink-0 text-[11.5px] text-muted-foreground">{t('预计 {time}', { time: etaLabel(item.eta) })}</span>
      ) : null}
    </>
  )
}

/** "Waits for" / "holds up" links under an item row; each opens the other item. */
function ItemRefs({ item, onOpen }: { item: Item; onOpen: (r: ItemRef) => void }) {
  if (!item.blockedBy.length && !item.blocks.length) return null
  return (
    <span className="flex min-w-0 flex-wrap gap-x-3 pl-5 text-[11.5px]">
      {item.blockedBy.map((r) => (
        <button key={`b-${refName(r)}`} type="button" onClick={() => onOpen(r)} className="min-w-0 truncate text-warning hover:underline">
          {t('被 {ref} 卡住', { ref: refName(r, item.line) })}
        </button>
      ))}
      {item.blocks.map((r) => (
        <button key={`h-${refName(r)}`} type="button" onClick={() => onOpen(r)} className="min-w-0 truncate text-muted-foreground hover:text-foreground hover:underline">
          {t('卡住了 {ref}', { ref: refName(r, item.line) })}
        </button>
      ))}
    </span>
  )
}

/** The line's own 说明 / 重点 / 产物, at the top of an opened card. */
function LineNotes({ note }: { note: string }) {
  const n = parseNoteSections(note)
  const rows: [string, string, boolean][] = [
    [t('说明'), n.context, false],
    [t('重点'), n.highlights, false],
    [t('产物'), n.artifacts, true],
  ]
  if (!rows.some(([, body]) => body)) return null
  return (
    <dl className="flex flex-col gap-1 rounded-control bg-muted/40 px-2 py-1.5">
      {rows.map(([label, body, mono]) =>
        body ? (
          <div key={label} className="flex min-w-0 gap-2 text-[12.5px]">
            <dt className="shrink-0 font-medium text-muted-foreground">{label}</dt>
            <dd className={cn('min-w-0 break-words whitespace-pre-wrap text-body', mono && 'font-mono text-[12px]')}>{body}</dd>
          </div>
        ) : null,
      )}
    </dl>
  )
}

/** One line's events, newest first; a row opens up to its full text. */
function Details({ line, tasks, events, people }: { line: Line; tasks: Task[]; events: TimelineEvent[]; people: Record<string, TimelinePerson> }) {
  const ids = new Set(tasks.map((x) => x.id))
  const evs = events.filter((e) => e.taskId && ids.has(e.taskId)).sort((a, b) => b.at - a.at)
  const [open, setOpen] = useState('')
  if (!evs.length) return <p className="px-1.5 py-2 text-[12px] text-muted-foreground">{t('还没有事件。')}</p>
  return (
    <ul className="flex flex-col">
      {evs.slice(0, 80).map((e, i) => {
        const key = `${e.taskId}-${e.at}-${i}`
        const rejected = evs.filter((x) => x.taskId === e.taskId && x.at <= e.at && x.kind === 'rejected').length
        return (
          <li key={key} className="border-b border-border/60 last:border-b-0">
            <button type="button" onClick={() => setOpen(open === key ? '' : key)} aria-expanded={open === key} className="flex w-full min-w-0 items-baseline gap-2 px-1.5 py-1 text-left text-[12px] hover:bg-accent">
              <span className="shrink-0 text-muted-foreground tabular-nums">
                {dayLabel(e.at).date} {hhmm(e.at)}
              </span>
              <span className={cn('shrink-0 font-medium', e.kind === 'rejected' ? 'text-destructive' : 'text-brand')}>{eventLabel(e, rejected)}</span>
              <span className={cn('min-w-0 flex-1 text-body', open !== key && 'truncate')}>{eventText(e)}</span>
              <span className="ml-auto shrink-0 text-muted-foreground">{people[e.actorId]?.name ?? ''}</span>
            </button>
            {open === key && e.title && <p className="px-1.5 pb-1 text-[11.5px] break-words text-muted-foreground">{line.name} · {e.title}</p>}
          </li>
        )
      })}
    </ul>
  )
}

/** One item inside a line's global flow: status, progress, blockers, owners and its step graph. */
function FlowItem({ line, item, inline, ctx, onOpen }: { line: Line; item: Item; inline: boolean; ctx: WorkstreamContext; onOpen: (r: ItemRef) => void }) {
  return (
    <div className="flex min-w-0 flex-col gap-1 rounded-control border border-border/70 bg-card/60 p-2">
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
        <span className="min-w-0 truncate text-[12.5px] font-medium text-foreground">{item.name}</span>
        {item.auto && <AutoBadge title={t('缺少事项任务，按步骤自动归组')} />}
        <ItemStatus item={item} />
        <span className="shrink-0 text-[11.5px] text-muted-foreground tabular-nums">{item.done}/{item.total}</span>
        <ItemFlags item={item} />
        <button type="button" className="ml-auto shrink-0 text-xs text-brand hover:underline" onClick={() => onOpen({ line: line.name, item: item.name })}>
          {t('事项详情')}
        </button>
      </div>
      {itemStatus(item) === 'done' && <ItemProgress item={item} />}
      <ItemRefs item={item} onOpen={onOpen} />
      <ExternalInputs inputs={item.externalInputs} />
      {item.steps.length ? (
        inline ? (
          <StepGraph key={item.name} item={item} node={(step) => (
            <StepNode step={step} selected={false} onSelect={(s) => onOpen({ line: line.name, item: item.name, step: s.name, ...(s.key !== s.name ? { stepKey: s.key } : {}) })} ctx={ctx} />
          )} />
        ) : (
          <ul className="flex flex-wrap gap-1.5 text-[11.5px]">
            {item.steps.map((s) => (
              <li key={s.key} className="flex min-w-0 items-center gap-1 rounded-chip border border-border px-1.5 py-0.5">
                <span className={cn('size-1.5 shrink-0 rounded-full', STATUS_DOT[quietHistory(s.current.historyHint) ? 'todo' : s.current.status])} aria-hidden="true" />
                <span className="min-w-0 truncate">{s.name}</span>
                <span className="shrink-0 text-muted-foreground">
                  {s.current.assignee?.name ?? t('未指派')} · {displayStatus(s.current)}
                </span>
              </li>
            ))}
          </ul>
        )
      ) : (
        <ul className="flex flex-col">
          {item.tasks.map((task) => (
            <CompactTask key={task.id} task={task} />
          ))}
        </ul>
      )}
    </div>
  )
}

function groupLabel(line: Line) {
  return line.tasks[0].groupName || line.groupId
}

function focusLabel(task: Task) {
  if (task.reading?.title) return task.reading.title
  const prefix = parsePrefix(task.title)
  return prefix?.segs.slice(1).join(' · ') || shortText(taskTitle(task))
}

function LineSection({
  line, inlineKeys, ctx, onOpen, collapsed, onToggle, byId, people,
}: {
  line: Line
  inlineKeys: Set<Item>
  ctx: WorkstreamContext
  onOpen: (r: ItemRef) => void
  collapsed: boolean
  onToggle: () => void
  byId: ReadonlyMap<string, Task>
  people: Record<string, TimelinePerson>
}) {
  const { completed, current, action } = lineFocus(line, byId)
  const retained = action === 'record'
  const blocked = current?.freezeReason || (action === 'unblock' && current && (taskBlocker(current) || t('未记录受阻原因')))
  const active = line.items.filter((item) => itemStatus(item) !== 'done')
  const history = line.items.filter((item) => itemStatus(item) === 'done')
  const ownTasks = line.tasks.filter((x) => parsePrefix(x.title)?.segs.length === 1)
  const extraOwn = line.items.length ? ownTasks.filter((x) => x.id !== line.task?.id) : ownTasks
  const next = {
    record: t('保留记录'), ready: t('开始任务'), check: t('核对前置'), waiting: t('等待前置完成'),
    frozen: t('已冻结'), review: t('独立审核'), unblock: t('解决卡点'),
    continue: t('继续推进'), done: t('已完成'),
  }[action]
  const who = action === 'review'
    ? (current?.reviewerId ? people[current.reviewerId]?.name || t('指定审核人') : t('独立审核人'))
    : current?.assignee?.name || t('未指派')
  const renderItem = (item: Item) => (
    <FlowItem key={item.name} line={line} item={item} inline={inlineKeys.has(item)} ctx={ctx} onOpen={onOpen} />
  )
  return (
    <section data-workstream={line.groupId} className="flex min-w-0 flex-col rounded-card border border-border bg-card">
      <button type="button" onClick={onToggle} aria-expanded={!collapsed}
        className="flex w-full min-w-0 flex-col gap-2 rounded-card px-3 py-2.5 text-left hover:bg-accent/40">
        <span className="flex w-full min-w-0 items-center gap-2">
          <Dot health={line.health} />
          <span className="min-w-0 truncate text-sm font-semibold text-foreground" title={line.name}>{line.task?.reading?.line || line.tasks.find((x) => x.reading?.line)?.reading?.line || current?.reading?.title || line.name}</span>
          <span className="min-w-0 truncate rounded-chip bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground" title={line.groupId}>{groupLabel(line)}</span>
          <span className="ml-auto shrink-0 text-xs text-muted-foreground">{current ? (retained ? displayStatus(current) : t(HEALTH_LABEL[line.health])) : t('已完成')}</span>
          <ChevronDown className={cn('size-3.5 shrink-0 text-muted-foreground', collapsed && '-rotate-90')} />
        </span>
        {line.goal && <span className="line-clamp-1 text-xs text-muted-foreground">{line.task?.reading?.description || line.goal}</span>}
        {current?.status === 'blocked' && !retained && <BlockTime since={current.blockedAt} exact />}
        <span className="grid w-full min-w-0 gap-1 text-[13px] sm:grid-cols-3 sm:gap-3">
          <span className="flex min-w-0 gap-2 sm:flex-col sm:gap-0.5">
            <span className="w-16 shrink-0 text-xs text-muted-foreground sm:w-auto">{t('最近完成')}</span>
            <span className="min-w-0 truncate text-body" title={completed?.title}>{completed ? focusLabel(completed) : t('暂无完成记录')}</span>
          </span>
          {current && (
            <>
              <span className="flex min-w-0 gap-2 sm:flex-col sm:gap-0.5">
                <span className="w-16 shrink-0 text-xs text-muted-foreground sm:w-auto">{blocked ? t('卡点') : displayStatus(current)}</span>
                <span className={cn('line-clamp-2 min-w-0 break-words', blocked ? 'text-destructive' : 'text-body')} title={blocked || current.title}>
                  {blocked ? `${focusLabel(current)} · ${blocked}` : focusLabel(current)}
                </span>
              </span>
              <span className="flex min-w-0 gap-2 sm:flex-col sm:gap-0.5">
                <span className="w-16 shrink-0 text-xs text-muted-foreground sm:w-auto">{t('下一步')}</span>
                <span className="min-w-0 truncate font-medium text-foreground" title={current.title}>{retained ? next : `${next} · ${who}`}</span>
              </span>
            </>
          )}
        </span>
        <span className="flex flex-wrap gap-x-3 text-[11.5px] text-muted-foreground">
          {line.items.length > 0 && <span>{t('事项完成 {done}/{total}', { done: history.length, total: line.items.length })}</span>}
          {line.staleGoal && <span className="text-warning">{t('目标可能过期')}</span>}
          {line.counts.needsDecision > 0 && <span>{tp('{n} 件待你决定', line.counts.needsDecision)}</span>}
          {line.counts.stalled > 0 && <span className="text-warning">{tp('{n} 个步骤停滞', line.counts.stalled)}</span>}
          {line.eta && line.task?.status !== 'done' && (line.overdueHours > 0
            ? <span className="text-destructive">{t('已超期 {n} 小时', { n: line.overdueHours })}</span>
            : <span>{t('预计 {time}', { time: etaLabel(line.eta) })}</span>)}
        </span>
      </button>
      {!collapsed && (
        <div className="flex min-w-0 flex-col gap-2 border-t border-border p-2">
          <div className="flex justify-end"><ClearLine line={line.name} groupId={line.groupId} groupName={line.tasks[0]?.groupName}/></div>
          {active.map(renderItem)}
          {extraOwn.length > 0 && <ul>{extraOwn.map((task) => <CompactTask key={task.id} task={task} />)}</ul>}
          {history.length > 0 && (
            <details data-history="" className="text-xs text-muted-foreground">
              <summary className="cursor-pointer px-1 py-1">{t('已完成事项（{n}）', { n: history.length })}</summary>
              <div className="flex flex-col gap-2">{history.map(renderItem)}</div>
            </details>
          )}
          <details className="text-xs text-muted-foreground">
            <summary className="cursor-pointer px-1 py-1">{t('进展与分组依据')}</summary>
            <div className="flex flex-col gap-1.5 px-1 py-1 break-words">
              {line.summary && <p>{line.summary}</p>}
              {line.lastMilestone && <p>★ {dayLabel(line.lastMilestone.at).date} {line.lastMilestone.text}</p>}
              {line.auto && <Provenance kind="line" tasks={line.tasks} />}
              {line.task && <LineNotes note={line.task.note} />}
              {line.items.map((item) => (
                <div key={item.name}>
                  <strong>{item.name}</strong>
                  <ItemProgress item={item} />
                  {item.auto && <Provenance kind="item" tasks={item.tasks} />}
                </div>
              ))}
            </div>
          </details>
        </div>
      )}
    </section>
  )
}

/** All items of all lines, including items without steps. */
function ItemsTab({ lines, onOpen }: { lines: Line[]; onOpen: (groupId: string, r: ItemRef) => void }) {
  if (!lines.length) return <p className="px-1.5 py-2 text-[12px] text-muted-foreground">{t('还没有主线事项。')}</p>
  return (
    <div className="flex flex-col gap-2">
      {lines.map((line) => (
        <section key={line.key} className="rounded-card border border-border bg-card p-2">
          <h2 className="flex min-w-0 flex-wrap items-baseline gap-2 px-1 text-[12.5px] font-medium text-foreground">
            <Dot health={line.health} />
            <span className="min-w-0 truncate">{line.name} · {groupLabel(line)}</span>
            {line.auto && <AutoBadge title={t('缺少主线任务，按已有事项或步骤自动归组')} />}
            <span className="shrink-0 text-[11.5px] font-normal text-muted-foreground tabular-nums">{line.items.length}</span>
          </h2>
          {line.items.length ? (
            <ul className="mt-1 flex flex-col">
              {line.items.map((it) => (
                <li key={it.name}>
                  <button
                    type="button"
                    onClick={() => onOpen(line.groupId, { line: line.name, item: it.name })}
                    className="flex w-full min-w-0 flex-col gap-0.5 rounded-[6px] px-1.5 py-1 text-left hover:bg-accent"
                  >
                    <span className="flex w-full min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
                      <span className="min-w-0 shrink truncate text-[12.5px] font-medium text-foreground">{it.name}</span>
                      {it.auto && <AutoBadge title={t('缺少事项任务，按步骤自动归组')} />}
                      <ItemStatus item={it} />
                      <span className="shrink-0 text-[11.5px] text-muted-foreground tabular-nums">
                        {it.done}/{it.total}
                      </span>
                      <ItemFlags item={it} />
                      <span className="shrink-0 text-[11.5px] text-muted-foreground">{itemOwners(it).join(t('、')) || t('未指派')}</span>
                    </span>
                    <ItemProgress item={it} />
                  </button>
                  <ItemRefs item={it} onOpen={(r) => onOpen(line.groupId, r)} />
                </li>
              ))}
            </ul>
          ) : (
            <p className="px-1.5 py-1 text-[12px] text-muted-foreground">{t('这条主线还没有事项')}</p>
          )}
        </section>
      ))}
    </div>
  )
}

/** All events of all lines, newest first inside each line (the existing Details view). */
function DetailTab({ lines, events, people }: { lines: Line[]; events: TimelineEvent[]; people: Record<string, TimelinePerson> }) {
  if (!lines.length) return <p className="px-1.5 py-2 text-[12px] text-muted-foreground">{t('还没有主线事件。')}</p>
  return (
    <div className="flex flex-col gap-2">
      {lines.map((line) => (
        <section key={line.key} className="rounded-card border border-border bg-card p-2">
          <h2 className="flex min-w-0 items-center gap-2 px-1 text-[12.5px] font-medium text-foreground">
            <Dot health={line.health} />
            <span className="min-w-0 truncate">{line.name} · {groupLabel(line)}</span>
            {line.auto && <AutoBadge title={t('缺少主线任务，按已有事项或步骤自动归组')} />}
            <span className="ml-auto shrink-0 text-[11.5px] font-normal text-muted-foreground tabular-nums">{line.tasks.length}</span>
          </h2>
          <Details line={line} tasks={line.tasks} events={events} people={people} />
        </section>
      ))}
    </div>
  )
}

function linkLabel(e: TaskEdge, task: Task, other: Task): string {
  const title = taskTitle(other)
  if (e.kind === 'dependency') return e.to === task.id ? t('依赖：{title}', { title }) : t('被 {title} 依赖', { title })
  return e.to === task.id ? t('来自 {title} 的交付消息（推断）', { title }) : t('交付后产生 {title}（推断）', { title })
}

function TaskLinkChips({ task, group, byId }: { task: Task; group: TaskGroup; byId: Map<string, Task> }) {
  const edges = group.edges.filter((e) => e.from === task.id || e.to === task.id)
  if (!edges.length) return null
  return (
    <span className="flex min-w-0 flex-wrap gap-x-2 gap-y-0.5 pl-3 text-[11px]">
      {edges.map((e, i) => {
        const other = byId.get(e.from === task.id ? e.to : e.from)
        if (!other) return null
        return (
          <span
            key={`${e.from}-${e.to}-${e.kind}-${i}`}
            title={e.declared ? t('实线：写明的依赖') : t('虚线：由交付消息推断')}
            className={cn('min-w-0 truncate', e.declared ? 'border-b border-border text-body' : 'border-b border-dashed border-muted-foreground text-muted-foreground')}
          >
            {linkLabel(e, task, other)}
          </span>
        )
      })}
    </span>
  )
}

function TaskCard({
  task,
  group,
  byId,
  counts,
  onJump,
}: {
  task: Task
  group: TaskGroup
  byId: Map<string, Task>
  counts: Map<string, number>
  onJump: (gid: string, seq: number) => void
}) {
  const progress = parseProgress(task.progress)
  const blocker =
    !quietHistory(task.historyHint) && (task.status === 'blocked' || progress.health === 'blocked')
      ? taskBlocker(task) || t('未记录受阻原因')
      : ''
  const dispatch = dispatchOf(task)
  const sourceCount = task.sourceSeq ? counts.get(`${task.groupId}:${task.sourceSeq}`) ?? 0 : 0
  return (
    <div className="flex w-full min-w-0 flex-col gap-0.5 rounded-control border border-border/60 bg-card px-2 py-1.5 text-[12px] [content-visibility:auto]">
      <span className="flex min-w-0 items-baseline gap-1.5">
        <span className={cn('size-1.5 shrink-0 rounded-full', STATUS_DOT[quietHistory(task.historyHint) ? 'todo' : task.status])} aria-hidden="true" />
        <span className="min-w-0 truncate text-[12.5px] font-medium text-foreground" title={task.title}>{task.reading?.title || task.title}</span>
        <span className="ml-auto shrink-0 text-[11px] text-muted-foreground">
          {task.assignee?.name ?? t('未指派')} · {dayLabel(task.updatedAt).date}
        </span>
      </span>
      <span className="flex min-w-0 flex-wrap gap-x-2 gap-y-0.5 pl-3 text-[11.5px] text-muted-foreground">
        <span>{displayStatus(task)}</span>
        {task.origin && <button type="button" onClick={() => onJump(task.origin!.groupId, task.origin!.seq)} className="text-brand hover:underline">
          {t('原始指令 #{seq}', { seq: task.origin.seq })}
        </button>}
        {task.sourceSeq ? (
          <button type="button" onClick={() => onJump(task.groupId, task.sourceSeq!)} className="text-brand hover:underline">
            {t('来源 #{seq}', { seq: task.sourceSeq })}
          </button>
        ) : null}
        {sourceCount > 1 && <span title={t('同一消息来源，不是因果')}>{t('同源 {n} 项', { n: sourceCount })}</span>}
        {dispatch && (
          <span title={t('来源与派活备注一致，显示创建者和当前负责人')}>
            {t('派工线索：{from} → {to}', { from: dispatch.byName, to: dispatch.toName })}
          </span>
        )}
      </span>
      {blocker ? (
        <span className="pl-3 text-[11.5px] text-destructive">{t('卡点 · {text}', { text: blocker })}</span>
      ) : task.reading?.progress || progress.text ? (
        <span className="pl-3 text-[11.5px] text-muted-foreground">{t('最近进展 · {text}', { text: task.reading?.progress || progress.text })}</span>
      ) : null}
      <span className="pl-3 text-[11.5px] text-muted-foreground">
        {task.dependsOn === undefined ? t('尚未声明前置任务') : task.dependsOn.length
          ? t('已选 {n} 个前置任务', { n: task.dependsOn.length }) : t('无前置')}
      </span>
      <ExternalInputs inputs={group.externalInputs.get(task.id)} />
      <TaskLinkChips task={task} group={group} byId={byId} />
    </div>
  )
}

function PlainTaskRow(props: {
  task: Task
  group: TaskGroup
  byId: Map<string, Task>
  counts: Map<string, number>
  onJump: (gid: string, seq: number) => void
}) {
  return (
    <li className="flex min-w-0 [content-visibility:auto]">
      <TaskCard {...props} />
    </li>
  )
}

/** Larger groups use a compact list only when they have no internal edges. */
export const TASK_GRAPH_LIMIT = 24

interface TaskPath extends GraphRoute {}

/** Ordinary tasks as columns by dependency depth; unrelated tasks in one column are parallel branches. */
function TaskGraph({
  group,
  byId,
  counts,
  onJump,
}: {
  group: TaskGroup
  byId: Map<string, Task>
  counts: Map<string, number>
  onJump: (gid: string, seq: number) => void
}) {
  const box = useRef<HTMLDivElement>(null)
  const [paths, setPaths] = useState<TaskPath[]>([])
  const [size, setSize] = useState({ w: 0, h: 0, scrollable: false })
  const edges = group.edges.filter((e) => byId.has(e.from) && byId.has(e.to))
  const stacked = edges.length > 0 || group.externalInputs.size > 0
  const colOf = new Map<string, number>()
  group.columns.forEach((col, ci) => col.forEach((task) => colOf.set(task.id, ci)))
  const geometry = edges.map((e, i) => ({ key: `${e.from}>${e.to}#${i}`, from: e.from, to: e.to, declared: e.declared }))
  const sig =
    group.columns.map((col) => col.map((task) => task.id).join(',')).join('|') +
    '#' +
    geometry.map((g) => `${g.from}>${g.to}:${g.declared}`).join('|')
  // With links the columns are stages: parallel nodes stack vertically so columns stay narrow and
  // cross-column routes can go around them. External inputs also need room for their arrows.
  const needsBottom = geometry.some((g) => {
    const fc = colOf.get(g.from) ?? 0
    const tc = colOf.get(g.to) ?? 0
    return tc <= fc || tc > fc + 1
  })

  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    const draw = () => {
      const base = el.getBoundingClientRect()
      const rect = new Map<string, GraphRect>()
      for (const n of el.querySelectorAll<HTMLElement>('[data-task]')) {
        const r = n.getBoundingClientRect()
        rect.set(n.dataset.task!, { left: r.left - base.left, top: r.top - base.top, right: r.right - base.left, bottom: r.bottom - base.top })
      }
      const colRects: GraphRect[] = []
      for (const n of el.querySelectorAll<HTMLElement>('[data-column]')) {
        const ci = Number(n.dataset.column)
        const r = n.getBoundingClientRect()
        colRects[ci] = { left: r.left - base.left, top: r.top - base.top, right: r.right - base.left, bottom: r.bottom - base.top }
      }
      const routes = routeGraphEdges(geometry, rect, colOf, colRects)
      let w = el.clientWidth
      let h = el.clientHeight
      for (const r of rect.values()) {
        w = Math.max(w, r.right)
        h = Math.max(h, r.bottom)
      }
      for (const r of routes) {
        w = Math.max(w, r.maxX)
        h = Math.max(h, r.maxY)
      }
      setPaths(routes)
      setSize({ w, h, scrollable: w > base.width + 1 })
    }
    draw()
    const ro = new ResizeObserver(draw)
    ro.observe(el)
    for (const n of el.querySelectorAll('[data-task], [data-column]')) ro.observe(n)
    return () => ro.disconnect()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sig, group])

  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="min-w-0 overflow-x-auto pt-1 pb-1">
        <div ref={box} className={cn('relative flex min-w-full items-start gap-8', edges.length > 0 && 'pt-4', needsBottom && 'pb-10')}>
          <svg className="pointer-events-none absolute top-0 left-0 overflow-visible" width={size.w} height={size.h} aria-hidden="true">
            {paths.map((p) => (
              <g key={p.key}>
                <path
                  d={p.d}
                  fill="none"
                  className={p.declared ? 'stroke-foreground/45' : 'stroke-muted-foreground/60'}
                  strokeWidth={1.75}
                  strokeDasharray={p.declared ? undefined : '5 4'}
                />
                <path d={p.head} className={p.declared ? 'fill-foreground/45' : 'fill-muted-foreground/60'} />
              </g>
            ))}
          </svg>
          {group.columns.map((col, ci) => (
            <div key={ci} data-column={ci} className="relative flex min-w-[190px] flex-1 shrink-0 flex-col gap-1">
              {col.length > 1 && <span className="px-0.5 text-[10.5px] text-muted-foreground">{t('同列展示')}</span>}
              <div className={cn('flex min-w-0 items-start gap-3', stacked ? 'flex-col' : 'flex-row')}>
                {col.map((task) => (
                  <div key={task.id} data-task={task.id} className={cn('min-w-[190px]', stacked ? 'w-full' : 'flex-1')}>
                    <TaskCard task={task} group={group} byId={byId} counts={counts} onJump={onJump} />
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      </div>
      {size.scrollable && <p className="text-[11.5px] text-muted-foreground">{t('左右滑动查看后续任务')}</p>}
      {edges.length > 0 && (
        <span className="flex flex-wrap items-center gap-x-2 text-[11px] text-muted-foreground">
          {edges.some((e) => e.declared) && (
            <span className="flex items-center gap-1">
              <span className="inline-block w-4 border-t border-foreground/45" aria-hidden="true" />
              {t('实线：写明的依赖')}
            </span>
          )}
          {edges.some((e) => !e.declared) && (
            <span className="flex items-center gap-1">
              <span className="inline-block w-4 border-t border-dashed border-muted-foreground" aria-hidden="true" />
              {t('虚线：由交付消息推断')}
            </span>
          )}
        </span>
      )}
    </div>
  )
}

/** Ordinary tasks grouped by group, side by side (horizontal scroll on narrow screens). */
function PlainGroups({ groups, onJump }: { groups: TaskGroup[]; onJump: (gid: string, seq: number) => void }) {
  if (!groups.length) return null
  const hasLinks = groups.some((g) => g.edges.length > 0 || g.externalInputs.size > 0)
  return (
    <section className="flex flex-col gap-1.5">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 px-0.5">
        <h2 className="text-[12.5px] font-medium text-foreground">{t('普通任务（按群并列）')}</h2>
        <span className="text-[11.5px] text-muted-foreground">{t('只按明确依赖和交付消息来源关联，同源或时间接近不算因果。')}</span>
        {hasLinks && (
          <span className="flex flex-wrap items-center gap-x-2 text-[11px] text-muted-foreground">
            <span className="flex items-center gap-1">
              <span className="inline-block w-4 border-t border-border" aria-hidden="true" />
              {t('实线：写明的依赖')}
            </span>
            <span className="flex items-center gap-1">
              <span className="inline-block w-4 border-t border-dashed border-muted-foreground" aria-hidden="true" />
              {t('虚线：由交付消息推断')}
            </span>
          </span>
        )}
      </div>
      <div className="flex snap-x gap-2 overflow-x-auto pb-1 md:grid md:grid-cols-2 md:overflow-visible xl:grid-cols-3">
        {groups.map((g) => {
          const byId = new Map(g.tasks.map((task) => [task.id, task]))
          const counts = new Map<string, number>()
          for (const c of g.sources) counts.set(`${c.groupId}:${c.seq}`, c.taskIds.length)
          return (
            <div key={g.groupId} className="flex w-full min-w-0 shrink-0 snap-start flex-col gap-1 rounded-card border border-border bg-card p-2 [content-visibility:auto] md:shrink">
              <h3 className="flex min-w-0 items-baseline gap-2 px-0.5 text-[12.5px] font-medium text-foreground">
                <span className="min-w-0 truncate">{g.groupName || g.groupId}</span>
                <span className="shrink-0 text-[11.5px] font-normal text-muted-foreground tabular-nums">{g.tasks.length}</span>
              </h3>
              {g.tasks.length <= TASK_GRAPH_LIMIT || g.edges.length > 0 ? (
                <TaskGraph group={g} byId={byId} counts={counts} onJump={onJump} />
              ) : (
                <ul className="flex flex-col gap-1">
                  {g.tasks.map((task) => (
                    <PlainTaskRow key={task.id} task={task} group={g} byId={byId} counts={counts} onJump={onJump} />
                  ))}
                </ul>
              )}
            </div>
          )
        })}
      </div>
    </section>
  )
}

/**
 * The workstreams view: pinned decisions, a page-level view switcher (global flow by default,
 * all items, all detail events), every line with all its items and step graphs, automatic
 * grouping provenance for missing parents, and ordinary tasks side by side per group.
 */
export function LinesView({ onJump, className }: { onJump: (gid: string, seq: number) => void; className?: string }) {
  const tick = useSettled(useStore((s) => s.taskTick))
  const me = useStore((s) => s.me)
  const groups = useStore((s) => s.groups)
  const groupsLoaded = useStore((s) => s.groupsLoaded)
  const membership = useMemo(() => (groupsLoaded ? groups.map((g) => g.id).sort().join(',') : null), [groupsLoaded, groups])
  const visibleGroupIds = useMemo(() => (membership === null ? null : new Set(membership.split(','))), [membership])
  const [rawTasks, setRawTasks] = useState<Task[] | null>(null)
  const [events, setEvents] = useState<TimelineEvent[]>([])
  const [people, setPeople] = useState<Record<string, TimelinePerson>>({})
  const [err, setErr] = useState('')
  const [truncated, setTruncated] = useState(false)
  const [toggled, setToggled] = useState<Set<string>>(() => new Set())
  const [tab, setTab] = useState<'flow' | 'items' | 'detail'>('flow')
  const [picked, setPicked] = useState<(ItemRef & { groupId: string }) | null>(null)
  const [allGraphs, setAllGraphs] = useState(false)
  const [jobs, setJobs] = useState<WsJob[]>([])
  const [snapshot, setSnapshot] = useState<WsWorking[]>([])
  const liveWorking = useStore((s) => s.working)
  const liveInfo = useStore((s) => s.workingInfo)
  const scope = `${me?.id ?? ''}:${membership ?? ''}`
  const scopeRef = useRef('')

  useEffect(() => {
    const ac = new AbortController()
    const changed = scopeRef.current !== scope
    scopeRef.current = scope
    if (changed) {
      setRawTasks(null)
      setEvents([])
      setPeople({})
      setJobs([])
      setSnapshot([])
      setPicked(null)
      setToggled(new Set())
      setAllGraphs(false)
    }
    setErr('')
    const opts = { signal: ac.signal }
    const load = async () => {
      const history = await api<Record<string, unknown>>('GET', '/workstream?tasks=1', undefined, opts)
      // Older servers do not include tasks in the snapshot.
      const board = Array.isArray(history.tasks) ? history
        : await api<Record<string, unknown>>('GET', '/tasks?status=all', undefined, opts)
      return { board, history }
    }
    load().then(
      ({ board, history }) => {
        if (ac.signal.aborted || scopeRef.current !== scope) return
        const data = normalizeWorkstream(history)
        const list = normalizeTasks(board.tasks)
        setRawTasks(list)
        setEvents(data.events)
        setPeople(data.people)
        setJobs(data.jobs)
        setSnapshot(data.working)
        setTruncated(taskListTruncated(list.length, Boolean(board.truncated || history.truncated), board === history))
      },
      (e) => {
        if (!ac.signal.aborted && scopeRef.current === scope) setErr(errorText(e))
      },
    )
    return () => ac.abort()
  }, [tick, scope])

  const tasks = useMemo(() => (rawTasks ? visibleTasksForGroups(rawTasks, visibleGroupIds) : null), [rawTasks, visibleGroupIds])
  const visibleEvents = useMemo(() => visibleEventsForGroups(events, visibleGroupIds), [events, visibleGroupIds])
  // Agents at work in a group right now (running, or a background job there): their steps there
  // are not stalled. Keyed as a string so the tree is rebuilt only when the set changes.
  const shared = useMemo(() => sharedDoing(tasks ?? []), [tasks])
  const ctx = useMemo<WorkstreamContext>(() => {
    const names = new Map(groups.map((g) => [g.id, g.name]))
    const working = visibleWorking(names, liveWorking, liveInfo, snapshot)
    return { working, jobs: jobs.filter((job) => names.has(job.groupId)), shared, groupName: (gid: string) => names.get(gid) ?? '' }
  }, [liveWorking, liveInfo, snapshot, jobs, groups, shared])
  // Background jobs can stay "running" after an unreported failure; they don't suppress stalls.
  const busyKey = useMemo(() => Object.entries(ctx.working)
    .flatMap(([gid, agents]) => Object.keys(agents).map((id) => `${gid}/${id}`))
    .sort().join('\n'), [ctx.working])
  const ws = useMemo(() => buildWorkstreams(tasks ?? [], visibleEvents, Date.now(), new Set(busyKey ? busyKey.split('\n') : [])), [tasks, visibleEvents, busyKey])
  const flowLines = useMemo(() => {
    const complete = (line: Line) => line.tasks.every((task) => task.status === 'done')
    return [...ws.lines].sort((a, b) => Number(complete(a)) - Number(complete(b)))
  }, [ws])
  const allItems = useMemo(() => flowLines.flatMap((line) => line.items)
    .sort((a, b) => Number(itemStatus(a) === 'done') - Number(itemStatus(b) === 'done')), [flowLines])
  const graphSplit = useMemo(() => splitFlowGraphs(allItems, allGraphs), [allItems, allGraphs])
  const inlineKeys = useMemo(() => new Set(graphSplit.shown), [graphSplit])
  const byId = useMemo(() => new Map(tasks?.map((task) => [task.id, task])), [tasks])
  const pickedLine = ws.lines.find((line) => line.groupId === picked?.groupId && line.name === picked?.line)
  const pickedItem = pickedLine?.items.find((item) => item.name === picked?.item)
  const openRef = (groupId: string, r: ItemRef) => setPicked({ ...r, groupId })
  const toggleLine = (name: string) =>
    setToggled((prev) => {
      const next = new Set(prev)
      if (next.has(name)) next.delete(name)
      else next.add(name)
      return next
    })
  const pinned = useMemo(() => ws.lines.flatMap((l) => l.decisions.map((d) => ({ ...d, line: `${l.name} · ${groupLabel(l)}` }))).sort((a, b) => b.at - a.at), [ws])

  if (err) return <Empty>{err}</Empty>
  if (!tasks || scopeRef.current !== scope)
    return (
      <div className={cn('grid place-items-center py-10', className)}>
        <LoaderCircle className="size-4 animate-spin text-muted-foreground" aria-label={t('加载中')} />
      </div>
    )
  const empty = !ws.lines.length && !ws.groups.length && !ws.unclassified.length
  if (empty && !truncated)
    return (
      <Empty icon={<GitBranch />} title={t('还没有任务')}>
        {t('任务标题以【主线】【主线·事项】【主线·事项·步骤】开头时，会按主线展示；其他任务按群并列显示。')}
      </Empty>
    )

  return (
    <div className={cn('flex flex-col gap-2', className)}>
      {truncated && <p role="status" className="text-xs text-warning">{t('仅显示最近的记录，较早的任务或进展可能缺失。')}</p>}
      {pinned.length > 0 && (
        <section className="flex flex-col gap-1 rounded-card border border-border bg-card p-2">
          <h2 className="px-0.5 text-[12.5px] font-medium text-foreground">{t('待你决定')}</h2>
          <ul className="flex flex-col">
            {pinned.map((d) => (
              <li key={`${d.groupId}-${d.seq}-${d.at}`}>
                <button type="button" onClick={() => d.seq && onJump(d.groupId, d.seq)} className="flex w-full min-w-0 items-baseline gap-2 rounded-[6px] px-1.5 py-1 text-left text-[12.5px] hover:bg-accent">
                  <span className="min-w-0 flex-1 truncate text-foreground">{d.title}</span>
                  <span className="shrink-0 text-[11.5px] text-muted-foreground">{d.line}</span>
                  <span className="shrink-0 text-[11.5px] text-muted-foreground tabular-nums">{dayLabel(d.at).date}</span>
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}

      <Segmented
        label={t('显示方式')}
        value={tab}
        onValueChange={(v) => setTab(v as typeof tab)}
        options={[
          { value: 'flow', label: t('流程图') },
          { value: 'items', label: t('事项') },
          { value: 'detail', label: t('明细') },
        ]}
      />

      {tab === 'flow' && (
        <>
          {ws.lines.length > 0 && (
            <div className="flex flex-col gap-2">
              {flowLines.map((line) => (
                <LineSection
                  key={line.key}
                  line={line}
                  inlineKeys={inlineKeys}
                  ctx={ctx}
                  byId={byId}
                  people={people}
                  onOpen={(r) => openRef(line.groupId, r)}
                  collapsed={toggled.has(line.key) !== line.tasks.every((task) => task.status === 'done')}
                  onToggle={() => toggleLine(line.key)}
                />
              ))}
            </div>
          )}
          {graphSplit.rest.length > 0 && (
            <button type="button" onClick={() => setAllGraphs(true)} className="self-start text-xs text-brand hover:underline">
              {t('显示其余 {n} 个事项的流程图', { n: graphSplit.rest.length })}
            </button>
          )}
          <PlainGroups groups={ws.groups} onJump={onJump} />
        </>
      )}
      {tab === 'items' && <ItemsTab lines={ws.lines} onOpen={openRef} />}
      {tab === 'detail' && <DetailTab lines={ws.lines} events={visibleEvents} people={people} />}

      {pickedLine && pickedItem && (
        <ItemGraph
          key={JSON.stringify([pickedLine.key, pickedItem.name, picked?.step, picked?.stepKey])}
          line={pickedLine}
          item={pickedItem}
          initialStep={picked?.step}
          initialStepKey={picked?.stepKey}
          events={visibleEvents}
          people={people}
          ctx={ctx}
          onOpenItem={(r) => openRef(pickedLine.groupId, r)}
          onClose={() => setPicked(null)}
          onJump={onJump}
        />
      )}
    </div>
  )
}
