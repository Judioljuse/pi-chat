import { localStore } from '@/lib/storage'
import { useEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent } from 'react'
import { Check, Copy, Ellipsis, FolderGit2, KeyRound, Monitor, Pencil, Plus, RefreshCw, RotateCcw, Search, Trash2, X } from 'lucide-react'
import TaskRows, { type TaskRow } from '@/components/beautiful/task-rows'
import CodeBlock from '@/components/beautiful/code-block'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/motion/dropdown-menu'
import { Collapsible, CollapsibleContent, CollapsibleIndicator, CollapsibleTrigger } from '@/components/motion/collapsible'
import { Alert, AlertClose, AlertContent, AlertDescription, AlertIcon } from '@/components/motion/alert'
import { BotSettings } from '@/components/agents/bot'
import { SystemCheck } from '@/components/agents/system-check'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { AgentOverview } from '@/components/agents/overview'
import { AgentStateChip } from '@/components/pichat/agent-state'
import { AgentTag, PrincipalAvatar } from '@/components/pichat/avatar'
import { useConfirm } from '@/components/pichat/confirm'
import { CopyField } from '@/components/pichat/copy-field'
import { Empty, Field, Page, Section } from '@/components/pichat/page'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { accessHint, listenerCommand, noticeEncodingHint, groupAgents, type MachineGroup, type ProjectGroup } from '@/lib/agent-groups'
import { api, ApiError, getAndKeep, lastGet } from '@/lib/api'
import { getLang, t, tk, tp } from '@/lib/t'
import { copy, fmtTime, PLATFORM, PLATFORM_LIMITS } from '@/lib/format'
import { agentStateOf, terminalModeOf, fail, getState, loadAgents, loadGroups, loadInfo, notify, setState, useStore, workingAgentIds } from '@/lib/store'
import { navigate } from '@/lib/router'
import type { Agent, Grant, Member, ModelRouting, Message } from '@/lib/types'
import { cn } from '@/lib/utils'

type PairCode = { code: string; instruction: string; expiresAt?: number }

const NONE = '__none'
const ALL = '*'

function replaceAgent(id: string, patch: Partial<Agent>) {
  setState((s) => ({ agents: s.agents?.map((x) => (x.id === id ? { ...x, ...patch } : x)) ?? null }))
}

export function Agents() {
  const system = useStore((s) => s.route.name === 'agents' && s.route.system)
  const [revision, setRevision] = useState(0)
  const agents = useStore((s) => s.agents)
  const [refreshing, setRefreshing] = useState(false)

  useEffect(() => {
    loadAgents().catch(fail)
    if (!getState().groupsLoaded) loadGroups().catch(() => {})
  }, [])

  const refresh = async () => {
    setRefreshing(true)
    await loadAgents().catch(fail)
    setRevision((value) => value + 1)
    setRefreshing(false)
  }

  return (
    <Page
      className={system ? 'max-w-[1440px]' : undefined}
      title={t('我的 agent')}
      back="#/"
      actions={
        <Button variant="ghost" size="sm" onClick={refresh} disabled={refreshing}>
          <RefreshCw className={cn(refreshing && 'animate-spin')} />
          {t('刷新')}
        </Button>
      }
    >
      <Tabs value={system ? 'system' : 'manage'} onValueChange={(v) => navigate(v === 'system' ? '#/agents/system' : '#/agents')} className="gap-4">
        <TabsList aria-label={t('我的 agent')}>
          <TabsTrigger value="manage">{t('管理 agent')}</TabsTrigger>
          <TabsTrigger value="system">{t('系统检测')}</TabsTrigger>
        </TabsList>
        <TabsContent value="manage" className="flex flex-col gap-4">
          {/* Mounted while the list loads too, so its request runs alongside /agents rather than after it. */}
          {agents?.length !== 0 && <AgentOverview />}
          <PairSection />
          {agents == null ? (
            <Skeleton className="h-64 w-full rounded-card" />
          ) : agents.length === 0 ? (
            <Empty className="py-10">{t('还没有 agent。生成配对码，让你的 Claude Code、pi、Codex 或 Antigravity CLI 接进来。')}</Empty>
          ) : (
            <AgentGroups agents={agents} />
          )}
        </TabsContent>
        <TabsContent value="system">
          <SystemPanel agents={agents} revision={revision} />
        </TabsContent>
      </Tabs>
    </Page>
  )
}

/** Custom group names from GET /agent-groups; an older server without the endpoint leaves them empty. */
function useGroupNames() {
  const [names, setNames] = useState<Record<string, string>>(() => lastGet<{ names?: Record<string, string> }>('/agent-groups')?.names ?? {})
  const [supported, setSupported] = useState(true)
  useEffect(() => {
    getAndKeep<{ names?: Record<string, string> }>('/agent-groups')
      .then((r) => setNames(r.names ?? {}))
      .catch((e) => {
        if (e instanceof ApiError && (e.status === 404 || e.status === 405)) setSupported(false)
      })
  }, [])
  const rename = async (key: string, name: string) => {
    try {
      const r = await api<{ names?: Record<string, string> }>('PUT', '/agent-groups', { key, name })
      setNames(r.names ?? {})
      notify(name ? t('已改名') : t('已恢复默认名称'))
      return true
    } catch (e) {
      fail(e)
      return false
    }
  }
  return { names, rename: supported ? rename : undefined }
}

function SystemPanel({ agents, revision }: { agents: Agent[] | null; revision: number }) {
  const { names } = useGroupNames()
  if (!agents) return <Skeleton className="h-64 w-full rounded-card" />
  return <SystemCheck machines={groupAgents(agents, names)} revision={revision} />
}

function AgentGroups({ agents }: { agents: Agent[] }) {
  const { names, rename } = useGroupNames()
  const [q, setQ] = useState('')
  const focus = useStore((s) => (s.route.name === 'agents' ? s.route.focus : undefined))
  const needle = q.trim().toLowerCase()
  const shown = useMemo(
    () => (needle ? agents.filter((a) => a.displayName.toLowerCase().includes(needle)) : agents),
    [agents, needle],
  )
  const machines = useMemo(() => groupAgents(shown, names), [shown, names])
  return (
    <div className="flex flex-col gap-3">
      {agents.length > 3 && (
        <label className="flex h-8 items-center gap-2 rounded-control border border-border bg-card px-2 text-muted-foreground transition-colors focus-within:border-input">
          <Search className="size-4 shrink-0" />
          <input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onKeyDown={(e) => e.key === 'Escape' && setQ('')}
            placeholder={t('按名字搜索 agent')}
            aria-label={t('按名字搜索 agent')}
            className="h-full min-w-0 flex-1 bg-transparent text-[13px] text-foreground outline-none placeholder:text-muted-foreground"
          />
          {q && (
            <button type="button" aria-label={t('清除搜索')} onClick={() => setQ('')} className="grid size-5 place-items-center rounded-chip hover:bg-accent hover:text-foreground">
              <X className="size-3.5" />
            </button>
          )}
        </label>
      )}
      {machines.length === 0 ? (
        <Empty className="py-6">{t('没有名字包含「{q}」的 agent', { q: q.trim() })}</Empty>
      ) : (
        machines.map((m) => (
          <MachineSection
            key={m.key}
            m={m}
            forceOpen={!!needle || (!!focus && m.agents.some((a) => a.id === focus))}
            rename={rename}
          />
        ))
      )}
    </div>
  )
}

// Machine sections start collapsed (with many agents the page gets very long); the ones
// the user opened are remembered.
const OPEN_KEY = 'pichat.agentGroups.open'
const readOpen = (): string[] => {
  try {
    const v = JSON.parse(localStore.getItem(OPEN_KEY) || '[]')
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []
  } catch {
    return []
  }
}

function MachineSection({
  m,
  forceOpen,
  rename,
}: {
  m: MachineGroup<Agent>
  forceOpen: boolean
  rename?: (key: string, name: string) => Promise<boolean>
}) {
  const [open, setOpenState] = useState(() => readOpen().includes(m.key))
  const setOpen = (o: boolean) => {
    setOpenState(o)
    const rest = readOpen().filter((k) => k !== m.key)
    localStore.setItem(OPEN_KEY, JSON.stringify(o ? [...rest, m.key].slice(-100) : rest))
  }
  const [editing, setEditing] = useState(false)
  const flat = m.projects.length === 1 && !m.projects[0].key
  return (
    <Collapsible open={open || forceOpen} onOpenChange={setOpen} className="flex flex-col" data-machine={m.key}>
      <div className="group/head flex min-h-9 items-center gap-1.5">
        {editing && rename ? (
          <InlineRename
            value={m.label}
            placeholder={m.defaultLabel}
            onCancel={() => setEditing(false)}
            onSave={async (name) => (await rename(m.key, name === m.defaultLabel ? '' : name)) && setEditing(false)}
          />
        ) : (
          <CollapsibleTrigger className="-ml-2 min-h-8 w-auto min-w-0 flex-initial gap-2 rounded-control px-2 py-1 font-normal hover:bg-accent/60">
            <Monitor className="size-4 shrink-0 text-muted-foreground" />
            <span className="truncate text-[14px] font-medium text-foreground" title={m.label !== m.defaultLabel ? m.defaultLabel : undefined}>
              {m.label}
            </span>
            <span className="shrink-0 text-[12.5px] text-muted-foreground tabular-nums">
              {tp('{n} 个', m.agents.length)} · {tp('{n} 个实时连接', m.online)}
            </span>
            <CollapsibleIndicator className="ml-0" />
          </CollapsibleTrigger>
        )}
        {!editing && rename && !m.unknown && (
          <RenameButton label={t('重命名电脑「{name}」', { name: m.label })} onClick={() => setEditing(true)} />
        )}
      </div>
      <CollapsibleContent>
        <div className="flex flex-col gap-4 pt-1 pb-2">
          {flat
            ? m.projects[0].agents.map((a) => <AgentCard key={a.id} a={a} />)
            : m.projects.map((p) => <ProjectBlock key={p.key ?? 'other'} p={p} rename={rename} />)}
        </div>
      </CollapsibleContent>
    </Collapsible>
  )
}

function ProjectBlock({ p, rename }: { p: ProjectGroup<Agent>; rename?: (key: string, name: string) => Promise<boolean> }) {
  const [editing, setEditing] = useState(false)
  return (
    <div className="flex flex-col gap-2 border-l border-border pl-3" data-project={p.key ?? ''}>
      <div className="group/head flex min-h-7 items-center gap-1.5">
        {editing && rename && p.key ? (
          <InlineRename
            value={p.label}
            placeholder={p.defaultLabel}
            onCancel={() => setEditing(false)}
            onSave={async (name) => (await rename(p.key!, name === p.defaultLabel ? '' : name)) && setEditing(false)}
          />
        ) : (
          <>
            <FolderGit2 className={cn('size-3.5 shrink-0 text-muted-foreground', !p.key && 'opacity-60')} />
            <span className="truncate text-[13px] font-medium text-body" title={p.title || undefined}>
              {p.label}
            </span>
            <span className="shrink-0 text-[12px] text-muted-foreground tabular-nums">{p.agents.length}</span>
            {rename && p.key && <RenameButton label={t('重命名项目分组「{name}」', { name: p.label })} onClick={() => setEditing(true)} />}
          </>
        )}
      </div>
      {p.agents.map((a) => (
        <AgentCard key={a.id} a={a} />
      ))}
    </div>
  )
}

function RenameButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={t('重命名')}
      onClick={onClick}
      className="grid size-6 shrink-0 place-items-center rounded-chip text-muted-foreground opacity-0 transition-opacity group-hover/head:opacity-100 hover:bg-accent hover:text-foreground focus-visible:opacity-100 [@media(hover:none)]:opacity-100 [&_svg]:size-3.5"
    >
      <Pencil />
    </button>
  )
}

/** Pencil -> inline input. Enter saves, Esc cancels; an empty name resets to the default label. */
function InlineRename({
  value,
  placeholder,
  onSave,
  onCancel,
}: {
  value: string
  placeholder: string
  onSave: (name: string) => Promise<unknown>
  onCancel: () => void
}) {
  const [name, setName] = useState(value)
  const [busy, setBusy] = useState(false)
  const save = async () => {
    if (busy) return
    const v = name.trim()
    if (v === value) return onCancel()
    setBusy(true)
    await onSave(v)
    setBusy(false)
  }
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      save()
    } else if (e.key === 'Escape') onCancel()
  }
  return (
    <div className="flex min-w-0 flex-1 items-center gap-1">
      <Input
        autoFocus
        value={name}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={onKey}
        maxLength={40}
        placeholder={t('{name}（留空恢复默认）', { name: placeholder })}
        aria-label={t('分组名称')}
        className="h-7 max-w-72 bg-card text-[13px]"
        disabled={busy}
      />
      <Button variant="ghost" size="icon-sm" aria-label={t('保存')} onClick={save} disabled={busy}>
        <Check />
      </Button>
      <Button variant="ghost" size="icon-sm" aria-label={t('取消')} onClick={onCancel} disabled={busy}>
        <X />
      </Button>
    </div>
  )
}

function GroupSelect({
  value,
  onChange,
  placeholder,
  extra,
  className,
}: {
  value: string
  onChange: (v: string) => void
  placeholder: string
  extra?: { value: string; label: string }[]
  className?: string
}) {
  const groups = useStore((s) => s.groups)
  const rooms = useMemo(() => groups.filter((g) => g.kind === 'group'), [groups])
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger className={cn('w-full bg-background', className)}>
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent position="popper">
        {extra?.map((x) => (
          <SelectItem key={x.value} value={x.value}>
            {x.label}
          </SelectItem>
        ))}
        {rooms.map((g) => (
          <SelectItem key={g.id} value={g.id}>
            {g.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function PairSection() {
  const [pair, setPair] = useState<PairCode | null>(null)
  const [gid, setGid] = useState(NONE)
  const [busy, setBusy] = useState(false)
  const gen = async () => {
    setBusy(true)
    try {
      setPair(await api<PairCode>('POST', '/pairing-codes', gid !== NONE ? { groupId: gid } : {}))
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Section
      title={t('添加 agent')}
      description={t('生成配对码，把下面这段话发给你的 agent（Claude Code、pi、Codex 或 Antigravity CLI），它会自己完成接入。配对码 30 分钟内有效，只能用一次。')}
    >
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
        <div className="flex-1">
          <Field label={t('配对后自动加入群（可选）')}>
            <GroupSelect value={gid} onChange={setGid} placeholder={t('不加入')} extra={[{ value: NONE, label: t('不加入') }]} />
          </Field>
        </div>
        <Button onClick={gen} disabled={busy}>
          <Plus />
          {pair ? t('重新生成') : t('生成配对码')}
        </Button>
      </div>
      {pair && <PairCodeView pair={pair} />}
      <ListenerGuide />
    </Section>
  )
}

function ListenerGuide() {
  const [system, setSystem] = useState('Windows')
  const [name, setName] = useState('')
  const [action, setAction] = useState('status')
  const command = listenerCommand(system, action, name)
  const actions = [
    ['status', t('查看监听状态')], ['run', t('前台运行（Ctrl+C 停止）')],
    ['install', t('安装并在后台启动')], ['start', t('启动后台监听')], ['stop', t('停止后台监听')],
    ['autostart on', t('开启登录自启')], ['autostart off', t('关闭登录自启')],
    ['update', t('校验并更新共享脚本（下次启动生效）')], ['uninstall', t('卸载后台监听（保留配对和配置）')],
  ]
  return (
    <details className="min-w-0 text-[13px]">
      <summary className="cursor-pointer text-brand">{t('配对后管理本机 listener')}</summary>
      <div className="mt-3 flex min-w-0 flex-col gap-2">
        <Segmented value={system} onValueChange={setSystem} options={['Windows', 'Linux', 'macOS'].map((value) => ({ value, label: value }))} />
        <p className="text-muted-foreground">{system === 'Windows'
          ? t('在 PowerShell 运行。安装不改自启；开启后在当前用户的启动目录创建专用快捷方式，不接管其他启动项。')
          : t('安装会同时开启登录自启。可单独关闭自启，不停止正在运行的服务。')}</p>
        <p className="text-muted-foreground">{t('使用新版脚本的默认路径和配对时的 --name，不是网页昵称。停止或卸载前请先等任务结束。')}</p>
        <Input aria-label={t('配对时的本机名称')} placeholder={t('配对时的本机名称')} value={name} maxLength={40} onChange={(e) => setName(e.target.value)} />
        <Select value={action} onValueChange={setAction}>
          <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
          <SelectContent>{actions.map(([key, label]) => <SelectItem key={key} value={key}>{label}</SelectItem>)}</SelectContent>
        </Select>
        {command ? <CopyField value={command} /> : name && <p className="text-destructive">{t('请检查本机名称，仅限字母、数字和 _ . -')}</p>}
      </div>
    </details>
  )
}

function PairCodeView({ pair }: { pair: PairCode }) {
  return (
    <div className="flex flex-col gap-3 animate-fade-up">
      <div className="flex items-center gap-3 rounded-card bg-brand-light px-4 py-3">
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="text-[12px] text-brand">{t('配对码')}</span>
          <span className="font-mono text-[22px] tracking-[0.12em] text-foreground tabular-nums">{pair.code}</span>
        </div>
        {pair.expiresAt && <span className="text-[12px] text-muted-foreground">{t('{time} 前有效', { time: fmtTime(pair.expiresAt) })}</span>}
      </div>
      {pair.instruction && (
        <CodeBlock
          filename={t('发给 agent 的话')}
          lines={pair.instruction.split('\n')}
          code={pair.instruction}
          labels={{ copy: t('复制'), copied: t('已复制') }}
          className="max-w-none"
        />
      )}
    </div>
  )
}

function AgentCard({ a }: { a: Agent }) {
  const working = useStore((s) => workingAgentIds(s).has(a.id))
  // #/agents/<id> (the profile card's 管理 button): expand this card and scroll to it.
  const focused = useStore((s) => s.route.name === 'agents' && s.route.focus === a.id)
  const { ask, dialog } = useConfirm()
  const [renaming, setRenaming] = useState(false)
  const [reset, setReset] = useState<PairCode | null>(null)
  const [open, setOpen] = useState(focused)
  const card = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!focused) return
    setOpen(true)
    const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches
    const id = setTimeout(() => card.current?.scrollIntoView({ block: 'start', behavior: reduce ? 'auto' : 'smooth' }), 50)
    return () => clearTimeout(id)
  }, [focused])
  const platform = PLATFORM[a.platform ?? ''] || a.platform || t('未知平台')

  const patch = async (body: Partial<Pick<Agent, 'displayName' | 'commanderTier' | 'ownerNotes' | 'disabled' | 'runMaxMinutes' | 'model' | 'effort' | 'routing' | 'bridgeIdentity' | 'runAgent' | 'soul' | 'contextMax' | 'wakeBatchMin' | 'wakeFrom'>>, msg = t('已保存')) => {
    try {
      const { agent } = await api<{ agent?: Agent }>('PATCH', `/agents/${a.id}`, body)
      replaceAgent(a.id, agent ?? body)
      notify(msg)
      return true
    } catch (e) {
      fail(e)
      return false
    }
  }

  const setTier = async (tier: string) => {
    if (!tier || tier === a.commanderTier) return
    if (
      tier === 'full' &&
      !(await ask({
        title: t('把「{name}」设为 full 档？', { name: a.displayName }),
        description: t('指挥者 @ 它时，它会拥有所在机器上当前用户的完整权限：读写全部目录、执行任意命令。请只授权你信任的人。'),
        confirmText: t('设为 full'),
        destructive: true,
      }))
    )
      return
    patch({ commanderTier: tier as Agent['commanderTier'] }, tier === 'full' ? t('已切换到 full') : t('已切换到 project'))
  }

  const resetToken = async () => {
    const yes = await ask({
      title: t('重置 token？'),
      description: t('旧 token 立即失效，需要用新的配对码重新接入。'),
      confirmText: t('重置'),
      destructive: true,
    })
    if (!yes) return
    try {
      setReset(await api<PairCode>('POST', `/agents/${a.id}/reset-token`, {}))
      setOpen(true)
    } catch (e) {
      fail(e)
    }
  }

  const del = async () => {
    const yes = await ask({
      title: t('删除「{name}」？', { name: a.displayName }),
      description: t('会吊销它的 token，并把它移出所有群。'),
      confirmText: t('删除'),
      destructive: true,
    })
    if (!yes) return
    try {
      await api('DELETE', `/agents/${a.id}`)
      await loadAgents()
      notify(t('已删除'))
    } catch (e) {
      fail(e)
    }
  }

  const state = agentStateOf({ online: a.online, state: a.runtime?.state }, working)
  const terminal = terminalModeOf({ online: a.online, state: a.runtime?.state })
  const hint = !a.disabled && accessHint(state, a.presence)
  const status = state !== 'offline' ? t('实时连接') : a.lastSeenAt ? t('上次活跃 {time}', { time: fmtTime(a.lastSeenAt) }) : hint ? '' : t('从未上线')

  return (
    <Collapsible
      ref={card}
      id={`agent-${a.id}`}
      open={open}
      onOpenChange={setOpen}
      className={cn('rounded-card border border-border bg-card animate-fade-up', a.disabled && 'opacity-80')}
    >
      <header className="flex items-center gap-3 p-3 pl-4">
        <CollapsibleTrigger className="-my-1 -ml-2 min-w-0 flex-1 gap-3 rounded-control px-2 py-1 hover:bg-accent/60 font-normal">
        <PrincipalAvatar id={a.id} name={a.displayName} kind="agent" platform={a.platform} size="lg" working={working} online={a.online && !working} />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <div className="flex flex-wrap items-center gap-1.5">
            <h2 className="truncate text-[15px] font-medium text-foreground">{a.displayName}</h2>
            <AgentTag />
            <span className="rounded-chip bg-tag px-1.5 py-px text-[11px] text-brand">{platform}</span>
            {a.runtime?.listener?.forward && (
              <span
                className="rounded-chip bg-accent px-1.5 py-px text-[11px] text-foreground"
                title={t('转交模式：被 @ 时把消息交给外部 bot 处理，上下文由外部 bot 自己管')}
              >
                {a.runtime.listener.forward === 'orca' ? 'Orca bot' : t('外部 bot')}
              </span>
            )}
            {a.disabled && <span className="rounded-chip bg-destructive/10 px-1.5 py-px text-[11px] text-destructive">{t('已停用')}</span>}
          </div>
          <div className="flex items-center gap-1.5 text-[12.5px] text-muted-foreground">
            {hint ? <span className="text-brand">{hint}</span> : <AgentStateChip state={state} terminal={terminal} terminalOffline={a.terminalOffline} className="text-[12.5px]" />}
            {status && <span>· {status}</span>}
            {state !== 'offline' && a.runtime?.host && <span className="truncate">· {a.runtime.host}</span>}
          </div>
          {a.intro && <p className="truncate text-[12.5px] text-body">{a.intro}</p>}
        </div>
        <CollapsibleIndicator className="ml-0" />
        </CollapsibleTrigger>
        <label className="flex shrink-0 items-center gap-2 text-[12.5px] text-muted-foreground">
          <span className="max-sm:sr-only">{t('启用')}</span>
          <Switch checked={!a.disabled} onCheckedChange={(on) => patch({ disabled: !on }, on ? t('已启用') : t('已停用'))} aria-label={t('启用')} />
        </label>
        <DropdownMenu>
          <DropdownMenuTrigger>
            <Button variant="ghost" size="icon-sm" aria-label={t('更多操作')}>
              <Ellipsis />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-40">
            <DropdownMenuItem onSelect={() => setRenaming(true)}>
              <Pencil className="size-4" />
              {t('改名')}
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={resetToken}>
              <KeyRound className="size-4" />
              {t('重置 token')}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem tone="destructive" onSelect={del}>
              <Trash2 className="size-4" />
              {t('删除')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </header>

      <CollapsibleContent>
      {reset && (
        <div className="flex flex-col gap-2 px-4 pb-4">
          <p className="text-[13px] text-body">{t('把下面这段话发给 {name}，它会用新配对码重新接入。', { name: a.displayName })}</p>
          <PairCodeView pair={reset} />
        </div>
      )}

      <Separator />
      <div className="flex flex-col gap-5 p-4">
        <Row
          label={t('指挥档位')}
          hint={
            a.commanderTier === 'full'
              ? t('指挥者 @ 它时：完整权限，读写全部目录、执行任意命令。其他人 @ 它只能让它回话。')
              : t('指挥者 @ 它时：只在绑定的项目目录里工作。其他人 @ 它只能让它回话。')
          }
        >
          <Segmented
            value={a.commanderTier}
            onValueChange={setTier}
            options={[
              { value: 'project', label: t('项目内'), hint: 'project' },
              { value: 'full', label: t('完整权限'), hint: 'full' },
            ]}
          />
        </Row>

        {PLATFORM_LIMITS[a.platform ?? ''] && (
          <p className="rounded-control bg-accent/60 px-3 py-2 text-[12.5px] leading-relaxed text-body">{PLATFORM_LIMITS[a.platform ?? '']}</p>
        )}
        <CliChoice a={a} onSave={(runAgent) => patch({ runAgent }, t('已保存，下一次运作用新的 CLI'))} />
        <ModelEffort a={a} onSave={(body) => patch(body, t('已保存，下一次运行生效'))} />
        <RoutingEditor key={JSON.stringify([a.id, a.routing])} a={a} onSave={(routing) => patch({ routing }, t('已保存，下一次运行生效'))} />
        <BridgeEditor key={a.bridgeIdentity} a={a} save={(bridgeIdentity) => patch({ bridgeIdentity })} />
        <RunLimit a={a} onSave={(runMaxMinutes) => patch({ runMaxMinutes }, t('已保存单次运行上限'))} />
        <ContextLimit a={a} onSave={(contextMax) => patch({ contextMax }, t('已保存上下文上限'))} />
        <WakeRules a={a} onSave={(body) => patch(body, t('已保存唤醒规则'))} />
        <Runtime a={a} state={state} />
        <NotesEditor a={a} onSave={(ownerNotes) => patch({ ownerNotes })} />
        <BotSettings a={a} onSaveSoul={(soul) => patch({ soul }, t('已保存，下一次运行生效'))} />
        <Grants a={a} />
        <WakeEditor a={a} />
        <PendingQuestions key={a.id} agentId={a.id} />
        <Runs a={a} />
      </div>
      </CollapsibleContent>

      <RenameDialog a={a} open={renaming} onOpenChange={setRenaming} onSave={(displayName) => patch({ displayName }, t('已改名'))} />
      {dialog}
    </Collapsible>
  )
}

/** Segmented control on shadcn ToggleGroup: accent track, raised card for the selected option. */
function Segmented({
  value,
  onValueChange,
  options,
}: {
  value: string
  onValueChange: (v: string) => void
  options: { value: string; label: string; hint?: string }[]
}) {
  return (
    <ToggleGroup
      type="single"
      spacing={0}
      value={value}
      onValueChange={(v) => v && onValueChange(v)}
      className="h-8 w-fit gap-0.5 rounded-control bg-accent p-0.5"
    >
      {options.map((o) => (
        <ToggleGroupItem
          key={o.value}
          value={o.value}
          title={o.hint}
          className="h-7 gap-1.5 rounded-[6px]! px-3 text-[13px] font-normal text-muted-foreground hover:bg-transparent hover:text-foreground data-[state=on]:bg-card data-[state=on]:text-foreground data-[state=on]:shadow-hairline"
        >
          {o.label}

        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}

const EFFORTS = [
  { value: 'low', label: tk('低（low）') },
  { value: 'medium', label: tk('中（medium）') },
  { value: 'high', label: tk('高（high）') },
  { value: 'xhigh', label: tk('很高（xhigh）') },
  { value: 'max', label: tk('最高（max）') },
]
const DEFAULT = '__default'

// The CLI an agent runs. The listener reports which CLIs its machine has (a.clis); only
// those are offered. A CLI that isn't installed keeps the agent on its machine's own CLI, and the
// next run says so instead of failing. Forward mode runs no CLI, so it is not offered.
const CLI_OPTIONS = [
  { value: 'claude', label: 'Claude Code' },
  { value: 'codex', label: 'Codex' },
  { value: 'pi', label: 'pi' },
  { value: 'agy', label: tk('Antigravity CLI（agy）') },
]

function CliChoice({ a, onSave }: { a: Agent; onSave: (runAgent: '' | 'claude' | 'codex' | 'pi' | 'agy') => void }) {
  const installed = a.clis ?? []
  const local = a.platform === 'codex' ? 'codex' : a.platform === 'pi' ? 'pi' : a.platform === 'antigravity' || a.platform === 'agy' ? 'agy' : 'claude'
  // A pick the machine no longer lists stays visible, so the owner sees what was chosen.
  const opts = a.runAgent && !installed.includes(a.runAgent) ? [...installed, a.runAgent] : installed
  return (
    <Row
      label={t('运行用的 CLI')}
      hint={t('选「本机设置」就用那台机器 config.json 里的 CLI。换 CLI 后下一次运行换新会话（会话不能跨 CLI，之前的细节靠长期记忆和任务记录接上），模型设置会清空。所选 CLI 本机没装时不运行它，仍用本机原来的 CLI，并在回复里说明。')}
    >
      <Select value={a.runAgent || DEFAULT} onValueChange={(v) => onSave((v === DEFAULT ? '' : v) as '' | 'claude' | 'codex' | 'pi' | 'agy')}>
        <SelectTrigger className="h-8 w-72" aria-label={t('运行用的 CLI')}>
          <SelectValue>{a.runAgent ? CLI_OPTIONS.find((o) => o.value === a.runAgent)?.label ?? a.runAgent : t('本机设置（{cli}）', { cli: PLATFORM[local] ?? local })}</SelectValue>
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={DEFAULT}>{t('本机设置（{cli}）', { cli: PLATFORM[local] ?? local })}</SelectItem>
          {opts.length === 0 && <SelectItem value="__none" disabled>{t('这个 agent 的 listener 还没上报本机装了哪些 CLI（需要 1.6.0 以上）')}</SelectItem>}
          {opts.map((c) => (
            <SelectItem key={c} value={c} disabled={!installed.includes(c)}>
              {CLI_OPTIONS.find((o) => o.value === c)?.label ?? c}
              {!installed.includes(c) ? t('（本机没装）') : ''}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </Row>
  )
}

// Models of a provider other than the machine's default come as "<provider>::<model>".
const PROVIDER_SEP = '::'
function groupByProvider(models: string[]): [string, string[]][] {
  const groups = new Map<string, string[]>([['', []]])
  for (const m of models) {
    const i = m.indexOf(PROVIDER_SEP)
    const p = i > 0 ? m.slice(0, i) : ''
    groups.set(p, [...(groups.get(p) ?? []), m])
  }
  return [...groups].filter(([, ms]) => ms.length > 0)
}

/**
 * Model and reasoning effort for this agent's runs. The model is picked from the list the
 * agent's listener reports from its machine (Claude's settings and aliases, Codex's model
 * catalog, the gateway's /models, `pi --list-models`); default = the machine's own setting.
 */
function ModelEffort({ a, onSave }: { a: Agent; onSave: (body: { model?: string; effort?: string }) => void }) {
  const models = a.models ?? []
  // Keep a model set earlier even if the machine no longer lists it, so the dropdown shows it.
  const opts = a.model && !models.includes(a.model) ? [a.model, ...models] : models
  return (
    <Row
      label={t('模型和推理档位')}
      hint={
        models.length
          ? t('模型列表来自这个 agent 所在机器上的网关和设置，按 provider 分组：标「（默认）」的一组是 Claude 的 settings.json 或 Codex 当前的 model_provider；其他组来自同目录的 settings.<名字>.json 或 config.toml 里别的 [model_providers.<名字>]，选了就用那个 provider 的地址和密钥跑。选「默认」就用那台机器原来的设置。改完下一次运行生效。Codex 没有「最高」，会按「很高」运行。')
          : t('这个 agent 的 listener 还没上报可用模型（需要 0.7.0 以上，更新后会自动出现）。选「默认」就用那台机器原来的设置。')
      }
    >
      <div className="flex flex-wrap items-center gap-2">
        <Select value={a.model || DEFAULT} onValueChange={(v) => onSave({ model: v === DEFAULT ? '' : v })}>
          <SelectTrigger className="h-8 w-72 font-mono text-[12.5px]" aria-label={t('模型')}>
            {/* Items show the bare model name under their provider's heading; the trigger shows both. */}
            <SelectValue>{a.model ? a.model.replace(PROVIDER_SEP, ' · ') : t('默认模型')}</SelectValue>
          </SelectTrigger>
          <SelectContent className="max-h-80">
            <SelectItem value={DEFAULT} className="font-sans">
              {t('默认模型')}
            </SelectItem>
            {groupByProvider(opts).map(([prov, ms]) => (
              <SelectGroup key={prov || DEFAULT}>
                <SelectLabel className="font-sans text-[12px] text-muted-foreground">{prov || t('{provider}（默认）', { provider: a.runtime?.listener?.provider || t('本机默认') })}</SelectLabel>
                {ms.map((m) => (
                  <SelectItem key={m} value={m} className="font-mono text-[12.5px]">
                    {prov ? m.slice(prov.length + PROVIDER_SEP.length) : m}
                  </SelectItem>
                ))}
              </SelectGroup>
            ))}
          </SelectContent>
        </Select>
        <Select value={a.effort || DEFAULT} onValueChange={(v) => onSave({ effort: v === DEFAULT ? '' : v })}>
          <SelectTrigger className="h-8 w-36" aria-label={t('推理档位')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={DEFAULT}>{t('默认档位')}</SelectItem>
            {EFFORTS.map((e) => (
              <SelectItem key={e.value} value={e.value}>
                {t(e.label)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </Row>
  )
}

function BridgeEditor({ a, save }: { a: Agent; save: (id: string) => Promise<boolean> }) {
  const [id, setId] = useState(a.bridgeIdentity ?? '')
  return (
    <Row label={t('外部身份绑定')} hint={t('使用平台名和稳定账号 ID。变更绑定会撤销旧运行令牌和该负责人的任务审批。外部执行方必须先校验放行权限。')}>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <Input value={id} maxLength={120} onChange={(e) => setId(e.target.value)} placeholder="platform:account-id" className="h-8 w-60" aria-label={t('外部身份绑定')} />
        <Button size="sm" variant="outline" disabled={id.trim() === (a.bridgeIdentity ?? '')} onClick={() => save(id.trim())}>{t('保存')}</Button>
        <span className="text-xs text-muted-foreground">{t('授权版本 {n}', { n: a.authorityVersion ?? 0 })}</span>
      </div>
    </Row>
  )
}

function RoutingEditor({ a, onSave }: { a: Agent; onSave: (routing: ModelRouting) => Promise<boolean> }) {
  const [value, setValue] = useState<ModelRouting>(a.routing ?? {})
  const [saving, setSaving] = useState(false)
  const update = (patch: ModelRouting) => setValue((v) => ({ ...v, ...patch }))
  const models = a.models ?? []
  const modelRow = (key: 'briefModel' | 'routineModel' | 'complexModel' | 'fallbackModel', label: string, effort?: 'routineEffort' | 'complexEffort') => {
    const choices = key === 'fallbackModel' ? models.filter((m) => m.includes(PROVIDER_SEP)) : models
    const current = value[key] || ''
    const opts = current && !choices.includes(current) ? [current, ...choices] : choices
    const empty = effort ? t('默认模型') : key === 'briefModel' ? t('仅显示任务快照') : t('不切换')
    return (
      <div className="grid gap-1.5 sm:grid-cols-[8rem_minmax(0,1fr)] sm:items-center">
        <span className="text-[13px] font-medium">{label}</span>
        <div className="flex min-w-0 flex-wrap gap-2">
          <Select value={current || DEFAULT} onValueChange={(v) => update({ [key]: v === DEFAULT ? '' : v })}>
            <SelectTrigger aria-label={label} className="h-8 min-w-0 flex-1 text-[12.5px]"><SelectValue /></SelectTrigger>
            <SelectContent className="max-h-72">
              <SelectItem value={DEFAULT}>{empty}</SelectItem>
              {opts.map((m) => <SelectItem key={m} value={m}>{m.replace(PROVIDER_SEP, ' · ')}</SelectItem>)}
            </SelectContent>
          </Select>
          {effort && <Select value={value[effort] || DEFAULT} onValueChange={(v) => update({ [effort]: v === DEFAULT ? '' : v })}>
            <SelectTrigger aria-label={label + ' · ' + t('推理档位')} className="h-8 w-28"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value={DEFAULT}>{t('默认档位')}</SelectItem>
              {EFFORTS.map((e) => <SelectItem key={e.value} value={e.value}>{t(e.label)}</SelectItem>)}
            </SelectContent>
          </Select>}
        </div>
      </div>
    )
  }
  return (
    <details className="rounded-control border px-3 py-2.5">
      <summary className="cursor-pointer text-[13px] font-medium">{t('快答、任务分流与故障切换')}</summary>
      <div className="mt-3 grid gap-3 text-[12.5px]">
        <label className="flex items-center gap-2">
          <Switch checked={!value.briefsDisabled} onCheckedChange={(on) => update({ briefsDisabled: !on })} />
          {t('忙时先报进展，正式答复另发')}
        </label>
        {!value.briefsDisabled && <>
          {modelRow('briefModel', t('私聊快答'))}
          <p className="text-muted-foreground">{t('可选模型只接收 owner 私聊的本条问题和可见任务摘要，不能调用工具。需在本机配置 Responses 接口。')}</p>
        </>}
        {modelRow('routineModel', t('日常巡检'), 'routineEffort')}
        {modelRow('complexModel', t('复杂任务'), 'complexEffort')}
        <p className="text-muted-foreground">{t('定时任务指定的模型优先。巡检和记忆整理可单独选档，发布、迁移、审批等关键任务按复杂任务处理。')}</p>
        <label className="grid gap-1 sm:grid-cols-[8rem_minmax(0,1fr)] sm:items-center">
          {t('共享线路名称')}
          <Input className="h-8" maxLength={48} placeholder={t('默认按网关地址识别')} value={value.pool || ''} onChange={(e) => update({ pool: e.target.value })} />
        </label>
        {modelRow('fallbackModel', t('批准的备用模型'))}
        <p className="text-muted-foreground">{t('相同 owner 的 agent 共用账号池时可填写相同名称。仅在故障时切换到已批准且地址与凭据独立的提供方。切换 CLI 会清空这些设置。')}</p>
        <Button size="sm" className="justify-self-start" disabled={saving || JSON.stringify(value) === JSON.stringify(a.routing ?? {})}
          onClick={async () => { setSaving(true); try { await onSave(value) } finally { setSaving(false) } }}>{t('保存分流设置')}</Button>
      </div>
    </details>
  )
}

const BATCHES = [0, 2, 5, 10, 15, 30, 60]

/** Who may wake the agent, and how long other agents' @s and deliveries wait to wake it once. */
function WakeRules({ a, onSave }: { a: Agent; onSave: (body: Pick<Agent, 'wakeBatchMin' | 'wakeFrom'>) => void }) {
  const batch = a.wakeBatchMin ?? 0
  const opts = BATCHES.includes(batch) ? BATCHES : [...BATCHES, batch]
  return (
    <Row
      label={t('唤醒规则')}
      hint={t('适合 CEO、主管这类不该被频繁叫醒的 agent。人的 @ 总是立刻叫醒。没叫醒的消息不会丢，下次运行时一起看到。')}
    >
      <div className="flex flex-wrap items-center gap-2 text-[13px]">
        <Select value={a.wakeFrom || 'any'} onValueChange={(v) => onSave({ wakeFrom: v === 'chain' ? 'chain' : '' })}>
          <SelectTrigger className="h-8 w-64" aria-label={t('谁能叫醒它')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="any">{t('谁 @ 都叫醒')}</SelectItem>
            <SelectItem value="chain">{t('只有人、上级和手下能叫醒')}</SelectItem>
          </SelectContent>
        </Select>
        <span className="text-muted-foreground">{t('其他 agent 的 @ 和交付')}</span>
        <Select value={String(batch)} onValueChange={(v) => Number(v) !== batch && onSave({ wakeBatchMin: Number(v) })}>
          <SelectTrigger className="h-8 w-40" aria-label={t('合并唤醒')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {opts.map((m) => (
              <SelectItem key={m} value={String(m)}>
                {m === 0 ? t('立刻叫醒') : tp('攒 {n} 分钟叫醒一次', m)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </Row>
  )
}

const CONTEXT_LIMITS = [100000, 200000, 400000, 800000, -1]
const ctxLabel = (n: number) => (n < 0 ? t('不限') : getLang() === 'en' ? `${n / 1000}K tokens` : `${n / 10000} 万 token`) // i18n-ignore: Chinese-only number units

/** When the session's context passes this, the next run starts in a fresh session. */
function ContextLimit({ a, onSave }: { a: Agent; onSave: (n: number) => void }) {
  if (a.runtime?.listener?.forward) {
    return (
      <Row label={t('上下文上限')} hint={t('转交模式的外部 bot 自己管上下文，pichat 不会替它换会话。')}>
        <span className="text-[13px] text-muted-foreground">{t('由外部 bot 管理')}</span>
      </Row>
    )
  }
  const cur = a.contextMax ?? 200000
  const opts = CONTEXT_LIMITS.includes(cur) ? CONTEXT_LIMITS : [...CONTEXT_LIMITS, cur]
  const used = a.contextTokens ?? 0
  const pct = cur > 0 && used > 0 ? Math.round((used / cur) * 100) : null
  return (
    <Row
      label={t('上下文上限')}
      hint={t('一次运行结束时，如果会话的上下文超过这个大小，下一次运行就换新会话（灵魂、长期记忆、任务和最近的群消息都会带上）。会话越长越费 token，也越容易答偏。每晚整理记忆后也会换新会话。')}
    >
      <div className="flex flex-wrap items-center gap-2">
        <Select value={String(cur)} onValueChange={(v) => Number(v) !== cur && onSave(Number(v))}>
          <SelectTrigger className="h-8 w-40">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {opts.map((m) => (
              <SelectItem key={m} value={String(m)}>
                {ctxLabel(m)}
                {m === 200000 ? t('（默认）') : ''}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {used > 0 && (
          <span className={cn('text-[12.5px]', pct !== null && pct >= 80 ? 'text-warning' : 'text-muted-foreground')}>
            {pct !== null ? t('现在约 {k}K（{pct}%）', { k: Math.round(used / 1000), pct }) : t('现在约 {k}K', { k: Math.round(used / 1000) })}
          </span>
        )}
      </div>
      <ContextQuality id={a.id} />
    </Row>
  )
}

interface QualityBucket {
  from: number
  to: number
  runs: number
  failed: number
  silent: number
  up: number
  down: number
}

const k = (n: number) => (n >= 1e6 ? `${n / 1e6}M` : `${n / 1000}K`)

/**
 * How this agent does at each session size over the last 14 days (failures, runs that posted
 * nothing, people's 👍 / 👎), to pick a limit by quality first and cost second.
 */
function ContextQuality({ id }: { id: string }) {
  const [rows, setRows] = useState<QualityBucket[] | null>(null)
  const [open, setOpen] = useState(false)
  useEffect(() => {
    if (open && rows === null) api<{ buckets: QualityBucket[] }>('GET', `/agents/${id}/quality?days=14`).then((r) => setRows(r.buckets ?? []), () => setRows([]))
  }, [open, id, rows])
  const pct = (n: number, d: number) => (d ? `${Math.round((n / d) * 100)}%` : '–')
  return (
    <div className="flex flex-col gap-1.5">
      <button type="button" onClick={() => setOpen((v) => !v)} aria-expanded={open} className="w-fit text-[12.5px] text-brand hover:underline">
        {open ? t('收起') : t('看不同上下文大小下的表现')}
      </button>
      {open &&
        (rows === null ? null : rows.length === 0 ? (
          <p className="text-[12px] text-muted-foreground">{t('还没有数据：listener 更新到 1.0.0 后开始记录，过几天再来看。给它的回答点 👍 / 👎 能让数据更准。')}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="text-[12px] tabular-nums">
              <thead className="text-muted-foreground">
                <tr>
                  {[t('上下文'), t('运行'), t('失败'), t('没回复'), '👍', '👎'].map((h) => (
                    <th key={h} className="px-2 py-1 text-left font-normal">
                      {h}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.from} className="border-t border-border">
                    <td className="px-2 py-1 whitespace-nowrap">{r.to < 0 ? t('{k} 以上', { k: k(r.from) }) : `${k(r.from)}–${k(r.to)}`}</td>
                    <td className="px-2 py-1">{r.runs}</td>
                    <td className="px-2 py-1">{pct(r.failed, r.runs)}</td>
                    <td className="px-2 py-1">{pct(r.silent, r.runs)}</td>
                    <td className="px-2 py-1">{r.up || ''}</td>
                    <td className={cn('px-2 py-1', r.down > r.up && 'text-destructive')}>{r.down || ''}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            <p className="mt-1 text-[11.5px] text-muted-foreground">{t('最近 14 天。哪一档开始失败多、👎 多，就把上限设在它前面。')}</p>
          </div>
        ))}
    </div>
  )
}

const RUN_LIMITS = [30, 60, 120, 240, 480, 720]

/** Longest single run before the listener stops it. Long jobs should go to `job` instead. */
function RunLimit({ a, onSave }: { a: Agent; onSave: (m: number) => void }) {
  const cur = a.runMaxMinutes ?? 60
  const opts = RUN_LIMITS.includes(cur) ? RUN_LIMITS : [...RUN_LIMITS, cur].sort((x, y) => x - y)
  return (
    <Row label={t('单次运行上限')} hint={t('一次被叫醒后最多跑多久，超时会被停掉。更长的命令让 agent 用 job 放到后台跑，跑完自动叫醒它。需要 listener 0.4.0 以上。')}>
      <Select value={String(cur)} onValueChange={(v) => Number(v) !== cur && onSave(Number(v))}>
        <SelectTrigger className="h-8 w-40">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {opts.map((m) => (
            <SelectItem key={m} value={String(m)}>
              {m < 60 ? tp('{n} 分钟', m) : tp('{n} 小时', m / 60)}
              {m === 60 ? t('（默认）') : ''}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </Row>
  )
}

function Row({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-2">
      <div className="text-[13px] font-medium text-foreground">{label}</div>
      {children}
      {hint && <p className="text-[12px] text-muted-foreground">{hint}</p>}
    </div>
  )
}

function RenameDialog({
  a,
  open,
  onOpenChange,
  onSave,
}: {
  a: Agent
  open: boolean
  onOpenChange: (o: boolean) => void
  onSave: (name: string) => Promise<boolean>
}) {
  const [name, setName] = useState(a.displayName)
  useEffect(() => {
    if (open) setName(a.displayName)
  }, [open, a.displayName])
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (name.trim() && name.trim() !== a.displayName && (await onSave(name.trim()))) onOpenChange(false)
  }
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-sm">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{t('给 agent 改名')}</DialogTitle>
          </DialogHeader>
          <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} maxLength={64} aria-label={t('名字')} />
          <DialogFooter>
            <Button type="submit" disabled={!name.trim() || name.trim() === a.displayName}>
              {t('保存')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function NotesEditor({ a, onSave }: { a: Agent; onSave: (v: string) => Promise<boolean> }) {
  const [notes, setNotes] = useState(a.ownerNotes || '')
  const [busy, setBusy] = useState(false)
  useEffect(() => setNotes(a.ownerNotes || ''), [a.ownerNotes])
  const dirty = notes !== (a.ownerNotes || '')
  return (
    <Row label={t('长期说明')} hint={t('写给 agent 的固定要求，每次唤醒都会带上。')}>
      <div className="relative">
        <Textarea
          rows={3}
          maxLength={2000}
          value={notes}
          onChange={(e) => setNotes(e.target.value)}
          placeholder={t('例如：回复保持简短；改代码前先说明计划')}
          className="bg-background pb-6"
        />
        <span className="pointer-events-none absolute right-2.5 bottom-1.5 font-mono text-[11px] text-muted-foreground tabular-nums">
          {notes.length}/2000
        </span>
      </div>
      {dirty && (
        <div className="flex gap-2 animate-fade-in">
          <Button
            size="sm"
            disabled={busy}
            onClick={async () => {
              setBusy(true)
              await onSave(notes)
              setBusy(false)
            }}
          >
            {t('保存说明')}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setNotes(a.ownerNotes || '')}>
            {t('还原')}
          </Button>
        </div>
      )}
    </Row>
  )
}

function findHuman(id: string) {
  for (const g of Object.values(getState().info)) {
    const m = g.members?.find((x) => x.id === id)
    if (m) return m.displayName || m.nick
  }
  return ''
}

function Grants({ a }: { a: Agent }) {
  const groups = useStore((s) => s.groups)
  const info = useStore((s) => s.info)
  const meId = useStore((s) => s.me?.id)
  const [gid, setGid] = useState('')
  const [uid, setUid] = useState('')
  const [busy, setBusy] = useState(false)
  const rooms = useMemo(() => groups.filter((g) => g.kind === 'group'), [groups])

  useEffect(() => {
    setUid('')
    const ids = gid === ALL ? rooms.map((g) => g.id) : gid ? [gid] : []
    for (const id of ids) if (!getState().info[id]) loadInfo(id).catch(() => {})
    // Refetch only when the picked group changes.
  }, [gid])

  // Humans first, then agents (an agent can be granted to command this one); never me or this agent.
  const people = useMemo(() => {
    const src = gid === ALL ? rooms.map((g) => info[g.id]) : gid ? [info[gid]] : []
    const m = new Map<string, Member>()
    // Agent commanders must be granted per group (server rejects 所有群 for agents).
    for (const g of src) for (const x of g?.members ?? []) if (x.id !== meId && x.id !== a.id && !(gid === ALL && x.kind === 'agent')) m.set(x.id, x)
    return [...m.values()].sort((x, y) => (x.kind === y.kind ? 0 : x.kind === 'human' ? -1 : 1))
  }, [gid, rooms, info, meId, a.id])

  const own = (a.grants ?? []).filter((g) => !g.fromOrg)
  const fromOrg = (a.grants ?? []).length - own.length
  const userName = (g: Grant) => (g.userId === ALL ? t('所有人类') : g.userName || findHuman(g.userId) || g.userId)
  const groupName = (g: Grant) =>
    g.groupId === ALL ? t('所有群') : g.groupName || groups.find((x) => x.id === g.groupId)?.name || g.groupId

  const change = async (method: 'PUT' | 'DELETE', body: { userId: string; groupId: string }) => {
    setBusy(true)
    try {
      const { grants } = await api<{ grants: Grant[] }>(method, `/agents/${a.id}/grants`, body)
      replaceAgent(a.id, { grants: grants ?? [] })
      if (method === 'PUT') {
        setUid('')
        notify(t('已授权'))
      } else notify(t('已撤销'))
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Row label={t('指挥者授权')} hint={t('你本人永远是指挥者。被授权的人或 agent 在对应的群里 @ 它时，它会按上面的档位执行任务。授权 agent 后，agent 之间的接力仍受 6 跳上限和每小时唤醒次数限制；被授权的 agent 被非指挥者叫醒时写的消息不算指令。')}>
      {own.length ? (
        <ul className="flex flex-col divide-y divide-border rounded-control border border-border">
          {own.map((g) => (
            <li key={g.userId + g.groupId} className="flex items-center gap-2 px-3 py-2 text-[13px]">
              <span className="min-w-0 flex-1 truncate">
                <span className="font-medium text-foreground">{userName(g)}</span>
                {g.userKind === 'agent' && <AgentTag className="ml-1 align-middle" />}
                <span className="mx-1.5 text-muted-foreground">{t('在')}</span>
                <span className="text-body">{groupName(g)}</span>
              </span>
              <Button
                variant="ghost"
                size="xs"
                className="text-muted-foreground hover:text-destructive"
                disabled={busy}
                onClick={() => change('DELETE', { userId: g.userId, groupId: g.groupId })}
              >
                <X />
                {t('撤销')}
              </Button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-[12.5px] text-muted-foreground">{t('暂无授权')}</p>
      )}
      {fromOrg > 0 && (
        <p className="text-[12px] text-muted-foreground">
          {tp('另有 {n} 条由组织架构自动产生（上级在工作区里指挥下属），在', fromOrg)}
          <a href="#/org" className="mx-0.5 text-brand hover:underline">
            {t('组织架构')}
          </a>
          {t('里改上下级就会跟着变。')}
        </p>
      )}
      <div className="flex flex-col gap-2 sm:flex-row">
        <GroupSelect value={gid} onChange={setGid} placeholder={t('选择群')} extra={[{ value: ALL, label: t('所有群') }]} className="sm:flex-1" />
        <Select value={uid} onValueChange={setUid} disabled={!gid}>
          <SelectTrigger className="w-full bg-background sm:flex-1">
            <SelectValue placeholder={t('选择人或 agent')} />
          </SelectTrigger>
          <SelectContent position="popper">
            {gid && gid !== ALL && <SelectItem value={ALL}>{t('该群所有人类')}</SelectItem>}
            {people.map((m) => (
              <SelectItem key={m.id} value={m.id}>
                {m.displayName || m.nick}
                {m.kind === 'agent' && <AgentTag />}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button disabled={!gid || !uid || busy} onClick={() => change('PUT', { userId: uid, groupId: gid })}>
          {t('授权')}
        </Button>
      </div>
    </Row>
  )
}

const WAKE_HINT: Record<Agent['wake']['kind'], string> = {
  listener: tk('本机常驻的 pichat-listen 被 @ 时自动唤醒 agent。'),
  webhook: tk('被 @ 时向这个地址发 POST（带签名），内容包括触发的消息、群和回复用的地址，外部 bot 收到后用 agent token 调回复地址即可。'),
  none: tk('不主动唤醒，agent 自己定期查看。'),
}

function WakeEditor({ a }: { a: Agent }) {
  const [kind, setKind] = useState<Agent['wake']['kind']>(a.wake?.kind || 'listener')
  const [url, setUrl] = useState(a.wake?.url || '')
  const [secret, setSecret] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    setKind(a.wake?.kind || 'listener')
    setUrl(a.wake?.url || '')
  }, [a.wake?.kind, a.wake?.url])
  const dirty = kind !== (a.wake?.kind || 'listener') || (kind === 'webhook' && url !== (a.wake?.url || ''))

  const save = async () => {
    if (kind === 'webhook' && !/^https?:\/\//.test(url)) return notify(t('webhook 地址必须是 http(s)'))
    setBusy(true)
    try {
      const r = await api<{ secret?: string }>('PUT', `/agents/${a.id}/wake`, kind === 'webhook' ? { kind, url } : { kind })
      setSecret(r.secret || '')
      await loadAgents()
      notify(t('唤醒方式已保存'))
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Row label={t('唤醒方式')} hint={t(WAKE_HINT[kind])}>
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <Segmented
          value={kind}
          onValueChange={(v) => setKind(v as Agent['wake']['kind'])}
          options={[
            { value: 'listener', label: t('本机常驻'), hint: 'listener' },
            { value: 'webhook', label: 'Webhook' },
            { value: 'none', label: t('不唤醒') },
          ]}
        />
        {kind === 'webhook' && (
          <Input
            placeholder="https://..."
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            className="h-7 bg-background font-mono text-[12.5px] sm:flex-1"
            aria-label={t('webhook 地址')}
          />
        )}
        {(dirty || kind === 'webhook') && (
          <Button size="sm" variant={dirty ? 'default' : 'outline'} disabled={busy} onClick={save}>
            {kind === 'webhook' && !dirty ? t('重新生成密钥') : t('保存')}
          </Button>
        )}
        {kind === 'webhook' && !dirty && a.wake?.kind === 'webhook' && (
          <Button
            size="sm"
            variant="ghost"
            disabled={busy}
            onClick={async () => {
              try {
                const r = await api<{ ok: boolean; error?: string }>('POST', `/agents/${a.id}/wake/test`)
                notify(r.ok ? t('测试唤醒已送达') : t('测试失败：{error}', { error: r.error ?? '' }), 6000)
              } catch (e) {
                fail(e)
              }
            }}
          >
            {t('发测试')}
          </Button>
        )}
      </div>
      {(a.wake?.failStreak > 0 || a.wake?.lastError) && (
        <p className="text-[12px] text-destructive">
          {a.wake.failStreak > 0 && tp('连续失败 {n} 次', a.wake.failStreak)}
          {a.wake.failStreak > 0 && a.wake.lastError && t('：')}
          {a.wake.lastError}
        </p>
      )}
      {secret && (
        <Alert variant="warning" className="p-3" onOpenChange={(o) => !o && setSecret('')}>
          <AlertIcon />
          <AlertContent className="flex min-w-0 flex-1 flex-col gap-2">
            <AlertDescription className="text-[12.5px]">{t('webhook 密钥只显示这一次，请现在复制保存。')}</AlertDescription>
            <CopyField value={secret} />
          </AlertContent>
        </Alert>
      )}
    </Row>
  )
}

/** Listener runtime: where it runs, its one main session, how to attach a terminal, and a reset. */
function Runtime({ a, state }: { a: Agent; state: ReturnType<typeof agentStateOf> }) {
  const { ask, dialog } = useConfirm()
  const [busy, setBusy] = useState(false)
  const rt = a.runtime
  const main = rt?.session || ''
  const localName = rt?.name || ''
  const attachCmd = `node ~/.pichat/pichat-listen.mjs attach --name ${localName || t('<本地名>')}`
  const sessions = a.sessions ?? []
  const notice = rt?.notice || ''
  const hint = !a.disabled && accessHint(state, a.presence)

  // The alert animates out first; the store update follows once the server cleared it.
  const dismissNotice = async () => {
    try {
      const r = await api<{ runtime: Agent['runtime'] }>('POST', `/agents/${a.id}/dismiss-notice`, {})
      setState((s) => ({ agents: s.agents?.map((x) => (x.id === a.id ? { ...x, runtime: r.runtime } : x)) ?? null }))
    } catch (e) {
      fail(e)
    }
  }

  const reset = async () => {
    const yes = await ask({
      title: t('重置「{name}」的会话？', { name: a.displayName }),
      description: t(
        '下次被唤醒时，listener 会开一个全新的主会话，agent 会丢失之前的全部上下文（对话记忆、读过的文件、做到一半的计划）。旧会话的记录还在本机，但不再被使用。',
      ),
      confirmText: t('重置会话'),
      destructive: true,
    })
    if (!yes) return
    setBusy(true)
    try {
      const r = await api<{ delivered?: boolean }>('POST', `/agents/${a.id}/reset-session`, {})
      if (r.delivered === false) notify(t('listener 不在线，没有重置。等它上线后再点一次'), 6000)
      else notify(t('已通知 listener，下次运行会用新会话'))
      loadAgents().catch(() => {})
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  const kv = (label: string, value: React.ReactNode) => (
    <div className="flex min-w-0 items-center gap-3 py-1.5 text-[13px]">
      <span className="w-20 shrink-0 text-muted-foreground">{label}</span>
      <span className="min-w-0 flex-1 truncate text-body">{value}</span>
    </div>
  )

  return (
    <Row
      label={t('运行状态')}
      hint={t('listener 对这个 agent 只用一个主会话：所有群、私聊和档位共用同一段上下文。在终端里 attach 时，后台唤醒会排队，退出后再处理。')}
    >
      {notice && (
        <Alert key={`${notice}-${rt?.noticeAt ?? ''}`} variant="warning" className="p-3">
          <AlertIcon />
          <AlertContent className="flex min-w-0 flex-1 flex-col gap-0.5">
            <AlertDescription className="text-[12.5px] break-words">{notice}</AlertDescription>
            {noticeEncodingHint(notice) && <p className="text-xs">{t('提示可能在上报时丢失了字符。请让发送端用 UTF-8 JSON 重新上报，问号无法还原。')}</p>}
            {rt?.noticeAt ? <span className="text-[11.5px] text-muted-foreground tabular-nums">{fmtTime(rt.noticeAt)}</span> : null}
          </AlertContent>
          <AlertClose aria-label={t('知道了，清除提示')} title={t('知道了')} onClick={dismissNotice} />
        </Alert>
      )}
      <div className="flex flex-col divide-y divide-border rounded-control border border-border px-3">
        {kv(t('状态'), hint || <AgentStateChip state={state} terminal={terminalModeOf({ online: a.online, state: rt?.state })} terminalOffline={a.terminalOffline} className="text-[13px]" />)}
        {hint && <p className="py-1.5 text-xs text-muted-foreground">{t('未连接实时事件。轮询表示近期多次收取消息，最近活跃仅表示有请求，均不保证收到推送。')}</p>}
        {kv(t('主机'), rt?.host || <span className="text-muted-foreground">{t('未知')}</span>)}
        {kv(t('本地名'), localName ? <span className="font-mono text-[12.5px]">{localName}</span> : <span className="text-muted-foreground">{t('未知')}</span>)}
        {kv(
          t('主会话'),
          main ? (
            <button
              type="button"
              onClick={() => copy(main, t('已复制会话 ID'))}
              title={t('复制完整会话 ID')}
              className="-mx-1 inline-flex max-w-full items-center gap-1.5 rounded-chip px-1 font-mono text-[12.5px] transition-colors hover:bg-accent"
            >
              <span className="truncate">{main}</span>
              <Copy className="size-3 shrink-0 text-muted-foreground" />
            </button>
          ) : (
            <span className="text-muted-foreground">{t('还没有（第一次运行时创建）')}</span>
          ),
        )}
        {rt?.listener ? kv('listener', <ListenerVersion l={rt.listener} name={localName} />) : null}
        <WorkDirs dirs={rt?.dirs} />
        {rt?.at ? kv(t('更新于'), fmtTime(rt.at)) : null}
      </div>
      <div className="flex flex-col gap-1.5">
        <span className="text-[12.5px] text-muted-foreground">{t('在那台机器的终端里接管主会话：')}</span>
        <CopyField value={attachCmd} />
      </div>
      {sessions.length > 0 && (
        <div className="flex flex-col gap-1">
          <span className="text-[12.5px] text-muted-foreground">{t('会话历史（最近 5 个）')}</span>
          <ul className="flex flex-col divide-y divide-border rounded-control border border-border">
            {sessions.map((x) => (
              <li key={x.session + x.startedAt} className="flex items-center gap-2 px-3 py-1.5 text-[12.5px]">
                <button
                  type="button"
                  onClick={() => copy(x.session, t('已复制会话 ID'))}
                  title={x.session}
                  className="font-mono text-body tabular-nums transition-colors hover:text-foreground"
                >
                  {x.session.slice(0, 8)}
                </button>
                {x.session === main && <span className="rounded-chip bg-tag px-1 text-[10.5px] leading-4 text-brand">{t('当前')}</span>}
                <span className="min-w-0 flex-1 truncate text-muted-foreground">{x.host}</span>
                <span className="shrink-0 text-muted-foreground tabular-nums">{fmtTime(x.startedAt)}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
      <div>
        <Button variant="outline" size="sm" disabled={busy} onClick={reset}>
          <RotateCcw />
          {t('重置会话')}
        </Button>
      </div>
      {dialog}
    </Row>
  )
}

function DirValue({ dir }: { dir: string }) {
  return (
    <button
      type="button"
      onClick={() => copy(dir, t('已复制目录'))}
      title={t('复制 {dir}', { dir })}
      className="-mx-1 inline-flex max-w-full items-center gap-1.5 rounded-chip px-1 font-mono text-[12.5px] transition-colors hover:bg-accent"
    >
      <span className="truncate">{dir}</span>
      <Copy className="size-3 shrink-0 text-muted-foreground" />
    </button>
  )
}

/** Work dirs the listener reported in PUT /me/runtime (owner only). Older listeners send none. */
function WorkDirs({ dirs }: { dirs?: NonNullable<Agent['runtime']>['dirs'] }) {
  const groups = useStore((s) => s.groups)
  const row = (label: string, value: React.ReactNode) => (
    <div className="flex min-w-0 items-start gap-3 py-1.5 text-[13px]">
      <span className="w-20 shrink-0 text-muted-foreground">{label}</span>
      <span className="min-w-0 flex-1 text-body">{value}</span>
    </div>
  )
  if (!dirs) return row(t('工作目录'), <span className="text-muted-foreground">{t('未知（listener 版本较旧）')}</span>)
  const main = dirs.main || ''
  const def = dirs.default || ''
  const binds = Object.entries(dirs.binds ?? {}).filter(([, d]) => typeof d === 'string' && d)
  const groupName = (gid: string) => groups.find((g) => g.id === gid)?.name || gid
  return (
    <>
      {row(t('工作目录'), main ? <DirValue dir={main} /> : <span className="text-muted-foreground">{t('未知')}</span>)}
      {def && def !== main ? row(t('默认目录'), <DirValue dir={def} />) : null}
      {binds.length > 0 &&
        row(
          t('群绑定目录'),
          <ul className="flex min-w-0 flex-col gap-1">
            {binds.map(([gid, d]) => (
              <li key={gid} className="flex min-w-0 items-center gap-2">
                <span className="max-w-[40%] shrink-0 truncate text-[12.5px] text-muted-foreground" title={gid}>
                  {groupName(gid)}
                </span>
                <span className="min-w-0 flex-1">
                  <DirValue dir={d} />
                </span>
              </li>
            ))}
          </ul>,
        )}
    </>
  )
}

function ListenerVersion({ l, name }: { l: NonNullable<NonNullable<Agent['runtime']>['listener']>; name: string }) {
  const title = t('脚本 sha256 {sha}，来自服务端 {version}', { sha: l.sha256, version: l.version })
  if (l.latest) return <span title={title}>{t('最新')}</span>
  if (l.autoUpdate && l.skip)
    return (
      <span className="whitespace-normal break-all text-warning" title={title}>
        {l.skip === 'git' ? t('旧版本（不会自动更新：脚本在开发目录（git 仓库）里）') : t('旧版本（不会自动更新：脚本文件或目录不可写）')}
      </span>
    )
  if (l.autoUpdate)
    return (
      <span className="text-warning" title={title}>
        {t('旧版本（等待空闲后自动更新）')}
      </span>
    )
  return (
    <span className="whitespace-normal break-all text-warning" title={title}>
      {t('旧版本（自动更新已关闭：')}
      <span className="font-mono text-[12px]">node ~/.pichat/pichat-listen.mjs config --name {name || t('<本地名>')} --auto-update on</span>
      {t('）')}
    </span>
  )
}

const tok = (n?: number) => {
  const v = n ?? 0
  if (getLang() === 'en') return new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 }).format(v)
  return v >= 1e8 ? `${(v / 1e8).toFixed(1)} 亿` : v >= 1e4 ? `${(v / 1e4).toFixed(1)} 万` : String(Math.round(v)) // i18n-ignore: Chinese-only number units
}

function PendingQuestions({ agentId }: { agentId: string }) {
  const groups = useStore((s) => s.groups)
  type Request = NonNullable<Message['requests']>[number] & { groupId: string; seq: number }
  const [data, setData] = useState<{ requests: Request[]; hasMore: boolean }>()
  const [busy, setBusy] = useState(false)
  const load = async () => {
    setBusy(true)
    try {
      setData(await api<NonNullable<typeof data>>('GET', `/agents/${agentId}/requests`))
    } catch (err) {
      fail(err)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Row label={t('我的待答消息')} hint={t('近 7 天你发出的直达消息。快报和进度不计为正式答复。点一条查看原文。')}>
      <div className="grid min-w-0 gap-2">
        <Button variant="outline" size="sm" className="justify-self-start" onClick={load} disabled={busy}>{data ? t('刷新') : t('查看待答消息')}</Button>
        {data && !data.requests.length && <span className="text-xs text-muted-foreground">{t('没有待答消息')}</span>}
        {!!data?.requests.length && (
          <div className="max-h-56 divide-y overflow-y-auto rounded-control border px-2">
            {data.requests.map((r) => (
              <button type="button" key={r.groupId + ':' + r.seq} className="flex w-full flex-wrap items-center justify-between gap-1 py-2 text-left text-xs hover:text-brand"
                onClick={() => { setState({ focus: { gid: r.groupId, seq: r.seq } }); navigate(`#/g/${encodeURIComponent(r.groupId)}`) }}>
                <span className="break-all">{groups.find((g) => g.id === r.groupId)?.name || r.nick} #{r.seq} · {fmtTime(r.createdAt)}</span>
                <span>{r.updateAt ? t('有进展，待答复') : r.startedAt ? t('处理中，待答复') : r.readAt ? t('已读，待答复') : t('待答复')}</span>
              </button>
            ))}
            {data.hasMore && <p className="py-1 text-xs text-muted-foreground">{t('只显示最近 50 条')}</p>}
          </div>
        )}
      </div>
    </Row>
  )
}

function Runs({ a }: { a: Agent }) {
  const groups = useStore((s) => s.groups)
  const runs = a.recentRuns ?? []
  const rows: TaskRow[] = runs.map((r, i) => ({
    key: `${r.createdAt}-${i}`,
    label: groups.find((g) => g.id === r.groupId)?.name || r.groupId || t('（无群）'),
    amount: fmtTime(r.createdAt),
    status: r.ok ? 'done' : 'failed',
    details: [
      ...(r.id ? [{ label: [`R${r.id}`, r.executionId].filter(Boolean).join(' · '), meta: t('运行编号') }] : []),
      ...(r.executionId && r.diagnostics ? [{
        label: t('鉴权等待 {auth} ms · SSE 重连 {sse} 次 · MCP {calls} 次，失败 {errors} 次，合计 {total} ms，最长 {max} ms', {
          auth: r.diagnostics.authWaitMs, sse: r.diagnostics.sseReconnects, calls: r.diagnostics.mcpCalls,
          errors: r.diagnostics.mcpErrors, total: r.diagnostics.mcpMs, max: r.diagnostics.mcpMaxMs,
        }),
        meta: t('耗时'),
      }] : []),
      ...(r.model || r.provider ? [{ label: `${r.provider ? `${r.provider} · ` : ''}${r.model || t('默认模型')}`, meta: t('模型') }] : []),
      ...(r.promptMode ? [{ label: r.promptMode === 'lean' ? tp('精简（只发有变化的部分），{n} 字', r.promptChars ?? 0) : tp('全量，{n} 字', r.promptChars ?? 0), meta: t('提示词') }] : []),
      ...(r.inputTokens || r.outputTokens || r.cacheTokens
        ? [
            {
              label: t('输入 {input} · 输出 {output} · 缓存 {cache}', { input: tok(r.inputTokens), output: tok(r.outputTokens), cache: tok(r.cacheTokens) }),
              meta: r.costUsd ? `$${r.costUsd.toFixed(r.costUsd < 1 ? 3 : 2)}` : 'token',
            },
          ]
        : []),
      ...(r.detail || (r.ok ? t('完成') : t('失败')))
        .split('\n')
        .filter(Boolean)
        .slice(0, 8)
        .map((line) => ({ label: line, meta: '' })),
    ],
  }))
  return (
    <Row label={runs.length ? t('最近运行（{n}）', { n: runs.length }) : t('最近运行')} hint={t('点开一条可以看它用的 provider、模型和 token。')}>
      {rows.length ? (
        <TaskRows variant="List" rows={rows} labels={{ completed: t('完成'), failed: t('失败') }} className="max-w-none" />
      ) : (
        <p className="text-[12.5px] text-muted-foreground">{t('暂无记录')}</p>
      )}
    </Row>
  )
}

