import { api, ApiError } from './api'
import { maybeNotify } from './desktop-notify'
import {
  applyAgentEvent,
  applyDecisionEvent,
  applyTaskEvent,
  refreshTaskViews,
  fullSync,
  getState,
  loadInfo,
  patchMember,
  patchMessage,
  receiveMessage,
  receiveRecall,
  refreshGroupsSoon,
  setState,
  setWorking,
  softSync,
} from './store'
import type { AgentEvent } from './store'
import type { Message } from './types'

// everHello survives reconnects so each later hello catches up on the gap.
let es: EventSource | null = null
let everHello = false
let retryTimer: ReturnType<typeof setTimeout> | undefined

function parse<T>(e: Event): T {
  try {
    return JSON.parse((e as MessageEvent).data || '{}') as T
  } catch {
    return {} as T
  }
}

export function connectEvents() {
  closeEvents()
  if (__PICHAT_DEMO__) {
    // The static demo has no event stream; scripted replies arrive through this hook.
    import('./demo').then(({ onDemoMessage }) =>
      onDemoMessage((m) => {
        receiveMessage(m)
        refreshGroupsSoon()
      }),
    )
    return
  }
  const src = new EventSource('/api/v1/events')
  es = src
  const on = <T>(type: string, f: (d: T) => void) => src.addEventListener(type, (e) => {
    if (es === src) f(parse<T>(e))
  })

  on('hello', () => {
    const reconnecting = everHello || getState().disconnected
    setState({disconnected: false})
    if (reconnecting) softSync()
    everHello = true
  })
  on<Message>('message', (m) => {
    receiveMessage(m)
    refreshGroupsSoon()
    maybeNotify(m).catch(() => {})
  })
  on<{ groupId: string; seq: number }>('recall', ({ groupId, seq }) => {
    receiveRecall(groupId, seq)
    // An excerpt may have supported another task's explanation.
    const state = getState()
    if (state.route.name === 'tasks' || state.tasks[groupId]) refreshTaskViews(groupId)
    if (state.route.name === 'tasks') window.dispatchEvent(new Event('pichat:tidy'))
    refreshGroupsSoon()
  })
  on<{ groupId: string; memberId: string; seq: number; at?: number }>('read', ({ groupId, memberId, seq, at }) => {
    if (at) {
      for (const m of getState().chats[groupId]?.msgs ?? []) {
        if (m.seq > seq || !m.requests?.some((r) => r.agentId === memberId && !r.readAt)) continue
        patchMessage(groupId, m.seq, { requests: m.requests.map((r) => r.agentId === memberId && !r.readAt ? { ...r, readAt: at } : r) })
      }
    }
    const mem = getState().info[groupId]?.members.find((x) => x.id === memberId)
    if (mem && seq > (mem.lastReadSeq || 0)) patchMember(groupId, memberId, { lastReadSeq: seq })
    if (memberId === getState().me?.id) refreshGroupsSoon()
  })
  on<{ groupId: string }>('group', ({ groupId }) => {
    if (getState().info[groupId]) loadInfo(groupId).catch(() => {})
    refreshGroupsSoon()
  })
  on('groups', () => refreshGroupsSoon())
  on<import('./types').Working & { groupId: string }>('working', (w) => {
    if (w.groupId && w.agentId) setWorking(w.groupId, w.agentId, w.startedAt || 0, w)
  })
  on<{ id?: string }>('swarm', (e) => window.dispatchEvent(new CustomEvent('pichat:swarm', { detail: e.id })))
  on<AgentEvent>('agent', (e) => {
    if (e.agentId && e.state) applyAgentEvent(e)
  })
  on<{ groupId?: string }>('task_reset', (e) => refreshTaskViews(e.groupId))
  on('task_tidy_progress', () => window.dispatchEvent(new Event('pichat:tidy')))
  on<{ groupId?: string; task?: unknown; taskId?: string; deleted?: boolean }>('task', (e) => applyTaskEvent(e))
  on<{ groupId?: string; decision?: import('./types').Decision }>('decision', (e) => applyDecisionEvent(e))
  on<{ groupId: string; seq: number; requests: Message['requests'] }>('request_state', (e) =>
    patchMessage(e.groupId, e.seq, { requests: e.requests }))
  on('resync', () => fullSync())
  on<{ available?: boolean }>('update', (e) => {
    if (getState().me?.isAdmin) setState({ updateAvailable: !!e.available })
  })
  on('restarting', () => setState({ restarting: true }))

  src.onerror = () => {
    if (es !== src) return
    setState({disconnected: true, decisionsState: 'unknown'})
    if (src.readyState !== EventSource.CLOSED) return
    clearTimeout(retryTimer)
    // EventSource hides the status; /me routes a 401 to the login handler.
    retryTimer = setTimeout(() => {
      if (es !== src || !getState().me) return
      api('GET', '/me').then(
        () => { if (es === src) connectEvents() },
        (e) => {
          if (es === src && (!(e instanceof ApiError) || e.status !== 401)) connectEvents()
        },
      )
    }, 5000)
  }
}

export function closeEvents() {
  clearTimeout(retryTimer)
  if (es) {
    es.close()
    es = null
  }
}

export const eventsAlive = () => __PICHAT_DEMO__ || (!!es && es.readyState !== EventSource.CLOSED)
