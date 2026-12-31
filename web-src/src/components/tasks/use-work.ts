import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, ApiError, errorText } from '@/lib/api'
import { useStore } from '@/lib/store'
import { normalizeTasks } from '@/lib/tasks'
import { buildGoals, type WorkSnapshot } from '@/lib/work-goals'

export async function fetchWork(path: string, signal: AbortSignal): Promise<WorkSnapshot> {
  const raw = await api<WorkSnapshot>('GET', path, undefined, { signal })
  return { ...raw, tasks: normalizeTasks(raw.tasks), plans: raw.plans ?? [], dispatch: raw.dispatch ?? {} }
}

export function progressPath(gid: string, seqs: number[]) {
  return '/work-overview?groupId=' + encodeURIComponent(gid) + '&seqs=' + seqs.join(',')
}

// One subscription per page, never one request per card. Invalidate a
// snapshot on membership changes even if the subsequent read fails.
export function useWork(path: string, preserveGroup = false) {
  const viewer = useStore((s) => s.me?.id)
  const membership = useStore((s) =>
    s.groupsLoaded
      ? s.groups
          .map((g) => g.id)
          .sort()
          .join(',')
      : null,
  )
  const tick = useStore((s) => s.taskTick)
  const disconnected = useStore((s) => s.disconnected)
  const decisions = useStore((s) => (s.decisionsState === 'fresh' ? s.decisions : null))
  const lastTick = useRef(tick)
  const lastScope = useRef('')
  const [version, refresh] = useState(0)
  const [result, setResult] = useState<{ scope: string; data?: WorkSnapshot; error?: string }>()
  const reload = useCallback(() => refresh((n) => n + 1), [])
  // The set of messages grows on every send. Retain already matched progress
  // while loading new rows, but never across a group or permission change.
  const key = preserveGroup ? path.split('&seqs=')[0] : path
  const scope = viewer && membership !== null && path ? JSON.stringify([viewer, membership, key]) : ''
  const current = scope && result?.scope === scope ? result : undefined
  const snapshot = current?.data
  useEffect(() => {
    if (!scope) return
    const ac = new AbortController()
    let timeout = 0
    const fetchIfVisible = () => {
      if (ac.signal.aborted || document.hidden) return
      timeout = window.setTimeout(() => ac.abort('timeout'), 15000)
      fetchWork(path, ac.signal)
        .then(
          (data) => {
            if (!ac.signal.aborted) setResult({ scope, data })
          },
          (e) => {
            if (ac.signal.aborted && ac.signal.reason !== 'timeout') return
            const discard = e instanceof ApiError && [401, 403, 404].includes(e.status)
            setResult((prev) => ({ scope, error: errorText(e), data: !discard && prev?.scope === scope ? prev.data : undefined }))
          },
        )
        .finally(() => clearTimeout(timeout))
    }
    // WebKit rejects fetches initiated by a pending timer as the document
    // navigates away. Stop at pagehide, resume on a visible restored page.
    let frame = 0
    const start = window.setTimeout(
      () => {
        frame = requestAnimationFrame(fetchIfVisible)
      },
      path.includes('?') ? 120 : 0,
    )
    const stop = () => {
      clearTimeout(start)
      clearTimeout(timeout)
      cancelAnimationFrame(frame)
      ac.abort()
    }
    window.addEventListener('pagehide', stop)
    return () => {
      window.removeEventListener('pagehide', stop)
      stop()
    }
  }, [scope, path, version])
  // Coalesce bursts of events, including a supervisor and multiple child
  // tasks being updated in the same transaction.
  useEffect(() => {
    if (!scope || __PICHAT_DEMO__) return
    let timer = 0
    const schedule = () => {
      if (timer || document.hidden) return
      timer = window.setTimeout(() => {
        timer = 0
        reload()
      }, 350)
    }
    const hasLive = !!(snapshot?.jobs?.some((j) => j.status === 'running') || (snapshot?.working?.length ?? 0) > 0)
    const poll = window.setInterval(schedule, disconnected || current?.error || hasLive ? 15000 : 60000)
    window.addEventListener('pichat:swarm', schedule)
    const restore = (event: PageTransitionEvent) => {
      if (event.persisted) schedule()
    }
    window.addEventListener('pageshow', restore)
    window.addEventListener('online', schedule)
    document.addEventListener('visibilitychange', schedule)
    return () => {
      clearInterval(poll)
      clearTimeout(timer)
      window.removeEventListener('pichat:swarm', schedule)
      window.removeEventListener('pageshow', restore)
      window.removeEventListener('online', schedule)
      document.removeEventListener('visibilitychange', schedule)
    }
  }, [scope, disconnected, current?.error, reload])
  useEffect(() => {
    const changed = lastTick.current !== tick && lastScope.current === scope
    lastTick.current = tick
    lastScope.current = scope
    if (!changed || !scope || document.hidden) return
    const timer = window.setTimeout(reload, 300)
    return () => clearTimeout(timer)
  }, [scope, tick, reload])
  const goals = useMemo(
    () => (snapshot ? buildGoals(snapshot, decisions ?? [], Date.now(), preserveGroup) : []),
    [snapshot, decisions, preserveGroup],
  )
  return { snapshot, goals, reload, error: current?.error }
}
