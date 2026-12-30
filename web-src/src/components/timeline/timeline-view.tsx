import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { CalendarDays, ChevronLeft, CornerDownRight, LoaderCircle } from 'lucide-react'
import { Segmented } from '@/components/pichat/segmented'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { api, errorText } from '@/lib/api'
import { navigate } from '@/lib/router'
import { setState, useStore } from '@/lib/store'
import { RISK_LABEL, STATUS_LABEL, type TaskStatus } from '@/lib/tasks'
import { colorMap, dayLabel, hourRange, weekHeads, isDone, KIND_LABEL, dayBlocks, layoutBars, layoutMonth, normalizeTimeline, TIMELINE_DAYS, type TaskSpan, type TimelineData, type TimelineEvent } from '@/lib/timeline'
import { cn } from '@/lib/utils'
import { t, tp } from '@/lib/t'

const GUTTER_PX = 44
const HOUR_PX = 52
/** Per view: bar height and the narrowest a day column gets (wider views scroll sideways). */
const DENSITY: Record<number, { bar: number; minDay: number }> = {
  3: { bar: 50, minDay: 180 },
  7: { bar: 34, minDay: 110 },
  14: { bar: 24, minDay: 64 },
  30: { bar: 20, minDay: 48 },
}
const ALL = '__all'
const OUTSIDE = '__outside'
const NOBODY = '#94a3b8'

const hhmm = (ms: number) => new Date(ms).toTimeString().slice(0, 5)
const statusText = (s: TaskSpan) => (s.status === 'deleted' ? t('已删除') : STATUS_LABEL[s.status as TaskStatus] ? t(STATUS_LABEL[s.status as TaskStatus]) : s.status)
const riskText = (r: string) => (RISK_LABEL[r as keyof typeof RISK_LABEL] ? t(RISK_LABEL[r as keyof typeof RISK_LABEL]) : '')

function DaysSwitch({ value, onChange }: { value: number; onChange: (n: number) => void }) {
  return (
    <Segmented
      size="sm"
      value={String(value)}
      label={t('显示天数')}
      onValueChange={(v) => onChange(Number(v))}
      options={TIMELINE_DAYS.map((n) => ({ value: String(n), label: tp('{n} 天', n) }))}
    />
  )
}

/** One task on the calendar: a block at its hours, or a bar in the all-day strip. */
function TaskChip({ t: task, color, name, days, selected, onClick, bar }: { t: TaskSpan; color: string; name: string; days: number; selected: boolean; onClick: () => void; bar?: boolean }) {
  const open = !task.end && task.status !== 'deleted'
  const mark = task.status === 'done' ? '✔ ' : task.status === 'blocked' ? '⚠ ' : ''
  const rejects = task.rejects > 0 ? ` ✖${task.rejects}` : ''
  const label =
    t('{title}：{name}，{status}，{from}–{to}', { title: task.title, name, status: statusText(task), from: hhmm(task.start), to: task.end ? hhmm(task.end) : t('现在') }) +
    (task.rejects ? tp('，打回 {n} 次', task.rejects) : '')
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={selected}
      aria-label={label}
      title={label}
      className={cn(
        'flex h-full w-full min-w-0 flex-col overflow-clip rounded-[5px] border-l-[3px] px-1.5 text-left text-[11.5px] leading-tight text-foreground transition-shadow hover:shadow-hairline',
        bar && days >= 14 ? 'justify-center py-0' : 'justify-start py-1',
        open && 'border-r border-r-dashed',
        task.status === 'deleted' && 'opacity-60',
        selected && 'ring-2 ring-foreground/70',
      )}
      style={{
        borderLeftColor: color,
        borderRightColor: open ? color : undefined,
        background: `${color}1f`,
      }}
    >
      {/* A bar that starts off-screen keeps its label at the visible left edge. */}
      <span className="sticky left-1 flex w-fit max-w-full min-w-0 flex-col self-start">
        <span className={cn('min-w-0 truncate font-medium', task.status === 'deleted' && 'line-through')}>
          {mark}
          {task.title}
          {rejects && <span className="font-normal text-destructive">{rejects}</span>}
        </span>
        {bar && days === 3 && (
          <span className="min-w-0 truncate text-muted-foreground tabular-nums">
            {name} · {statusText(task)}
            {task.risk ? ` · ${riskText(task.risk)}` : ''}
          </span>
        )}
        {bar && days === 7 && (
          <span className="min-w-0 truncate text-muted-foreground">
            {name} · {statusText(task)}
          </span>
        )}
        {!bar && (
          <>
            <span className="min-w-0 truncate text-muted-foreground">{name}</span>
            <span className="min-w-0 truncate text-muted-foreground tabular-nums">
              {hhmm(task.start)}–{task.end ? hhmm(task.end) : t('现在')} · {statusText(task)}
              {task.risk ? ` · ${riskText(task.risk)}` : ''}
            </span>
          </>
        )}
      </span>
    </button>
  )
}

const MONTH_ROWS = 4
const MONTH_BAR_PX = 20

/**
 * The 30-day view (v1.1.1), like a phone calendar's month: a row per week, Sunday first. A task is
 * a bar in each week it touches; at most MONTH_ROWS bars per week, the rest counted as "+N" under
 * the day. Tap a date (or "+N") to open that day by the hour.
 */
function MonthGrid({
  d,
  tasks,
  today,
  sel,
  colorOf,
  nameOf,
  onPick,
  onOpenDay,
}: {
  d: TimelineData
  tasks: TaskSpan[]
  today: number
  sel: string
  colorOf: (id: string) => string
  nameOf: (id: string) => string
  onPick: (id: string) => void
  onOpenDay: (day: number) => void
}) {
  const weeks = useMemo(() => layoutMonth(tasks, d.dayStarts, d.now), [tasks, d])
  return (
    <div className="flex flex-col rounded-control border border-border bg-card">
      <div className="grid grid-cols-7 border-b border-border text-center text-[11px] text-muted-foreground">
        {weekHeads().map((w) => (
          <span key={w} className="py-1">
            {w}
          </span>
        ))}
      </div>
      {weeks.map((w, wi) => {
        const shown = Math.min(w.rows, MONTH_ROWS)
        const hidden = w.days.map((_, c) => w.bars.filter((b) => b.row >= MONTH_ROWS && b.from <= c && b.to >= c).length)
        return (
          <div key={wi} className="relative border-b border-border last:border-b-0">
            <div className="grid grid-cols-7">
              {w.days.map((day, c) => (
                <div key={c} className={cn('flex flex-col items-center pt-1', c > 0 && 'border-l border-border/60', day === today && 'bg-brand-light/40')}>
                  {day >= 0 ? (
                    <button
                      type="button"
                      onClick={() => onOpenDay(day)}
                      title={t('看 {date} 每个小时的任务', { date: dayLabel(d.dayStarts[day]).date })}
                      className={cn(
                        'grid size-6 place-items-center rounded-full text-[12.5px] font-medium tabular-nums hover:bg-accent',
                        day === today ? 'bg-destructive text-white hover:bg-destructive' : c === 0 || c === 6 ? 'text-muted-foreground' : 'text-foreground',
                      )}
                    >
                      {new Date(d.dayStarts[day]).getDate()}
                    </button>
                  ) : (
                    <span className="size-6" />
                  )}
                  <div style={{ height: shown * (MONTH_BAR_PX + 2) + 2 }} />
                  {hidden[c] > 0 && day >= 0 ? (
                    <button type="button" onClick={() => onOpenDay(day)} className="mb-0.5 text-[10.5px] text-muted-foreground hover:text-foreground">
                      +{hidden[c]}
                    </button>
                  ) : (
                    <span className="h-1" />
                  )}
                </div>
              ))}
            </div>
            {w.bars
              .filter((b) => b.row < MONTH_ROWS)
              .map((b) => (
                <div
                  key={b.task.id}
                  className="absolute px-0.5"
                  style={{ left: `${(b.from / 7) * 100}%`, width: `${((b.to - b.from + 1) / 7) * 100}%`, top: 30 + b.row * (MONTH_BAR_PX + 2), height: MONTH_BAR_PX }}
                >
                  <TaskChip t={b.task} color={colorOf(b.task.assigneeId)} name={nameOf(b.task.assigneeId)} days={30} selected={sel === b.task.id} onClick={() => onPick(b.task.id)} bar />
                </div>
              ))}
          </div>
        )
      })}
    </div>
  )
}

function eventLine(e: TimelineEvent, d: TimelineData) {
  const who = d.people[e.actorId]?.name || ''
  switch (e.kind) {
    case 'status':
      return t('{who} 改成「{status}」', { who, status: STATUS_LABEL[e.status as TaskStatus] ? t(STATUS_LABEL[e.status as TaskStatus]) : (e.status ?? '') })
    case 'assigned':
      return e.detail || t('{who} 改了负责人', { who })
    case 'rejected':
      return e.detail ? t('{who} 打回：{detail}', { who, detail: e.detail }) : t('{who} 打回', { who })
    case 'passed':
      return t('{who} 审核通过', { who })
    default:
      return `${who} ${KIND_LABEL[e.kind] ? t(KIND_LABEL[e.kind]) : e.kind}`
  }
}

function Details({ t: task, d, color, showGroup, onJump }: { t: TaskSpan; d: TimelineData; color: string; showGroup: boolean; onJump: (gid: string, seq: number) => void }) {
  const evs = d.events.filter((e) => e.taskId === task.id)
  const name = d.people[task.assigneeId]?.name || t('未指派')
  return (
    <div className="flex flex-col gap-1.5 rounded-control border border-border bg-background p-2.5">
      <div className="flex min-w-0 items-start gap-2">
        <span className="mt-1 size-2.5 shrink-0 rounded-full" style={{ background: color }} aria-hidden="true" />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className={cn('text-[13.5px] font-medium break-words text-foreground', task.status === 'deleted' && 'line-through')}>{task.title}</span>
          <span className="text-[12px] text-muted-foreground tabular-nums">
            {name} · {statusText(task)} · {dayLabel(task.start).date} {hhmm(task.start)} → {task.end ? `${dayLabel(task.end).date} ${hhmm(task.end)}` : t('现在')}
            {task.rejects ? ` · ${tp('打回 {n} 次', task.rejects)}` : ''}
            {showGroup && d.groups[task.groupId] ? ` · ${d.groups[task.groupId]}` : ''}
          </span>
        </div>
        {task.seq && (
          <button type="button" onClick={() => onJump(task.groupId, task.seq!)} className="flex shrink-0 items-center gap-1 rounded-[6px] px-1.5 py-1 text-[12px] text-brand hover:bg-accent">
            <CornerDownRight className="size-3.5" />
            {t('来源消息 #{seq}', { seq: task.seq })}
          </button>
        )}
      </div>
      {evs.length > 0 && (
        <ul className="flex flex-col gap-0.5 border-t border-border pt-1.5">
          {evs.map((e, i) => (
            <li key={i} className="flex min-w-0 items-baseline gap-2 text-[12px]">
              <span className="shrink-0 text-muted-foreground tabular-nums">
                {dayLabel(e.at).date} {hhmm(e.at)}
                {e.approx ? '≈' : ''}
              </span>
              <span className={cn('shrink-0 font-medium', e.kind === 'rejected' ? 'text-destructive' : isDone(e) ? 'text-success' : 'text-brand')}>
                {isDone(e) ? t('完成') : KIND_LABEL[e.kind] ? t(KIND_LABEL[e.kind]) : e.kind}
              </span>
              <span className="min-w-0 break-words text-body">{eventLine(e, d)}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

/**
 * v1.1.1: the tasks as a calendar week. Days run left to right, hours top to bottom; a task is a
 * block from when it was created to when it was done (open ones run to now), coloured by who
 * does it. Tasks that cross midnight sit in the strip above the hours. Click one for its history.
 */
export function TimelineView({ groupId, className }: { groupId?: string; className?: string }) {
  const [days, setDays] = useState(7)
  const [data, setData] = useState<TimelineData | null>(null)
  const [err, setErr] = useState('')
  const [sel, setSel] = useState('')
  const [org, setOrg] = useState(ALL)
  const tick = useStore((s) => s.taskTick)

  useEffect(() => {
    const ac = new AbortController()
    const q = new URLSearchParams({ days: String(days) })
    if (groupId) q.set('groupId', groupId)
    api<Record<string, unknown>>('GET', `/timeline?${q}`, undefined, {
      signal: ac.signal,
    }).then(
      (r) => {
        setData(normalizeTimeline(r))
        setErr('')
      },
      (e) => !ac.signal.aborted && setErr(errorText(e)),
    )
    return () => ac.abort()
  }, [days, groupId, tick])
  useEffect(() => setSel(''), [days, groupId, org])

  const orgOf = useMemo(() => new Map((data?.chart ?? []).map((a) => [a.id, a.orgId])), [data])
  const tasks = useMemo(() => {
    if (!data) return []
    if (org === ALL) return data.tasks
    const known = new Set((data.orgs ?? []).map((o) => o.id))
    return data.tasks.filter((t) => (org === OUTSIDE ? !known.has(orgOf.get(t.assigneeId) ?? '') : orgOf.get(t.assigneeId) === org))
  }, [data, org, orgOf])
  const colors = useMemo(() => {
    const order = [...(data?.chart ?? []).map((a) => a.id), ...tasks.map((t) => t.assigneeId).filter(Boolean)]
    return colorMap(order)
  }, [data, tasks])
  const colorOf = (id: string) => (id ? (colors.get(id) ?? NOBODY) : NOBODY)
  const nameOf = (id: string) => (id ? data?.people[id]?.name || id : t('未指派'))
  const lay = useMemo(() => (data ? layoutBars(tasks, data.dayStarts, data.now) : null), [data, tasks])
  const [openDay, setOpenDay] = useState(-1)
  useEffect(() => setOpenDay(-1), [days, groupId])
  const { allDay: wholeDay, blocks } = useMemo(() => (data && openDay >= 0 ? dayBlocks(tasks, data.dayStarts[openDay], data.now) : { allDay: [], blocks: [] }), [data, tasks, openDay])
  // Narrow screens scroll the days sideways: start at today, the right end.
  const scroller = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const el = scroller.current
    if (el) el.scrollLeft = el.scrollWidth
  }, [data, openDay, org])
  const [lo, hi] = hourRange(blocks)
  const legend = useMemo(() => [...new Set(tasks.map((t) => t.assigneeId))].sort((a, b) => [...colors.keys()].indexOf(a) - [...colors.keys()].indexOf(b)), [tasks, colors])
  const selected = tasks.find((t) => t.id === sel)

  const jump = (gid: string, seq: number) => {
    setState({ focus: { gid, seq } })
    if (!groupId) navigate(`#/g/${encodeURIComponent(gid)}`)
  }

  const dens = DENSITY[days] ?? DENSITY[7]
  const hours = Array.from({ length: hi - lo }, (_, i) => lo + i)
  const today = data ? data.days - 1 : -1
  const nowMin = data && openDay === today ? (data.now - data.dayStarts[today]) / 60_000 : -1
  const pick = (id: string) => setSel((s) => (s === id ? '' : id))
  const dayCount = (d: number) => lay?.bars.filter((b) => b.from <= d && b.to >= d).length ?? 0

  return (
    <div className={cn('flex min-w-0 flex-col gap-2', className)}>
      <div className="flex flex-wrap items-center gap-2">
        <DaysSwitch value={days} onChange={setDays} />
        {!groupId && !!data?.orgs?.length && (
          <Select value={org} onValueChange={setOrg}>
            <SelectTrigger size="sm" className="h-7 w-36 bg-background text-[12.5px]" aria-label={t('组织')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent position="popper">
              <SelectItem value={ALL}>{t('全部组织')}</SelectItem>
              {data.orgs.map((o) => (
                <SelectItem key={o.id} value={o.id}>
                  {o.name}
                </SelectItem>
              ))}
              <SelectItem value={OUTSIDE}>{t('组织之外')}</SelectItem>
            </SelectContent>
          </Select>
        )}
        {legend.length > 0 && (
          <ul className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-[12px] text-body" aria-label={t('颜色图例')}>
            {legend.map((id) => (
              <li key={id || '-'} className="flex items-center gap-1.5">
                <span className="size-2.5 rounded-[3px]" style={{ background: colorOf(id) }} aria-hidden="true" />
                {nameOf(id)}
              </li>
            ))}
          </ul>
        )}
      </div>
      {err && !data ? (
        <p className="py-6 text-center text-[13px] text-destructive">{err}</p>
      ) : !data || !lay ? (
        <div className="grid place-items-center py-8">
          <LoaderCircle className="size-4 animate-spin text-muted-foreground" aria-label={t('加载中')} />
        </div>
      ) : !tasks.length ? (
        <div className="flex flex-col items-center gap-2 px-4 py-8 text-center">
          <CalendarDays className="size-5 text-muted-foreground" />
          <p className="text-[13px] text-muted-foreground">{tp('最近 {n} 天没有任务。', data.days)}</p>
        </div>
      ) : openDay < 0 && days === 30 ? (
        <MonthGrid d={data} tasks={tasks} today={today} sel={sel} colorOf={colorOf} nameOf={nameOf} onPick={pick} onOpenDay={setOpenDay} />
      ) : openDay < 0 ? (
        <>
          <div ref={scroller} className="overflow-x-auto rounded-control border border-border bg-card">
            <div style={{ minWidth: data.days * dens.minDay }}>
              <div className="flex border-b border-border">
                {data.dayStarts.map((ms, i) => {
                  const { date, week } = dayLabel(ms)
                  const n = dayCount(i)
                  return (
                    <button
                      key={ms}
                      type="button"
                      onClick={() => setOpenDay(i)}
                      title={t('看 {date} 每个小时的任务', { date })}
                      className={cn(
                        'flex min-w-0 flex-1 flex-col items-center border-l border-border py-1 text-[11.5px] leading-tight text-muted-foreground tabular-nums first:border-l-0 hover:bg-accent hover:text-foreground',
                        i === today && 'font-medium text-foreground',
                      )}
                    >
                      <span>
                        {date} {i === today ? t('今天') : week}
                      </span>
                      <span className="text-[10.5px] font-normal text-muted-foreground">{n ? tp('{n} 个任务', n) : '—'}</span>
                    </button>
                  )
                })}
              </div>
              <div className="relative" style={{ height: lay.rows * (dens.bar + 4) + 8 }}>
                <div className="pointer-events-none absolute inset-0 flex" aria-hidden="true">
                  {data.dayStarts.map((ms, i) => (
                    <div key={ms} className={cn('flex-1 border-l border-border/70 first:border-l-0', i === today && 'bg-brand-light/40')} />
                  ))}
                </div>
                {lay.bars.map((b) => (
                  <div
                    key={b.task.id}
                    className="absolute px-0.5"
                    style={{
                      left: `${(b.from / data.days) * 100}%`,
                      width: `${((b.to - b.from + 1) / data.days) * 100}%`,
                      top: 4 + b.row * (dens.bar + 4),
                      height: dens.bar,
                    }}
                  >
                    <TaskChip t={b.task} color={colorOf(b.task.assigneeId)} name={nameOf(b.task.assigneeId)} days={days} selected={sel === b.task.id} onClick={() => pick(b.task.id)} bar />
                  </div>
                ))}
              </div>
            </div>
          </div>
        </>
      ) : (
        <>
          <div className="flex items-center gap-2">
            <Button variant="ghost" size="sm" className="h-7 px-2 text-[12.5px]" onClick={() => setOpenDay(-1)}>
              <ChevronLeft />
              {t('回到按天')}
            </Button>
            <span className="text-[13px] font-medium text-foreground">
              {dayLabel(data.dayStarts[openDay]).date} {openDay === today ? t('今天') : dayLabel(data.dayStarts[openDay]).week}
            </span>
            <span className="text-[12px] text-muted-foreground">{tp('{n} 个任务', blocks.length + wholeDay.length)}</span>
            <span className="ml-auto flex gap-1">
              <Button variant="ghost" size="sm" className="h-7 px-2 text-[12px]" disabled={openDay <= 0} onClick={() => setOpenDay((d) => d - 1)}>
                {t('前一天')}
              </Button>
              <Button variant="ghost" size="sm" className="h-7 px-2 text-[12px]" disabled={openDay >= today} onClick={() => setOpenDay((d) => d + 1)}>
                {t('后一天')}
              </Button>
            </span>
          </div>
          {wholeDay.length > 0 && (
            <div className="flex rounded-control border border-border bg-card">
              <div className="flex shrink-0 items-start justify-end pt-1.5 pr-1.5 text-[10.5px] text-muted-foreground" style={{ width: GUTTER_PX }}>
                {t('全天')}
              </div>
              <ul className="flex min-w-0 flex-1 flex-col gap-1 border-l border-border p-1">
                {wholeDay.map((t) => (
                  <li key={t.id} style={{ height: 34 }}>
                    <TaskChip t={t} color={colorOf(t.assigneeId)} name={nameOf(t.assigneeId)} days={7} selected={sel === t.id} onClick={() => pick(t.id)} bar />
                  </li>
                ))}
              </ul>
            </div>
          )}
          {!blocks.length ? (
            <p className="rounded-control border border-border bg-card py-6 text-center text-[13px] text-muted-foreground">
              {wholeDay.length ? t('这天没有在某个时段开始或完成的任务。') : t('这天没有任务。')}
            </p>
          ) : (
            <div className="flex rounded-control border border-border bg-card">
              <div className="relative shrink-0" style={{ width: GUTTER_PX, height: hours.length * HOUR_PX }}>
                {hours.map((h, i) => (
                  <span key={h} className="absolute right-1.5 -translate-y-1/2 text-[10.5px] text-muted-foreground tabular-nums" style={{ top: i * HOUR_PX }}>
                    {i ? `${h}:00` : ''}
                  </span>
                ))}
              </div>
              <div className="relative min-w-0 flex-1 border-l border-border" style={{ height: hours.length * HOUR_PX }}>
                {hours.map((h, i) => (
                  <div key={h} className="absolute inset-x-0 border-t border-border/60" style={{ top: i * HOUR_PX }} aria-hidden="true" />
                ))}
                {nowMin >= lo * 60 && nowMin <= hi * 60 && (
                  <div className="absolute inset-x-0 z-10 border-t-2 border-destructive/70" style={{ top: ((nowMin - lo * 60) / 60) * HOUR_PX }} aria-hidden="true" />
                )}
                {blocks.map((b) => (
                  <div
                    key={b.task.id}
                    className="absolute p-[1px]"
                    style={{
                      top: ((Math.max(b.startMin, lo * 60) - lo * 60) / 60) * HOUR_PX,
                      height: Math.max(20, ((b.endMin - Math.max(b.startMin, lo * 60)) / 60) * HOUR_PX),
                      left: `${(b.col / b.cols) * 100}%`,
                      width: `${100 / b.cols}%`,
                    }}
                  >
                    <TaskChip t={b.task} color={colorOf(b.task.assigneeId)} name={nameOf(b.task.assigneeId)} days={3} selected={sel === b.task.id} onClick={() => pick(b.task.id)} />
                  </div>
                ))}
              </div>
            </div>
          )}
        </>
      )}
      {data && tasks.length > 0 && (
        <>
          {selected ? (
            <Details t={selected} d={data} color={colorOf(selected.assigneeId)} showGroup={!groupId} onJump={jump} />
          ) : (
            <p className="text-[12px] text-muted-foreground">
              {t('每个任务是一条横条，从新建那天连到完成那天，没做完的连到今天；颜色是负责人。✔ 完成，⚠ 受阻，✖ 被打回的次数，右边虚线是还在进行。点日期看那天每个小时的任务，点任务看它的变化记录。')}
            </p>
          )}
        </>
      )}
    </div>
  )
}
