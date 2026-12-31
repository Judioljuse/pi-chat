import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ArrowUpRight, Maximize2, Minus, Plus, RotateCcw } from 'lucide-react'
import {
  buildFlowGraph,
  FLOW_NODE_H,
  FLOW_NODE_W,
  FLOW_PAD,
  type FlowEdge,
  type FlowNodePos,
} from '@/lib/flow-graph'
import { fmtDateTime } from '@/lib/format'
import { t, tp } from '@/lib/t'
import { cn } from '@/lib/utils'
import { closed, sourcePath, type WorkGoal, type WorkJob, type WorkLiveTurn, type WorkPart } from '@/lib/work-goals'
import { matchTaskExecution } from '@/lib/live-execution'
import { ExecutionNodePill, LiveExecutionStrip } from './live-execution'
import { DeliverableInlineBar, type TaskDeliverable } from './task-deliverables'
import type { TaskRenderer } from './task-row'

const MIN_ZOOM = 0.3
const MAX_ZOOM = 1.8
const DRAG_THRESHOLD = 5

function storageKey(goalId: string) {
  return `pichat:flow-pos:${goalId}`
}

function loadSavedPositions(goalId: string): Record<string, FlowNodePos> {
  try {
    const raw = localStorage.getItem(storageKey(goalId))
    if (!raw) return {}
    const parsed = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object') return {}
    const out: Record<string, FlowNodePos> = {}
    for (const [k, v] of Object.entries(parsed)) {
      const pos = v as { x?: unknown; y?: unknown }
      if (typeof pos?.x === 'number' && Number.isFinite(pos.x) && typeof pos?.y === 'number' && Number.isFinite(pos.y)) {
        out[k] = { x: pos.x, y: pos.y }
      }
    }
    return out
  } catch {
    return {}
  }
}

function savePositions(goalId: string, pos: Record<string, FlowNodePos>) {
  try {
    if (Object.keys(pos).length === 0) localStorage.removeItem(storageKey(goalId))
    else localStorage.setItem(storageKey(goalId), JSON.stringify(pos))
  } catch {
    // ignore private mode / quota failures
  }
}

function clamp(v: number, min: number, max: number) {
  return Math.max(min, Math.min(max, v))
}

function computeEdgePath(src: FlowNodePos, dst: FlowNodePos) {
  const sCx = src.x + FLOW_NODE_W / 2
  const sCy = src.y + FLOW_NODE_H / 2
  const dCx = dst.x + FLOW_NODE_W / 2
  const dCy = dst.y + FLOW_NODE_H / 2

  // Standard left -> right flow.
  if (dst.x >= src.x + FLOW_NODE_W - 12) {
    const x1 = src.x + FLOW_NODE_W
    const y1 = sCy
    const x2 = dst.x - 2
    const y2 = dCy
    const dx = Math.max(28, (x2 - x1) * 0.5)
    return {
      d: `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`,
      head: `M ${x2 - 7} ${y2 - 4} L ${x2 + 1} ${y2} L ${x2 - 7} ${y2 + 4} Z`,
    }
  }
  // Right -> left when user drags a target node to the left of its source.
  if (src.x >= dst.x + FLOW_NODE_W - 12) {
    const x1 = src.x
    const y1 = sCy
    const x2 = dst.x + FLOW_NODE_W + 2
    const y2 = dCy
    const dx = Math.max(28, (x1 - x2) * 0.5)
    return {
      d: `M ${x1} ${y1} C ${x1 - dx} ${y1}, ${x2 + dx} ${y2}, ${x2} ${y2}`,
      head: `M ${x2 + 7} ${y2 - 4} L ${x2 - 1} ${y2} L ${x2 + 7} ${y2 + 4} Z`,
    }
  }
  // Vertically aligned nodes.
  if (dCy >= sCy) {
    const x1 = sCx
    const y1 = src.y + FLOW_NODE_H
    const x2 = dCx
    const y2 = dst.y - 2
    const dy = Math.max(20, (y2 - y1) * 0.5)
    return {
      d: `M ${x1} ${y1} C ${x1} ${y1 + dy}, ${x2} ${y2 - dy}, ${x2} ${y2}`,
      head: `M ${x2 - 4} ${y2 - 7} L ${x2} ${y2 + 1} L ${x2 + 4} ${y2 - 7} Z`,
    }
  }
  const x1 = sCx
  const y1 = src.y
  const x2 = dCx
  const y2 = dst.y + FLOW_NODE_H + 2
  const dy = Math.max(20, (y1 - y2) * 0.5)
  return {
    d: `M ${x1} ${y1} C ${x1} ${y1 - dy}, ${x2} ${y2 + dy}, ${x2} ${y2}`,
    head: `M ${x2 - 4} ${y2 + 7} L ${x2} ${y2 - 1} L ${x2 + 4} ${y2 + 7} Z`,
  }
}

function edgeColor(e: FlowEdge, isActive: boolean) {
  if (isActive) return 'var(--brand)'
  if (e.state === 'stuck') return 'var(--destructive)'
  if (e.state === 'waiting') return 'var(--warning)'
  if (e.state === 'handed') return 'var(--brand)'
  return 'var(--muted-foreground)'
}

function edgeDash(kind: FlowEdge['kind']) {
  if (kind === 'seq') return '6 4'
  if (kind === 'hierarchy') return '2 4'
  return undefined
}

export function WorkstreamFlow({
  goal,
  allTasks = [],
  jobs = [],
  working = [],
  deliverablesByTask,
  onPreview,
  render,
  phaseTag,
}: {
  goal: WorkGoal
  allTasks?: import('@/lib/tasks').Task[]
  jobs?: WorkJob[]
  working?: WorkLiveTurn[]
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
  const [overrides, setOverrides] = useState<Record<string, FlowNodePos>>(() => loadSavedPositions(goal.id))
  const [view, setView] = useState({ x: 0, y: 0, scale: 1 })
  const [draggingId, setDraggingId] = useState<string | null>(null)
  const [panning, setPanning] = useState(false)
  const viewportRef = useRef<HTMLDivElement>(null)
  const dragRef = useRef<{
    kind: 'node' | 'pan'
    key?: string
    startX: number
    startY: number
    origX: number
    origY: number
    moved: boolean
    pointerId: number
  } | null>(null)
  const skipClickRef = useRef(false)
  const fittedRef = useRef('')
  const userAdjustedRef = useRef(false)

  useEffect(() => {
    setOverrides(loadSavedPositions(goal.id))
    fittedRef.current = ''
    userAdjustedRef.current = false
  }, [goal.id])

  const positions = useMemo(() => {
    const out: Record<string, FlowNodePos> = {}
    for (const p of goal.parts) {
      out[p.key] = overrides[p.key] ?? graph.positions[p.key] ?? { x: FLOW_PAD, y: FLOW_PAD }
    }
    return out
  }, [goal.parts, graph.positions, overrides])

  const bounds = useMemo(() => {
    let minX = Infinity
    let minY = Infinity
    let maxX = -Infinity
    let maxY = -Infinity
    for (const pos of Object.values(positions)) {
      minX = Math.min(minX, pos.x)
      minY = Math.min(minY, pos.y)
      maxX = Math.max(maxX, pos.x + FLOW_NODE_W)
      maxY = Math.max(maxY, pos.y + FLOW_NODE_H)
    }
    if (!Number.isFinite(minX)) return { minX: 0, minY: 0, maxX: 400, maxY: 200, w: 400, h: 200 }
    return { minX, minY, maxX, maxY, w: maxX - minX + FLOW_PAD * 2, h: maxY - minY + FLOW_PAD * 2 }
  }, [positions])

  const fitView = useCallback(
    (customBounds?: typeof bounds) => {
      const el = viewportRef.current
      if (!el) return
      const b = customBounds ?? bounds
      const vw = el.clientWidth || 640
      const vh = el.clientHeight || 360
      const scale = clamp(Math.min(vw / Math.max(1, b.w), vh / Math.max(1, b.h), 1), MIN_ZOOM, 1)
      const x = (vw - (b.maxX - b.minX) * scale) / 2 - b.minX * scale
      const y = (vh - (b.maxY - b.minY) * scale) / 2 - b.minY * scale
      setView({ x, y, scale })
    },
    [bounds],
  )

  useEffect(() => {
    const el = viewportRef.current
    if (!el) return
    const fitIfAuto = () => {
      if (userAdjustedRef.current) return
      fitView()
      fittedRef.current = goal.id
    }
    const id = requestAnimationFrame(fitIfAuto)
    const ro = new ResizeObserver(fitIfAuto)
    ro.observe(el)
    return () => {
      cancelAnimationFrame(id)
      ro.disconnect()
    }
  }, [goal.id, fitView])

  // Ctrl/Cmd + Wheel zoom (keeps normal page scroll untouched).
  useEffect(() => {
    const el = viewportRef.current
    if (!el) return
    const onWheel = (e: WheelEvent) => {
      if (!e.ctrlKey && !e.metaKey) return
      e.preventDefault()
      const rect = el.getBoundingClientRect()
      const px = e.clientX - rect.left
      const py = e.clientY - rect.top
      const factor = e.deltaY < 0 ? 1.12 : 1 / 1.12
      userAdjustedRef.current = true
      setView((prev) => {
        const nextScale = clamp(prev.scale * factor, MIN_ZOOM, MAX_ZOOM)
        const ratio = nextScale / prev.scale
        return {
          scale: nextScale,
          x: px - (px - prev.x) * ratio,
          y: py - (py - prev.y) * ratio,
        }
      })
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [])

  const zoomBy = (factor: number) => {
    const el = viewportRef.current
    const vw = el?.clientWidth || 640
    const vh = el?.clientHeight || 360
    const px = vw / 2
    const py = vh / 2
    userAdjustedRef.current = true
    setView((prev) => {
      const nextScale = clamp(prev.scale * factor, MIN_ZOOM, MAX_ZOOM)
      const ratio = nextScale / prev.scale
      return {
        scale: nextScale,
        x: px - (px - prev.x) * ratio,
        y: py - (py - prev.y) * ratio,
      }
    })
  }

  const resetLayout = () => {
    userAdjustedRef.current = false
    setOverrides({})
    savePositions(goal.id, {})
    let minX = Infinity
    let minY = Infinity
    let maxX = -Infinity
    let maxY = -Infinity
    for (const pos of Object.values(graph.positions)) {
      minX = Math.min(minX, pos.x)
      minY = Math.min(minY, pos.y)
      maxX = Math.max(maxX, pos.x + FLOW_NODE_W)
      maxY = Math.max(maxY, pos.y + FLOW_NODE_H)
    }
    if (Number.isFinite(minX)) {
      fitView({ minX, minY, maxX, maxY, w: maxX - minX + FLOW_PAD * 2, h: maxY - minY + FLOW_PAD * 2 })
    }
  }

  const onNodePointerDown = (e: React.PointerEvent<HTMLButtonElement>, key: string) => {
    if (e.button !== 0) return
    e.stopPropagation()
    const pos = positions[key]
    dragRef.current = {
      kind: 'node',
      key,
      startX: e.clientX,
      startY: e.clientY,
      origX: pos.x,
      origY: pos.y,
      moved: false,
      pointerId: e.pointerId,
    }
    e.currentTarget.setPointerCapture(e.pointerId)
  }

  const onNodePointerMove = (e: React.PointerEvent<HTMLButtonElement>) => {
    const d = dragRef.current
    if (!d || d.kind !== 'node' || !d.key || d.pointerId !== e.pointerId) return
    const dx = e.clientX - d.startX
    const dy = e.clientY - d.startY
    if (!d.moved && Math.hypot(dx, dy) < DRAG_THRESHOLD) return
    if (!d.moved) {
      d.moved = true
      userAdjustedRef.current = true
      setDraggingId(d.key)
    }
    const nx = Math.round(d.origX + dx / view.scale)
    const ny = Math.round(d.origY + dy / view.scale)
    setOverrides((prev) => ({ ...prev, [d.key!]: { x: nx, y: ny } }))
  }

  const onNodePointerUp = (e: React.PointerEvent<HTMLButtonElement>) => {
    const d = dragRef.current
    if (!d || d.kind !== 'node' || d.pointerId !== e.pointerId) return
    if (d.moved) {
      skipClickRef.current = true
      setOverrides((prev) => {
        savePositions(goal.id, prev)
        return prev
      })
    }
    dragRef.current = null
    setDraggingId(null)
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId)
    }
  }

  const onCanvasPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return
    if ((e.target as HTMLElement).closest('[data-flow-node]')) return
    dragRef.current = {
      kind: 'pan',
      startX: e.clientX,
      startY: e.clientY,
      origX: view.x,
      origY: view.y,
      moved: false,
      pointerId: e.pointerId,
    }
    setPanning(true)
    userAdjustedRef.current = true
    e.currentTarget.setPointerCapture(e.pointerId)
  }

  const onCanvasPointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = dragRef.current
    if (!d || d.kind !== 'pan' || d.pointerId !== e.pointerId) return
    const dx = e.clientX - d.startX
    const dy = e.clientY - d.startY
    setView((prev) => ({ ...prev, x: d.origX + dx, y: d.origY + dy }))
  }

  const onCanvasPointerUp = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = dragRef.current
    if (!d || d.kind !== 'pan' || d.pointerId !== e.pointerId) return
    dragRef.current = null
    setPanning(false)
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId)
    }
  }

  const active = goal.parts.find((p) => p.key === selectedKey) ?? goal.parts[0]
  const execScopeTasks = allTasks.length ? allTasks : goal.tasks
  const activeExec = useMemo(
    () => matchTaskExecution(active?.task, execScopeTasks, jobs, working),
    [active?.task, execScopeTasks, jobs, working],
  )
  if (!active) return null
  const activeDelivs = active.task ? deliverablesByTask[active.task.id] ?? [] : []
  const lastProgressTs = active.progressAt || active.task?.progressAt || active.task?.lastActiveAt || active.task?.updatedAt || 0
  const hasCustomLayout = Object.keys(overrides).length > 0
  const canvasHeight = clamp(Math.round(bounds.h * 0.92), 300, 480)

  return (
    <section className="space-y-3 rounded-card border border-border bg-card p-4" aria-label={t('主线流程')}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <h3 className="text-[14px] font-semibold text-foreground">{t('主线流程（从左到右）')}</h3>
          <div className="flex flex-wrap items-center gap-3 text-[12px] text-muted-foreground">
            <span className="inline-flex items-center gap-1.5">
              <span className="inline-block h-0.5 w-4 bg-brand" />
              {t('前置依赖')}
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="inline-block h-0 w-4 border-t-2 border-dotted border-muted-foreground" />
              {t('层级派生')}
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="inline-block h-0 w-4 border-t-2 border-dashed border-muted-foreground" />
              {t('阶段衔接')}
            </span>
          </div>
        </div>
        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={() => zoomBy(1 / 1.15)}
            aria-label={t('缩小')}
            className="grid size-7 place-items-center rounded-control border border-border bg-card text-body transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand"
          >
            <Minus className="size-3.5" />
          </button>
          <span className="min-w-[42px] text-center text-[12px] text-muted-foreground tabular-nums">
            {Math.round(view.scale * 100)}%
          </span>
          <button
            type="button"
            onClick={() => zoomBy(1.15)}
            aria-label={t('放大')}
            className="grid size-7 place-items-center rounded-control border border-border bg-card text-body transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand"
          >
            <Plus className="size-3.5" />
          </button>
          <button
            type="button"
            onClick={() => fitView()}
            aria-label={t('适应视图')}
            title={t('适应视图')}
            className="inline-flex h-7 items-center gap-1 rounded-control border border-border bg-card px-2 text-[12px] text-body transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand"
          >
            <Maximize2 className="size-3" />
            <span className="hidden sm:inline">{t('适应')}</span>
          </button>
          {hasCustomLayout && (
            <button
              type="button"
              onClick={resetLayout}
              aria-label={t('重置布局')}
              title={t('重置布局')}
              className="inline-flex h-7 items-center gap-1 rounded-control border border-border bg-card px-2 text-[12px] text-body transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand"
            >
              <RotateCcw className="size-3" />
              <span className="hidden sm:inline">{t('重置')}</span>
            </button>
          )}
        </div>
      </div>

      <div
        ref={viewportRef}
        onPointerDown={onCanvasPointerDown}
        onPointerMove={onCanvasPointerMove}
        onPointerUp={onCanvasPointerUp}
        onPointerCancel={onCanvasPointerUp}
        className={cn(
          'relative w-full overflow-hidden rounded-control border border-border/70 bg-muted/25 select-none',
          panning ? 'cursor-grabbing' : 'cursor-grab',
        )}
        style={{
          height: canvasHeight,
          backgroundImage: 'radial-gradient(color-mix(in srgb, var(--border) 90%, transparent) 1px, transparent 1px)',
          backgroundSize: `${Math.max(12, Math.round(20 * view.scale))}px ${Math.max(12, Math.round(20 * view.scale))}px`,
          backgroundPosition: `${view.x}px ${view.y}px`,
          touchAction: draggingId || panning ? 'none' : 'pan-y',
        }}
      >
        <div
          className="absolute top-0 left-0 origin-top-left"
          style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})` }}
        >
          <svg className="pointer-events-none absolute top-0 left-0 overflow-visible" width={1} height={1} aria-hidden="true">
            {graph.edges.map((e) => {
              const s = positions[e.from]
              const d = positions[e.to]
              if (!s || !d) return null
              const isActive = active.key === e.from || active.key === e.to
              const color = edgeColor(e, isActive)
              const { d: pathD, head } = computeEdgePath(s, d)
              return (
                <g key={`${e.from}>${e.to}`}>
                  <path
                    d={pathD}
                    fill="none"
                    stroke={color}
                    strokeWidth={isActive ? 2.2 : 1.6}
                    strokeDasharray={edgeDash(e.kind)}
                    strokeOpacity={isActive ? 1 : 0.78}
                  />
                  <path d={head} fill={color} fillOpacity={isActive ? 1 : 0.82} />
                </g>
              )
            })}
          </svg>

          {goal.parts.map((part) => {
            const pos = positions[part.key]
            const isSel = part.key === active.key
            const isDrag = draggingId === part.key
            const count = part.task ? (deliverablesByTask[part.task.id] ?? []).filter((x) => x.kind !== 'evidence').length : 0
            const colIdx = graph.columns.findIndex((c) => c.some((x) => x.key === part.key))
            const colLabel = t('步骤 {n}', { n: colIdx >= 0 ? colIdx + 1 : 1 })
            return (
              <button
                key={part.key}
                type="button"
                data-flow-node={part.key}
                aria-pressed={isSel}
                onPointerDown={(e) => onNodePointerDown(e, part.key)}
                onPointerMove={onNodePointerMove}
                onPointerUp={onNodePointerUp}
                onPointerCancel={onNodePointerUp}
                onClick={() => {
                  if (skipClickRef.current) {
                    skipClickRef.current = false
                    return
                  }
                  setSelectedKey(part.key)
                }}
                style={{
                  left: pos.x,
                  top: pos.y,
                  width: FLOW_NODE_W,
                  height: FLOW_NODE_H,
                  touchAction: 'none',
                }}
                className={cn(
                  'absolute flex flex-col justify-between rounded-control border p-3 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand',
                  isDrag ? 'z-20 cursor-grabbing border-brand bg-card shadow-md' : 'z-10 cursor-grab',
                  !isDrag && (isSel ? 'border-brand bg-brand-light' : 'border-border bg-card hover:bg-accent/60'),
                )}
              >
                <div className="flex items-center justify-between gap-1.5">
                  <span className="text-[12px] text-muted-foreground tabular-nums">{colLabel}</span>
                  {phaseTag(part.phase)}
                </div>
                <div className="line-clamp-2 text-[13px] font-semibold leading-5 text-foreground">{part.title}</div>
                <ExecutionNodePill exec={matchTaskExecution(part.task, execScopeTasks, jobs, working)} />
                <div className="flex items-center justify-between gap-2 text-[12px] text-muted-foreground tabular-nums">
                  <span className="truncate">{part.person || t('未分配')}</span>
                  {count > 0 && <span className="shrink-0">{tp('{n} 份交付', count)}</span>}
                </div>
              </button>
            )
          })}
        </div>
        <div className="pointer-events-none absolute right-2 bottom-2 rounded-sm bg-card/85 px-2 py-0.5 text-[11px] text-muted-foreground backdrop-blur-xs">
          {t('拖动节点调整位置 · 拖空白处平移 · ⌘/Ctrl+滚轮缩放')}
        </div>
      </div>

      <div className="space-y-2 border-t border-border pt-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h4 className="text-[14px] font-semibold text-foreground">{active.title}</h4>
          {phaseTag(active.phase)}
        </div>
        {active.progress && <p className="text-[13px] leading-5 text-body">{active.progress}</p>}
        <LiveExecutionStrip exec={activeExec} person={active.person} />
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] text-muted-foreground tabular-nums">
          <span>{t('负责人：{name}', { name: active.person || t('未分配') })}</span>
          {lastProgressTs > 0 ? <span>{t('最后进展 {time}', { time: fmtDateTime(lastProgressTs) })}</span> : null}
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
