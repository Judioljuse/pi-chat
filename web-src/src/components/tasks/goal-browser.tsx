import { useDecisionStatus } from '@/components/chat/use-decision-status'
import { useDeferredValue, useEffect, useMemo, useState } from 'react'
import { FolderOpen, ListChecks, LoaderCircle, Search, SlidersHorizontal, Users, X } from 'lucide-react'
import { Empty } from '@/components/pichat/page'
import { Segmented } from '@/components/pichat/segmented'
import { Popover, PopoverTrigger, PopoverContent } from '@/components/ui/popover'
import { api } from '@/lib/api'
import { BlockTime } from './block-time'
import { fmtDateTime, fmtTime } from '@/lib/format'
import { navigate } from '@/lib/router'
import { useStore } from '@/lib/store'
import { locale, t, tp } from '@/lib/t'
import { sortTasks, type Task } from '@/lib/tasks'
import { orgSections, type ChartAgent } from '@/lib/timeline'
import { cn } from '@/lib/utils'
import { anchored, attention, closed, goalPath, goalRank, type WorkGoal } from '@/lib/work-goals'
import type { TaskRenderer } from './task-row'
import { GoalDetail, kindLabel, PhaseTag } from './goal-detail'

type Chart = { orgs: { id: string; name: string }[]; chart: ChartAgent[] }
const empty = { topic: '', group: '', owner: '', status: 'all', org: '', q: '', byOrg: false }
export type Filters = typeof empty

function matches(g: WorkGoal, f: Filters, chart: Chart, task?: Task) {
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
  list: boolean
  onList: (v: boolean) => void
  render: TaskRenderer
  filters: Filters
  setFilters: (v: Filters) => void
}
export function GoalBrowser({ selected, goals, list, onList, render, filters, setFilters }: Props) {
  const { status, stale } = useDecisionStatus()
  const me = useStore((s) => s.me?.id)
  const groups = useStore((s) => s.groups)
  const [chart, setChart] = useState<Chart>({ orgs: [], chart: [] })
  const [filtersOpen, open] = useState(false)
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
  const flags = !!(filters.topic || filters.group || filters.owner || filters.status !== 'all' || filters.org)
  const fields = 'h-9 min-w-0 rounded-control border border-border bg-card px-2 text-sm'
  const headings = [
    t('等你决定'),
    t('遇到困难'),
    t('主线与协作'),
    t('独立任务'),
    t('至少 7 天未更新'),
    t('暂缓、值守与旧记录'),
    t('已结束'),
  ]
  const sizes = useMemo(() => {
    const counts = Array<number>(7).fill(0)
    for (const goal of filtered) counts[goalRank(goal)]++
    return counts
  }, [filtered])
  const currentCount = sizes[0] + sizes[1] + sizes[2] + sizes[3]
  const historical = sizes[4] + sizes[5] + sizes[6]
  const page = filtered.slice(0, limit)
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
          {controls}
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
              headings.map((title, i) => {
                const rows = page.filter((g) => goalRank(g) === i)
                if (!rows.length) return null
                return (
                  <section key={i} className="space-y-1">
                    <h2 className="flex items-baseline gap-2 px-2 pt-3 pb-1 text-[12px] font-medium text-muted-foreground">
                      <span>{title}</span>
                      {sizes[i] > 1 && <span className="tabular-nums">{sizes[i]}</span>}
                    </h2>
                    {rows.map((g) => (
                      <a
                        key={g.id}
                        href={goalPath(g.id)}
                        data-goal-row={g.id}
                        aria-current={active === g ? 'true' : undefined}
                        className={cn(
                          'block space-y-1.5 rounded-card border border-transparent px-3 py-3 text-[13px] [overflow-wrap:anywhere] hover:bg-accent',
                          active === g && '@min-[740px]/browser:border-brand/20 @min-[740px]/browser:bg-tag/75',
                        )}
                      >
                        <div className="flex items-start justify-between gap-2">
                          <span className="line-clamp-2 min-w-0 text-sm font-semibold">{g.title}</span>
                          <PhaseTag phase={g.phase} />
                        </div>
                        <p className="line-clamp-2 leading-[1.55] text-body">{g.summary}</p>
                        {g.interruption && (
                          <div className="flex items-center gap-1.5">
                            <BlockTime since={g.interruption.since} exact />
                          </div>
                        )}
                        <div className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
                          {g.kind === 'team' ? (
                            <Users className="size-3.5 shrink-0" />
                          ) : (
                            <FolderOpen className="size-3.5 shrink-0" />
                          )}
                          <span>{kindLabel(g)}</span>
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
                          <div className="flex flex-wrap gap-x-2 text-xs text-muted-foreground tabular-nums">
                            {!g.interruption && !!g.created && g.created !== g.updated && (
                              <span>{t('{time} 创建', { time: fmtDateTime(g.created) })}</span>
                            )}
                            {!!g.check && <span>{t('下次检查 {time}', { time: fmtTime(g.check) })}</span>}
                          </div>
                        )}
                      </a>
                    ))}
                  </section>
                )
              })
            )}
            {total > limit && (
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
            <GoalDetail goal={active} render={render} />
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
