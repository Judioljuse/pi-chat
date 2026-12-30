import { useEffect, useMemo, useRef, useState } from 'react'
import { ChevronRight, Clock, ListTodo, LoaderCircle, TriangleAlert, Workflow } from 'lucide-react'
import { AgentStateChip } from '@/components/pichat/agent-state'
import { PrincipalAvatar } from '@/components/pichat/avatar'
import { Section } from '@/components/pichat/page'
import { getAndKeep, lastGet } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { getLang, t, tp } from '@/lib/t'
import { activityText } from '@/lib/activity'
import { setState, useStore } from '@/lib/store'
import { accessHint } from '@/lib/agent-groups'
import type { AgentPresence, AgentState } from '@/lib/types'
import { cn } from '@/lib/utils'

interface Run {
  groupId: string
  groupName: string
  ok: boolean
  start: number
  end: number
  detail: string
}
interface OverviewAgent {
  id: string
  orgId?: string
  name: string
  platform: string
  state: AgentState
  presence?: AgentPresence
  lastSeenAt?: number
  model: string
  terminalOffline: boolean
  contextMax?: number
  contextTokens?: number
  forward?: string
  working: { groupId: string; groupName: string; startedAt: number; activity?: string | null; activityAt?: number | null }[]
  runs: Run[]
  tokensToday: number
  lastFailure: Run | null
  tasks: { id: string; title: string; status: string; groupName: string }[]
  /** v1.3.0: queued = waiting on its machine's queue (wait says for what); startedAt is then when it was submitted. */
  jobs: { id: string; label: string; groupName: string; startedAt: number; queued?: boolean; wait?: string }[]
  alarms: { id: string; fireAt: number; note: string; groupName: string }[]
}
interface Overview {
  agents: OverviewAgent[]
  dayStart: number
  now: number
}

const num = (n: number) =>
  getLang() === 'en'
    ? new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 }).format(n)
    : n >= 1e8 ? `${(n / 1e8).toFixed(1)} 亿` : n >= 1e4 ? `${(n / 1e4).toFixed(1)} 万` : String(n) // i18n-ignore: Chinese-only number units
const mins = (ms: number) => {
  const m = Math.max(0, Math.round(ms / 60000))
  return m < 60 ? tp('{n} 分钟', m) : t('{h} 小时 {m} 分', { h: Math.floor(m / 60), m: m % 60 })
}

/** Live "12 分钟" since t, ticking every 20 s. */
function useNow(every = 20000) {
  const [now, setNow] = useState(Date.now())
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), every)
    return () => clearInterval(id)
  }, [every])
  return now
}

/** What the agent is doing right now, in one line. */
function Doing({ a, now }: { a: OverviewAgent; now: number }) {
  if (accessHint(a.state, a.presence) && !a.working.length && !a.jobs.length) return <span>{a.lastSeenAt ? t('上次活跃 {time}', { time: fmtTime(a.lastSeenAt) }) : t('未连接实时事件')}</span>
  if (a.state === 'offline' && !a.working.length && !a.jobs.length) {
    const last = a.runs.at(-1)
    return <span className="text-muted-foreground">{last ? t('listener 没有连上服务器，上次运行 {time}', { time: fmtTime(last.end) }) : t('listener 没有连上服务器')}</span>
  }
  if (a.terminalOffline) return <span className="text-warning">{t('终端模式，但终端没有在监听，@ 会排队')}</span>
  if (a.working.length) {
    const w = a.working[0]
    const stale = !!w.activityAt && now - w.activityAt > 10 * 60000
    return (
      <span className={stale ? 'text-warning' : 'text-brand'}>
        {t('在「{group}」处理中 · {time}', { group: w.groupName, time: mins(now - w.startedAt) })}
        {a.working.length > 1 && tp('（还有 {n} 个群）', a.working.length - 1)}
        {w.activity && (stale ? ` · ${t('{time}没有新动作，可能卡住了', { time: mins(now - w.activityAt!) })}` : ` · ${activityText(w.activity)}`)}
      </span>
    )
  }
  const runningJob = a.jobs.find((j) => !j.queued)
  if (runningJob) return <span>{t('后台任务「{label}」运行中 · {time}', { label: runningJob.label, time: mins(now - runningJob.startedAt) })}</span>
  if (a.jobs.length) return <span>{a.jobs[0].wait ? t('后台任务「{label}」排队中（等{wait}）', { label: a.jobs[0].label, wait: a.jobs[0].wait }) : t('后台任务「{label}」排队中', { label: a.jobs[0].label })}</span>
  const last = a.runs.at(-1)
  return <span className="text-muted-foreground">{last ? t('空闲，上次运行 {time}', { time: fmtTime(last.end) }) : t('空闲，今天还没运行过')}</span>
}

function AgentRow({ a, now }: { a: OverviewAgent; now: number }) {
  const [open, setOpen] = useState(false)
  const next = a.tasks.find((t) => t.status === 'todo')
  const doing = a.tasks.find((t) => t.status === 'doing' || t.status === 'blocked')
  const failed = a.runs.filter((r) => !r.ok).length
  return (
    <li className="border-t border-border first:border-t-0">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        className="flex w-full items-start gap-3 px-1 py-2.5 text-left transition-colors hover:bg-accent/50"
      >
        <PrincipalAvatar id={a.id} name={a.name} kind="agent" platform={a.platform} size="md" working={a.working.length > 0} />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
            <span className="min-w-0 truncate text-[13.5px] font-medium text-foreground">{a.name}</span>
            {(!a.working.length && accessHint(a.state, a.presence)) || <AgentStateChip state={a.working.length ? 'running' : a.state} terminal={a.state === 'attached'} terminalOffline={a.terminalOffline} />}
            {a.forward && <span className="shrink-0 rounded-chip bg-accent px-1.5 py-px text-[11px] text-foreground">{a.forward === 'orca' ? 'Orca bot' : t('外部 bot')}</span>}
            <span className="shrink-0 text-[11.5px] text-muted-foreground tabular-nums max-sm:basis-full sm:ml-auto">
              {tp('今天 {n} 次', a.runs.length)}{failed ? t('，失败 {n}', { n: failed }) : ''} · {tp('{tokens} token', a.tokensToday, { tokens: num(a.tokensToday) })}
              {!a.forward && !!a.contextTokens && (
                <span className={a.contextMax && a.contextMax > 0 && a.contextTokens >= a.contextMax * 0.8 ? 'text-warning' : ''}>
                  {' '}· {t('上下文')} {Math.round(a.contextTokens / 1000)}K{a.contextMax && a.contextMax > 0 ? `/${Math.round(a.contextMax / 1000)}K` : ''}
                </span>
              )}
            </span>
          </div>
          <div className="truncate text-[12.5px]">
            <Doing a={a} now={now} />
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 text-[12px] text-muted-foreground">
            {doing && (
              <span className="flex min-w-0 items-center gap-1">
                <Workflow className="size-3 shrink-0" />
                <span className="truncate">{doing.status === 'blocked' ? t('受阻：{title}', { title: doing.title }) : t('进行中：{title}', { title: doing.title })}</span>
              </span>
            )}
            {next && (
              <span className="flex min-w-0 items-center gap-1">
                <ListTodo className="size-3 shrink-0" />
                <span className="truncate">{t('下一步：{title}', { title: next.title })}</span>
              </span>
            )}
            {a.alarms[0] && (
              <span className="flex items-center gap-1">
                <Clock className="size-3 shrink-0" />
                {t('{time} 定时', { time: fmtTime(a.alarms[0].fireAt) })}
              </span>
            )}
            {a.lastFailure && (
              <span className="flex min-w-0 items-center gap-1 text-destructive">
                <TriangleAlert className="size-3 shrink-0" />
                <span className="truncate">{t('{time} 失败', { time: fmtTime(a.lastFailure.end) })}</span>
              </span>
            )}
          </div>
        </div>
        <ChevronRight className={cn('mt-1 size-4 shrink-0 text-muted-foreground transition-transform', open && 'rotate-90')} />
      </button>
      {open && (
        <div className="flex flex-col gap-1.5 pb-3 pl-12 text-[12.5px]">
          {a.model && <div className="text-muted-foreground">{t('模型：{model}', { model: a.model })}</div>}
          {a.tasks.length > 0 && (
            <div className="flex flex-col gap-0.5">
              <div className="text-muted-foreground">{t('任务')}</div>
              {a.tasks.map((tsk) => (
                <div key={tsk.id} className="truncate text-body">
                  [{{ doing: t('进行中'), blocked: t('受阻'), todo: t('待办') }[tsk.status] ?? tsk.status}] {tsk.title}
                  <span className="text-muted-foreground"> · {tsk.groupName}</span>
                </div>
              ))}
            </div>
          )}
          {a.jobs.map((j) => (
            <div key={j.id} className="text-body">
              {t('后台任务「{label}」', { label: j.label })} · {j.groupName} ·{' '}
              {j.queued
                ? j.wait
                  ? t('排队中，等{wait}，已等 {time}', { wait: j.wait, time: mins(now - j.startedAt) })
                  : t('排队中，已等 {time}', { time: mins(now - j.startedAt) })
                : t('已跑 {time}', { time: mins(now - j.startedAt) })}
            </div>
          ))}
          {a.alarms.map((x) => (
            <div key={x.id} className="truncate text-body">
              {t('定时 {time}', { time: fmtTime(x.fireAt) })} · {x.groupName}
              {x.note ? t('：{note}', { note: x.note }) : ''}
            </div>
          ))}
          <div className="text-muted-foreground">{t('今天最近的运行')}</div>
          {a.runs.length === 0 && <div className="text-muted-foreground">{t('还没有')}</div>}
          {a.runs
            .slice(-5)
            .reverse()
            .map((r, i) => (
              <div key={i} className={cn('truncate', r.ok ? 'text-body' : 'text-destructive')}>
                {fmtTime(r.start)}–{fmtTime(r.end)} · {r.groupName || t('（无群）')} · {r.detail}
              </div>
            ))}
        </div>
      )}
    </li>
  )
}

/** One lane per agent across today: runs as blocks (red when failed), "now" as a line. */
function Timeline({ o, now }: { o: Overview; now: number }) {
  const t0 = o.dayStart
  // Show from the first activity of the day (at least 6 hours back) to now.
  const first = Math.min(...o.agents.flatMap((a) => a.runs.map((r) => r.start)), now)
  const from = Math.max(t0, Math.min(first, now - 6 * 3600e3))
  const span = Math.max(now - from, 3600e3)
  const pct = (t: number) => `${Math.min(100, Math.max(0, ((t - from) / span) * 100))}%`
  const hours: number[] = []
  for (let h = Math.ceil(from / 3600e3) * 3600e3; h <= now; h += 3600e3) hours.push(h)
  const step = Math.max(1, Math.ceil(hours.length / 8))
  return (
    <div className="flex flex-col gap-1.5" role="img" aria-label={t('今天每个 agent 的运行时间线')}>
      {o.agents.map((a) => (
        <div key={a.id} className="flex items-center gap-2">
          <span className="w-24 shrink-0 truncate text-[12px] text-body">{a.name}</span>
          <div className="relative h-4 min-w-0 flex-1 rounded-[3px] bg-accent/60">
            {a.runs.map((r, i) => (
              <span
                key={i}
                title={`${fmtTime(r.start)}–${fmtTime(r.end)} ${r.groupName} ${r.ok ? '' : t('失败')}\n${r.detail}`}
                className={cn('absolute inset-y-0 min-w-[2px] rounded-[2px]', r.ok ? 'bg-brand/70' : 'bg-destructive')}
                style={{ left: pct(r.start), width: `calc(${pct(r.end)} - ${pct(r.start)})` }}
              />
            ))}
            {a.working.map((w) => (
              <span
                key={w.groupId}
                title={t('在「{group}」处理中', { group: w.groupName })}
                className="absolute inset-y-0 min-w-[2px] rounded-[2px] bg-brand motion-safe:animate-pulse"
                style={{ left: pct(w.startedAt), width: `calc(100% - ${pct(w.startedAt)})` }}
              />
            ))}
            {a.alarms
              .filter((x) => x.fireAt <= now + span)
              .map((x) => (
                <span key={x.id} title={t('定时 {time}', { time: fmtTime(x.fireAt) })} className="absolute -top-0.5 h-5 w-px bg-warning" style={{ left: pct(x.fireAt) }} />
              ))}
          </div>
        </div>
      ))}
      <div className="ml-26 flex justify-between pl-0.5 text-[10.5px] text-muted-foreground tabular-nums">
        {hours
          .filter((_, i) => i % step === 0)
          .map((h) => (
            <span key={h}>{new Date(h).getHours()}:00</span>
          ))}
        <span>{t('现在')}</span>
      </div>
    </div>
  )
}

/** v0.9.3: one collapsible timeline per organisation; agents outside any start collapsed. */
function OrgTimelines({ o, now }: { o: Overview; now: number }) {
  const [orgs, setOrgs] = useState<{ id: string; name: string }[] | null>(() => lastGet<{ orgs: { id: string; name: string }[] }>('/orgs')?.orgs ?? null)
  useEffect(() => {
    getAndKeep<{ orgs: { id: string; name: string }[] }>('/orgs').then((r) => setOrgs(r.orgs ?? []), () => setOrgs((v) => v ?? []))
  }, [])
  if (!orgs) return null
  const known = new Set(orgs.map((x) => x.id))
  const blocks = [
    ...orgs.map((g) => ({ key: g.id, name: g.name, agents: o.agents.filter((a) => a.orgId === g.id), open: true })),
    { key: 'none', name: orgs.length ? t('不属于任何组织') : t('全部 agent'), agents: o.agents.filter((a) => !a.orgId || !known.has(a.orgId)), open: !orgs.length },
  ].filter((b) => b.agents.length)
  return (
    <>
      {blocks.map((b) => (
        <TimelineBlock key={b.key} name={b.name} agents={b.agents} o={o} now={now} defaultOpen={b.open} />
      ))}
    </>
  )
}

function TimelineBlock({ name, agents, o, now, defaultOpen }: { name: string; agents: OverviewAgent[]; o: Overview; now: number; defaultOpen: boolean }) {
  const [open, setOpen] = useState(defaultOpen)
  const runs = agents.reduce((n, a) => n + a.runs.length, 0)
  const tokens = agents.reduce((n, a) => n + a.tokensToday, 0)
  return (
    <div className="flex flex-col gap-1.5">
      <button type="button" onClick={() => setOpen((v) => !v)} aria-expanded={open} className="flex items-center gap-1.5 py-1 text-left text-[12.5px] text-body hover:text-foreground">
        <ChevronRight className={cn('size-3.5 transition-transform', open && 'rotate-90')} />
        <span className="font-medium">{name}</span>
        <span className="text-muted-foreground tabular-nums">
          {tp('{n} 个 agent', agents.length)} · {tp('今天 {n} 次', runs)} · {tp('{tokens} token', tokens, { tokens: num(tokens) })}
        </span>
      </button>
      {open && <Timeline o={{ ...o, agents }} now={now} />}
    </div>
  )
}

function needsLook(a: OverviewAgent, now: number) {
  if (a.working.length || a.jobs.length || a.terminalOffline) return true
  const lf = a.lastFailure
  return !!lf && now - lf.end < 6 * 3600e3
}

function NowSection({ o, now }: { o: Overview; now: number }) {
  const [showRest, setShowRest] = useState(false)
  const busy = o.agents.filter((a) => needsLook(a, now))
  const rest = o.agents.filter((a) => !needsLook(a, now))
  const offline = rest.filter((a) => a.state === 'offline' && !accessHint(a.state, a.presence)).length
  return (
    <Section title={busy.length ? tp('现在在做什么（{n} 个在忙或要看一下）', busy.length) : t('现在在做什么')}>
      {busy.length > 0 ? (
        <ul className="mt-1 flex flex-col">
          {busy.map((a) => (
            <AgentRow key={a.id} a={a} now={now} />
          ))}
        </ul>
      ) : (
        <p className="mt-1 text-[12.5px] text-muted-foreground">{t('现在没有 agent 在干活，也没有卡住或失败的。')}</p>
      )}
      {rest.length > 0 && (
        <div className="mt-1">
          <button
            type="button"
            onClick={() => setShowRest((v) => !v)}
            aria-expanded={showRest}
            className="flex items-center gap-1 rounded-chip px-1 py-1 text-[12.5px] text-muted-foreground hover:text-foreground"
          >
            <ChevronRight className={cn('size-3.5 transition-transform', showRest && 'rotate-90')} />
            {offline ? tp('{n} 个空闲（其中 {offline} 个离线）', rest.length, { offline }) : tp('{n} 个空闲', rest.length)}
            {t('：')}
            {rest.slice(0, 6).map((a) => a.name).join(t('、'))}
            {rest.length > 6 ? ' …' : ''}
          </button>
          {showRest && (
            <ul className="flex flex-col">
              {rest.map((a) => (
                <AgentRow key={a.id} a={a} now={now} />
              ))}
            </ul>
          )}
        </div>
      )}
    </Section>
  )
}

/** Top of 「我的 agent」: what every agent is doing now, and today's runs as a timeline (v0.6.0). */
export function AgentOverview() {
  const [o, setO] = useState<Overview | null>(() => lastGet<Overview>('/agents/overview') ?? null)
  const [err, setErr] = useState(false)
  const now = useNow()
  // Refetch when a run starts or ends anywhere, or an agent's state changes.
  const working = useStore((s) => s.working)
  const agents = useStore((s) => s.agents)
  const sig = useMemo(() => JSON.stringify([working, agents?.map((a) => [a.id, a.online, a.runtime?.state])]), [working, agents])
  // The first fetch goes out at once, alongside the page's /agents (the page mounts this while the
  // agent list is still loading); later changes are batched for 300 ms. The agent list arriving
  // after that first fetch is not a change worth a second request.
  const started = useRef(false)
  const listKnown = useRef(agents != null)
  useEffect(() => {
    const load = () =>
      getAndKeep<Overview>('/agents/overview').then(
        (r) => {
          setO(r)
          setErr(false)
        },
        () => setErr(true),
      )
    if (!started.current) {
      started.current = true
      load()
      return
    }
    if (!listKnown.current && agents != null) {
      listKnown.current = true
      return
    }
    const t = setTimeout(load, 300)
    return () => clearTimeout(t)
  }, [sig])
  useEffect(() => {
    const t = setInterval(() => getAndKeep<Overview>('/agents/overview').then(setO, () => {}), 60000)
    return () => clearInterval(t)
  }, [])
  // Reuse the overview refresh; polling clients do not produce SSE state changes.
  useEffect(() => {
    if (!o) return
    const latest = new Map(o.agents.map((a) => [a.id, a]))
    setState((s) => {
      if (!s.agents) return {}
      let changed = false
      const next = s.agents.map((a) => {
        const row = latest.get(a.id)
        if (!row?.presence || a.online || a.disabled || row.state !== 'offline' || (row.lastSeenAt ?? 0) < (a.lastSeenAt ?? 0)) return a
        if (row.presence === a.presence && (row.lastSeenAt ?? 0) === (a.lastSeenAt ?? 0)) return a
        changed = true
        return { ...a, presence: row.presence, lastSeenAt: row.lastSeenAt }
      })
      return changed ? { agents: next } : {}
    })
  }, [o])
  if (err && !o) return null
  if (!o)
    return (
      <Section>
        <LoaderCircle className="size-4 animate-spin text-muted-foreground" />
      </Section>
    )
  if (!o.agents.length) return null
  return (
    <>
      <NowSection o={o} now={now} />
      <Section title={t('今天的时间线')}>
        <div className="mt-2 flex flex-col gap-1">
          <OrgTimelines o={o} now={now} />
        </div>
        <p className="mt-2 text-[11.5px] text-muted-foreground">{t('蓝色是一次运行，红色是失败，闪动的是正在运行，黄线是定时。终端模式下在终端里处理的消息不会画在这里。')}</p>
      </Section>
    </>
  )
}
