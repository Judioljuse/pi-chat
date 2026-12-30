import { useEffect, useMemo, useRef, useState } from 'react'
import { ArrowLeftRight, Network, Pencil, Plus, Trash2 } from 'lucide-react'
import { AgentStateChip } from '@/components/pichat/agent-state'
import { PrincipalAvatar } from '@/components/pichat/avatar'
import { Empty, Page, Section } from '@/components/pichat/page'
import { useConfirm } from '@/components/pichat/confirm'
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
function ReplaceDialog({ a, all, byId, excluded, open, onOpenChange, onDone }: {
  a: OrgAgent
  all: OrgAgent[]
  byId: Map<string, OrgAgent>
  excluded: Set<string>
  open: boolean
  onOpenChange: (o: boolean) => void
  onDone: () => void
}) {
  const [to, setTo] = useState('')
  const [joinGroups, setJoinGroups] = useState(true)
  const [moveSchedules, setMoveSchedules] = useState(true)
  const [fate, setFate] = useState<'leave' | 'report'>('leave')
  const [returnTo, setReturnTo] = useState('')
  const previousId = byId.get(to)?.bossId
  const previous = previousId && previousId !== a.bossId ? byId.get(previousId) : undefined
  const [busy, setBusy] = useState(false)
  const candidates = all.filter((x) => !excluded.has(x.id))
  const valid = candidates.some((x) => x.id === to)
  const run = async () => {
    if (!valid) return
    setBusy(true)
    try {
      const r = await api<{ joinedGroups?: string[]; reassignedTasks?: number; movedSchedules?: number; returnedTasks?: number }>('POST', '/org/replace', {
        from: a.id,
        to,
        returnTasksTo: previous?.id === returnTo ? returnTo : undefined,
        joinGroups,
        moveSchedules,
        fromFate: fate,
      })
      notify(t('{from} 的位置已交给 {to}：新加入 {groups} 个群，接手 {tasks} 个任务、{schedules} 个定时任务', {
        from: a.name,
        to: byId.get(to)?.name ?? to,
        groups: (r.joinedGroups ?? []).length,
        tasks: r.reassignedTasks ?? 0,
        schedules: r.movedSchedules ?? 0,
      }))
      if (r.returnedTasks && previous) notify(t('已交还 {n} 个任务给原上级 {boss}', { n: r.returnedTasks, boss: previous.name }))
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
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('替换 {name}', { name: a.name })}</DialogTitle>
          <DialogDescription>
            {t('把它的位置整个交给另一个 agent：上级、组织、职位、职责、下属、工作区里的活和没做完的任务都跟着过去。原来的负责人会离开组织（也可以改成成为新负责人的下属）。')}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-2.5 text-[13px]">
          <div className="flex items-center gap-2">
            <span className="text-muted-foreground">{t('接替的 agent')}</span>
            <Select value={to} onValueChange={(id) => { setTo(id); setReturnTo('') }}>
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
          {previous && (
            <label className="flex items-center gap-1.5">
              <Switch checked={returnTo === previous.id} onCheckedChange={(on) => setReturnTo(on ? previous.id : '')} />
              {t('把 {agent} 在原上级工作区的未完成任务交还给 {boss}，任务留在原群', { agent: byId.get(to)?.name ?? to, boss: previous.name })}
            </label>
          )}
          <label className="flex items-center gap-1.5">
            <Switch checked={joinGroups} onCheckedChange={setJoinGroups} />
            {t('接手普通群的未完成任务（含共同群），并加入尚未加入的群')}
          </label>
          <label className="flex items-center gap-1.5">
            <Switch checked={moveSchedules} onCheckedChange={setMoveSchedules} />
            {joinGroups ? t('转交工作区和普通群的定时任务') : t('仅转交工作区的定时任务，普通群不变')}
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
          <p className="text-[12.5px] text-muted-foreground">{t('双方都有工作区时，任务将合并到接替者的工作区，原工作区和聊天记录会删除。若有无法交接的工作，替换会取消。双方和原直属下属下次运行会收到交接说明。')}</p>
          <div className="flex justify-end gap-1.5">
            <Button size="sm" variant="ghost" onClick={() => onOpenChange(false)}>
              {t('取消')}
            </Button>
            <Button size="sm" onClick={run} disabled={busy || !valid}>
              <ArrowLeftRight />
              {t('替换')}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}

function dutyTemplates() {
  return [
    { name: t('总指挥'), text: t('对最终结果负责。用户纠偏时，先说清目标、优先级变化、暂停项、责任人和下一次交付。授权内自主定方向、分配资源、处理跨线冲突和验收。盘点、排查、实验、制表和初稿交给对应主管。只亲自核对影响决策的关键证据。未接单先查投递与权限，再改派或启用备援。确需接手时说明原因、范围和退出条件，更新实际负责人，重要成果交他人独审。复核当前授权、冻结及审批后再放行。') + t('对用户先交代哪件事有了什么结果、影响和下一步。只在确实需要决策时请用户介入。') },
    { name: t('开发主管'), text: t('只为明确业务目标派工，允许团队空闲。先检查已有成果和验收缺口，再安排工作。复现问题，按风险选择测试和审核深度，用能满足要求的简单实现。核对执行环境、权限和接单，重复受阻换方案或执行者。每项只保留一个检查负责人和一个兜底提醒。交付关联目标、成果消息和验证，区分规格、实现与复现。') + t('派工标题写清动作和对象。汇报时说明谁接单、谁在等什么、何时复查。') },
    { name: t('执行者'), text: t('核对目标、环境与权限，接单后标为进行中。先检查已有结果，重试只补未完成的步骤。受阻记录原因、已试方法和备选。交付写清实际结果、验证和风险，用 deliverySeq 关联本人发出的成果消息。独审任务等待指定审核人验收。') + t('每条进度单独读也能懂，写清已核实的结果和下一步。内部编号放在依据里。') },
    { name: t('独立审核'), text: t('按目标和约定的通过条件检查实际交付，核对消息作者和范围版本。本人制作或接手的成果交给另一位审核人。区分规格、实现、复现与最终业务效果。阻塞项一次列全，附复现步骤、实际影响和通过条件。资金、生产、数据完整性和权限变更逐项核对授权与回滚，独审不能代替 owner 审批。') + t('先写通过与否和对使用者的影响。未通过时说明具体缺口及谁来修复。') },
    { name: t('进度协调'), text: t('只跟踪异常。核实未接单、逾期、重复受阻、批准后未推进、待验收和冻结变化，先查已有成果。按实际权限向对应负责人报告变化、所需决定和下一次检查。保持一个检查负责人和一个兜底提醒。无变化不重复催办，不靠派工填满空闲，不代做、不代验、不代批。') + t('没有实质变化就不打扰。提醒要说清谁在等谁、影响什么、下次何时检查。') },
  ]
}

/** v0.9.1: pick the boss, title and duties of one agent; the boss list leaves out the agent and everyone below it. */
function Editor({ a, all, below, orgs, onDone }: { a: OrgAgent; all: OrgAgent[]; below: Set<string>; orgs: OrgUnit[]; onDone: () => void }) {
  const [boss, setBoss] = useState(a.bossId || TOP)
  const [org, setOrg] = useState(a.orgId || NO_ORG)
  const [title, setTitle] = useState(a.orgTitle ?? '')
  const [duty, setDuty] = useState(a.orgDuty ?? '')
  const [template, setTemplate] = useState('')
  const templates = dutyTemplates()
  const preview = templates[Number.parseInt(template, 10)]?.text
  const appended = [duty.trimEnd(), preview].filter(Boolean).join('\n')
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
      <div className="flex flex-wrap items-center gap-2">
        <Select value={template} onValueChange={setTemplate}>
          <SelectTrigger className="h-8 w-44" aria-label={t('职责模板')}>
            <SelectValue placeholder={t('预览职责模板')} />
          </SelectTrigger>
          <SelectContent>
            {templates.map((item, i) => <SelectItem key={i} value={String(i)}>{item.name}</SelectItem>)}
          </SelectContent>
        </Select>
        <span className="text-xs text-muted-foreground">{t('仅修改草稿，保存后生效。模板不会授予新权限。')}</span>
      </div>
      {preview && (
        <div className="space-y-2 rounded-control bg-muted p-2.5">
          <p className="leading-relaxed">{preview}</p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" onClick={() => { setDuty(preview); setTemplate('') }}>
              {duty ? t('替换草稿') : t('填入职责')}
            </Button>
            {duty && <Button size="sm" variant="outline" disabled={appended.length > 1000} onClick={() => { setDuty(appended); setTemplate('') }}>
              {t('保留原文并追加')}
            </Button>}
            <Button size="sm" variant="ghost" onClick={() => setTemplate('')}>{t('取消')}</Button>
          </div>
        </div>
      )}
      <Textarea
        rows={preview || duty.length > 120 ? 6 : 3}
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
          {(a.helperIds.length > 0 || a.bossId || a.orgId || a.orgTitle || a.orgDuty) && (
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
          excluded={new Set([...next, ...below])}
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
  const { ask, dialog } = useConfirm()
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
        <label className="flex items-center gap-1.5 text-[12.5px] text-body" title={t('开启后，只有你在对应审批卡上点选批准，agent 才能把高风险任务标成完成')}>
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
          type="button"
          size="sm"
          variant="ghost"
          className="h-7 text-muted-foreground hover:text-destructive"
          onClick={async () => {
            if (await ask({
              title: t('删除组织「{name}」？里面的 agent 和上下级都保留，只是不再属于这个组织。', { name: o.name }),
              confirmText: t('删除'),
              destructive: true,
            })) {
              void run(() => api('DELETE', `/orgs/${o.id}`), t('已删除组织'))
            }
          }}
        >
          <Trash2 />
          {t('删除')}
        </Button>
        {dialog}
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
  const loadSeq = useRef(0)
  const load = () => {
    const seq = ++loadSeq.current
    Promise.all([
      getAndKeep<{ agents: OrgAgent[] }>('/agents/overview'),
      getAndKeep<{ orgs: OrgUnit[] }>('/orgs'),
    ]).then(([ao, og]) => {
      if (seq !== loadSeq.current) return
      setList(ao.agents ?? [])
      setOrgs(og.orgs ?? [])
    }, (e) => {
      if (seq === loadSeq.current) fail(e)
    })
  }
  useEffect(() => {
    load()
    const t = setInterval(() => { if (!document.hidden) load() }, 60000)
    return () => { clearInterval(t); loadSeq.current++ }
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
