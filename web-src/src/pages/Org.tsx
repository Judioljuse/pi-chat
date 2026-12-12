import { useEffect, useMemo, useState } from 'react'
import { ArrowLeftRight, Network, Pencil, Plus, Trash2 } from 'lucide-react'
import { AgentStateChip } from '@/components/pichat/agent-state'
import { PrincipalAvatar } from '@/components/pichat/avatar'
import { Empty, Page, Section } from '@/components/pichat/page'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { api, getAndKeep, lastGet } from '@/lib/api'
import { fail, loadAgents, notify } from '@/lib/store'
import type { AgentState } from '@/lib/types'
import { cn } from '@/lib/utils'
import { getLang, t, tp } from '@/lib/t'

interface OrgAgent {
  id: string
  name: string
  platform: string
  state: AgentState
  model: string
  provider?: string
  helperIds: string[]
  bossId?: string
  orgId?: string
  host?: string
  orgTitle?: string
  orgDuty?: string
  wakeBatchMin: number
  wakeFrom: string
  checkup?: { runs: number; silentRuns: number; delegated: number; doneToday: number; openTasks: number; rejectedRounds: number; orgBlocked: number; warnings: string[] }
  runs: { ok: boolean }[]
  tokensToday: number
  working: unknown[]
}

const TOP = '__top'
const NO_ORG = '__none'

export interface OrgUnit {
  id: string
  name: string
  goal: string
  strict: boolean
  /** v0.9.5: a high-risk task needs the owner's approval before an agent closes it. */
  highOwner?: boolean
  /** v0.9.8: rounds two peers may wake each other (0 = no limit). */
  peerLimit?: number
  agentIds: string[]
}

/** v1.6.2: hand a lead's position to another agent in one step (POST /org/replace). */
function ReplaceDialog({ a, all, byId, open, onOpenChange, onDone }: {
  a: OrgAgent
  all: OrgAgent[]
  byId: Map<string, OrgAgent>
  open: boolean
  onOpenChange: (o: boolean) => void
  onDone: () => void
}) {
  const [to, setTo] = useState('')
  const [joinGroups, setJoinGroups] = useState(true)
  const [moveSchedules, setMoveSchedules] = useState(true)
  const [fate, setFate] = useState<'leave' | 'report'>('leave')
  const [busy, setBusy] = useState(false)
  // Leaders that can take the place: anyone but this agent and its reports.
  const below = useMemo(() => {
    const out = new Set<string>()
    const walk = (id: string) => {
      for (const h of byId.get(id)?.helperIds ?? []) if (!out.has(h)) (out.add(h), walk(h))
    }
    walk(a.id)
    return out
  }, [a.id, byId])
  const candidates = all.filter((x) => x.id !== a.id && !below.has(x.id))
  const run = async () => {
    if (!to) return
    setBusy(true)
    try {
      const r = await api<{ joinedGroups?: string[]; reassignedTasks?: number; movedSchedules?: number }>('POST', '/org/replace', {
        from: a.id,
        to,
        joinGroups,
        moveSchedules,
        fromFate: fate,
      })
      notify(t('{from} 的位置已交给 {to}：接手了 {groups} 个群、{tasks} 个任务、{schedules} 个定时任务', {
        from: a.name,
        to: byId.get(to)?.name ?? to,
        groups: (r.joinedGroups ?? []).length,
        tasks: r.reassignedTasks ?? 0,
        schedules: r.movedSchedules ?? 0,
      }))
      await loadAgents().catch(() => {})
      onDone()
      onOpenChange(false)
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('替换 {name}', { name: a.name })}</DialogTitle>
          <DialogDescription>
            {t('把它的位置整个交给另一个 agent：上级、组织、职位、职责、下属、工作区里的活和没做完的任务都跟着过去。原来的负责人会离开组织（也可以改成成为新负责人的下属）。')}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-2.5 text-[13px]">
          <div className="flex items-center gap-2">
            <span className="text-muted-foreground">{t('接替的 agent')}</span>
            <Select value={to} onValueChange={setTo}>
              <SelectTrigger className="h-8 w-56" aria-label={t('接替的 agent')}>
                <SelectValue placeholder={t('选一个 agent')} />
              </SelectTrigger>
              <SelectContent>
                {candidates.map((x) => (
                  <SelectItem key={x.id} value={x.id}>
                    {x.name}
                    {x.orgTitle ? t('（{title}）', { title: x.orgTitle }) : ''}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {!candidates.length && <p className="text-[12.5px] text-muted-foreground">{t('没有可以接替的 agent：它的手下不能接替它，需要另一个没有上下级关系的 agent。')}</p>}
          <label className="flex items-center gap-1.5">
            <Switch checked={joinGroups} onCheckedChange={setJoinGroups} aria-label={t('让接替的 agent 加入原来在的群')} />
            {t('让它加入原来负责人所在的群')}
          </label>
          <label className="flex items-center gap-1.5">
            <Switch checked={moveSchedules} onCheckedChange={setMoveSchedules} aria-label={t('把定时任务转给接替的 agent')} />
            {t('把原来负责人的定时任务转给它')}
          </label>
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-muted-foreground">{t('原来的负责人')}</span>
            <Select value={fate} onValueChange={(v) => setFate(v as 'leave' | 'report')}>
              <SelectTrigger className="h-8 w-44" aria-label={t('原来的负责人去哪')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="leave">{t('离开组织')}</SelectItem>
                <SelectItem value="report">{t('成为新负责人的下属')}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <p className="text-[12.5px] text-muted-foreground">{t('替换后会在工作区和受影响的群里发一条组织变动通知；新负责人和原负责人下一次运行时各会看到一条交接说明。')}</p>
          <div className="flex justify-end gap-1.5">
            <Button size="sm" variant="ghost" onClick={() => onOpenChange(false)}>
              {t('取消')}
            </Button>
            <Button size="sm" onClick={run} disabled={busy || !to}>
              <ArrowLeftRight />
              {t('替换')}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}

/** v0.9.1: pick the boss, title and duties of one agent; the boss list leaves out the agent and everyone below it. */
function Editor({ a, all, below, orgs, onDone }: { a: OrgAgent; all: OrgAgent[]; below: Set<string>; orgs: OrgUnit[]; onDone: () => void }) {
  const [boss, setBoss] = useState(a.bossId || TOP)
  const [org, setOrg] = useState(a.orgId || NO_ORG)
  const [title, setTitle] = useState(a.orgTitle ?? '')
  const [duty, setDuty] = useState(a.orgDuty ?? '')
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try {
      await api('PUT', `/agents/${a.id}/org`, { bossId: boss === TOP ? '' : boss, title, duty, orgId: org === NO_ORG ? '' : org })
      notify(t('已保存'))
      await loadAgents().catch(() => {})
      onDone()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="flex flex-col gap-2 rounded-control border border-border bg-background p-2.5 text-[13px] animate-fade-in">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-muted-foreground">{t('上级')}</span>
        <Select value={boss} onValueChange={setBoss}>
          <SelectTrigger className="h-8 w-48" aria-label={t('上级')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={TOP}>{t('无（直接向我汇报）')}</SelectItem>
            {all
              .filter((x) => x.id !== a.id && !below.has(x.id))
              .map((x) => (
                <SelectItem key={x.id} value={x.id}>
                  {x.name}
                  {x.orgTitle ? t('（{title}）', { title: x.orgTitle }) : ''}
                </SelectItem>
              ))}
          </SelectContent>
        </Select>
        {boss === TOP && orgs.length > 0 && (
          <>
            <span className="text-muted-foreground">{t('组织')}</span>
            <Select value={org} onValueChange={setOrg}>
              <SelectTrigger className="h-8 w-40" aria-label={t('组织')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={NO_ORG}>{t('不属于任何组织')}</SelectItem>
                {orgs.map((o) => (
                  <SelectItem key={o.id} value={o.id}>
                    {o.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </>
        )}
        {boss !== TOP && <span className="text-[12px] text-muted-foreground">{t('跟上级在同一个组织')}</span>}
        <span className="text-muted-foreground">{t('职位')}</span>
        <Input value={title} onChange={(e) => setTitle(e.target.value)} maxLength={20} placeholder={t('例如 开发主管')} aria-label={t('职位')} className="h-8 w-40 bg-card" />
      </div>
      <Textarea
        rows={3}
        maxLength={1000}
        value={duty}
        onChange={(e) => setDuty(e.target.value)}
        placeholder={t('职责：管哪些事、交付标准是什么、什么情况要向上级汇报。会写进它每次运行的提示词。')}
        aria-label={t('职责')}
        className="bg-card text-[13px]"
      />
      <div className="flex gap-1.5">
        <Button size="sm" onClick={save} disabled={busy}>
          {t('保存')}
        </Button>
        <Button size="sm" variant="ghost" onClick={onDone}>
          {t('取消')}
        </Button>
      </div>
    </div>
  )
}

/** v0.9.6 role check-up: today's numbers, and what looks off. */
function Checkup({ c, hasReports }: { c: NonNullable<OrgAgent['checkup']>; hasReports: boolean }) {
  const parts = [
    hasReports ? t('派活 {n}', { n: c.delegated }) : null,
    t('完成 {n}', { n: c.doneToday }),
    t('手上 {n}', { n: c.openTasks }),
    c.rejectedRounds ? tp('被打回 {n} 轮', c.rejectedRounds) : null,
    c.orgBlocked ? t('越级 @ 被拦 {n}', { n: c.orgBlocked }) : null,
    c.silentRuns ? t('无回复 {n}/{runs}', { n: c.silentRuns, runs: c.runs }) : null,
  ].filter(Boolean)
  return (
    <div className="flex w-full flex-col gap-0.5 text-[11.5px]">
      <span className="text-muted-foreground tabular-nums">{t('今天：{stats}', { stats: parts.join(' · ') })}</span>
      {c.warnings.map((w) => (
        <span key={w} className="text-warning">
          ⚠ {w}
        </span>
      ))}
    </div>
  )
}

// English uses compact numbers (12.3K, 1.2B); Chinese keeps 万 / 亿.
const compact = (n: number) => new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 }).format(n)
const num = (n: number) =>
  n >= 1e4 && getLang() === 'en'
    ? compact(n)
    : n >= 1e8
      ? `${(n / 1e8).toFixed(1)} 亿` // i18n-ignore
      : n >= 1e4
        ? `${(n / 1e4).toFixed(1)} 万` // i18n-ignore
        : String(n)

function Node({ a, byId, depth, seen, reload, orgs }: { a: OrgAgent; byId: Map<string, OrgAgent>; depth: number; seen: Set<string>; reload: () => void; orgs: OrgUnit[] }) {
  const kids = a.helperIds.map((id) => byId.get(id)).filter((x): x is OrgAgent => !!x && !seen.has(x.id))
  const next = new Set([...seen, a.id])
  const failed = a.runs.filter((r) => !r.ok).length
  const [editing, setEditing] = useState(false)
  const [replacing, setReplacing] = useState(false)
  const [showDuty, setShowDuty] = useState(false)
  const below = useMemo(() => {
    const out = new Set<string>()
    const walk = (id: string) => {
      for (const h of byId.get(id)?.helperIds ?? []) if (!out.has(h)) (out.add(h), walk(h))
    }
    walk(a.id)
    return out
  }, [a.id, byId])
  return (
    <li className="flex flex-col gap-1.5">
      <div
        className={cn('flex flex-wrap items-center gap-2 rounded-control border border-border bg-card px-3 py-2 text-[13px]', depth === 0 && 'border-brand/40')}
      >
        <PrincipalAvatar id={a.id} name={a.name} kind="agent" platform={a.platform} size="sm" working={a.working.length > 0} />
        <a href={`#/agents/${a.id}`} className="font-medium text-foreground hover:underline">
          {a.name}
        </a>
        {a.orgTitle && <span className="rounded-chip bg-tag px-1.5 text-[11.5px] leading-5 text-brand">{a.orgTitle}</span>}
        {a.host && <span className="text-[11.5px] text-muted-foreground">{a.host}</span>}
        <AgentStateChip state={a.state} />
        <span className="font-mono text-[12px] text-muted-foreground">
          {a.model ? a.model.replace('::', ' · ') : `${a.provider ? `${a.provider} · ` : ''}${t('默认模型')}`}
        </span>
        <span className="ml-auto flex items-center gap-3 text-[12px] text-muted-foreground tabular-nums">
          {a.wakeFrom === 'chain' && <span>{t('只听上下级')}</span>}
          {a.wakeBatchMin > 0 && <span>{tp('攒 {n} 分钟', a.wakeBatchMin)}</span>}
          <span>
            {tp('今天 {n} 次', a.runs.length)}
            {failed ? t('（失败 {n}）', { n: failed }) : ''}
          </span>
          <span>{num(a.tokensToday)} token</span>
          <Button size="icon-sm" variant="ghost" aria-label={t('编辑 {name} 的上级、职位和职责', { name: a.name })} onClick={() => setEditing((v) => !v)}>
            <Pencil />
          </Button>
          {a.helperIds.length > 0 && (
            <Button size="icon-sm" variant="ghost" aria-label={t('替换 {name}', { name: a.name })} title={t('把它的位置交给另一个 agent')} onClick={() => setReplacing(true)}>
              <ArrowLeftRight />
            </Button>
          )}
        </span>
        {a.orgDuty && !editing && (
          <button
            type="button"
            onClick={() => setShowDuty((v) => !v)}
            className={cn('w-full text-left text-[12px] text-muted-foreground hover:text-body', showDuty ? 'whitespace-pre-line' : 'truncate')}
            title={showDuty ? t('收起职责') : t('展开职责')}
          >
            {showDuty ? a.orgDuty : t('职责：{duty}', { duty: a.orgDuty.split('\n')[0] })}
          </button>
        )}
        {a.checkup && !editing && <Checkup c={a.checkup} hasReports={a.helperIds.length > 0} />}
      </div>
      {replacing && (
        <ReplaceDialog
          a={a}
          all={[...byId.values()]}
          byId={byId}
          open={replacing}
          onOpenChange={setReplacing}
          onDone={reload}
        />
      )}
      {editing && (
        <Editor
          a={a}
          all={[...byId.values()]}
          below={below}
          orgs={orgs}
          onDone={() => {
            setEditing(false)
            reload()
          }}
        />
      )}
      {kids.length > 0 && (
        <ul className="ml-5 flex flex-col gap-1.5 border-l border-border pl-4">
          {kids.map((k) => (
            <Node key={k.id} a={k} byId={byId} depth={depth + 1} seen={next} reload={reload} orgs={orgs} />
          ))}
        </ul>
      )}
    </li>
  )
}

function OrgHeader({ o, onChange }: { o: OrgUnit; onChange: () => void }) {
  const [editing, setEditing] = useState(false)
  const [name, setName] = useState(o.name)
  const [goal, setGoal] = useState(o.goal)
  const run = async (f: () => Promise<unknown>, ok: string) => {
    try {
      await f()
      notify(ok)
      onChange()
    } catch (e) {
      fail(e)
    }
  }
  if (!editing)
    return (
      <div className="flex flex-wrap items-center gap-2">
        <label className="flex items-center gap-1.5 text-[12.5px] text-body">
          <Switch checked={o.strict} onCheckedChange={(on) => run(() => api('PATCH', `/orgs/${o.id}`, { strict: on }), on ? t('已打开汇报关系限制') : t('已关闭汇报关系限制'))} aria-label={t('{name} 的汇报关系限制', { name: o.name })} />
          {t('按汇报关系限制 @')}
        </label>
        <label className="flex items-center gap-1.5 text-[12.5px] text-body" title={t('开着时，agent 要先用 ask_decision 请你批准，你回复后才能把高风险任务标成完成')}>
          <Switch
            checked={o.highOwner !== false}
            onCheckedChange={(on) => run(() => api('PATCH', `/orgs/${o.id}`, { highOwner: on }), on ? t('高风险任务要你批准') : t('高风险任务不用你批准'))}
            aria-label={t('{name} 的高风险任务要我批准', { name: o.name })}
          />
          {t('高风险任务要我批准')}
        </label>
        <label className="flex items-center gap-1.5 text-[12.5px] text-body" title={t('同一个上级下面的同事之间，从上次有人说话起最多互相叫醒几次；上下级之间不限')}>
          {t('同级来回')}
          <Select
            value={String(o.peerLimit ?? 6)}
            onValueChange={(v) => run(() => api('PATCH', `/orgs/${o.id}`, { peerLimit: Number(v) }), v === '0' ? t('同级来回不限次数') : tp('同级来回最多 {n} 次', Number(v)))}
          >
            <SelectTrigger className="h-7 w-24" aria-label={t('{name} 的同级来回次数', { name: o.name })}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {[...new Set([3, 6, 10, 20, 0, o.peerLimit ?? 6])].map((n) => (
                <SelectItem key={n} value={String(n)}>
                  {n === 0 ? t('不限') : tp('{n} 次', n)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </label>
        <Button size="sm" variant="ghost" className="h-7" onClick={() => setEditing(true)}>
          <Pencil />
          {t('改名字和目标')}
        </Button>
        <Button
          size="sm"
          variant="ghost"
          className="h-7 text-muted-foreground hover:text-destructive"
          onClick={() => confirm(t('删除组织「{name}」？里面的 agent 和上下级都保留，只是不再属于这个组织。', { name: o.name })) && run(() => api('DELETE', `/orgs/${o.id}`), t('已删除组织'))}
        >
          <Trash2 />
          {t('删除')}
        </Button>
      </div>
    )
  return (
    <div className="flex flex-col gap-2 rounded-control border border-border bg-background p-2.5 animate-fade-in">
      <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={30} aria-label={t('组织名')} className="h-8 bg-card" />
      <Textarea rows={2} maxLength={1000} value={goal} onChange={(e) => setGoal(e.target.value)} placeholder={t('组织的目标，会写进里面每个 agent 的提示词')} aria-label={t('组织目标')} className="bg-card text-[13px]" />
      <div className="flex gap-1.5">
        <Button size="sm" onClick={() => run(() => api('PATCH', `/orgs/${o.id}`, { name, goal }), t('已保存')).then(() => setEditing(false))}>
          {t('保存')}
        </Button>
        <Button size="sm" variant="ghost" onClick={() => setEditing(false)}>
          {t('取消')}
        </Button>
      </div>
    </div>
  )
}

interface SharedSkill {
  name: string
  title: string
  description: string
  body: string
  custom: boolean
  default: string
}

/** v0.9.5: the working methods every agent gets as a skill (installed by the listener), editable. */
function Skills() {
  const [list, setList] = useState<SharedSkill[] | null>(null)
  const [open, setOpen] = useState<string | null>(null)
  const [draft, setDraft] = useState('')
  useEffect(() => {
    api<{ skills: SharedSkill[] }>('GET', '/skills').then((r) => setList(r.skills ?? []), () => setList([]))
  }, [])
  const save = async (name: string, body: string, ok: string) => {
    try {
      const r = await api<{ skills: SharedSkill[] }>('PUT', `/skills/${name}`, { body })
      setList(r.skills ?? [])
      setOpen(null)
      notify(ok)
    } catch (e) {
      fail(e)
    }
  }
  if (!list?.length) return null
  return (
    <Section
      title={t('共享 skill')}
      description={t('所有 agent 都会装上这几个做事方法（Claude Code、Codex，以及有 skill 目录的 pi），需要时自己加载，不占每次运行的提示词。改了以后一小时内同步到各台电脑。')}
    >
      <ul className="flex flex-col gap-1.5">
        {list.map((sk) => (
          <li key={sk.name} className="flex flex-col gap-1.5 rounded-control border border-border bg-card px-3 py-2 text-[13px]">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium text-foreground">{sk.title}</span>
              {sk.custom && <span className="rounded-chip bg-tag px-1.5 text-[11px] leading-5 text-brand">{t('已修改')}</span>}
              <span className="min-w-0 flex-1 truncate text-[12px] text-muted-foreground">{sk.description}</span>
              <Button
                size="sm"
                variant="ghost"
                className="h-7"
                onClick={() => {
                  setOpen(open === sk.name ? null : sk.name)
                  setDraft(sk.body)
                }}
              >
                <Pencil />
                {open === sk.name ? t('收起') : t('查看和修改')}
              </Button>
            </div>
            {open === sk.name && (
              <div className="flex flex-col gap-2 animate-fade-in">
                <Textarea rows={14} maxLength={8000} value={draft} onChange={(e) => setDraft(e.target.value)} aria-label={t('{title} 的内容', { title: sk.title })} className="bg-background font-mono text-[12.5px]" />
                <div className="flex gap-1.5">
                  <Button size="sm" onClick={() => save(sk.name, draft, t('已保存，一小时内同步到各台电脑'))} disabled={!draft.trim()}>
                    {t('保存')}
                  </Button>
                  {sk.custom && (
                    <Button size="sm" variant="ghost" onClick={() => save(sk.name, '', t('已恢复默认'))}>
                      {t('恢复默认')}
                    </Button>
                  )}
                </div>
              </div>
            )}
          </li>
        ))}
      </ul>
    </Section>
  )
}

/** #/org: named organisations (v0.9.3), each a reporting tree, with model, runs and tokens today per agent. */
export function Org() {
  const [list, setList] = useState<OrgAgent[] | null>(() => lastGet<{ agents: OrgAgent[] }>('/agents/overview')?.agents ?? null)
  const [orgs, setOrgs] = useState<OrgUnit[]>(() => lastGet<{ orgs: OrgUnit[] }>('/orgs')?.orgs ?? [])
  const [newName, setNewName] = useState('')
  const load = () =>
    Promise.all([
      getAndKeep<{ agents: OrgAgent[] }>('/agents/overview').then((r) => setList(r.agents ?? [])),
      getAndKeep<{ orgs: OrgUnit[] }>('/orgs').then((r) => setOrgs(r.orgs ?? [])),
    ]).catch(fail)
  useEffect(() => {
    load()
    const t = setInterval(load, 60000)
    return () => clearInterval(t)
  }, [])
  const byId = useMemo(() => new Map((list ?? []).map((a) => [a.id, a])), [list])
  // Heads: agents nobody has as a helper. A head's organisation is its tree's.
  const heads = useMemo(() => {
    const isHelper = new Set((list ?? []).flatMap((a) => a.helperIds))
    return (list ?? []).filter((a) => !isHelper.has(a.id))
  }, [list])
  const tokensOf = (ids: Set<string>) => (list ?? []).filter((a) => ids.has(a.id)).reduce((n, a) => n + a.tokensToday, 0)
  const create = async () => {
    try {
      await api('POST', '/orgs', { name: newName.trim() })
      setNewName('')
      notify(t('已新建组织，给它的负责人点铅笔选这个组织'))
      load()
    } catch (e) {
      fail(e)
    }
  }
  const tree = (as: OrgAgent[]) => (
    <ul className="flex flex-col gap-3">
      {as.map((a) => (
        <Node key={a.id} a={a} byId={byId} depth={a.helperIds.length ? 0 : 1} seen={new Set()} reload={load} orgs={orgs} />
      ))}
    </ul>
  )
  const loose = heads.filter((a) => !a.orgId || !orgs.some((o) => o.id === a.orgId))
  return (
    <Page title={t('组织架构')} back="#/">
      {list && list.length === 0 && <Empty icon={<Network />} title={t('还没有 agent')} />}
      {orgs.map((o) => {
        const ids = new Set(o.agentIds ?? [])
        const top = heads.filter((a) => a.orgId === o.id)
        return (
          <Section
            key={o.id}
            title={
              <span>
                {o.name}
                <span className="ml-2 text-[12px] font-normal text-muted-foreground">
                  {tp('{n} 个 agent · 今天 {tokens} token', ids.size, { tokens: num(tokensOf(ids)) })}
                </span>
              </span>
            }
            description={o.goal || t('还没写目标。目标会写进这个组织里每个 agent 的提示词。')}
          >
            <OrgHeader o={o} onChange={load} />
            <div className="mt-2">{top.length ? tree(top) : <p className="text-[12.5px] text-muted-foreground">{t('还没有 agent。给负责人点铅笔，选这个组织，它和它下面的 agent 会一起进来。')}</p>}</div>
          </Section>
        )
      })}
      {loose.length > 0 && (
        <Section title={t('不属于任何组织')} description={t('点铅笔给 agent 选上级、职位和职责；没有上级的可以选一个组织。agent 每次运行都会知道自己的职责、该向谁汇报、能派活给谁。')}>
          {tree(loose)}
        </Section>
      )}
      <Skills />
      <Section title={t('新建组织')} description={t('比如「产品开发」「量化研究」。组织在服务端，不同电脑上的 agent 都可以放进同一个组织。默认按汇报关系限制 @：agent 只能叫醒自己的上级和直接下属，跨组织只有负责人之间能叫醒；人的 @ 不受限制。')}>
        <form
          className="flex gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (newName.trim()) create()
          }}
        >
          <Input value={newName} onChange={(e) => setNewName(e.target.value)} maxLength={30} placeholder={t('组织名')} aria-label={t('新组织名')} className="h-8 w-56 bg-background" />
          <Button type="submit" size="sm" variant="outline" className="h-8" disabled={!newName.trim()}>
            <Plus />
            {/* '新建' is also a timeline event ("Created"); here it is the button. */}
            {t('新建#create')}
          </Button>
        </form>
      </Section>
    </Page>
  )
}
