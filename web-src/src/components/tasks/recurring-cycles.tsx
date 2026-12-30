import { useEffect, useState } from 'react'
import { ArrowUpRight, LoaderCircle } from 'lucide-react'
import { api, errorText } from '@/lib/api'
import { fmtDateTime } from '@/lib/format'
import { t, tp } from '@/lib/t'
import { sourcePath } from '@/lib/work-goals'
import { DeliverableInlineBar, type TaskDeliverable } from './task-deliverables'

interface CycleEntry {
  cycleNo: number
  status: string
  summary: string
  deliverySeq: number
  deliverables: TaskDeliverable[]
  actorId: string
  completedAt: number
  nextAt: number
}

export function RecurringCycles({
  taskId,
  groupId,
  version,
  onPreview,
}: {
  taskId: string
  groupId: string
  version: number
  onPreview: (d: TaskDeliverable) => void
}) {
  const [cycles, setCycles] = useState<CycleEntry[] | null>(null)
  const [err, setErr] = useState('')

  useEffect(() => {
    if (!taskId || __PICHAT_DEMO__) {
      setCycles([])
      return
    }
    const ac = new AbortController()
    api<{ cycles?: CycleEntry[] }>('GET', `/tasks/${encodeURIComponent(taskId)}/cycles`, undefined, { signal: ac.signal })
      .then((res) => {
        if (!ac.signal.aborted) {
          setCycles(res.cycles ?? [])
          setErr('')
        }
      })
      .catch((e) => {
        if (!ac.signal.aborted) setErr(errorText(e))
      })
    return () => ac.abort()
  }, [taskId, version])

  if (err) return <p className="text-[12px] text-destructive">{err}</p>
  if (cycles === null) return <LoaderCircle className="size-4 animate-spin text-muted-foreground" aria-label={t('加载中')} />
  if (!cycles.length) {
    return (
      <section className="rounded-card border border-border bg-card p-4">
        <p className="text-[13px] text-muted-foreground">{t('还没有已完成的历史轮次记录。')}</p>
      </section>
    )
  }

  return (
    <section className="divide-y divide-border rounded-card border border-border bg-card px-4">
      {cycles.map((c, idx) => (
        <div key={`${c.cycleNo}-${c.completedAt}-${idx}`} className="flex flex-wrap items-start justify-between gap-3 py-3 text-[13px]">
          <div className="min-w-0 flex-1 space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <span className="rounded-sm bg-brand-light px-1.5 py-0.5 text-[12px] font-medium text-brand tabular-nums">
                {tp('第 {n} 轮', c.cycleNo || cycles.length - idx)}
              </span>
              <span className="inline-flex items-center gap-1 rounded-sm bg-success/10 px-1.5 py-0.5 text-[12px] font-medium text-success">
                <span className="size-1.5 rounded-full bg-current" />
                {t('已完成')}
              </span>
              {c.completedAt > 0 && <span className="text-[12px] text-muted-foreground tabular-nums">{fmtDateTime(c.completedAt)}</span>}
            </div>
            {c.summary && <p className="text-[13px] leading-5 text-body">{c.summary}</p>}
            <DeliverableInlineBar items={c.deliverables ?? []} onPreview={onPreview} />
          </div>
          {c.deliverySeq > 0 && (
            <a
              href={sourcePath(groupId, c.deliverySeq)}
              className="inline-flex shrink-0 items-center gap-1 text-[12px] font-medium text-brand hover:underline"
            >
              {t('原消息')} #{c.deliverySeq}
              <ArrowUpRight className="size-3.5" />
            </a>
          )}
        </div>
      ))}
    </section>
  )
}
