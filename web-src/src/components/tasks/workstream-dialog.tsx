import { useState } from 'react'
import { FolderPlus, GitFork, Plus } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { api } from '@/lib/api'
import { fail, notify } from '@/lib/store'
import { t } from '@/lib/t'
import { cn } from '@/lib/utils'
import type { WorkGoal, Workstream } from '@/lib/work-goals'

export function CreateWorkstreamButton({ onDone }: { onDone: () => void }) {
  const [open, setOpen] = useState(false)
  const [title, setTitle] = useState('')
  const [summary, setSummary] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!title.trim() || busy) return
    setBusy(true)
    try {
      await api('POST', '/workstreams', { title: title.trim(), summary: summary.trim() })
      notify(t('主线已创建'))
      setTitle('')
      setSummary('')
      setOpen(false)
      onDone()
    } catch (err) {
      fail(err)
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="inline-flex h-8 shrink-0 items-center gap-1 rounded-control border border-border bg-card px-2.5 text-[12px] font-medium text-foreground transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand"
      >
        <Plus className="size-3.5 text-brand" />
        {t('新建主线')}
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t('新建主线')}</DialogTitle>
            <DialogDescription>{t('跨工作区归拢多轮协作和任务，方便持续跟踪每次迭代进展。')}</DialogDescription>
          </DialogHeader>
          <form onSubmit={submit} className="space-y-3">
            <label className="grid gap-1 text-[13px]">
              <span className="font-medium">{t('主线标题')}</span>
              <input
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                maxLength={120}
                placeholder={t('例如：多因子组合判优与 LightGBM 策略验证')}
                className="h-9 rounded-control border border-border bg-background px-3 text-[13px]"
                required
              />
            </label>
            <label className="grid gap-1 text-[13px]">
              <span className="font-medium">{t('目标摘要（选填）')}</span>
              <textarea
                value={summary}
                onChange={(e) => setSummary(e.target.value)}
                maxLength={500}
                rows={3}
                className="rounded-control border border-border bg-background px-3 py-2 text-[13px]"
              />
            </label>
            <div className="flex justify-end gap-2 pt-1">
              <Button type="button" variant="outline" size="sm" onClick={() => setOpen(false)}>
                {t('取消')}
              </Button>
              <Button type="submit" size="sm" disabled={busy || !title.trim()}>
                {t('创建')}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>
    </>
  )
}

export function AttachWorkstreamButton({
  goal,
  workstreams,
  onDone,
}: {
  goal: WorkGoal
  workstreams: Workstream[]
  onDone: () => void
}) {
  const [open, setOpen] = useState(false)
  const [newTitle, setNewTitle] = useState('')
  const [busy, setBusy] = useState(false)
  const active = workstreams.filter((w) => w.status === 'active')

  const taskIds = goal.tasks.map((x) => x.id)
  const swarmIds = goal.plans.map((p) => p.id)

  const attachTo = async (wsId: string) => {
    if (busy) return
    setBusy(true)
    try {
      await api('PATCH', `/workstreams/${encodeURIComponent(wsId)}`, { addTaskIds: taskIds, addSwarmIds: swarmIds })
      notify(t('已归入主线'))
      setOpen(false)
      onDone()
    } catch (err) {
      fail(err)
    } finally {
      setBusy(false)
    }
  }

  const createAndAttach = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!newTitle.trim() || busy) return
    setBusy(true)
    try {
      await api('POST', '/workstreams', { title: newTitle.trim(), taskIds, swarmIds })
      notify(t('已新建并归入主线'))
      setNewTitle('')
      setOpen(false)
      onDone()
    } catch (err) {
      fail(err)
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="inline-flex h-7 shrink-0 items-center gap-1 rounded-control border border-border bg-card px-2 text-[12px] font-medium text-body transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand"
      >
        <FolderPlus className="size-3.5 text-brand" />
        {goal.workstreamId ? t('切换主线') : t('归入主线')}
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{goal.workstreamId ? t('切换主线') : t('归入主线')}</DialogTitle>
            <DialogDescription>{t('将当前任务、关联协作及其子协作原地合并到同一条主线，不中断正在运行的作业。')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            {active.length > 0 && (
              <div className="max-h-56 space-y-1.5 overflow-y-auto">
                {active.map((w) => {
                  const isCurrent = w.id === goal.workstreamId
                  return (
                    <button
                      key={w.id}
                      type="button"
                      disabled={busy || isCurrent}
                      onClick={() => attachTo(w.id)}
                      className={cn(
                        'flex w-full items-center gap-2 rounded-control border px-3 py-2 text-left text-[13px] transition-colors hover:bg-accent disabled:opacity-60',
                        isCurrent ? 'border-brand bg-brand-light' : 'border-border bg-card',
                      )}
                    >
                      <GitFork className="size-3.5 shrink-0 text-brand" />
                      <span className="min-w-0 flex-1 truncate font-medium">{w.title}</span>
                      {isCurrent && <span className="text-[12px] text-brand">{t('当前')}</span>}
                    </button>
                  )
                })}
              </div>
            )}
            <form onSubmit={createAndAttach} className="space-y-2 border-t border-border pt-3">
              <div className="text-[12px] font-medium text-muted-foreground">{t('或新建一条主线并立即归入')}</div>
              <div className="flex gap-2">
                <input
                  value={newTitle}
                  onChange={(e) => setNewTitle(e.target.value)}
                  maxLength={120}
                  placeholder={t('输入主线名称')}
                  className="h-9 min-w-0 flex-1 rounded-control border border-border bg-background px-3 text-[13px]"
                />
                <Button type="submit" size="sm" disabled={busy || !newTitle.trim()}>
                  {t('创建并归入')}
                </Button>
              </div>
            </form>
          </div>
        </DialogContent>
      </Dialog>
    </>
  )
}
