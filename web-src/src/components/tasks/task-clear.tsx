import { useEffect, useState } from 'react'
import { Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { api, errorText } from '@/lib/api'
import { fmtDateTime } from '@/lib/format'
import { getState, notify, refreshTaskViews, useStore } from '@/lib/store'
import { navigate } from '@/lib/router'
import { STATUS_LABEL, type Task, type TaskStatus } from '@/lib/tasks'
import { t, tk, tp } from '@/lib/t'

const reasons: Record<string, string> = {
  permission: tk('只有群主、管理员或创建者能清除'),
  swarm: tk('协作还没结束，请先到协作详情处理'),
  running: tk('作业还在运行或尚未确认退出'),
  decision: tk('还有待答复的决定'),
  frozen: tk('任务已冻结，请先核对交付依据'),
  dependency: tk('仍有保留的任务依赖它'),
  protected: tk('任务仍需跟进或保留交付依据'),
}
export const protectedReason = (code: string) => (reasons[code] ? t(reasons[code]) : t('暂不能清除'))

type Target = { groupId: string; groupName?: string; line?: string; taskId?: string }
type Entry = { id: string; title: string; displayTitle?: string; status: TaskStatus; updatedAt: number; protected?: string }
type Preview = { confirm: string; entries: Entry[]; count: number; checks: number }

function Confirmation({ target, onClose }: { target: Target; onClose: () => void }) {
  const [preview, setPreview] = useState<Preview>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [version, refresh] = useState(0)
  const { groupId, groupName, line, taskId } = target
  const group = useStore((s) => s.groups.find((g) => g.id === groupId))
  const loaded = useStore((s) => s.groupsLoaded)
  useEffect(() => {
    if (loaded && !group) onClose()
  }, [loaded, group, onClose])
  useEffect(() => {
    const ac = new AbortController()
    setError('')
    setPreview(undefined)
    api<Preview>('POST', '/task-history/clear', { groupId, line, taskId }, { signal: ac.signal }).then(
      (data) => {
        if (!ac.signal.aborted) setPreview(data)
      },
      (e) => {
        if (!ac.signal.aborted) setError(errorText(e))
      },
    )
    return () => ac.abort()
  }, [groupId, line, taskId, version])
  const submit = async () => {
    if (!preview?.count || busy) return
    setBusy(true)
    try {
      const res = await api<{ count: number }>('POST', '/task-history/clear', { groupId, line, taskId, confirm: preview.confirm })
      refreshTaskViews(groupId)
      const route = getState().route
      if (route.name === 'tasks' && route.goal && preview.entries.some((x) => !x.protected && x.id === route.goal))
        navigate('#/tasks')
      notify(tp('已清除 {n} 个任务，可在任务回收站恢复', res.count))
      onClose()
    } catch (e) {
      setError(errorText(e))
      setBusy(false)
    }
  }
  const entries = preview?.entries || []
  const protectedCount = entries.length - (preview?.count || 0)
  const label = groupName || group?.name
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose()
      }}
    >
      <DialogContent className="flex max-h-[88dvh] min-w-0 flex-col sm:max-w-lg" onOpenAutoFocus={(e) => e.preventDefault()}>
        <DialogHeader className="pr-7 [overflow-wrap:anywhere]">
          <DialogTitle>{line ? t('清除主线「{line}」', { line }) : t('清除这个任务？')}</DialogTitle>
          <DialogDescription>
            {label && <strong className="mr-1 font-medium text-foreground">{label}</strong>}
            {line ? t('包括这条主线下的全部任务，不受当前筛选影响。') : t('只清除这一项，其他任务不变。')}
          </DialogDescription>
        </DialogHeader>
        {preview && (
          <div className="min-h-0 space-y-2 overflow-y-auto overscroll-contain text-[13px]">
            {!!protectedCount && <p className="text-mention-me">{tp('保留 {n} 项，原因见下方', protectedCount)}</p>}
            <ul className="divide-y divide-border">
              {[...entries]
                .sort((a, b) => Number(!!b.protected) - Number(!!a.protected))
                .map((e) => (
                  <li key={e.id} className="space-y-1 py-2 [overflow-wrap:anywhere]">
                    <p className="font-medium">{e.displayTitle || e.title}</p>
                    {e.displayTitle && e.displayTitle !== e.title && <p className="text-xs text-muted-foreground">{e.title}</p>}
                    <p className="text-xs text-muted-foreground">
                      {t(STATUS_LABEL[e.status])} · {t('{time} 更新', { time: fmtDateTime(e.updatedAt) })}
                    </p>
                    {e.protected && <p className="text-xs text-mention-me">{protectedReason(e.protected)}</p>}
                  </li>
                ))}
            </ul>
          </div>
        )}
        {preview && preview.count > 0 && (
          <p className="text-[13px] leading-relaxed text-body">
            {t('全群的任务列表都会更新。可从回收站恢复，原消息和文件会保留。')}
            {preview.checks > 0 && <> {tp('{n} 项定时跟进也会取消，恢复时不会重启。', preview.checks)}</>}
          </p>
        )}
        {!preview && !error && <p role="status">{t('正在核对任务和依赖…')}</p>}
        {error && (
          <p role="alert" className="text-destructive">
            {error}
          </p>
        )}
        <DialogFooter className="flex-row justify-end">
          <Button variant="outline" disabled={busy} onClick={onClose}>
            {t('取消')}
          </Button>
          {error ? (
            <Button onClick={() => refresh((n) => n + 1)}>{t('重新核对')}</Button>
          ) : (
            !!preview?.count && (
              <Button variant="destructive" disabled={busy} onClick={submit}>
                {taskId ? t('确认清除') : tp('清除 {n} 个任务', preview.count)}
              </Button>
            )
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

export function useClearTask() {
  const [target, setTarget] = useState<Target>()
  return {
    remove: (task: Task) => setTarget({ taskId: task.id, groupId: task.groupId, groupName: task.groupName }),
    dialog: target ? <Confirmation target={target} onClose={() => setTarget(undefined)} /> : null,
  }
}

export function ClearLine({ line, groupId, groupName }: { line: string; groupId: string; groupName?: string }) {
  const [open, setOpen] = useState(false)
  if (__PICHAT_DEMO__ || !line || !groupId) return null
  return (
    <>
      <button
        type="button"
        className="inline-flex min-h-8 items-center gap-1 px-1 text-xs font-medium text-muted-foreground hover:text-destructive"
        onClick={() => setOpen(true)}
      >
        <Trash2 className="size-3.5" />
        {t('清除主线')}
      </button>
      {open && <Confirmation target={{ line, groupId, groupName }} onClose={() => setOpen(false)} />}
    </>
  )
}

type Batch = { batch: string; groupId: string; groupName: string; label: string; count: number; at: number; sample: string }

export function TaskTrash({ close }: { close: () => void }) {
  const [batches, set] = useState<Batch[]>()
  const [busy, restoring] = useState('')
  const [version, refresh] = useState(0)
  const [error, setError] = useState('')
  const tick = useStore((s) => s.taskTick)
  useEffect(() => {
    const ac = new AbortController()
    api<{ batches: Batch[] }>('GET', '/task-history/trash', undefined, { signal: ac.signal }).then(
      (r) => {
        if (!ac.signal.aborted) set(r.batches)
      },
      (e) => {
        if (!ac.signal.aborted) setError(errorText(e))
      },
    )
    return () => ac.abort()
  }, [version, tick])
  const restore = async (b: Batch) => {
    if (busy) return
    restoring(b.batch + b.groupId)
    setError('')
    try {
      const r = await api<{ count: number }>('POST', '/task-history/restore', { groupId: b.groupId, batch: b.batch })
      notify(tp('已恢复 {n} 项', r.count))
      refreshTaskViews(b.groupId)
      refresh((n) => n + 1)
    } catch (e) {
      setError(errorText(e))
    } finally {
      restoring('')
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(v) => {
        if (!v) close()
      }}
    >
      <DialogContent className="flex max-h-[88dvh] flex-col sm:max-w-lg">
        <DialogHeader className="pr-7">
          <DialogTitle>{t('任务回收站')}</DialogTitle>
          <DialogDescription>{t('按清除批次恢复到原群，保留原状态和依赖。不会重新派工或重启已取消的跟进。')}</DialogDescription>
        </DialogHeader>
        {error && (
          <p role="alert" className="text-destructive">
            {error}{' '}
            <button
              className="text-brand"
              onClick={() => {
                setError('')
                refresh((n) => n + 1)
              }}
            >
              {t('刷新')}
            </button>
          </p>
        )}
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
          {batches ? (
            !batches.length ? (
              <p className="py-6 text-center text-muted-foreground">{t('没有可恢复的任务')}</p>
            ) : (
              <ul className="divide-y divide-border">
                {batches.map((b) => (
                  <li key={b.batch + b.groupId} className="flex items-start justify-between gap-2 py-3">
                    <div className="min-w-0 flex-1 space-y-1 [overflow-wrap:anywhere]">
                      <p className="text-xs text-muted-foreground">
                        {b.groupName} · {fmtDateTime(b.at)}
                      </p>
                      <p className="font-medium">
                        {b.label || t('批量整理')} · {tp('{n} 个任务', b.count)}
                      </p>
                      {(b.count > 1 || !b.label) && (
                        <p className="line-clamp-2 text-xs leading-relaxed text-muted-foreground">
                          {b.sample}
                          {b.count > 3 ? '…' : ''}
                        </p>
                      )}
                    </div>
                    <Button size="sm" disabled={!!busy} variant="outline" onClick={() => restore(b)}>
                      {t('恢复')}
                    </Button>
                  </li>
                ))}
              </ul>
            )
          ) : (
            !error && <p role="status">{t('加载中')}</p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}
