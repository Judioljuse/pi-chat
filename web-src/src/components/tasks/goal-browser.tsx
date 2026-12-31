import { useDecisionStatus } from '@/components/chat/use-decision-status'
import { useDeferredValue, useEffect, useMemo, useState } from 'react'
import { ChevronDown, Link2, ListChecks, LoaderCircle, Play, Search, SlidersHorizontal, X } from 'lucide-react'
import { Empty } from '@/components/pichat/page'
import { Segmented } from '@/components/pichat/segmented'
import { Popover, PopoverTrigger, PopoverContent } from '@/components/ui/popover'
import { api } from '@/lib/api'
import { BlockTime } from './block-time'
import { LegacyTriage } from './legacy-triage'
import { fmtDateTime, fmtTime } from '@/lib/format'
import { navigate } from '@/lib/router'
import { fail, notify, useStore } from '@/lib/store'
import { locale, t, tp } from '@/lib/t'
import { isOpen, sortTasks, type Task } from '@/lib/tasks'
import { orgSections, type ChartAgent } from '@/lib/timeline'
import { cn } from '@/lib/utils'
import {
  anchored,
  attention,
  closed,
  goalPath,
  goalStructure,
  goalType,
  sourcePath,
  type GoalSection,
  type GoalStructure,
  type GoalType,
  type WorkGoal,
  type WorkJob,
  type WorkLiveTurn,
  type Workstream,
} from '@/lib/work-goals'
import type { TaskRenderer } from './task-row'
import { GoalDetail, PhaseTag, StructBadge, TypeBadge } from './goal-detail'
import { CreateWorkstreamButton } from './workstream-dialog'

type Chart = { orgs: { id: string; name: string }[]; chart: ChartAgent[] }
const empty = {
  topic: '',
  group: '',
  owner: '',
  status: 'all',
  org: '',
  q: '',
  byOrg: false,
  structure: 'all' as 'all' | GoalStructure,
  taskType: 'all' as 'all' | GoalType,
}
export type Filters = typeof empty

function matches(g: WorkGoal, f: Filters, chart: Chart, task?: Task) {
  if (f.structure !== 'all' && goalStructure(g) !== f.structure) return false
  if (f.taskType !== 'all' && goalType(g) !== f.taskType) return false
  const parts = task ? g.parts.filter((x) => x.task?.id === task.id) : g.parts
  const phase = task ? parts[0]?.phase || g.phase : g.phase
  if ((f.status === 'open' && closed(phase)) || (f.status === 'done' && !closed(phase))) return false
  if (f.status === 'decision' && !g.decisions.some((x) => !task || x.taskId === task.id)) return false
  if (f.status === 'blocked' && !attention(phase) && !parts.some((x) => x.task?.status === 'blocked' || attention(x.phase)))
    return false
  if (f.group && !(task ? task.groupId === f.group : g.groupIds.includes(f.group))) return false
  if (f.topic && !parts.some((x) => x.task?.reading?.topic === f.topic)) return false
  const people = parts.flatMap((x) => [x.personId, x.task?.assignee?.id || ''])
  if (!task) people.push(...g.plans.flatMap((p) => [p.lead, ...p.steps.map((x) => x.reviewer || '')]))
  if (f.owner && !people.includes(f.owner)) return false
  if (f.org && !chart.chart.some((x) => x.orgId === f.org && people.includes(x.id))) return false
  const q = f.q.trim().toLowerCase()
  if (!q) return true
  return [
    g.title,
    ...(!task ? [g.lead, g.summary, ...g.plans.flatMap((p) => [p.goal, ...Object.values(p.names)])] : []),
    ...parts.flatMap((p) => [
      p.title,
      p.person,
      p.progress,
      p.task?.title,
      p.task?.groupName,
      p.task?.goal,
      p.task?.blockedBy,
      p.task?.note,
      ...Object.values(p.task?.reading ?? {}),
    ]),
  ].some((x) => x?.toLowerCase().includes(q))
}

interface Props {
  selected?: string
  goals: WorkGoal[]
  workstreams?: Workstream[]
  jobs?: WorkJob[]
  working?: WorkLiveTurn[]
  allTasks?: Task[]
  onReload?: () => void
  onJump?: (gid: string, seq: number) => void
  list: boolean
  onList: (v: boolean) => void
  render: TaskRenderer
  filters: Filters
  setFilters: (v: Filters) => void
}
export function GoalBrowser({ selected, goals, workstreams = [], jobs = [], working = [], allTasks = [], onReload = () => {}, onJump = () => {}, list, onList, render, filters, setFilters }: Props) {
  const { status, stale } = useDecisionStatus()
  const me = useStore((s) => s.me?.id)
  const groups = useStore((s) => s.groups)
  const [chart, setChart] = useState<Chart>({ orgs: [], chart: [] })
  const [filtersOpen, open] = useState(false)
  const [historyOpen, setHistoryOpen] = useState(false)
  const [resuming, setResuming] = useState('')
  const [limit, setLimit] = useState(80)
  useEffect(() => {
    const ac = new AbortController()
    api<Chart>('GET', '/orgs/chart', undefined, { signal: ac.signal }).then(
      (data) => {
        if (!ac.signal.aborted) setChart({ orgs: data.orgs ?? [], chart: data.chart ?? [] })
      },
      () => {},
    )
    return () => ac.abort()
  }, [])
  const current = useDeferredValue(filters)
  const update = (f: Partial<Filters>) => {
    const next = { ...filters, ...f }
    setFilters(next)
    setLimit(80)
    if (selected && !goals.some((g) => anchored(g, selected) && matches(g, next, chart))) {
      onList(false)
      navigate('#/tasks')
    }
  }
  const filtered = useMemo(
    () => (list && !selected ? [] : goals.filter((g) => matches(g, current, chart))),
    [goals, current, chart, list, selected],
  )
  const cards = useMemo(
    () => (!list ? [] : sortTasks(goals.flatMap((g) => g.tasks.filter((x) => matches(g, current, chart, x))))),
    [goals, current, chart, list],
  )
  const sections = useMemo(
    () => (list && current.byOrg ? orgSections(cards.slice(0, limit), chart.orgs, chart.chart, me) : null),
    [cards, current.byOrg, chart, me, limit, list],
  )
  const people = useMemo(() => {
    const all = new Map<string, string>()
    for (const goal of goals) {
      for (const p of goal.plans) for (const [id, name] of Object.entries(p.names)) all.set(id, name)
      for (const x of goal.tasks) if (x.assignee) all.set(x.assignee.id, x.assignee.name)
    }
    return [...all].filter(([id]) => id !== me).sort((a, b) => a[1].localeCompare(b[1], locale()))
  }, [goals, me])
  const topics = useMemo(() => {
    const names = new Set<string>()
    for (const g of goals) for (const task of g.tasks) if (task.reading?.topic) names.add(task.reading.topic)
    return [...names].sort((a, b) => a.localeCompare(b, locale()))
  }, [goals])
  const used = useMemo(() => new Set(goals.flatMap((g) => g.groupIds)), [goals])
  const active = selected ? goals.find((g) => anchored(g, selected)) : filtered[0]
  const total = list && !selected ? cards.length : filtered.length
  const flags = !!(
    filters.topic ||
    filters.group ||
    filters.owner ||
    filters.status !== 'all' ||
    filters.org ||
    filters.structure !== 'all' ||
    filters.taskType !== 'all'
  )
  const fields = 'h-9 min-w-0 rounded-control border border-border bg-card px-2 text-sm'
  const sectionsDef: { key: GoalSection; title: string }[] = [
    { key: 'attention', title: t('需要你介入') },
    { key: 'active', title: t('正在推进') },
    { key: 'trouble', title: t('团队排障中') },
    { key: 'recentClosed', title: t('近期结项（3 天内）') },
    { key: 'history', title: t('更早历史') },
  ]
  const grouped = useMemo(() => {
    const map: Record<GoalSection, WorkGoal[]> = { attention: [], active: [], trouble: [], recentClosed: [], history: [] }
    for (const goal of filtered) map[goal.section || 'active'].push(goal)
    return map
  }, [filtered])
  const currentCount = grouped.attention.length + grouped.active.length + grouped.trouble.length + grouped.recentClosed.length
  const historical = grouped.history.length
  const showHistory = historyOpen || !!current.q.trim() || current.status === 'done'
  const resumeGoal = async (g: WorkGoal) => {
    const targets = g.tasks.filter((x) => isOpen(x) && (x.dispatchState === 'legacy_paused' || x.dispatchState === 'escalated'))
    if (!targets.length || resuming) return
    setResuming(g.id)
    try {
      for (const task of targets) await api('POST', `/tasks/${encodeURIComponent(task.id)}/resume-dispatch`, {})
      notify(t('自动调度已恢复'))
      onReload()
    } catch (e) {
      fail(e)
    } finally {
      setResuming('')
    }
  }
  const detail = !!selected
  const showList = list && !detail
  const controls = (
    <div className="flex min-w-0 items-center gap-2">
      <div className="relative min-w-0 flex-1">
        <Search className="pointer-events-none absolute top-2.5 left-2.5 size-4 text-muted-foreground" />
        <input
          value={filters.q}
          onChange={(e) => update({ q: e.target.value })}
          placeholder={t('搜索目标、任务或成员')}
          aria-label={t('搜索目标、任务或成员')}
          className={cn(fields, 'w-full px-8 text-base md:text-[13px]')}
        />
        {filters.q && (
          <button
            type="button"
            onClick={() => update({ q: '' })}
            aria-label={t('清空搜索')}
            className="absolute top-0 right-0 grid size-9 place-items-center text-muted-foreground"
          >
            <X className="size-4" />
          </button>
        )}
      </div>
      <Popover open={filtersOpen} onOpenChange={open}>
        <PopoverTrigger asChild>
          <button
            aria-label={t('筛选')}
            className={cn(
              fields,
              'flex shrink-0 items-center gap-1.5 text-[13px] hover:bg-accent',
              flags && 'border-brand/50 bg-tag text-brand',
            )}
          >
            <SlidersHorizontal className="size-3.5" />
            {flags ? t('已筛选') : t('筛选')}
          </button>
        </PopoverTrigger>
        <PopoverContent
          align="end"
          className="grid max-h-[min(80dvh,var(--radix-popover-content-available-height,80dvh))] w-[min(18rem,88vw)] gap-3 overflow-y-auto rounded-card p-4 text-[13px]"
        >
          <label className="grid gap-1">
            {t('状态')}
            <select className={fields} value={filters.status} onChange={(e) => update({ status: e.target.value })}>
              <option value="all">{t('全部')}</option>
              <option value="open">{t('未完成')}</option>
              <option value="decision">{t('等你决定')}</option>
              <option value="blocked">{t('受阻')}</option>
              <option value="done">{t('已结束')}</option>
            </select>
          </label>
          {(topics.length > 0 || filters.topic) && (
            <label className="grid gap-1">
              {t('主题')}
              <select className={fields} value={filters.topic} onChange={(e) => update({ topic: e.target.value })}>
                <option value="">{t('全部')}</option>
                {filters.topic && !topics.includes(filters.topic) && <option value={filters.topic}>{filters.topic}</option>}
                {topics.map((name) => (
                  <option key={name} value={name}>
                    {name}
                  </option>
                ))}
              </select>
            </label>
          )}
          <label className="grid gap-1">
            {t('负责人')}
            <select className={fields} value={filters.owner} onChange={(e) => update({ owner: e.target.value })}>
              <option value="">{t('全部')}</option>
              <option value={me}>{t('我负责的')}</option>
              {people.map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </select>
          </label>
          <label className="grid gap-1">
            {t('群聊')}
            <select className={fields} value={filters.group} onChange={(e) => update({ group: e.target.value })}>
              <option value="">{t('全部')}</option>
              {groups
                .filter((g) => used.has(g.id))
                .map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name || t('私聊')}
                  </option>
                ))}
            </select>
          </label>
          {!!chart.orgs.length && (
            <label className="grid gap-1">
              {t('组织')}
              <select className={fields} value={filters.org} onChange={(e) => update({ org: e.target.value })}>
                <option value="">{t('全部')}</option>
                {chart.orgs.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
              </select>
            </label>
          )}
          {showList && (
            <label className="flex gap-2">
              <input type="checkbox" checked={filters.byOrg} onChange={(e) => update({ byOrg: e.target.checked })} />
              {t('按组织')}
            </label>
          )}
          <div className="flex items-center justify-between">
            <button className="p-1 text-brand" onClick={() => update(empty)}>
              {t('重置')}
            </button>
            <button className="rounded-control bg-primary px-4 py-2 text-primary-foreground" onClick={() => open(false)}>
              {t('完成')}
            </button>
          </div>
        </PopoverContent>
      </Popover>
    </div>
  )
  const noResults =
    current.status === 'decision' && (status !== 'fresh' || stale) ? (
      <p role="status" className="p-3 text-[13px] text-muted-foreground">
        {stale ? t('暂时无法核对待决定事项，正在重新连接。') : t('加载中')}
      </p>
    ) : (
      <Empty icon={<ListChecks />} title={goals.length && (flags || filters.q) ? t('没有匹配的任务') : t('没有任务')}>
        {goals.length && (flags || filters.q) ? (
          <button className="text-brand" onClick={() => update(empty)}>
            {t('清除筛选')}
          </button>
        ) : (
          t('在群聊里点「任务」新建，或者在消息上选「转为任务」。')
        )}
      </Empty>
    )
  return (
    <div className="@container/browser flex min-h-0 min-w-0 flex-1">
      <section
        className={cn(
          'flex min-h-0 w-full flex-col',
          !showList &&
            '@min-[740px]/browser:w-[34%] @min-[740px]/browser:min-w-[295px] @min-[740px]/browser:max-w-[385px] @min-[740px]/browser:border-r @min-[740px]/browser:border-border @min-[740px]/browser:bg-muted/15',
          detail && 'hidden @min-[740px]/browser:flex',
        )}
      >
        <div className="mx-auto w-full max-w-[820px] space-y-3 px-4 pt-4 pb-2">
          <div className="flex items-center justify-between gap-2">
            <Segmented
              label={t('显示方式')}
              value={showList ? 'list' : 'overview'}
              onValueChange={(s) => {
                onList(s === 'list')
                if (selected) navigate('#/tasks')
              }}
              options={[
                { value: 'overview', label: t('总览') },
                { value: 'list', label: t('清单') },
              ]}
            />
            <div className="flex items-center gap-2">
              {!__PICHAT_DEMO__ && <CreateWorkstreamButton onDone={onReload} />}
              {total > 0 && (
                <span className="text-[12px] text-muted-foreground tabular-nums">
                  {showList
                    ? tp('{n} 个任务', total)
                    : !flags && !current.q && historical >= 10 && currentCount > 0
                      ? tp('先看 {n} 项', currentCount)
                      : tp('{n} 个目标', total)}
                </span>
              )}
            </div>
          </div>
          {controls}
          <div className="space-y-1.5">
            <div className="flex items-center gap-1 overflow-x-auto [scrollbar-width:none]" role="group" aria-label={t('按结构筛选')}>
              {([
                ['all', t('全部')],
                ['line', t('主线')],
                ['single', t('独立任务')],
              ] as const).map(([val, label]) => (
                <button
                  key={val}
                  type="button"
                  aria-pressed={filters.structure === val}
                  onClick={() => update({ structure: val })}
                  className={cn(
                    'h-7 shrink-0 rounded-control border px-2.5 text-[12px] font-medium whitespace-nowrap transition-colors',
                    filters.structure === val
                      ? 'border-brand/35 bg-tag text-brand'
                      : 'border-transparent text-body hover:bg-accent hover:text-foreground',
                  )}
                >
                  {label}
                </button>
              ))}
            </div>
            <div className="flex items-center gap-1 overflow-x-auto [scrollbar-width:none]" role="group" aria-label={t('按类型筛选')}>
              {([
                ['all', t('全部类型')],
                ['recurring', t('周期')],
                ['swarm', t('Swarm 协作')],
                ['normal', t('普通')],
              ] as const).map(([val, label]) => (
                <button
                  key={val}
                  type="button"
                  aria-pressed={filters.taskType === val}
                  onClick={() => update({ taskType: val })}
                  className={cn(
                    'h-7 shrink-0 rounded-control border px-2.5 text-[12px] font-medium whitespace-nowrap transition-colors',
                    filters.taskType === val
                      ? 'border-brand/35 bg-tag text-brand'
                      : 'border-transparent text-body hover:bg-accent hover:text-foreground',
                  )}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
          {!showList && allTasks.length > 0 && <LegacyTriage tasks={allTasks} onDone={onReload} />}
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain" data-goal-list>
          <div className="mx-auto w-full max-w-[820px] space-y-2 px-2.5 pb-10">
            {!total ? (
              noResults
            ) : showList ? (
              sections ? (
                sections.map((sec) => (
                  <section key={sec.key} className="space-y-2 px-1 py-2">
                    <h2 className="font-medium">
                      {sec.name} · {sec.count}
                    </h2>
                    {sec.people.map((p) => (
                      <div key={p.key}>
                        <h3
                          className="py-2 text-[13px] text-muted-foreground"
                          style={{ paddingInlineStart: 8 + Math.min(p.depth, 4) * 12 }}
                        >
                          {p.name} {p.title}
                        </h3>
                        <ul>{p.tasks.map((x) => render(x))}</ul>
                      </div>
                    ))}
                  </section>
                ))
              ) : (
                <ul className="divide-y divide-border">{cards.slice(0, limit).map((x) => render(x))}</ul>
              )
            ) : (
              sectionsDef.map(({ key, title }) => {
                const allRows = grouped[key]
                if (!allRows.length) return null
                const isHistory = key === 'history'
                if (isHistory && !showHistory) {
                  return (
                    <section key={key} className="pt-2">
                      <button
                        type="button"
                        onClick={() => setHistoryOpen(true)}
                        className="flex w-full items-center justify-between rounded-control px-3 py-2 text-[12px] font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                      >
                        <span className="tabular-nums">{title} ({allRows.length})</span>
                        <ChevronDown className="size-4 -rotate-90" />
                      </button>
                    </section>
                  )
                }
                const rows = isHistory ? allRows.slice(0, limit) : allRows
                return (
                  <section key={key} className="space-y-1">
                    <div className="flex items-center justify-between px-2 pt-3 pb-1">
                      <h2 className="flex items-baseline gap-2 text-[12px] font-medium text-muted-foreground">
                        <span>{title}</span>
                        <span className="tabular-nums">{allRows.length}</span>
                      </h2>
                      {isHistory && !current.q.trim() && current.status !== 'done' && (
                        <button
                          type="button"
                          onClick={() => setHistoryOpen(false)}
                          className="text-[12px] text-muted-foreground hover:text-foreground"
                        >
                          {t('收起')}
                        </button>
                      )}
                    </div>
                    {rows.map((g) => (
                      <div
                        key={g.id}
                        data-goal-row={g.id}
                        aria-current={active === g ? 'true' : undefined}
                        className={cn(
                          'rounded-card border border-transparent px-3 py-3 text-[13px] [overflow-wrap:anywhere] transition-colors hover:bg-accent',
                          active === g && '@min-[740px]/browser:border-brand/20 @min-[740px]/browser:bg-tag/75',
                        )}
                      >
                        <a href={goalPath(g.id)} className="block space-y-1.5">
                          <div className="flex items-center justify-between gap-2">
                            <span className="flex min-w-0 flex-wrap items-center gap-1">
                              <StructBadge goal={g} />
                              <TypeBadge type={goalType(g)} />
                            </span>
                            <PhaseTag phase={g.phase} />
                          </div>
                          <span className="line-clamp-2 block min-w-0 text-[14px] font-semibold">{g.title}</span>
                          {g.brief ? (
                            <div className="space-y-1 text-[12px] leading-5">
                              <p className="line-clamp-2 text-body">{g.brief.now}</p>
                              {g.brief.blocker && (
                                <p className="line-clamp-1 text-warning">{t('卡点：{text}', { text: g.brief.blocker })}</p>
                              )}
                              <p className="line-clamp-1 text-muted-foreground">{t('下一步：{text}', { text: g.brief.next })}</p>
                            </div>
                          ) : (
                            <p className="line-clamp-2 leading-[1.55] text-body">{g.summary}</p>
                          )}
                          {!!g.externalDeps?.length && (
                            <div className="flex flex-wrap gap-1">
                              {g.externalDeps.slice(0, 2).map((ed) => (
                                <span
                                  key={ed.id}
                                  className="inline-flex max-w-full items-center gap-1 rounded-chip bg-muted px-2 py-0.5 text-[12px] text-muted-foreground"
                                >
                                  <Link2 className="size-3 shrink-0" />
                                  <span className="truncate">{t('依赖：{title}', { title: ed.title })}</span>
                                </span>
                              ))}
                            </div>
                          )}
                          {g.interruption && (
                            <div className="flex items-center gap-1.5">
                              <BlockTime since={g.interruption.since} exact />
                            </div>
                          )}
                          <div className="flex min-w-0 items-center gap-1.5 text-[12px] text-muted-foreground">
                            <span className="min-w-0 flex-1 truncate">
                              {[g.lineCaption && g.lineCaption !== g.title && g.lineCaption, g.tasks[0]?.groupName || g.lead]
                                .filter(Boolean)
                                .join(' · ')}
                            </span>
                            {!!g.updated && (
                              <span className="shrink-0 tabular-nums">{t('{time} 更新', { time: fmtDateTime(g.updated) })}</span>
                            )}
                          </div>
                          {(!!g.check || (!g.interruption && !!g.created && g.created !== g.updated)) && (
                            <div className="flex flex-wrap gap-x-2 text-[12px] text-muted-foreground tabular-nums">
                              {!g.interruption && !!g.created && g.created !== g.updated && (
                                <span>{t('{time} 创建', { time: fmtDateTime(g.created) })}</span>
                              )}
                              {!!g.check && <span>{t('下次检查 {time}', { time: fmtTime(g.check) })}</span>}
                            </div>
                          )}
                        </a>
                        {(g.decisions.length > 0 || g.breakerPaused || g.legacyPaused) && (
                          <div className="mt-2 flex flex-wrap items-center gap-2">
                            {g.decisions.length > 0 && (
                              <a
                                href={sourcePath(g.decisions[0].groupId, g.decisions[0].seq)}
                                className="inline-flex h-8 items-center rounded-control bg-brand px-3 text-[12px] font-medium text-primary-foreground transition-opacity hover:opacity-90"
                              >
                                {t('去决定')}
                              </a>
                            )}
                            {(g.breakerPaused || g.legacyPaused) && (
                              <button
                                type="button"
                                disabled={resuming === g.id}
                                onClick={() => resumeGoal(g)}
                                className="inline-flex h-8 items-center gap-1 rounded-control border border-border bg-card px-3 text-[12px] font-medium text-foreground transition-colors hover:bg-accent disabled:opacity-50"
                              >
                                <Play className="size-3" />
                                {t('恢复调度')}
                              </button>
                            )}
                          </div>
                        )}
                      </div>
                    ))}
                  </section>
                )
              })
            )}
            {(showList ? cards.length > limit : showHistory && grouped.history.length > limit) && (
              <button className="w-full py-3 text-[13px] text-brand" onClick={() => setLimit((n) => n + 80)}>
                {t('加载更多')}
              </button>
            )}
          </div>
        </div>
      </section>
      {!showList && (
        <div key={active?.id} className={cn('min-w-0 flex-1 overflow-y-auto', !detail && 'hidden @min-[740px]/browser:block')}>
          {detail && (
            <a href="#/tasks" className="hidden px-4 pt-4 text-brand min-[900px]:inline-flex @min-[740px]/browser:!hidden">
              {t('返回任务')}
            </a>
          )}
          {active ? (
            <GoalDetail goal={active} workstreams={workstreams} jobs={jobs} working={working} allTasks={allTasks} render={render} onReload={onReload} onJump={onJump} />
          ) : selected ? (
            <Empty title={t('无法打开这个目标')}>
              <a className="text-brand" href="#/tasks">
                {t('返回任务')}
              </a>
            </Empty>
          ) : (
            !!total && <LoaderCircle className="mx-auto mt-8 size-5 animate-spin" />
          )}
        </div>
      )}
    </div>
  )
}

export const initialFilters = empty
