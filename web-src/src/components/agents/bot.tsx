import { useEffect, useRef, useState } from 'react'
import { Play, Plus, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { navigate } from '@/lib/router'
import { t, tk, tp } from '@/lib/t'
import { fail, notify, useStore } from '@/lib/store'
import type { Agent } from '@/lib/types'
import { cn } from '@/lib/utils'

interface Memory {
  id: string
  content: string
  source: 'agent' | 'owner'
  updatedAt: number
}

export function Block({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-2">
      <div className="text-[13px] font-medium text-foreground">{label}</div>
      {children}
      {hint && <p className="text-[12px] text-muted-foreground">{hint}</p>}
    </div>
  )
}

/** The bot's soul: persona text that goes into every prompt. */
function SoulEditor({ a, onSave }: { a: Agent; onSave: (soul: string) => Promise<boolean> }) {
  const [soul, setSoul] = useState(a.soul || '')
  const [busy, setBusy] = useState(false)
  useEffect(() => setSoul(a.soul || ''), [a.soul])
  const dirty = soul !== (a.soul || '')
  return (
    <Block label={t('灵魂（角色设定）')} hint={t('它是谁、负责什么、怎么做事、说话风格。每次运行都放进提示词，换机器、重置会话也不变。')}>
      <div className="relative">
        <Textarea
          rows={4}
          maxLength={4000}
          value={soul}
          onChange={(e) => setSoul(e.target.value)}
          placeholder={t('例如：你是研究项目的主管。先想清楚再派活，派给手下的活要写明验收标准；群里只汇报结论，不刷过程。')}
          className="bg-background pb-6"
        />
        <span className="pointer-events-none absolute right-2.5 bottom-1.5 font-mono text-[11px] text-muted-foreground tabular-nums">{soul.length}/4000</span>
      </div>
      {dirty && (
        <div className="flex gap-2 animate-fade-in">
          <Button
            size="sm"
            disabled={busy}
            onClick={async () => {
              setBusy(true)
              await onSave(soul)
              setBusy(false)
            }}
          >
            {t('保存灵魂')}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setSoul(a.soul || '')}>
            {t('还原')}
          </Button>
        </div>
      )}
    </Block>
  )
}

/** Long-term memories kept on the server: the bot writes them with memory_write, the owner can edit. */
function Memories({ a }: { a: Agent }) {
  const [list, setList] = useState<Memory[] | null>(null)
  const [draft, setDraft] = useState('')
  const [editing, setEditing] = useState<{ id: string; text: string } | null>(null)
  const loadSeq = useRef(0)
  const load = () => {
    const seq = ++loadSeq.current
    return api<{ memories: Memory[] }>('GET', `/agents/${a.id}/memories`).then(
      (r) => { if (seq === loadSeq.current) setList(r.memories ?? []) },
      () => { if (seq === loadSeq.current) setList([]) },
    )
  }
  useEffect(() => {
    load()
    return () => { loadSeq.current++ }
  }, [a.id])
  const run = async (f: () => Promise<unknown>, ok: string) => {
    try {
      await f()
      notify(ok)
      await load()
    } catch (e) {
      fail(e)
    }
  }
  return (
    <Block label={list ? t('长期记忆（{n}）', { n: list.length }) : t('长期记忆')} hint={t('agent 用 memory_write 记下以后用得上的事，最近 50 条每次运行都会放进提示词。你可以在这里加、改、删。')}>
      {list && list.length > 0 && (
        <ul className="flex max-h-72 flex-col gap-1 overflow-y-auto rounded-control border border-border bg-background p-1.5">
          {list.map((m) => (
            <li key={m.id} className="group/mem flex items-start gap-2 rounded-chip px-1.5 py-1 hover:bg-accent/50">
              {editing?.id === m.id ? (
                <form
                  className="flex flex-1 flex-col gap-1.5"
                  onSubmit={(e) => {
                    e.preventDefault()
                    run(() => api('PATCH', `/memories/${m.id}`, { content: editing.text }), t('已修改')).then(() => setEditing(null))
                  }}
                >
                  <Textarea rows={2} maxLength={1000} value={editing.text} onChange={(e) => setEditing({ id: m.id, text: e.target.value })} className="bg-card text-[12.5px]" />
                  <div className="flex gap-1.5">
                    <Button type="submit" size="sm" disabled={!editing.text.trim()}>
                      {t('保存')}
                    </Button>
                    <Button type="button" size="sm" variant="ghost" onClick={() => setEditing(null)}>
                      {t('取消')}
                    </Button>
                  </div>
                </form>
              ) : (
                <>
                  <button type="button" onClick={() => setEditing({ id: m.id, text: m.content })} className="min-w-0 flex-1 text-left text-[12.5px] whitespace-pre-wrap text-body" title={t('点一下修改')}>
                    {m.content}
                    <span className="ml-1.5 text-[11px] text-muted-foreground">
                      {m.source === 'owner' ? t('你写的') : t('agent 记的')} · {fmtTime(m.updatedAt)}
                    </span>
                  </button>
                  <button
                    type="button"
                    aria-label={t('删除这条记忆')}
                    onClick={() => run(() => api('DELETE', `/memories/${m.id}`), t('已删除'))}
                    className="grid size-6 shrink-0 place-items-center rounded-chip text-muted-foreground opacity-0 group-hover/mem:opacity-100 hover:text-destructive focus-visible:opacity-100 pointer-coarse:opacity-100 [&_svg]:size-3.5"
                  >
                    <Trash2 />
                  </button>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      {list && list.length === 0 && <p className="text-[12.5px] text-muted-foreground">{t('还没有记忆。')}</p>}
      <form
        className="flex gap-1.5"
        onSubmit={(e) => {
          e.preventDefault()
          if (draft.trim()) run(() => api('POST', `/agents/${a.id}/memories`, { content: draft.trim() }), t('已记下')).then(() => setDraft(''))
        }}
      >
        <input
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          maxLength={1000}
          placeholder={t('替它记一条，例如：owner 喜欢先看结论再看细节')}
          aria-label={t('新记忆')}
          className="h-8 min-w-0 flex-1 rounded-control border border-input bg-background px-2.5 text-[13px] outline-none focus-visible:border-ring"
        />
        <Button type="submit" size="sm" variant="outline" className="h-8" disabled={!draft.trim()}>
          <Plus />
          {t('记下')}
        </Button>
      </form>
    </Block>
  )
}

/** Who it reports to and who reports to it; set on the org page (#/org), shown here. */
function OrgLine({ a }: { a: Agent }) {
  const all = useStore((s) => s.agents) ?? []
  const boss = all.find((x) => x.id === a.bossId)
  return (
    <Block label={t('组织架构')}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-body">
        {a.orgTitle && <span className="font-medium text-foreground">{a.orgTitle}</span>}
        <span>{t('上级：{name}', { name: boss ? boss.displayName : t('无（直接向你汇报）') })}</span>
        <span>{t('下属：{names}', { names: a.helpers?.length ? a.helpers.map((h) => h.name).join(t('、')) : t('无') })}</span>
        <a href="#/org" className="text-brand hover:underline">
          {t('去组织架构里改')}
        </a>
        {a.workspaceId && (
          <Button size="sm" variant="ghost" className="h-7" onClick={() => navigate(`#/g/${a.workspaceId}`)}>
            {t('打开工作区')}
          </Button>
        )}
      </div>
    </Block>
  )
}

interface Schedule {
  exceptionsOnly?: boolean
  id: string
  groupId: string
  groupName: string
  name: string
  prompt: string
  at: string | null
  everyMin: number | null
  enabled: boolean
  nextAt: number
  lastAt: number | null
  /** The model this schedule's firing runs on ('' = the agent's own). */
  model?: string
}

const OWN_MODEL = '__own'

interface Preset {
  exceptionsOnly?: boolean
  name: string
  at?: string
  every?: number
  prompt: string
  /** Where it runs: '' = the bot's workspace or the owner DM, 'owner-dm' = always the owner DM. */
  place?: string
}

// Built-in schedule presets (daily report, workstream check, progress patrol).
// The report reads the team through team_report, not the chat.
const PRESETS: Preset[] = [
  {
    name: tk('每日汇报'),
    at: '21:00',
    place: 'owner-dm',
    prompt:
      tk('给 owner 写今天的日报。先用 team_report 看你和下属今天的运行、token 和任务（不要去翻群聊），再按这个格式回复，每部分最多 5 条：\n1. 今天完成了什么（写结果，不写过程）\n2. 主线进展到哪一步，离目标还差什么\n3. 卡住的事和原因，需要谁做什么\n4. 明天的计划，各条线分给谁\n5. 需要 owner 拍板的事（没有就写「无」）\n最后一行写今天全队用了多少 token。'),
  },
  {
    name: tk('主线检查'),
    exceptionsOnly: true,
    every: 120,
    prompt: tk('用 team_report(exceptionsOnly=true) 检查异常。先验收已有成果，再处理影响目标的缺口。未接单先查投递和权限，重复受阻换方案或改派。没有必要工作时保留空闲，已有跟进不重复设置。没有新结果输出 [SILENT]。'),
  },
  {
    name: tk('进度协调巡检'),
    every: 60,
    exceptionsOnly: true,
    prompt: tk('用 team_report(exceptionsOnly=true) 核实可见异常。只向对应负责人汇报变化、影响和所需决定。不要代做、代验或代批，已有提醒不要重复催办。没有新情况输出 [SILENT]。'),
  },
]

const TIDY: Preset = {
  name: tk('整理记忆'),
  at: '02:00',
  prompt:
    tk('整理你的长期记忆：用 memory_list 看一遍全部记忆，把过时的、重复的、记错的用 memory_forget 删掉；几条说同一件事的，合并成一条新的（memory_write）再删掉旧的；今天新学到的偏好和约定补记下来。做完只回复一句：删了几条、合并了几条、新记了几条。'),
}

/** Recurring tasks the owner sets for the agent: daily at HH:MM or every N minutes. */
function Schedules({ a }: { a: Agent }) {
  // Where it can run: its owner DM, its groups and workspaces (from the server).
  const places = a.scheduleGroups ?? [{ id: 'owner-dm', name: t('和 owner 的私聊'), kind: 'dm' as const }]
  const [list, setList] = useState<Schedule[] | null>(null)
  const [draft, setDraft] = useState<{ name: string; prompt: string; mode: 'at' | 'every'; at: string; every: number; groupId: string; model: string; exceptionsOnly: boolean } | null>(null)
  const models = a.models ?? []
  const load = () => api<{ schedules: Schedule[] }>('GET', `/agents/${a.id}/schedules`).then((r) => setList(r.schedules ?? []), () => setList([]))
  useEffect(() => {
    load()
  }, [a.id])
  const run = async (f: () => Promise<unknown>, ok: string) => {
    try {
      await f()
      notify(ok)
      await load()
      return true
    } catch (e) {
      fail(e)
      return false
    }
  }
  const startNew = (preset?: Preset) =>
    setDraft({
      name: preset ? t(preset.name) : '',
      prompt: preset ? t(preset.prompt) : '',
      mode: preset?.every ? 'every' : 'at',
      at: preset?.at ?? '09:00',
      every: preset?.every ?? 60,
      groupId: preset?.place || a.workspaceId || 'owner-dm',
      model: '',
      exceptionsOnly: !!preset?.exceptionsOnly,
    })
  const save = async () => {
    if (!draft) return
    const body = { exceptionsOnly: draft.exceptionsOnly, name: draft.name, prompt: draft.prompt, groupId: draft.groupId, model: draft.model, ...(draft.mode === 'at' ? { at: draft.at } : { everyMin: draft.every }) }
    if (await run(() => api('POST', `/agents/${a.id}/schedules`, body), t('已添加定时任务'))) setDraft(null)
  }
  const when = (x: Schedule) =>
    x.at ? t('每天 {time}', { time: x.at }) : x.everyMin! >= 60 ? tp('每 {n} 小时', x.everyMin! / 60) : tp('每 {n} 分钟', x.everyMin!)
  // Presets are matched by name in either language: older ones were saved in Chinese.
  const has = (name: string) => !!list?.some((x) => x.name === name || x.name === t(name))
  return (
    <Block label={t('定时任务')} hint={t('到点时在选定的地方给它发一条任务并叫醒它，相当于你亲自派活。最短间隔 30 分钟。每个 agent 默认都有「整理记忆」（每天 02:00，在和你的私聊里，只整理 pichat 群里发生的事；那天没干活就跳过，不花 token），不需要可以暂停或删掉。')}>
      {list && list.length > 0 && (
        <ul className="flex flex-col gap-1.5">
          {list.map((x) => (
            <li key={x.id} className="flex flex-col gap-1 rounded-control border border-border bg-background px-2.5 py-1.5 text-[13px]">
              <div className="flex items-center gap-2">
                <span className="font-medium text-foreground">{x.name}</span>
                <span className="text-muted-foreground">
                  {when(x)} · {t('在「{group}」', { group: x.groupName })}
                  {x.model ? ` · ${t('用 {model}', { model: x.model.replace('::', ' · ') })}` : ''}
                </span>
                <span className="ml-auto flex items-center gap-1">
                  <Button size="icon-sm" variant="ghost" aria-label={t('现在运行 {name}', { name: x.name })} title={t('现在运行一次')} onClick={() => run(() => api('POST', `/schedules/${x.id}/run`), t('已发出，agent 马上会被叫醒'))}>
                    <Play />
                  </Button>
                  <Switch checked={x.enabled} onCheckedChange={(on) => run(() => api('PATCH', `/schedules/${x.id}`, { enabled: on }), on ? t('已开启') : t('已暂停'))} aria-label={t('开启 {name}', { name: x.name })} />
                  <Button size="icon-sm" variant="ghost" aria-label={t('删除 {name}', { name: x.name })} onClick={() => run(() => api('DELETE', `/schedules/${x.id}`), t('已删除'))}>
                    <Trash2 />
                  </Button>
                </span>
              </div>
              <p className="line-clamp-2 text-[12px] text-muted-foreground">{x.prompt}</p>
              <label className="flex items-center gap-2 text-xs text-muted-foreground">
                <Switch checked={!!x.exceptionsOnly} onCheckedChange={(value) => run(() => api('PATCH', `/schedules/${x.id}`, { exceptionsOnly: value }), t('已保存'))} />
                {t('仅当任务异常有变化时自动运行')}
              </label>
              <p className="text-[11.5px] text-muted-foreground">
                {x.enabled ? t('下次 {time}', { time: fmtTime(x.nextAt) }) : t('已暂停')}
                {x.lastAt ? ` · ${t('上次 {time}', { time: fmtTime(x.lastAt) })}` : ''}
              </p>
            </li>
          ))}
        </ul>
      )}
      {!draft ? (
        <div className="flex flex-wrap gap-1.5">
          <Button size="sm" variant="outline" className="h-7" onClick={() => startNew()}>
            <Plus />
            {t('添加定时任务')}
          </Button>
          {PRESETS.filter((p) => !has(p.name)).map((p) => (
            <Button key={p.name} size="sm" variant="ghost" className="h-7" onClick={() => startNew(p)}>
              {t(p.name)}
            </Button>
          ))}
          {!has(TIDY.name) && (
            <Button size="sm" variant="ghost" className="h-7" onClick={() => startNew(TIDY)}>
              {t('每晚整理记忆')}
            </Button>
          )}
        </div>
      ) : (
        <div className="flex flex-col gap-2 rounded-control border border-border bg-background p-2.5 animate-fade-in">
          <input
            value={draft.name}
            onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            maxLength={40}
            placeholder={t('名字，例如 整理记忆、早盘检查')}
            aria-label={t('定时任务名字')}
            className="h-8 rounded-control border border-input bg-card px-2.5 text-[13px] outline-none focus-visible:border-ring"
          />
          <label className="flex items-center gap-2 text-xs">
            <Switch checked={draft.exceptionsOnly} onCheckedChange={(v) => setDraft({ ...draft, exceptionsOnly: v })} />
            {t('仅当任务异常有变化时自动运行')}
          </label>
          <Textarea rows={3} maxLength={2000} value={draft.prompt} onChange={(e) => setDraft({ ...draft, prompt: e.target.value })} placeholder={t('到点时要它做什么，写清楚要求和怎么汇报')} className="bg-card text-[13px]" />
          <div className="flex flex-wrap items-center gap-2 text-[13px]">
            <Select value={draft.mode} onValueChange={(v) => setDraft({ ...draft, mode: v as 'at' | 'every' })}>
              <SelectTrigger className="h-8 w-28" aria-label={t('频率')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="at">{t('每天')}</SelectItem>
                <SelectItem value="every">{t('每隔')}</SelectItem>
              </SelectContent>
            </Select>
            {draft.mode === 'at' ? (
              <input type="time" value={draft.at} onChange={(e) => setDraft({ ...draft, at: e.target.value })} aria-label={t('时间')} className="h-8 rounded-control border border-input bg-card px-2 text-[13px]" />
            ) : (
              <Select value={String(draft.every)} onValueChange={(v) => setDraft({ ...draft, every: Number(v) })}>
                <SelectTrigger className="h-8 w-28" aria-label={t('间隔')}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {[30, 60, 120, 240, 360, 720].map((m) => (
                    <SelectItem key={m} value={String(m)}>
                      {m < 60 ? tp('{n} 分钟', m) : tp('{n} 小时', m / 60)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
            <span className="text-muted-foreground">{t('在')}</span>
            <Select value={draft.groupId} onValueChange={(v) => setDraft({ ...draft, groupId: v })}>
              <SelectTrigger className="h-8 w-44" aria-label={t('在哪个群')}>
                <SelectValue placeholder={t('选一个群')} />
              </SelectTrigger>
              <SelectContent>
                {places.map((g) => (
                  <SelectItem key={g.id} value={g.id}>
                    {g.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {models.length > 0 && (
            <div className="flex flex-wrap items-center gap-2 text-[13px]">
              <span className="text-muted-foreground">{t('用')}</span>
              <Select value={draft.model || OWN_MODEL} onValueChange={(v) => setDraft({ ...draft, model: v === OWN_MODEL ? '' : v })}>
                <SelectTrigger className="h-8 w-72 font-mono text-[12.5px]" aria-label={t('这个定时任务用的模型')}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="max-h-80">
                  <SelectItem value={OWN_MODEL} className="font-sans">
                    {t('agent 自己的模型')}
                  </SelectItem>
                  {models.map((m) => (
                    <SelectItem key={m} value={m} className="font-mono text-[12.5px]">
                      {m.replace('::', ' · ')}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <span className="text-[11.5px] text-muted-foreground">{t('只用于这个定时任务，比如平时用便宜的模型，早上定计划时用 opus。')}</span>
            </div>
          )}
          <p className="text-[11.5px] text-muted-foreground">{t('任务消息和它的回复都会出现在选的地方。只在工作区干活、不在群里的手下，选「和 owner 的私聊」。整理记忆这类后台活也建议放在私聊或工作区。')}</p>
          <div className="flex gap-1.5">
            <Button size="sm" onClick={save} disabled={!draft.name.trim() || !draft.prompt.trim() || !draft.groupId}>
              {t('保存')}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setDraft(null)}>
              {t('取消')}
            </Button>
          </div>
        </div>
      )}
    </Block>
  )
}

/**
 * What this agent's prompt actually carries about its job, in the order it reads them, and
 * whether its latest run got the full prompt or only what changed. For checking a setting took.
 */
function PromptView({ a }: { a: Agent }) {
  const [open, setOpen] = useState(false)
  const o = a.org
  const last = a.recentRuns?.find((r) => r.promptMode)
  const memCount = a.memoryCount ?? 0
  const rows: [string, string][] = [
    [t('组织'), o?.org ? `${o.org.name}${o.org.goal ? t('：{goal}', { goal: o.org.goal }) : ''}${o.org.strict ? t('（按汇报关系限制 @）') : ''}` : ''],
    [t('职位'), o?.title ?? ''],
    [t('职责'), o?.duty ?? ''],
    [t('上级'), o?.boss ? (o.boss.title ? t('{name}（{title}）', { name: o.boss.name, title: o.boss.title }) : o.boss.name) : o ? t('无，直接向你汇报') : ''],
    [t('直接下属'), o?.reports?.length ? o.reports.map((r) => (r.title ? t('{name}（{title}）', { name: r.name, title: r.title }) : r.name)).join(t('、')) : ''],
    [t('灵魂'), a.soul ?? ''],
    [t('长期说明'), a.ownerNotes ?? ''],
    [t('长期记忆'), memCount ? tp('{n} 条（最近 50 条会放进提示词）', memCount) : ''],
  ]
  return (
    <Block label={t('它收到的提示词')} hint={t('每次运行时，这些内容会放进它的提示词。在这里确认你改的设定已经生效。')}>
      <div className="flex flex-col gap-1 text-[12.5px]">
        <span className="text-muted-foreground">
          {last
            ? last.promptMode === 'lean'
              ? tp('上一次运行发的是精简版（只发有变化的部分，其余沿用本会话前面的），{n} 字。', last.promptChars ?? 0)
              : tp('上一次运行发的是全量，{n} 字。', last.promptChars ?? 0)
            : t('还没有记录（listener 更新到 0.9.6 后，下一次运行开始记录）。')}
        </span>
        <button type="button" onClick={() => setOpen((v) => !v)} className="w-fit text-brand hover:underline" aria-expanded={open}>
          {open ? t('收起') : t('展开看全部内容')}
        </button>
        {open && (
          <dl className="flex flex-col gap-1.5 rounded-control border border-border bg-background p-2.5 animate-fade-in">
            {rows.map(([k, v]) => (
              <div key={k} className="flex gap-2">
                <dt className="w-16 shrink-0 text-muted-foreground">{k}</dt>
                <dd className={cn('min-w-0 flex-1 whitespace-pre-line', v ? 'text-body' : 'text-muted-foreground')}>{v || t('（空）')}</dd>
              </div>
            ))}
          </dl>
        )}
      </div>
    </Block>
  )
}

/** Prompt preview, soul, memories, schedules, and org line in the agent card. */
export function BotSettings({ a, onSaveSoul }: { a: Agent; onSaveSoul: (soul: string) => Promise<boolean> }) {
  return (
    <>
      <PromptView a={a} />
      <SoulEditor a={a} onSave={onSaveSoul} />
      <Memories a={a} />
      <Schedules a={a} />
      <OrgLine a={a} />
    </>
  )
}
