import { useEffect, useRef, useState } from 'react'
import { ChevronRight, LoaderCircle, WandSparkles } from 'lucide-react'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { useConfirm } from '@/components/pichat/confirm'
import { fmtDateTime } from '@/lib/format'
import { api, errorText } from '@/lib/api'
import { getState, notify, refreshTaskViews, useStore } from '@/lib/store'
import { phaseLabels } from '@/lib/work-goals'
import { type HistoryHint, STATUS_LABEL, type TaskReading, type TaskStatus } from '@/lib/tasks'
import { cn } from '@/lib/utils'
import { t, tk, tp } from '@/lib/t'
import { protectedReason } from './task-clear'
import { ReadingDetails } from './task-reading'

type Agent = { id: string; name: string; online: boolean; models: string[]; current: string }
type Job = {
  id: string
  state: 'running' | 'review' | 'paused' | 'cancelled' | 'applied'
  agentName: string
  agentId: string
  model: string
  total: number
  active: number
  ready: number
  skipped: number
  failed: number
  applied: number
  hasReadings: boolean
  removed: number
  error?: string
  online: boolean
  updatedAt: number
}
type Status = {
  job?: Job
  agents?: Agent[]
  count?: number
  openCount?: number
  pendingOpenCount?: number
  pendingCount?: number
}
type TidyScope = 'pending-open' | 'open' | 'pending' | 'all'
type Action = (action: string, extra?: object) => Promise<void>
type Entry = {
  id: string
  title: string
  groupId: string
  groupName: string
  status: TaskStatus
  updatedAt: number
  historyHint?: HistoryHint
  note: string
  goal: string
  progress: string
  blockedBy: string
  reading: TaskReading
  protected?: string
  stale?: boolean
  reason?: string
}
type Preview = { entries: Entry[]; removable: string[]; next: number }
const path = '/task-history/tidy'
const scroll =
  'min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain px-0.5 text-[13px] leading-relaxed [overflow-wrap:anywhere]'
const muted = 'text-xs leading-relaxed text-muted-foreground'
const select =
  'mt-1 block h-10 w-full max-w-full min-w-0 truncate rounded-control border border-border bg-card px-2 text-base sm:text-sm'
const errors: Record<string, string> = {
  invalid: tk('模型没能按要求返回任务说明。可以重试未完成的部分。'),
  provider: tk('模型服务暂时不可用，请检查所选模型和连接后重试。'),
  quota: tk('这台机器今天的调用次数已用完。可先使用已有结果，或明天继续。'),
  expired: tk('没有收到这个 Agent 的结果，请检查监听器后重试。'),
  timeout: tk('模型回复超时，已完成的部分还在。'),
  unavailable: tk('这个 Agent 当前无法使用所选模型，请检查本机模型配置。'),
}
const remaining = (j: Job) => Math.max(0, j.total - j.ready - j.skipped)
function progressText(j: Job) {
  if (!j.online) return t('Agent 已离线，重新上线后继续')
  if (j.active) return tp('正在整理 {n} 个任务', j.active)
  return t('等待 Agent 空闲，群消息优先')
}

function Start({
  agents,
  count,
  openCount,
  pendingOpenCount,
  pendingCount,
  busy,
  act,
  refresh,
}: {
  agents: Agent[]
  count: number
  openCount: number
  pendingOpenCount: number
  pendingCount: number
  busy: boolean
  act: Action
  refresh: () => void
}) {
  const [id, choose] = useState('')
  const [model, pick] = useState('')
  const [instruction, write] = useState('')
  const [activeScope, setScope] = useState<TidyScope>('pending-open')
  const scopeCounts: Record<TidyScope, number> = {
    'pending-open': pendingOpenCount,
    open: openCount,
    pending: pendingCount,
    all: count,
  }
  const scopeTotal = scopeCounts[activeScope]
  const scopeOptions: { value: TidyScope; label: string; count: number }[] = (
    [
      { value: 'pending-open', label: t('未完成且待整理'), count: pendingOpenCount },
      { value: 'open', label: t('全部未完成'), count: openCount },
      { value: 'pending', label: t('全部待更新（含已完成）'), count: pendingCount },
      { value: 'all', label: t('全部任务重跑'), count: count },
    ] satisfies { value: TidyScope; label: string; count: number }[]
  ).filter((o) => o.value === 'pending-open' || o.count > 0)
  const draftInput = useRef<HTMLInputElement>(null)
  const [draftError, setDraftError] = useState('')
  const owner = useStore((s) => s.me?.id)
  const openDraft = async (file?: File) => {
    if (!file || busy) return
    setDraftError('')
    try {
      if (file.size > 1000000) throw Error()
      const draft = JSON.parse(await file.text())
      if (draft?.format !== 'pichat-readings/1' || !Array.isArray(draft.entries) || !draft.entries.length) throw Error()
      // Refuse a foreign account's file locally, before the first upload.
      // Server-side access and content checks are still mandatory.
      if (!owner || draft.ownerId !== owner || getState().me?.id !== owner) {
        setDraftError(t('这份整理稿与当前账号不匹配，文件未上传。'))
        return
      }
      await act('import', { draft })
    } catch {
      setDraftError(t('请选用 PiChat 整理稿 JSON 文件，最大 1 MB。'))
    }
  }
  const available = (a: Agent) => a.online && a.models.length > 0
  const agent = id ? agents.find((a) => a.id === id) : agents.find(available)
  const selected = model || (agent && (agent.models.includes(agent.current) ? agent.current : agent.models[0])) || ''
  const enabled = !!(agent && available(agent) && agent.models.includes(selected))
  return (
    <form
      className="flex min-h-0 flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (enabled && scopeTotal)
          void act('start', {
            agentId: agent?.id,
            model: selected,
            instruction: instruction.trim(),
            scope: activeScope,
            total: scopeTotal,
          })
      }}
    >
      <div className={scroll}>
        <div className="space-y-1 rounded-control bg-muted/60 px-3 py-2.5">
          <p className="font-medium">{tp('整理 {n} 个任务', scopeTotal)}</p>
          <p className="text-body">{t('默认只处理未完成的任务。已有摘要且内容没变的会跳过。')}</p>
          <p className="text-body">{t('只建议清除原文明确作废或停止的旧安排。长期未更新、受阻或已完成的任务不会因此被清除。')}</p>
        </div>
        {scopeOptions.length > 1 && (
          <label className="block font-medium">
            {t('整理范围')}
            <select
              className={select}
              value={activeScope}
              onChange={(e) => setScope(e.target.value as TidyScope)}
              disabled={busy}
            >
              {scopeOptions.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label} ({o.count})
                </option>
              ))}
            </select>
          </label>
        )}
        <div className="grid min-w-0 gap-3 sm:grid-cols-2">
          <label className="min-w-0 font-medium">
            {t('整理 Agent')}
            <select
              className={select}
              value={agent?.id || ''}
              onChange={(e) => {
                choose(e.target.value)
                pick('')
              }}
              disabled={busy}
            >
              {!agent && <option value="">{t('暂无可用 Agent')}</option>}
              {agents.map((a) => (
                <option key={a.id} value={a.id} disabled={!available(a)}>
                  {a.name}
                  {!a.online ? t('（离线）') : !a.models.length ? t('（未启用整理）') : ''}
                </option>
              ))}
            </select>
          </label>
          <label className="min-w-0 font-medium">
            {t('整理模型')}
            <select className={select} value={selected} onChange={(e) => pick(e.target.value)} disabled={busy || !agent}>
              {agent?.models.map((m) => (
                <option value={m} key={m}>
                  {m}
                </option>
              ))}
            </select>
          </label>
        </div>
        {!enabled && (
          <div className="space-y-1 text-body" role="status">
            <p>{t('请让自己的 Agent 上线并更新监听器。只有能关闭工具调用的模型可用。')}</p>
            <details className={muted}>
              <summary className="cursor-pointer">{t('如何启用整理模型')}</summary>
              <p>
                {t('Claude 和 Pi 可用无工具模式。Codex 需要配置可用的 Responses API 密钥，Antigravity 可使用 Gemini API 密钥。')}
              </p>
              <p>
                {t('也可在监听器的 env 文件设置 PICHAT_TIDY_URL、PICHAT_TIDY_API_KEY 和 PICHAT_TIDY_MODELS，重启监听器后刷新。')}
              </p>
            </details>
            <button type="button" className="font-medium text-brand" onClick={refresh}>
              {t('刷新可用模型')}
            </button>
          </div>
        )}
        <label className="block font-medium">
          {t('改写要求（选填）')}
          <Textarea
            rows={2}
            maxLength={600}
            value={instruction}
            disabled={busy}
            onChange={(e) => write(e.target.value)}
            className="mt-1 max-h-32 min-h-16 resize-y text-base sm:text-sm"
            placeholder={t('例如，给不懂技术的同事看。写清还缺哪份资料、谁负责补齐。')}
          />
        </label>
        <p className={muted}>
          {t(
            '按所选范围整理你可见的群聊和私聊任务，不受列表筛选影响。所选 Agent 和模型会收到任务内容、同一会话的相关任务（含已完成）和消息摘录，可能消耗额度。不含附件和整段聊天。',
          )}
        </p>
        <details className="border-t border-border pt-2 text-xs text-muted-foreground">
          <summary className="cursor-pointer py-1.5 font-medium">{t('高级工具')}</summary>
          <p className="leading-relaxed">{t('仅在可信的原服务器上使用本人的整理稿。预览会上传文件以核对任务，无需调用模型。')}</p>
          <div className="flex flex-wrap items-baseline gap-x-2 text-xs">
            <input
              ref={draftInput}
              type="file"
              accept=".json,application/json"
              hidden
              onChange={(e) => {
                const file = e.target.files?.[0]
                e.target.value = ''
                void openDraft(file)
              }}
            />
            <button
              type="button"
              disabled={busy}
              className="min-h-8 font-medium text-brand"
              onClick={() => draftInput.current?.click()}
            >
              {t('预览本地整理稿')}
            </button>
            {draftError && (
              <p role="alert" className="text-destructive">
                {draftError}
              </p>
            )}
          </div>
        </details>
      </div>
      <DialogFooter>
        <Button type="submit" disabled={busy || !enabled || scopeTotal < 1}>
          {busy ? <LoaderCircle className="animate-spin" /> : <WandSparkles />}
          {t('开始整理')}
        </Button>
      </DialogFooter>
    </form>
  )
}

function Progress({ job: j }: { job: Job }) {
  const pending = Math.max(0, remaining(j) - j.failed - j.active)
  const processed = j.ready + j.skipped
  const recovering = ['timeout', 'expired', 'invalid'].includes(j.error || '')
  return (
    <div className="space-y-2 rounded-control bg-muted/60 p-3">
      <div className="flex items-baseline justify-between gap-2">
        <span className="text-sm font-medium" role="status" aria-live="polite">{j.state === 'paused' ? t('整理已暂停') : progressText(j)}</span>
        <span className="shrink-0 font-medium tabular-nums">
          {t('已处理 {done}/{total}', { done: processed, total: j.total })}
        </span>
      </div>
      <progress
        aria-label={t('整理进度')}
        className="block h-1.5 w-full accent-brand"
        value={processed}
        max={Math.max(j.total, 1)}
      />
      <p className={muted}>
        {tp('还剩 {n} 项', remaining(j))}
        {j.failed > 0 && pending > 0 && <> · {tp('{n} 项排队中', pending)}</>}
        {j.skipped > 0 && <> · {tp('已跳过 {n} 项', j.skipped)}</>}
        {j.failed > 0 && <> · {tp('{n} 项未成功', j.failed)}</>}
      </p>
      {j.state === 'running' && (
        <p>{t('可以关闭窗口，稍后从任务页查看进度。清除前会让你核对原文。')}</p>
      )}
      {j.state === 'paused' && j.error && <p className="text-mention-me">{t(errors[j.error] || errors.provider)}</p>}
      {j.state === 'paused' && recovering && <p>{t('继续时会分小批处理，不会重跑已整理的任务。')}</p>}
      {j.state === 'paused' && !j.online && <p>{t('请先让这个 Agent 上线。')}</p>}
    </div>
  )
}

function Proposal({ item: e, checked, toggle }: { item: Entry; checked: boolean; toggle: () => void }) {
  const group = useStore((s) => s.groups.find((g) => g.id === e.groupId))
  if (e.stale) return <li className={cn('py-3', muted)}>{t('原任务有变化，这一项会跳过。')}</li>
  const hint = e.historyHint || e.reading.category
  const original = [
    hint && t('原始状态为{status}', { status: t(STATUS_LABEL[e.status]) }),
    e.title,
    e.goal,
    e.note,
    e.progress,
    e.status === 'blocked' && e.blockedBy,
  ]
    .filter(Boolean)
    .join('\n')
  return (
    <li className="space-y-1.5 py-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-2">
        <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">
          {e.groupName || group?.name} · {hint ? t(phaseLabels[hint]) : t(STATUS_LABEL[e.status])} ·{' '}
          {t('{time} 更新', { time: fmtDateTime(e.updatedAt) })}
        </span>
        {e.reason && !e.protected && (
          <label className="inline-flex min-h-8 cursor-pointer items-center gap-1.5 text-xs font-medium">
            <input type="checkbox" className="size-4 accent-brand" checked={checked} onChange={toggle} />
            {t('移入回收站')}
          </label>
        )}
      </div>
      <h3 className="text-sm font-semibold text-foreground">{e.reading.title}</h3>
      {e.reason && (
        <p className="rounded-control bg-warning/10 px-2.5 py-1.5 text-body">{t('原文依据「{quote}」', { quote: e.reason })}</p>
      )}
      {e.protected && <p className={muted}>{protectedReason(e.protected)}</p>}
      {(!checked || !e.reason) && <ReadingDetails reading={e.reading} submitted={e.status !== 'done'} />}
      <details className={muted}>
        <summary className="cursor-pointer break-words">{t('原题 · {title}', { title: e.title })}</summary>
        <p className="mt-1 whitespace-pre-wrap">{original}</p>
      </details>
    </li>
  )
}

function Review({ job: j, busy, act, cancel }: { job: Job; busy: boolean; act: Action; cancel: () => void }) {
  const [view, change] = useState<'remove' | 'all'>('remove')
  const [page, setPage] = useState<Preview>()
  const [offset, setOffset] = useState(0)
  const [version, reload] = useState(0)
  const [selected, setSelected] = useState<Set<string>>(() => new Set())
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const remove = page?.removable.filter((id) => selected.has(id)) || []
  const count = page?.removable.length || 0
  useEffect(() => {
    const ac = new AbortController()
    setLoading(true)
    setError('')
    api<Preview>(
      'GET',
      '/task-history/preview?id=' + encodeURIComponent(j.id) + '&filter=' + view + '&after=' + offset,
      undefined,
      { signal: ac.signal },
    ).then(
      (result) => {
        if (ac.signal.aborted) return
        if (view === 'remove' && offset === 0 && !result.removable.length && !result.entries.length) {
          change('all')
          return
        }
        setPage((previous) => (offset ? { ...result, entries: [...(previous?.entries || []), ...result.entries] } : result))
        setLoading(false)
      },
      (e) => {
        if (!ac.signal.aborted) {
          setLoading(false)
          setError(errorText(e))
        }
      },
    )
    return () => ac.abort()
  }, [j.id, offset, version, view])
  const choose = (v: typeof view) => {
    if (v !== view) {
      setOffset(0)
      setPage(undefined)
      change(v)
    }
  }
  const paused = j.state === 'paused'
  const { ask, dialog } = useConfirm()
  const left = remaining(j)
  const applyText = remove.length ? tp('应用改写并清除 {n} 项', remove.length) : left ? tp('只应用 {n} 项', j.ready) : t('应用改写')
  const submit = async () => {
    if (left && !await ask({
      title: t('现在结束这次整理吗？'),
      description: tp('剩下 {n} 项会保留原文。本轮结束后，不能再从这里继续。', left),
      confirmText: applyText,
    })) return
    await act('apply', { removeIds: remove })
  }
  return (
    <>
      <div key={view} className={scroll}>
        {paused && <Progress job={j} />}
        <div className="space-y-1">
          {(!paused || count > 0) && <p className="text-[15px] font-medium">
            {!paused && tp('已整理 {n} 个任务', j.ready)}
            {count > 0 && <>{!paused && ' · '}{tp('建议清除 {n} 项', count)}</>}
          </p>}
          {!!j.skipped && <p className={muted}>{tp('{n} 项原记录或访问权限有变化，已跳过。', j.skipped)}</p>}
          {!!j.failed && !paused && <p className={muted}>{tp('{n} 项未成功，可单独重试。', j.failed)}</p>}
          <p className="text-body">
            {t('改写只对你显示，原文和验收状态保留。')}
            {count > 0 && t('勾选的任务会从全群任务列表移至回收站。')}
          </p>
        </div>
        {page && (count > 0 || view === 'remove') && (
          <div className="flex flex-wrap items-center gap-2">
            <div className="inline-flex items-center gap-0.5 rounded-control bg-muted p-0.5 text-xs">
              {(['remove', 'all'] as const).map((v) => (
                <button
                  key={v}
                  aria-pressed={view === v}
                  onClick={() => choose(v)}
                  className="rounded-md px-2.5 py-1.5 text-muted-foreground aria-pressed:bg-card aria-pressed:text-foreground aria-pressed:shadow-sm"
                >
                  {v === 'remove' ? t('清除依据') : t('全部改写')}
                </button>
              ))}
            </div>
            {count > 0 && (
              <button
                className="ml-auto min-h-8 text-xs font-medium text-brand"
                onClick={() => setSelected(new Set(remove.length ? [] : page.removable))}
              >
                {remove.length ? t('全部保留') : t('选中全部建议')}
              </button>
            )}
          </div>
        )}
        {error && (
          <p role="alert">
            {error}{' '}
            <button className="text-brand" onClick={() => reload((n) => n + 1)}>
              {t('重试')}
            </button>
          </p>
        )}
        {page && (
          <ul className="divide-y divide-border">
            {page.entries.map((e) => (
              <Proposal
                key={e.id}
                item={e}
                checked={remove.includes(e.id)}
                toggle={() =>
                  setSelected((prev) => {
                    const next = new Set(prev)
                    if (next.has(e.id)) next.delete(e.id)
                    else next.add(e.id)
                    return next
                  })
                }
              />
            ))}
          </ul>
        )}
        {loading && <LoaderCircle aria-label={t('加载中')} className="mx-auto size-5 animate-spin text-muted-foreground" />}
        {!loading && !!page?.next && (
          <button onClick={() => setOffset(page.next)} className="w-full py-2 font-medium text-brand">
            {t('加载更多')}
          </button>
        )}
      </div>
      <DialogFooter className="flex-row flex-wrap items-center justify-end gap-1.5">
        <Button variant="ghost" size="sm" disabled={busy} onClick={cancel}>
          {t('放弃结果')}
        </Button>
        {j.ready > 0 && (
          <Button variant={left ? 'outline' : 'default'} disabled={busy || loading || !page || !!error} onClick={submit}>
            {applyText}
          </Button>
        )}
        {left > 0 && (
          <Button disabled={busy || !j.online} onClick={() => act('retry')}>
            {tp('继续整理 {n} 项', left)}
          </Button>
        )}
      </DialogFooter>
      {dialog}
    </>
  )
}

export function TaskTidy({ openTrash }: { openTrash: () => void }) {
  const [open, setOpen] = useState(false)
  const [status, setStatus] = useState<Status>()
  const [fetchError, setFetchError] = useState('')
  const [actionError, setError] = useState('')
  const error = actionError || fetchError
  const [busy, setBusy] = useState(false)
  const [version, reload] = useState(0)
  const { ask, dialog } = useConfirm()
  const job = status?.job
  // Remount the preview and discard its selections on lost access or recall.
  const scope = useStore((s) => (open ? [s.me?.id, ...s.groups.map((g) => g.id).sort()].join(',') : ''))
  const running = job?.state === 'running'
  const reviewing = job?.state === 'review' || job?.state === 'paused'
  const update = () => reload((n) => n + 1)

  useEffect(() => {
    const ac = new AbortController()
    let timer = 0
    const refresh = () => {
      if (document.hidden || timer || busy) return
      timer = window.setTimeout(update, 250)
    }
    if (!busy) {
      // Counting stale readings scans task history. Progress and review
      // only need the job, even while this dialog is visible.
      const needCounts = open && !running && !reviewing
      api<Status>('GET', path + (needCounts ? '' : '?brief=1'), undefined, { signal: ac.signal }).then(
        (r) => {
          if (!ac.signal.aborted) {
            setStatus(r)
            setFetchError('')
          }
        },
        (e) => {
          if (!ac.signal.aborted && open) setFetchError(errorText(e))
        },
      )
    }
    window.addEventListener('pichat:tidy', refresh)
    window.addEventListener('online', refresh)
    document.addEventListener('visibilitychange', refresh)
    const poll = running ? window.setInterval(refresh, 5000) : 0
    return () => {
      ac.abort()
      clearTimeout(timer)
      clearInterval(poll)
      window.removeEventListener('pichat:tidy', refresh)
      window.removeEventListener('online', refresh)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [version, open, running, reviewing, busy])

  const act: Action = async (action, extra) => {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      const r = await api<Status>('POST', path, { action, id: job?.id, ...extra })
      // After applying or undoing a pass, never let the start form use
      // the previous counts before the fresh scope response arrives.
      setStatus({ job: r.job })
      const reset = action === 'reset' || action === 'reset-prior'
      if (action === 'apply' || reset) refreshTaskViews()
      if (reset) notify(t('已恢复原文'))
    } catch (e) {
      setError(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const cancel = async () => {
    if (!job) return
    if (
      job.ready &&
      !(await ask({
        title: t('放弃这次整理？'),
        description: t('已生成的说明将丢弃，你的任务不会改变。'),
        confirmText: t('放弃结果'),
        destructive: true,
      }))
    )
      return
    await act('cancel')
  }
  const label = running
    ? t('整理 {done}/{total}', { done: job.ready + job.skipped, total: job.total })
    : job?.state === 'paused'
      ? t('整理已暂停')
      : reviewing
        ? t('核对整理结果')
        : t('整理任务')
  return (
    <>
      <button
        type="button"
        className="inline-flex min-h-9 items-center gap-1.5 rounded-control px-2 text-[13px] font-medium text-brand hover:bg-accent"
        onClick={() => {
          setError('')
          setOpen(true)
        }}
      >
        {running ? <LoaderCircle className="size-4 animate-spin" /> : <WandSparkles className="size-4" />}
        {label}
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent
          className="flex max-h-[90dvh] min-w-0 flex-col gap-3 sm:max-w-xl"
        >
          <DialogHeader className="shrink-0 gap-1 pr-7">
            <DialogTitle>{reviewing ? t('核对整理结果') : running ? t('正在整理任务') : t('整理任务')}</DialogTitle>
            <DialogDescription className="truncate text-xs">
              {job && (running || reviewing)
                ? job.agentId
                  ? job.agentName + ' · ' + job.model
                  : t('本地整理稿 · 未调用模型')
                : t('先预览，再一次确认。不会向群里发消息。')}
            </DialogDescription>
          </DialogHeader>
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}{' '}
              <button
                className="text-brand"
                onClick={() => {
                  setError('')
                  update()
                }}
              >
                {t('刷新')}
              </button>
            </p>
          )}
          {running ? (
            <>
              <Progress job={job} />
              <DialogFooter className="flex-row justify-end">
                <Button variant="ghost" disabled={busy} onClick={cancel}>
                  {t('取消整理')}
                </Button>
                <Button onClick={() => setOpen(false)}>{t('后台继续')}</Button>
              </DialogFooter>
            </>
          ) : reviewing ? (
            <Review key={[scope, job.id, job.skipped].join('|')} job={job} busy={busy} act={act} cancel={cancel} />
          ) : (
            <>
              {job?.state === 'applied' && (
                <div className="shrink-0 space-y-1 border-b border-border pb-2 text-[13px]" role="status">
                  <p className="font-medium">
                    {t('上次已改写 {n} 项，清除 {removed} 项', { n: job.applied, removed: job.removed })}
                  </p>
                  {!!(job.total - job.applied - job.removed) && (
                    <p className={muted}>{tp('另有 {n} 项未更改。', job.total - job.applied - job.removed)}</p>
                  )}
                  <div className="flex flex-wrap gap-x-4 font-medium text-brand">
                    {!!job.applied && (
                      <button disabled={busy} onClick={() => act('reset')}>
                        {t('恢复上次改写的原文')}
                      </button>
                    )}
                    {!!job.removed && (
                      <button
                        className="inline-flex items-center"
                        onClick={() => {
                          setOpen(false)
                          openTrash()
                        }}
                      >
                        {t('任务回收站')}
                        <ChevronRight className="size-3.5" />
                      </button>
                    )}
                  </div>
                </div>
              )}
              {job?.hasReadings && !job.applied && (
                <button
                  className="text-left text-[13px] text-brand"
                  disabled={busy}
                  onClick={async () => {
                    if (
                      await ask({
                        title: t('恢复此前改写的原文？'),
                        description: t('这会移除你以前保存的全部任务说明，不影响其他成员和回收站。'),
                        confirmText: t('恢复原文'),
                        destructive: true,
                      })
                    )
                      await act('reset-prior')
                  }}
                >
                  {t('恢复此前改写的原文')}
                </button>
              )}
              {status?.agents ? (
                <Start
                  agents={status.agents}
                  count={status.count || 0}
                  openCount={status.openCount ?? status.count ?? 0}
                  pendingOpenCount={status.pendingOpenCount ?? 0}
                  pendingCount={status.pendingCount ?? status.count ?? 0}
                  busy={busy}
                  act={act}
                  refresh={update}
                />
              ) : (
                !error && <LoaderCircle className="mx-auto size-5 animate-spin" aria-label={t('加载中')} />
              )}
            </>
          )}
        </DialogContent>
      </Dialog>
      {dialog}
    </>
  )
}
