import { useEffect, useState } from 'react'
import { ArrowUpRight, ChevronDown, Code2, FileCheck2, FileText, Image as ImageIcon, ShieldCheck, Table2 } from 'lucide-react'
import { canPreview, FilePreview } from '@/components/chat/file-preview'
import { api } from '@/lib/api'
import { fmtDateTime, fmtSize } from '@/lib/format'
import { t, tp } from '@/lib/t'
import type { FileRef } from '@/lib/types'
import { cn } from '@/lib/utils'
import { sourcePath, workTitle, type WorkGoal } from '@/lib/work-goals'

export type DeliverableKind = 'interactive' | 'report' | 'data' | 'chart' | 'evidence' | 'other'

export interface TaskDeliverable {
  fileId: string
  taskId?: string
  groupId: string
  name: string
  title: string
  kind: DeliverableKind
  mime: string
  size: number
  seq: number
  uploaderId?: string
  uploaderName?: string
  cycleNo?: number
  createdAt?: number
  explicit?: boolean
}

export function deliverableToFileRef(d: TaskDeliverable): FileRef {
  return { id: d.fileId, name: d.name, mime: d.mime, size: d.size }
}

export function DeliverableIcon({ kind, className }: { kind: DeliverableKind; className?: string }) {
  const cls = cn('size-3.5 shrink-0', className)
  if (kind === 'interactive') return <Code2 className={cls} />
  if (kind === 'data') return <Table2 className={cls} />
  if (kind === 'chart') return <ImageIcon className={cls} />
  if (kind === 'evidence') return <ShieldCheck className={cls} />
  return <FileText className={cls} />
}

export function kindText(kind: DeliverableKind) {
  if (kind === 'interactive') return t('交互页')
  if (kind === 'data') return t('明细表')
  if (kind === 'chart') return t('图表')
  if (kind === 'evidence') return t('核查依据')
  return t('报告')
}

export function useTaskDeliverables(taskIds: string[], version: number) {
  const key = [...new Set(taskIds.filter(Boolean))].sort().join(',')
  const [map, setMap] = useState<Record<string, TaskDeliverable[]>>({})
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    if (!key || __PICHAT_DEMO__) {
      setMap({})
      return
    }
    const ac = new AbortController()
    setLoading(true)
    api<{ deliverables?: Record<string, TaskDeliverable[]> }>(
      'GET',
      '/tasks/deliverables?ids=' + encodeURIComponent(key),
      undefined,
      { signal: ac.signal },
    )
      .then((res) => {
        if (!ac.signal.aborted) setMap(res.deliverables ?? {})
      })
      .catch(() => {
        if (!ac.signal.aborted) setMap({})
      })
      .finally(() => {
        if (!ac.signal.aborted) setLoading(false)
      })
    return () => ac.abort()
  }, [key, version])

  return { map, loading }
}

export function mergeDeliverables(map: Record<string, TaskDeliverable[]>, taskIds: string[]): TaskDeliverable[] {
  const byFile = new Map<string, TaskDeliverable>()
  for (const tid of taskIds) {
    for (const item of map[tid] ?? []) {
      const prev = byFile.get(item.fileId)
      if (!prev || (!prev.explicit && item.explicit)) byFile.set(item.fileId, item)
    }
  }
  return [...byFile.values()].sort((a, b) => {
    const ea = a.kind === 'evidence'
    const eb = b.kind === 'evidence'
    if (ea !== eb) return ea ? 1 : -1
    if (!!a.explicit !== !!b.explicit) return a.explicit ? -1 : 1
    return (b.createdAt || 0) - (a.createdAt || 0)
  })
}

export function DeliverableInlineBar({
  items,
  label,
  max = 4,
  onPreview,
  className,
}: {
  items: TaskDeliverable[]
  label?: string
  max?: number
  onPreview: (d: TaskDeliverable) => void
  className?: string
}) {
  const primary = items.filter((d) => d.kind !== 'evidence').slice(0, max)
  if (!primary.length) return null
  return (
    <div className={cn('flex flex-wrap items-center gap-x-1 gap-y-1.5', className)}>
      {label && <span className="mr-1 text-[12px] font-medium text-muted-foreground">{label}</span>}
      {primary.map((d, i) => (
        <span key={d.fileId} className="inline-flex max-w-full items-center gap-1">
          {i > 0 && (
            <span className="px-0.5 text-[12px] text-muted-foreground" aria-hidden="true">
              ·
            </span>
          )}
          <button
            type="button"
            onClick={() => onPreview(d)}
            className="inline-flex max-w-full items-center gap-1 rounded-chip px-1.5 py-0.5 text-[13px] font-medium text-brand transition-colors hover:bg-brand-light hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand"
          >
            <DeliverableIcon kind={d.kind} />
            <span className="truncate">{d.title || d.name}</span>
          </button>
        </span>
      ))}
    </div>
  )
}

export function DeliverablesPanel({
  goal,
  items,
  onPreview,
}: {
  goal: WorkGoal
  items: TaskDeliverable[]
  onPreview: (d: TaskDeliverable) => void
}) {
  const primary = items.filter((d) => d.kind !== 'evidence')
  const evidence = items.filter((d) => d.kind === 'evidence')
  const messageDeliveries = goal.tasks.filter((x) => x.deliverySeq).sort((a, b) => b.updatedAt - a.updatedAt)

  if (!items.length && !messageDeliveries.length) {
    return <p className="text-[12px] text-muted-foreground">{t('还没有关联交付原文。')}</p>
  }

  return (
    <section className="space-y-3">
      {primary.length > 0 && (
        <div className="divide-y divide-border rounded-card border border-border bg-card px-4">
          {primary.map((d) => {
            const ref = deliverableToFileRef(d)
            const previewable = canPreview(ref)
            return (
              <div key={d.fileId} className="flex flex-wrap items-center justify-between gap-3 py-3 text-[13px]">
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <DeliverableIcon kind={d.kind} className="text-brand" />
                    <span className="font-semibold text-foreground">{d.title || d.name}</span>
                    <span className="rounded-sm bg-muted px-1.5 py-0.5 text-[12px] font-medium text-muted-foreground">
                      {kindText(d.kind)}
                    </span>
                  </div>
                  <p className="truncate text-[12px] text-muted-foreground tabular-nums">
                    {[d.name, fmtSize(d.size), d.uploaderName, d.createdAt ? fmtDateTime(d.createdAt) : ''].filter(Boolean).join(' · ')}
                  </p>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  {previewable && (
                    <button
                      type="button"
                      onClick={() => onPreview(d)}
                      className="inline-flex h-8 items-center rounded-control border border-border bg-card px-2.5 text-[12px] font-medium text-foreground transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand"
                    >
                      {t('在线预览')}
                    </button>
                  )}
                  {d.seq > 0 && (
                    <a
                      href={sourcePath(d.groupId, d.seq)}
                      className="inline-flex h-8 items-center gap-1 rounded-control px-2 text-[12px] font-medium text-brand hover:bg-accent hover:underline"
                    >
                      {t('原消息')} #{d.seq}
                      <ArrowUpRight className="size-3.5" />
                    </a>
                  )}
                </div>
              </div>
            )
          })}
        </div>
      )}

      {messageDeliveries.length > 0 && (
        <div className="divide-y divide-border rounded-card border border-border bg-card px-4">
          {messageDeliveries.map((task) => (
            <div className="flex flex-wrap items-center gap-3 py-3 text-[13px]" key={task.id}>
              <FileCheck2 className="size-4 shrink-0 text-brand" />
              <div className="min-w-32 flex-1">
                <p className="font-medium">{task.reading?.title || workTitle(task.title)}</p>
                {!!task.reading?.delivery && <p className="text-body">{task.reading.delivery}</p>}
                <p className="text-[12px] text-muted-foreground">
                  {[
                    task.deliveredName,
                    task.freezeReason
                      ? t('待重新核对')
                      : task.reviewedBy
                        ? t('已独立审核')
                        : task.independentReview
                          ? t('待独立审核')
                          : t('已提交'),
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                </p>
              </div>
              <a
                className="inline-flex items-center gap-1 font-medium text-brand hover:underline"
                href={sourcePath(task.groupId, task.deliverySeq!)}
              >
                {t('查看交付')} #{task.deliverySeq}
                <ArrowUpRight className="size-3.5" />
              </a>
            </div>
          ))}
        </div>
      )}

      {evidence.length > 0 && (
        <details className="rounded-card border border-border bg-muted/35">
          <summary className="flex cursor-pointer list-none items-center gap-2 px-3.5 py-2.5 text-[12px] font-medium text-muted-foreground hover:text-foreground [&::-webkit-details-marker]:hidden">
            <ShieldCheck className="size-3.5 shrink-0" />
            <span>{tp('核查依据（{n} 项）', evidence.length)}</span>
            <ChevronDown className="ml-auto size-4" />
          </summary>
          <div className="divide-y divide-border border-t border-border px-3.5">
            {evidence.map((d) => (
              <div key={d.fileId} className="flex flex-wrap items-center justify-between gap-2 py-2.5 text-[12px]">
                <div className="min-w-0 flex-1">
                  <p className="truncate font-mono font-medium text-foreground">{d.name}</p>
                  <p className="text-muted-foreground tabular-nums">{[fmtSize(d.size), d.uploaderName].filter(Boolean).join(' · ')}</p>
                </div>
                <button
                  type="button"
                  onClick={() => onPreview(d)}
                  className="inline-flex h-7 items-center rounded-control border border-border bg-card px-2.5 text-[12px] font-medium text-foreground hover:bg-accent"
                >
                  {t('查看')}
                </button>
              </div>
            ))}
          </div>
        </details>
      )}
    </section>
  )
}

export function DeliverablePreviewModal({
  file,
  onClose,
}: {
  file: TaskDeliverable | null
  onClose: () => void
}) {
  if (!file) return null
  return <FilePreview f={deliverableToFileRef(file)} open onOpenChange={(v) => !v && onClose()} />
}
