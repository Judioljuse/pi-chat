import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowUpRight, LoaderCircle, Network, Plus, RefreshCw } from 'lucide-react'
import { api, errorText } from '@/lib/api'
import { navigate } from '@/lib/router'
import { t } from '@/lib/t'
import { cn } from '@/lib/utils'
import { mergeHistory, terminal, type SwarmControl, type SwarmIndex, type SwarmJump, type SwarmViewData } from '@/lib/swarm'
import { button, card, input, primary, stateLabel, sub, timestamp } from './common'
import { Controls, Plan } from './plan'
import { Board, Members } from './board'
import { Graph } from './graph'
import { Adopt, Decisions } from './planning'
import { Overview } from './overview'

type Tab = 'overview' | 'board' | 'members' | 'graph'

const pathFor = (id: string) => '/swarms/' + encodeURIComponent(id)
const open = (id: string) => navigate('#/tasks/swarm/' + encodeURIComponent(id))

function Panel({ data, index, control, busy, jump, older, loading }: {
  data: SwarmViewData; index: SwarmIndex; control: SwarmControl; busy: boolean; jump: SwarmJump; older: () => void; loading: boolean
}) {
  const [tab, setTab] = useState<Tab>('overview')
  const [step, setStep] = useState('')
  const head = useRef<HTMLDivElement>(null)
  const { run } = data
  const tabs: [Tab, string, number?][] = [
    ['overview', t('总览')], ['board', t('协作板'),data.total],
    ['members', t('成员'), data.members.length], ['graph', t('关系图')],
  ]
  const props = { data, teams: index.teams, busy, control, jump, board: (key: string) => {
    setStep(key)
    setTab('board')
    head.current?.scrollIntoView({ block:'start' })
  } }
  return <div className="min-w-0 space-y-3 [overflow-wrap:anywhere]">
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
      <span className={cn('inline-flex items-center gap-1.5 font-medium', run.state === 'running' && 'text-emerald-700 dark:text-emerald-400')}>
        <span className="size-1.5 rounded-full bg-current" />{stateLabel(run.state)}
      </span>
      {run.urgent && <span className="font-medium text-amber-700 dark:text-amber-400">{t('紧急派工')}</span>}
      <span className="font-mono select-all">{run.id}</span>
      <span>{t('更新于 {time}',{time:timestamp(run.updatedAt)})}</span>
      {run.parent && <button className="inline-flex items-center gap-1 py-1 text-brand hover:underline" onClick={() => open(run.parent!.id)}>{t('上级协作 · 步骤 {key}',{key:run.parent.step})}<ArrowUpRight className="size-3.5" /></button>}
      {run.origin && !!run.sourceSeq && <button className="ml-auto inline-flex items-center gap-1 py-1 text-brand hover:underline" onClick={() => jump(run.origin!,run.sourceSeq!)}>{t('回到原请求')} #{run.sourceSeq}<ArrowUpRight className="size-3.5" /></button>}
    </div>
    <h2 className="text-[18px] leading-7 font-semibold tracking-tight">{run.goal}</h2>
    {!terminal(run.state) && <Controls run={run} busy={busy} control={control} enabled={index.enabled} />}
    {data.directionPending && !terminal(run.state) && <p className="rounded-control bg-amber-500/10 p-3 text-[13px]">{t('主管有新的直达指令待核对，暂缓派工和验收。')}</p>}
    {run.heldByParent && <p className={sub}>{t('上级协作已暂停，将随上级一起恢复。')}</p>}
    {run.state === 'paused' && <p className="rounded-control bg-muted p-3 text-[13px]">{t('已暂停派工和验收。正在运行的外部进程需要单独确认。')}</p>}
    <div ref={head} className="flex max-w-full items-end gap-2 overflow-x-auto border-b border-border sm:gap-5" role="group" aria-label={t('协作视图')}>
      {tabs.map(([id,label,n]) => <button key={id} aria-pressed={id===tab} type="button" onClick={() => {setTab(id); if(id==='board') setStep('')}}
        className={cn('inline-flex shrink-0 items-center gap-1.5 border-b-2 px-0.5 py-2.5 text-[13px] font-medium sm:text-sm', id===tab ? 'border-foreground' : 'border-transparent text-muted-foreground hover:text-foreground')}>
        {label}{n !== undefined && <span className="text-xs font-normal text-muted-foreground tabular-nums">{n}</span>}
      </button>)}
    </div>
    {tab === 'overview' && <Overview {...props} />}
    {tab === 'board' && <Board {...props} step={step} setStep={setStep} before={data.more} loading={loading} older={older} />}
    {tab === 'members' && <Members {...props} />}
    {tab === 'graph' && <Graph {...props} older={older} loading={loading} />}
  </div>
}

export function SwarmView({ runId, onJump, embedded = false }: { runId: string; onJump: SwarmJump; embedded?: boolean }) {
  const [index, setIndex] = useState<SwarmIndex>()
  const [data, setData] = useState<SwarmViewData>()
  const [pinned, setPinned] = useState('')
  const [form, setForm] = useState<''|'start'|'adopt'>('')
  const creating = !!form
  const create = (active: boolean) => setForm(active ? 'start' : '')
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [problem, setProblem] = useState('')
  const [updates, refresh] = useState(0)
  const writing = useRef(false)
  const generation = useRef(0)
  const id = runId || pinned
  const active = data?.run.id === id ? data : undefined
  const reload = useCallback(() => refresh(n => n + 1), [])
  useEffect(() => {
    // SSE delivers revisions only. Fetch the permission-filtered view again
    // on reconnect, when foregrounded, and periodically for activity/jobs.
    let timer = 0
    const schedule = () => {
      if (document.hidden || timer) return
      timer = window.setTimeout(() => {timer = 0; reload()}, 300)
    }
    const poll = window.setInterval(schedule, 15000)
    window.addEventListener('pichat:swarm', schedule)
    document.addEventListener('visibilitychange', schedule)
    return () => {
      window.clearTimeout(timer)
      window.clearInterval(poll)
      window.removeEventListener('pichat:swarm',schedule)
      document.removeEventListener('visibilitychange',schedule)
    }
  }, [reload])
  useEffect(() => {
    const controller = new AbortController()
    const signal = controller.signal
    const gen = ++generation.current
    setError('')
    Promise.all([
      api<SwarmIndex>('GET','/swarms',undefined,{signal}),
      id ? api<SwarmViewData>('GET',pathFor(id),undefined,{signal}) : undefined,
    ]).then(([list,result]) => {
      if(signal.aborted || generation.current !== gen) return
      setIndex(list)
      if(!id && list.runs.length) setPinned(list.runs[0].id)
      if(!result) return
      setData(old => {
        if (!old || old.run.id !== id || !result.more || result.events.some(e => e.kind === 'invalidated' && e.id > (old.events.at(-1)?.id || 0))) return result
        if (result.run.revision < old.run.revision) return old
        const events = mergeHistory(old.events,result.events)
        // Do not splice across a gap after a very busy offline interval.
        if ((old.events.at(-1)?.id || 0) < (result.events[0]?.id || 0)) return result
        return { ...result, events, more:events.length < result.total }
      })
    }, e => {
      if (signal.aborted || generation.current !== gen) return
      setData(undefined)
      setIndex(undefined)
      setError(errorText(e))
    })
    return () => controller.abort()
  }, [id,updates])

  const older = async () => {
    if (!active?.more || loading) return
    setLoading(true)
    setProblem('')
    const gen = generation.current
    try {
      const previous = await api<SwarmViewData>('GET',pathFor(id)+'?before='+active.events[0].id)
      if (gen === generation.current) setData(old => old && old.run.id === id ? {...old, events:mergeHistory(previous.events,old.events),more:previous.more} : old)
    } catch(e) {
      setData(undefined)
      setError(errorText(e))
    } finally { setLoading(false) }
  }
  const control: SwarmControl = async req => {
    const starting = req.action === 'start' || req.action === 'adopt'
    if (writing.current || (!starting && !active)) return false
    writing.current = true
    setBusy(true)
    setProblem('')
    try {
      const body = starting ? req : {...req,id,revision:active?.run.revision}
      const next = await api<SwarmViewData>('POST','/swarms',body)
      if (starting || req.action === 'branch') {
        setPinned(next.run.id)
        open(next.run.id)
      }
      setData(next)
      return true
    } catch(e) {
      setProblem(errorText(e))
      return false
    } finally {
      writing.current = false
      setBusy(false)
      reload()
    }
  }

  if(error) return <div className={cn(card, 'space-y-3 p-4 text-sm')}>
    <p role="alert">{error}</p>
    <div className="flex gap-2"><button type="button" className={button} onClick={reload}>{t('重试')}</button>
      <button type="button" className={button} onClick={() => {setPinned('');navigate('#/tasks/swarm');reload()}}>{t('返回协作列表')}</button></div>
  </div>
  if (!index) return <LoaderCircle className="size-5 animate-spin self-center" aria-label={t('加载中')} />

  if (embedded) {
    return (
      <div className="@container min-w-0 space-y-3" data-swarm-embedded>
        {problem && (
          <p role="alert" className="rounded-control border bg-card p-3 text-[13px] text-destructive">
            {problem}
          </p>
        )}
        {!index.enabled && (
          <p className="text-[13px] text-muted-foreground">{t('协作派工已停用。请在管理设置中检查协作与任务工具。')}</p>
        )}
        {active ? (
          <Panel key={id} data={active} index={index} control={control} busy={busy} jump={onJump} older={older} loading={loading} />
        ) : (
          <LoaderCircle className="size-5 animate-spin self-center" aria-label={t('加载中')} />
        )}
      </div>
    )
  }

  return <div className="@container min-w-0" data-swarm>
    {problem && <p role="alert" className="sticky top-1 z-10 mb-3 rounded-control border bg-card p-3 text-[13px] text-destructive shadow-sm">{problem}</p>}
    {!index.enabled && <p className="mb-3 text-[13px] text-muted-foreground">{t('协作派工已停用。请在管理设置中检查协作与任务工具。')}</p>}
    <Decisions items={index.decisions || []} jump={onJump} open={open} disabled={busy || creating} />
    <div className="grid min-w-0 gap-4 @min-[790px]:grid-cols-[220px_minmax(0,1fr)] @min-[790px]:gap-6">
      <aside className="flex min-w-0 flex-wrap items-center gap-2 @min-[790px]:sticky @min-[790px]:top-2 @min-[790px]:flex-col @min-[790px]:items-stretch @min-[790px]:self-start">
        <div className="flex min-w-0 flex-1 items-center gap-2 @min-[790px]:mb-1">
          <Network className="size-4 shrink-0" />
          <h2 className="text-sm font-semibold">Swarm</h2>
          <button className="ml-auto rounded-md p-1.5 text-muted-foreground hover:bg-accent" onClick={reload} aria-label={t('刷新')}><RefreshCw className="size-3.5" /></button>
        </div>
        <button type="button" className={button} disabled={busy || creating || !index.enabled} onClick={() => { create(true); setProblem('') }}><Plus className="size-4" />{t('新建协作')}</button>
        {!!index.teams.length && <button type="button" className={button} disabled={busy || creating || !index.enabled} onClick={() => {setForm('adopt');setProblem('')}}>{t('接管任务')}</button>}
        {!!index.runs.length && <>
          {index.runs.length > 1 && <select className={cn(input,'basis-full @min-[790px]:hidden')} aria-label={t('选择协作')} disabled={busy || creating} value={id} onChange={e => open(e.target.value)}>
            {index.runs.map(r => <option value={r.id} key={r.id}>{stateLabel(r.state)} · {r.goal}</option>)}
            {active && !index.runs.some(r => r.id === id) && <option value={id}>{active.run.goal}</option>}
          </select>}
          <nav className="hidden max-h-[65dvh] min-w-0 space-y-1 overflow-y-auto @min-[790px]:block" aria-label={t('选择协作')}>
            {index.runs.map(r => <button key={r.id} disabled={busy || creating} aria-current={r.id === id && !creating} className={cn('block w-full rounded-control p-2.5 text-left text-[13px] hover:bg-accent',r.id===id && !creating && 'bg-accent')} onClick={() => open(r.id)}>
              <span className="line-clamp-2 font-medium [overflow-wrap:anywhere]">{r.goal}</span>
              <span className={sub}>{stateLabel(r.state)} · {timestamp(r.updatedAt)}</span>
            </button>)}
          </nav>
          {index.clipped && <span className={sub}>{t('仅列出最近的 100 次协作')}</span>}
        </>}
      </aside>
      {form === 'adopt' ? <Adopt teams={index.teams} control={control} busy={busy || !index.enabled} close={() => {create(false);setProblem('')}} />
        : creating ? <Plan teams={index.teams} control={control} busy={busy} close={() => {create(false);setProblem('')}} />
        : active ? <Panel key={id} data={active} index={index} control={control} busy={busy} jump={onJump} older={older} loading={loading} />
        : id ? <LoaderCircle className="size-5 animate-spin self-center" aria-label={t('加载中')} />
        : <div className={cn(card,'space-y-3 px-5 py-10 text-center')}>
          <Network className="mx-auto size-7 text-muted-foreground" />
          <h2 className="text-lg font-semibold">{t('让主管协调多条工作线')}</h2>
          <p className="mx-auto max-w-md text-sm text-muted-foreground">{index.teams.length ? t('直接把目标交给主管，主管可按需组织并行协作。也可以用 @Swarm 明确指定，或在这里手动分工。') : t('先在 Agent 设置里为主管添加直属下属，并确认工作区和指挥权限。')}</p>
          {index.teams.length ? <button type="button" className={primary} disabled={!index.enabled} onClick={() => create(true)}>{t('开始规划')}</button> : <a href="#/agents" className={primary}>{t('管理 Agent')} ↗</a>}
        </div>}
    </div>
  </div>
}
