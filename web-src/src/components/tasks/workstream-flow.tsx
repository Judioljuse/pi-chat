import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { ArrowUpRight } from 'lucide-react'
import { fmtDateTime } from '@/lib/format'
import { t, tp } from '@/lib/t'
import { cn } from '@/lib/utils'
import { attention, closed, sourcePath, type WorkGoal, type WorkPart } from '@/lib/work-goals'
import { DeliverableInlineBar, type TaskDeliverable } from './task-deliverables'
import type { TaskRenderer } from './task-row'

interface FlowEdge {
  from: string
  to: string
  declared: boolean
  state: 'past' | 'handed' | 'waiting' | 'stuck'
}

interface FlowGraph {
  columns: WorkPart[][]
  edges: FlowEdge[]
}

function buildFlowGraph(parts: WorkPart[]): FlowGraph {
  const byKey = new Map<string, WorkPart>()
  const byTaskId = new Map<string, string>()
  const byPlanStep = new Map<string, string>()
  for (const p of parts) {
    byKey.set(p.key, p)
    if (p.task?.id) byTaskId.set(p.task.id, p.key)
    if (p.plan && p.step) byPlanStep.set(`${p.plan.id}/${p.step.key}`, p.key)
  }

  const edges: FlowEdge[] = []
  const edgeSet = new Set<string>()
  const depsOf = new Map<string, string[]>()
  const pushEdge = (from: string, to: string, declared: boolean) => {
    if (!from || !to || from === to || !byKey.has(from) || !byKey.has(to)) return
    const sig = `${from}>${to}`
    if (edgeSet.has(sig)) return
    edgeSet.add(sig)
    const src = byKey.get(from)!
    const dst = byKey.get(to)!
    const state: FlowEdge['state'] = closed(dst.phase)
      ? 'past'
      : attention(src.phase)
        ? 'stuck'
        : closed(src.phase)
          ? 'handed'
          : 'waiting'
    edges.push({ from, to, declared, state })
    const list = depsOf.get(to) ?? []
    list.push(from)
    depsOf.set(to, list)
  }

  for (const p of parts) {
    if (p.task?.dependsOn?.length) {
      for (const depId of p.task.dependsOn) {
        const from = byTaskId.get(depId)
        if (from) pushEdge(from, p.key, true)
      }
    }
    if (p.task?.reviewOf) {
      const from = byTaskId.get(p.task.reviewOf)
      if (from) pushEdge(from, p.key, true)
    }
    if (p.task?.reworkOf) {
      const from = byTaskId.get(p.task.reworkOf)
      if (from) pushEdge(from, p.key, true)
    }
    if (p.plan && p.step?.needs?.length) {
      for (const need of p.step.needs) {
        const from = byPlanStep.get(`${p.plan.id}/${need}`)
        if (from) pushEdge(from, p.key, true)
      }
    }
  }

  // Topological level assignment with cycle safety.
  const ordered = [...parts].sort(
    (a, b) => (a.task?.createdAt || 0) - (b.task?.createdAt || 0) || a.key.localeCompare(b.key),
  )
  const level = new Map<string, number>()
  const visiting = new Set<string>()
  const getLevel = (key: string): number => {
    if (level.has(key)) return level.get(key)!
    if (visiting.has(key)) return 0
    visiting.add(key)
    let best = 0
    for (const from of depsOf.get(key) ?? []) {
      best = Math.max(best, getLevel(from) + 1)
    }
    visiting.delete(key)
    level.set(key, best)
    return best
  }

  let columns: WorkPart[][] = []
  if (edges.length > 0) {
    for (const p of ordered) getLevel(p.key)
    const maxCol = Math.max(0, ...level.values())
    columns = Array.from({ length: maxCol + 1 }, () => [])
    for (const p of ordered) columns[level.get(p.key) ?? 0].push(p)
    // Link adjacent columns gently when a node has no declared incoming edge.
    for (let ci = 1; ci < columns.length; ci++) {
      for (const dst of columns[ci]) {
        if ((depsOf.get(dst.key) ?? []).length === 0 && columns[ci - 1].length > 0) {
          pushEdge(columns[ci - 1][0].key, dst.key, false)
        }
      }
    }
  } else {
    // Pure chronological fallback when no explicit dependency links exist yet.
    columns = ordered.map((p) => [p])
    for (let i = 1; i < ordered.length; i++) {
      pushEdge(ordered[i - 1].key, ordered[i].key, false)
    }
  }

  return { columns: columns.filter((c) => c.length > 0), edges }
}

interface ArrowGeom {
  key: string
  d: string
  head: string
  color: string
  width: number
  dashed: boolean
}

export function WorkstreamFlow({
  goal,
  deliverablesByTask,
  onPreview,
  render,
  phaseTag,
}: {
  goal: WorkGoal
  deliverablesByTask: Record<string, TaskDeliverable[]>
  onPreview: (d: TaskDeliverable) => void
  render: TaskRenderer
  phaseTag: (phase: WorkPart['phase']) => React.ReactNode
}) {
  const graph = useMemo(() => buildFlowGraph(goal.parts), [goal.parts])
  const defaultSelected = useMemo(
    () => goal.parts.find((p) => !closed(p.phase))?.key ?? goal.parts[goal.parts.length - 1]?.key ?? '',
    [goal.parts],
  )
  const [selectedKey, setSelectedKey] = useState(defaultSelected)
  const active = goal.parts.find((p) => p.key === selectedKey) ?? goal.parts[0]
  const canvasRef = useRef<HTMLDivElement>(null)
  const [arrows, setArrows] = useState<ArrowGeom[]>([])
  const [svgSize, setSvgSize] = useState({ w: 0, h: 0 })

  useLayoutEffect(() => {
    const el = canvasRef.current
    if (!el) return
    const draw = () => {
      const base = el.getBoundingClientRect()
      const rects = new Map<string, { left: number; right: number; cy: number }>()
      for (const n of el.querySelectorAll<HTMLElement>('[data-flow-node]')) {
        const r = n.getBoundingClientRect()
        rects.set(n.dataset.flowNode!, {
          left: r.left - base.left,
          right: r.right - base.left,
          cy: r.top - base.top + r.height / 2,
        })
      }
      const next: ArrowGeom[] = []
      for (const e of graph.edges) {
        const a = rects.get(e.from)
        const b = rects.get(e.to)
        if (!a || !b) continue
        const x1 = a.right
        const y1 = a.cy
        const x2 = b.left - 2
        const y2 = b.cy
        const mx = x1 + (x2 - x1) * 0.52
        const isActive = active?.key === e.from || active?.key === e.to
        const color = isActive
          ? 'var(--brand)'
          : e.state === 'stuck'
            ? 'var(--destructive)'
            : e.state === 'waiting'
              ? 'var(--warning)'
              : e.state === 'handed'
                ? 'var(--brand)'
                : 'var(--muted-foreground)'
        const d =
          x2 > x1 + 8
            ? `M ${x1} ${y1} C ${mx} ${y1}, ${mx} ${y2}, ${x2} ${y2}`
            : `M ${x1} ${y1} L ${x1 + 12} ${y1} L ${x1 + 12} ${y2} L ${x2} ${y2}`
        const head = `M ${x2 - 6} ${y2 - 4} L ${x2 + 1} ${y2} L ${x2 - 6} ${y2 + 4} Z`
        next.push({
          key: `${e.from}>${e.to}`,
          d,
          head,
          color,
          width: isActive ? 2.2 : 1.6,
          dashed: !e.declared,
        })
      }
      setArrows(next)
      setSvgSize({ w: Math.ceil(el.scrollWidth), h: Math.ceil(el.scrollHeight) })
    }
    draw()
    const ro = new ResizeObserver(draw)
    ro.observe(el)
    return () => ro.disconnect()
  }, [graph, active?.key])

  if (!active) return null
  const activeDelivs = active.task ? deliverablesByTask[active.task.id] ?? [] : []

  return (
    <section className="space-y-3 rounded-card border border-border bg-card p-4" aria-label={t('主线流程')}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-[14px] font-semibold text-foreground">{t('主线流程（从左到右）')}</h3>
        <div className="flex flex-wrap items-center gap-3 text-[12px] text-muted-foreground">
          <span className="inline-flex items-center gap-1.5">
            <span className="inline-block h-0.5 w-4 bg-brand" />
            {t('前置依赖')}
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="inline-block h-0 w-4 border-t-2 border-dashed border-muted-foreground" />
            {t('时间衔接')}
          </span>
          <span>{t('点击节点查看详情')}</span>
        </div>
      </div>

      <div className="overflow-x-auto pb-2 pt-1">
        <div ref={canvasRef} className="relative flex w-max min-w-full items-center gap-7 px-1 py-1">
          <svg
            className="pointer-events-none absolute top-0 left-0 overflow-visible"
            width={svgSize.w}
            height={svgSize.h}
            aria-hidden="true"
          >
            {arrows.map((a) => (
              <g key={a.key}>
                <path
                  d={a.d}
                  fill="none"
                  stroke={a.color}
                  strokeWidth={a.width}
                  strokeDasharray={a.dashed ? '5 4' : undefined}
                />
                <path d={a.head} fill={a.color} />
              </g>
            ))}
          </svg>
          {graph.columns.map((col, ci) => (
            <div key={ci} className="relative z-10 flex w-[176px] shrink-0 flex-col gap-3">
              {col.map((part, ri) => {
                const isSel = part.key === active.key
                const count = part.task ? (deliverablesByTask[part.task.id] ?? []).filter((d) => d.kind !== 'evidence').length : 0
                const stageLabel = col.length > 1 ? t('阶段 {n}', { n: `${ci + 1}${String.fromCharCode(65 + ri)}` }) : t('阶段 {n}', { n: ci + 1 })
                return (
                  <button
                    key={part.key}
                    type="button"
                    data-flow-node={part.key}
                    aria-pressed={isSel}
                    onClick={() => setSelectedKey(part.key)}
                    className={cn(
                      'flex w-full flex-col gap-2 rounded-control border p-3 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand',
                      isSel ? 'border-brand bg-brand-light' : 'border-border bg-card hover:bg-accent/50',
                    )}
                  >
                    <div className="flex items-center justify-between gap-1.5">
                      <span className="text-[12px] text-muted-foreground tabular-nums">{stageLabel}</span>
                      {phaseTag(part.phase)}
                    </div>
                    <div className="line-clamp-2 text-[13px] font-semibold leading-5 text-foreground">{part.title}</div>
                    <div className="flex items-center justify-between gap-2 text-[12px] text-muted-foreground tabular-nums">
                      <span className="truncate">{part.person || t('未分配')}</span>
                      {count > 0 && <span className="shrink-0">{tp('{n} 份交付', count)}</span>}
                    </div>
                  </button>
                )
              })}
            </div>
          ))}
        </div>
      </div>

      <div className="space-y-2 border-t border-border pt-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h4 className="text-[14px] font-semibold text-foreground">{active.title}</h4>
          {phaseTag(active.phase)}
        </div>
        {active.progress && <p className="text-[13px] leading-5 text-body">{active.progress}</p>}
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] text-muted-foreground tabular-nums">
          <span>{t('负责人：{name}', { name: active.person || t('未分配') })}</span>
          {active.task?.updatedAt ? <span>{fmtDateTime(active.task.updatedAt)}</span> : null}
          {active.task?.deliverySeq ? (
            <a
              href={sourcePath(active.task.groupId, active.task.deliverySeq)}
              className="inline-flex items-center gap-1 font-medium text-brand hover:underline"
            >
              {t('原消息')} #{active.task.deliverySeq}
              <ArrowUpRight className="size-3.5" />
            </a>
          ) : null}
        </div>
        <DeliverableInlineBar items={activeDelivs} label={t('本步交付')} onPreview={onPreview} />
        {active.task && (
          <details className="pt-1">
            <summary className="cursor-pointer list-none text-[12px] font-medium text-brand hover:underline [&::-webkit-details-marker]:hidden">
              {t('展开任务详情与操作')}
            </summary>
            <ul className="mt-2">{render(active.task, { text: active.progress, personId: active.personId, goal: goal.title })}</ul>
          </details>
        )}
      </div>
    </section>
  )
}
