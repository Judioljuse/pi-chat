import { useMemo, useState } from 'react'
import { CheckSquare, Play, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { api } from '@/lib/api'
import { fmtDateTime } from '@/lib/format'
import { fail, notify } from '@/lib/store'
import { isOpen, type Task } from '@/lib/tasks'
import { t, tp } from '@/lib/t'
import { workTitle } from '@/lib/work-goals'

interface Props {
  tasks: Task[]
  onDone: () => void
}

/** Batch triage wizard for historical legacy_paused tasks: activate or bulk-cancel. */
export function LegacyTriage({ tasks, onDone }: Props) {
  const legacy = useMemo(() => tasks.filter((x) => isOpen(x) && x.dispatchState === 'legacy_paused'), [tasks])
  const [open, setOpen] = useState(false)
  const [selected, setSelected] = useState<Set<string>>(() => new Set())
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)

  if (legacy.length === 0) return null

  const toggle = (id: string) =>
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })

  const selectAll = () => {
    if (selected.size === legacy.length) setSelected(new Set())
    else setSelected(new Set(legacy.map((x) => x.id)))
  }

  const bulkCancel = async () => {
    const ids = [...selected]
    const why = reason.trim() || t('历史遗留任务批量清理')
    if (!ids.length || busy) return
    setBusy(true)
    try {
      const res = await api<{ count: number; skipped?: { id: string; error: string }[] }>('POST', '/tasks/bulk-cancel', {
        taskIds: ids,
        cancelReason: why,
      })
      const skipCount = res.skipped?.length ?? 0
      notify(
        skipCount
          ? t('已取消 {n} 项，跳过 {s} 项', { n: res.count, s: skipCount })
          : tp('已取消 {n} 项历史任务', res.count),
      )
      setSelected(new Set())
      setReason('')
      setOpen(false)
      onDone()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  const resumeSelected = async () => {
    const ids = [...selected]
    if (!ids.length || busy) return
    setBusy(true)
    try {
      let ok = 0
      for (const id of ids) {
        await api('POST', `/tasks/${encodeURIComponent(id)}/resume-dispatch`, {})
        ok++
      }
      notify(tp('已恢复 {n} 项任务的自动调度', ok))
      setSelected(new Set())
      setOpen(false)
      onDone()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <button
        type="button"
        onClick={() => {
          setSelected(new Set())
          setOpen(true)
        }}
        className="flex w-full items-center justify-between gap-2 rounded-control border border-border bg-muted/40 px-3 py-2 text-left text-[12px] text-foreground transition-colors hover:bg-accent"
      >
        <span className="min-w-0 truncate">{tp('有 {n} 项历史遗留任务暂未自动调度', legacy.length)}</span>
        <span className="shrink-0 font-medium text-brand">{t('批量处理')}</span>
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-h-[85dvh] max-w-xl overflow-hidden flex flex-col">
          <DialogHeader>
            <DialogTitle>{t('整理历史遗留任务')}</DialogTitle>
            <DialogDescription>
              {t('这些任务在升级前创建，已默认暂停自动调度。你可以选择恢复调度交给团队继续做，或批量取消归档。')}
            </DialogDescription>
          </DialogHeader>
          <div className="flex items-center justify-between gap-2 border-b border-border pb-2 text-[12px]">
            <button type="button" onClick={selectAll} className="inline-flex items-center gap-1.5 text-brand hover:underline">
              <CheckSquare className="size-3.5" />
              {selected.size === legacy.length ? t('取消全选') : t('全选')} ({selected.size}/{legacy.length})
            </button>
          </div>
          <ul className="min-h-0 flex-1 divide-y divide-border overflow-y-auto pr-1">
            {legacy.map((x) => (
              <li key={x.id} className="flex items-start gap-2.5 py-2.5 text-[13px]">
                <input
                  type="checkbox"
                  checked={selected.has(x.id)}
                  onChange={() => toggle(x.id)}
                  className="mt-1 size-4 shrink-0 accent-brand"
                />
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium">{x.reading?.title || workTitle(x.title)}</p>
                  <p className="mt-0.5 text-[12px] text-muted-foreground tabular-nums">
                    {[x.assignee?.name || t('未分配'), x.groupName, fmtDateTime(x.lastActiveAt || x.updatedAt)].filter(Boolean).join(' · ')}
                  </p>
                </div>
              </li>
            ))}
          </ul>
          <input
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder={t('批量取消原因（选填，默认“历史遗留任务批量清理”）')}
            className="h-9 rounded-control border border-border bg-card px-3 text-[13px] outline-none focus:border-input"
          />
          <DialogFooter className="gap-2">
            <Button variant="outline" disabled={!selected.size || busy} onClick={resumeSelected}>
              <Play className="size-3.5" />
              {t('恢复调度')}
            </Button>
            <Button variant="destructive" disabled={!selected.size || busy} onClick={bulkCancel}>
              <Trash2 className="size-3.5" />
              {t('批量取消')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
