import { deferPageRead } from './page-read.ts'
import { draftKey, tabStore } from './storage.ts'
import { useSyncExternalStore } from 'react'
import { toast } from 'sonner'
import { api, ApiError, errorText, forgetGets, resetApiSession } from './api.ts'
import type { Agent, AgentState, Group, GroupSummary, Me, Member, Message, RuntimeDirs, Working, Decision } from './types'
import { langPicked, normLang, setLang, t, type Lang } from './t.ts'
import { normalizeTask, normalizeTasks, removeTask, upsertTask, type Task } from './tasks.ts'

export type Route =
  | { name: 'home' }
  | { name: 'login' }
  | { name: 'redeem'; code: string }
  | { name: 'chat'; gid: string }
  | { name: 'settings'; gid: string }
  | { name: 'agents'; focus?: string; system?: boolean }
  | { name: 'admin' }
  | { name: 'me' }
  | { name: 'tasks'; swarm?: string; goal?: string; tool?: 'lines'|'timeline'|'files' }
  | { name: 'decisions' }
  | { name: 'usage' }
  | { name: 'org' }

export interface ChatState {
  msgs: Message[]
  hasMore: boolean
  loaded: boolean
  loading: boolean
  firstUnread: number | null
  /** Replied-to messages outside the loaded window, fetched on demand; null while loading. */
  quotes: Record<number, Message | null>
  /** Recalls received since opening, including ones that beat an in-flight history request. */
  recalls?: ReadonlySet<number>
}

export interface State {
  me: Me | null
  route: Route
  groups: GroupSummary[]
  groupsLoaded: boolean
  info: Record<string, Group>
  chats: Record<string, ChatState>
  /** groupId -> agentId -> startedAt (ms). */
  working: Record<string, Record<string, number>>
  /** Per group and agent: the latest heartbeat details (activity, via a bot), v0.8.3. */
  workingInfo: Record<string, Record<string, Working>>
  agents: Agent[] | null
  /** A message to scroll to once its chat is open (desktop notification click). */
  focus: { gid: string; seq: number; search?: boolean } | null
  /** Server version from GET /api/v1. */
  serverVersion: string
  /** Admins: a newer release can be installed (GET /admin/update, SSE 'update'). */
  updateAvailable: boolean
  /** The server announced a restart (SSE 'restarting'); the page reloads once it is back. */
  restarting: boolean
  /** groupId -> the group's tasks (all statuses), loaded when its chat opens. */
  tasks: Record<string, Task[]>
  /** Bumped on every 'task' SSE event, so the #/tasks board can apply or refetch. */
  taskTick: number
  /** Last task change from SSE, for the board. */
  lastTaskEvent: { groupId: string; task: Task | null; taskId: string } | null
  /** Open the task panel of this group once its chat is on screen (from the #/tasks board). */
  taskPanel: string | null
  /** One shared dialog for the home and sidebar entry points. */
  newChatDialog: 'group' | 'dm' | null
  /** Open decisions asked of me (v0.4.0), newest first; null until loaded. */
  decisions: Decision[] | null
  decisionsState: 'loading' | 'fresh' | 'unknown'
  disconnected: boolean
}

const initial = (): State => ({
  me: null,
  route: { name: 'home' },
  groups: [],
  groupsLoaded: false,
  info: {},
  chats: {},
  working: {},
  workingInfo: {},
  agents: null,
  focus: null,
  serverVersion: '',
  updateAvailable: false,
  restarting: false,
  tasks: {},
  taskTick: 0,
  lastTaskEvent: null,
  taskPanel: null,
  newChatDialog: null,
  decisions: null,
  decisionsState: 'loading',
  disconnected: false,
})

let state: State = initial()
const subs = new Set<() => void>()

export const getState = () => state

export function setState(patch: Partial<State> | ((s: State) => Partial<State>)) {
  const p = typeof patch === 'function' ? patch(state) : patch
  state = { ...state, ...p }
  subs.forEach((f) => f())
}

export function resetState() {
  decisionFetch++
  if (state.me) tabStore.clearPrefix(draftKey(state.me.id))
  groupsRequest++
  cancelGroupRefresh?.()
  for (const p of pendingReads.values()) p.cancel?.()
  pendingReads.clear()
  chatLoads.clear()
  catchUps.clear()
  groupVersions.clear()
  taskLoads.clear()
  taskRefresh?.()
  refreshOrigins?.()
  refreshHeader?.()
  resetApiSession()
  setState(initial())
}

const subscribe = (f: () => void) => {
  subs.add(f)
  return () => subs.delete(f)
}

/** Subscribe to a slice; the selector must return a stable reference for unchanged data. */
export function useStore<T>(select: (s: State) => T): T {
  return useSyncExternalStore(subscribe, () => select(state))
}

export const routeGid = () => {
  const r = state.route
  return r.name === 'chat' || r.name === 'settings' ? r.gid : undefined
}

// ---- toasts ----

export const notify = (msg: string, ms = 3500) => toast(msg, { duration: ms })
export const fail = (e: unknown) => toast.error(errorText(e))

// ---- chat helpers ----

const emptyChat = (): ChatState => ({ msgs: [], hasMore: true, loaded: false, loading: false, firstUnread: null, quotes: {} })

export const chatOf = (id: string): ChatState => state.chats[id] ?? emptyChat()

export function patchChat(id: string, f: (c: ChatState) => Partial<ChatState>) {
  setState((s) => {
    const c = s.chats[id] ?? emptyChat()
    return { chats: { ...s.chats, [id]: { ...c, ...f(c) } } }
  })
}

function recalled(m: Message): Message {
  return { ...m, recalled: true, text: '', files: [], meta: null, mentions: [], mentionAll: false, replyWakes: [] }
}

function mergeMsgs({ msgs: list, recalls }: ChatState, add: Message[] | undefined): Message[] {
  if (!add?.length) return list
  // Live appends and consecutive catch-up pages need neither a map nor
  // a sort of the entire conversation. Initial SSE buffers can overlap.
  if (add[0].seq > (list.at(-1)?.seq ?? 0) && add.every((x, i) => !i || x.seq > add[i - 1].seq)) {
    return list.concat(add.map(x => x.recalled || recalls?.has(x.seq) ? recalled(x) : x))
  }
  const m = new Map(list.map((x) => [x.seq, x]))
  for (const x of add) {
    const prev = m.get(x.seq)
    if (prev?.recalled) continue
    m.set(x.seq, x.recalled || recalls?.has(x.seq) ? recalled(x) : { ...prev, ...x })
  }
  return [...m.values()].sort((a, b) => a.seq - b.seq)
}

export function patchMessage(gid: string, seq: number, p: Partial<Message>) {
  const c = state.chats[gid]
  if (!c || (!c.quotes[seq] && !c.msgs.some(x => x.seq === seq))) return
  patchChat(gid, c => ({
    msgs: c.msgs.map(x => (x.seq === seq && !x.recalled ? { ...x, ...p } : x)),
    quotes: c.quotes[seq] && !c.quotes[seq].recalled ? { ...c.quotes, [seq]: { ...c.quotes[seq], ...p } } : c.quotes,
  }))
}

export function patchMember(gid: string, pid: string, p: Partial<Member>) {
  const g = state.info[gid]
  if (!g) return
  setState((s) => ({
    info: { ...s.info, [gid]: { ...g, members: g.members.map((m) => (m.id === pid ? { ...m, ...p } : m)) } },
  }))
}

// ---- working ----

function outsideGroups(gid: string) {
  return state.groupsLoaded && !state.groups.some((g) => g.id === gid)
}

export function setWorking(gid: string, agentId: string, startedAt: number, info?: Working) {
  if (outsideGroups(gid)) return
  setState((s) => {
    const g = { ...s.working[gid] }
    const i = { ...s.workingInfo[gid] }
    if (startedAt) {
      g[agentId] = startedAt
      if (info) i[agentId] = info
    } else {
      delete g[agentId]
      delete i[agentId]
    }
    return { working: { ...s.working, [gid]: g }, workingInfo: { ...s.workingInfo, [gid]: i } }
  })
}

function replaceWorking(gid: string, list: Working[] | undefined) {
  if (outsideGroups(gid)) return
  const g: Record<string, number> = {}
  const i: Record<string, Working> = {}
  for (const w of list ?? []) {
    g[w.agentId] = w.startedAt
    i[w.agentId] = w
  }
  setState((s) => ({ working: { ...s.working, [gid]: g }, workingInfo: { ...s.workingInfo, [gid]: i } }))
}

/** Agents running anywhere, from the group summaries plus live events. */
export function workingAgentIds(s: Pick<State, 'working'>): Set<string> {
  const ids = new Set<string>()
  for (const g of Object.values(s.working)) for (const id of Object.keys(g)) ids.add(id)
  return ids
}

// ---- agent runtime ----

export interface AgentEvent {
  agentId: string
  state: AgentState
  session?: string | null
  host?: string | null
  name?: string | null
  /** Sent on every event; null when there is no notice. Absent from older servers. */
  notice?: string | null
  noticeAt?: number | null
  /** Owner-only; absent from older servers and from non-owner events. */
  dirs?: RuntimeDirs | null
}

/** Apply a live 'agent' SSE event to every group member list and to my agents page. */
export function applyAgentEvent(e: AgentEvent) {
  setState((s) => {
    const info: Record<string, Group> = {}
    for (const [gid, g] of Object.entries(s.info)) {
      if (!g.members.some((m) => m.id === e.agentId)) {
        info[gid] = g
        continue
      }
      info[gid] = {
        ...g,
        members: g.members.map((m) =>
          m.id === e.agentId
            ? {
                ...m,
                state: e.state,
                online: e.state !== 'offline',
                mainSession: e.session ?? m.mainSession,
                notice: e.notice !== undefined ? e.notice : m.notice,
              }
            : m,
        ),
      }
    }
    const agents =
      s.agents?.map((a): Agent =>
        a.id === e.agentId
          ? {
              ...a,
              online: e.state !== 'offline',
              presence: e.state === 'offline' ? 'offline' : 'live',
              runtime: {
                ...a.runtime,
                state: e.state,
                session: e.session ?? a.runtime?.session,
                host: e.host ?? a.runtime?.host,
                name: e.name ?? a.runtime?.name,
                at: Date.now(),
                ...(e.notice !== undefined && { notice: e.notice, noticeAt: e.noticeAt }),
                ...(e.dirs !== undefined && { dirs: e.dirs }),
              },
            }
          : a,
      ) ?? null
    return { info, agents }
  })
}

/** Effective state: no SSE connection means offline whatever was stored; a live run means running. */
export function agentStateOf(m: { online?: boolean; state?: AgentState | null }, working = false): AgentState {
  if (m.online === false || m.state === 'offline') return 'offline'
  if (working || m.state === 'running') return 'running'
  if (m.state === 'attached') return 'attached'
  return m.online || m.state ? 'idle' : 'offline'
}

/** The agent's main session is open in a terminal, which takes the group's @s (终端模式). */
export const terminalModeOf = (m: { online?: boolean; state?: AgentState | null }) => m.online !== false && m.state === 'attached'

// ---- version and online update ----

export async function loadServerVersion(): Promise<string> {
  const r = await api<{ version?: string; lang?: string }>('GET', '')
  const v = r.version || ''
  if (v !== state.serverVersion) setState({ serverVersion: v })
  instanceLang = normLang(r.lang) || instanceLang
  applyLang()
  return v
}

// v1.4.0: the interface language is the person's own setting, else the instance default (from
// GET /api/v1). Before login the instance default applies unless this device picked one.
let instanceLang: Lang | '' = ''

export function applyLang() {
  if (!state.me && langPicked()) return
  const l = normLang(state.me?.lang) || instanceLang
  if (l) setLang(l)
}

/** Sets the instance default the admin page just saved and applies it if the person follows it. */
export function setInstanceLang(l: Lang) {
  instanceLang = l
  applyLang()
}

/** Admins only: whether the update dot shows on the 管理 nav item. */
export async function loadUpdateFlag() {
  if (!state.me?.isAdmin) return
  try {
    const r = await api<{ available?: boolean }>('GET', '/admin/update')
    setState({ updateAvailable: !!r.available })
  } catch {
    /* ignore */
  }
}

// ---- data ----

let groupsRequest = 0
const groupVersions = new Map<string, number>()

// Former members receive only a 'groups' event. The individual group's events
// (including the one reporting the removal) go to its remaining members.
function forgetGroup(id: string) {
  if (state.me) {
    const key = draftKey(state.me.id, id)
    tabStore.clearPrefix(key + ':')
    tabStore.removeItem(key)
  }
  groupVersions.set(id, (groupVersions.get(id) ?? 0) + 1)
  chatLoads.delete(id)
  catchUps.delete(id)
  pendingReads.get(id)?.cancel?.()
  pendingReads.delete(id)
  forgetGets()
  const without = <T>(map: Record<string, T>) => {
    const copy = { ...map }
    delete copy[id]
    return copy
  }
  setState(s => ({
    groups: s.groups.filter(g => g.id !== id),
    chats: without(s.chats), info: without(s.info),
    tasks: Object.fromEntries(Object.entries(without(s.tasks)).map(([gid, rows]) =>
      [gid, rows.map(row => row.origin?.groupId === id ? { ...row, origin: undefined } : row)])),
    working: without(s.working), workingInfo: without(s.workingInfo),
    decisions: s.decisions?.filter(d => d.groupId !== id) ?? null,
    focus: s.focus?.gid === id ? null : s.focus,
    taskPanel: s.taskPanel === id ? null : s.taskPanel,
    taskTick: s.taskTick + 1, lastTaskEvent: null,
  }))
  if (routeGid() === id) {
    notify(t('你已不在这个群里'))
    location.hash = '#/'
  }
}

export async function loadGroups() {
  const request = ++groupsRequest
  const { groups } = await api<{ groups: GroupSummary[] }>('GET', '/groups')
  if (request !== groupsRequest) return
  const list = groups ?? []
  const current = new Set(list.map(g => g.id))
  for (const g of state.groups) if (!current.has(g.id)) forgetGroup(g.id)
  setState((s) => {
    // Rebuild both maps together: a removed group must not survive in a different task's activity.
    const working: State['working'] = {}
    const workingInfo: State['workingInfo'] = {}
    for (const g of list) {
      working[g.id] = {}
      workingInfo[g.id] = {}
      for (const id of g.working ?? []) {
        working[g.id][id] = s.working[g.id]?.[id] ?? Date.now()
        const known = s.workingInfo[g.id]?.[id]
        if (known) workingInfo[g.id][id] = known
      }
    }
    return { groups: list, groupsLoaded: true, working, workingInfo }
  })
}

let cancelGroupRefresh: (() => void) | undefined

export function refreshGroupsSoon() {
  cancelGroupRefresh?.()
  cancelGroupRefresh = deferPageRead(300, () => { cancelGroupRefresh = undefined }, () => {
    loadGroups().catch(() => {})
  })
}

export async function loadInfo(id: string): Promise<Group> {
  const version = groupVersions.get(id)
  try {
    const { group } = await api<{ group: Group }>('GET', `/groups/${id}`)
    if (version !== groupVersions.get(id)) throw new DOMException('Group changed', 'AbortError')
    setState((s) => ({ info: { ...s.info, [id]: group } }))
    replaceWorking(id, group.working)
    return group
  } catch (e) {
    if (version === groupVersions.get(id) && e instanceof ApiError && (e.status === 403 || e.status === 404)) {
      forgetGroup(id)
    }
    throw e
  }
}

export async function loadAgents() {
  const { agents } = await api<{ agents: Agent[] }>('GET', '/agents')
  setState({ agents: agents ?? [] })
  return agents ?? []
}

const PAGE = 50
type Page = { messages: Message[]; lastSeq: number }

// The newest page without knowing lastSeq: every seq is below this.
const LATEST = Number.MAX_SAFE_INTEGER

// The group and its messages are fetched together: over a slow link each request is a round trip
// the page waits for, so opening a chat costs one round trip instead of two.
async function loadChat(id: string, pending: PendingChat) {
  const [g, r] = await Promise.all([loadInfo(id), api<Page>('GET', `/groups/${id}/messages?before=${LATEST}&limit=${PAGE}`)])
  if (chatLoads.get(id) !== pending) return
  const meId = state.me?.id
  const myRead = g.members.find((x) => x.id === meId)?.lastReadSeq ?? 0
  patchChat(id, (c) => {
    const msgs = mergeMsgs(c, [...r.messages, ...pending.messages])
    return {
      msgs,
      hasMore: (r.messages?.length ?? 0) >= PAGE && (msgs[0]?.seq ?? 0) > 1,
      firstUnread: msgs.find((x) => x.seq > myRead && x.author?.id !== meId)?.seq ?? null,
      loaded: true,
    }
  })
}

// A chat loaded ahead of time (recent chats after login, sidebar hover) opens from the
// store; opening one that is still loading waits for that same request.
type PendingChat = { messages: Message[] }
const chatLoads = new Map<string, PendingChat & { promise: Promise<void> }>()
export function prefetchChat(id: string): Promise<void> {
  if (chatOf(id).loaded) return Promise.resolve()
  const current = chatLoads.get(id)
  if (current) return current.promise
  const pending: PendingChat = { messages: [] }
  const promise = loadChat(id, pending).finally(() => {
    if (chatLoads.get(id) === pending) chatLoads.delete(id)
  })
  chatLoads.set(id, Object.assign(pending, { promise }))
  return promise
}

// SSE may beat the initial snapshot. Keep events only for chats actually loading.
export function receiveMessage(m: Message) {
  if (state.chats[m.groupId]?.loaded) patchChat(m.groupId, c => ({ msgs: mergeMsgs(c, [m]) }))
  else chatLoads.get(m.groupId)?.messages.push(m)
}

export function receiveRecall(id: string, seq: number) {
  if (!state.chats[id] && !chatLoads.has(id)) return
  patchChat(id, c => ({
    recalls: new Set(c.recalls).add(seq),
    msgs: c.msgs.map(m => m.seq === seq ? recalled(m) : m),
    quotes: c.quotes[seq] ? { ...c.quotes, [seq]: recalled(c.quotes[seq]) } : c.quotes,
  }))
}

export async function openChat(id: string) {
  if (!chatOf(id).loaded) {
    await prefetchChat(id)
  } else {
    const [g] = await Promise.all([loadInfo(id), catchUp(id)])
    // The cached chat keeps the divider from an earlier visit; recompute it from the fresh read position.
    const meId = state.me?.id
    const myRead = g.members.find((x) => x.id === meId)?.lastReadSeq ?? 0
    patchChat(id, (c) => ({
      firstUnread: myRead < g.lastSeq ? (c.msgs.find((x) => x.seq > myRead && x.author?.id !== meId)?.seq ?? null) : null,
    }))
  }
}

// Live events can arrive before the missing pages on reconnect. The server keeps
// a row even for recalled messages, so a gap always means we still need a page.
function loadedThrough({ msgs, hasMore }: ChatState) {
  // An initially empty chat can receive #2 before the first catch-up request.
  if (!msgs.length || (!hasMore && msgs[0].seq > 1)) return 0
  const last = msgs[msgs.length - 1].seq
  if (last - msgs[0].seq + 1 === msgs.length) return last
  for (let i = 1; i < msgs.length; i++) {
    if (msgs[i].seq !== msgs[i - 1].seq + 1) return msgs[i - 1].seq
  }
  return last
}

const catchUps = new Map<string, Promise<void>>()

export function catchUp(id: string): Promise<void> {
  if (!state.chats[id]?.loaded) return Promise.resolve()
  const current = catchUps.get(id)
  if (current) return current
  const pending: Promise<void> = fetchMissing(id, () => catchUps.get(id) === pending).finally(() => {
    if (catchUps.get(id) === pending) catchUps.delete(id)
  })
  catchUps.set(id, pending)
  return pending
}

async function fetchMissing(id: string, current: () => boolean) {
  // Bound work to the first response's high-water mark. SSE handles newer
  // messages. Never stop at a fixed page count or spin on a stale response.
  let target: number | undefined
  for (;;) {
    const after = loadedThrough(chatOf(id))
    const r = await api<Page>('GET', `/groups/${id}/messages?after=${after}&limit=${PAGE}`)
    if (!current() || !state.chats[id]?.loaded) return
    target ??= r.lastSeq
    patchChat(id, (c) => ({ msgs: mergeMsgs(c, r.messages) }))
    const through = loadedThrough(chatOf(id))
    if (through <= after || (target !== undefined ? through >= target : r.messages.length < PAGE)) return
  }
}

export async function loadOlder(id: string) {
  const c = state.chats[id]
  if (!c?.loaded || c.loading || !c.hasMore) return
  const before = c.msgs[0]?.seq
  if (!before || before <= 1) {
    patchChat(id, () => ({ hasMore: false }))
    return
  }
  patchChat(id, () => ({ loading: true }))
  try {
    const r = await api<Page>('GET', `/groups/${id}/messages?before=${before}&limit=${PAGE}`)
    if (!state.chats[id]?.loading) return
    patchChat(id, (c) => {
      const msgs = mergeMsgs(c, r.messages)
      return { msgs, hasMore: (r.messages?.length ?? 0) >= PAGE && (msgs[0]?.seq ?? 0) > 1 }
    })
  } finally {
    if (state.chats[id]?.loading) patchChat(id, () => ({ loading: false }))
  }
}

// Fetch an independent history window. Splicing it into msgs would turn
// the gap before today's messages into thousands of catch-up requests.
export async function messageWindow(gid:string, seq:number, signal:AbortSignal) {
  const version=groupVersions.get(gid)
  const r=await api<Page>('GET',`/groups/${gid}/messages?after=${Math.max(0,seq-21)}&limit=50`,undefined,{signal})
  if(signal.aborted || groupVersions.get(gid)!==version || !state.chats[gid]) return
  if(!r.messages.some(m=>m.seq===seq)) throw new Error(t('找不到这条消息'))
  patchChat(gid,c=>{
    const quotes={...c.quotes}
    for(const m of r.messages) quotes[m.seq]=c.recalls?.has(m.seq) || m.recalled ? recalled(m) : m
    return {quotes}
  })
  return r.messages.map(m=>m.seq)
}

/** Fetch a single message (for reply quotes outside the loaded window). */
export function loadQuote(gid: string, seq: number) {
  const c = chatOf(gid)
  if (seq in c.quotes || c.msgs.some((m) => m.seq === seq)) return
  patchChat(gid, (c) => ({ quotes: { ...c.quotes, [seq]: null } }))
  api<Page>('GET', `/groups/${gid}/messages?after=${seq - 1}&limit=1`)
    .then((r) => {
      const m = r.messages?.find((x) => x.seq === seq)
      if (m && state.chats[gid]?.quotes[seq] === null) {
        patchChat(gid, (c) => ({ quotes: { ...c.quotes, [seq]: c.recalls?.has(seq) ? recalled(m) : m } }))
      }
    })
    .catch(() => {
      if (state.chats[gid]?.quotes[seq] !== null) return
      const quotes = { ...state.chats[gid].quotes }
      delete quotes[seq]
      patchChat(gid, () => ({ quotes }))
    })
}

// Keep the largest actually seen cursor if a read receipt is lost. A
// reconnect may retry that number only, never the head of the conversation.
type PendingRead = { seq: number; cancel?: () => void; retry: number; busy: boolean }
const pendingReads = new Map<string, PendingRead>()

function queueReceipt(id: string, p: PendingRead, delay: number) {
  if (p.busy) return
  p.cancel?.()
  p.cancel = deferPageRead(delay, () => { p.cancel = undefined }, async () => {
    if (pendingReads.get(id) !== p || !state.me) return
    const seq = p.seq
    p.busy = true
    try {
      await api('POST', `/groups/${id}/read`, { seq }, { signal: AbortSignal.timeout(12000) })
      if (pendingReads.get(id) !== p) return
      const me = state.info[id]?.members.find(m => m.id === state.me?.id)
      if (me && me.lastReadSeq < seq) patchMember(id, me.id, { lastReadSeq: seq })
      setState(s => ({ groups: s.groups.map(g => g.id === id && g.lastSeq <= seq ? { ...g, unread: 0, mentionsMe: 0 } : g) }))
      if (p.seq === seq) pendingReads.delete(id)
      else p.retry = 0
    } catch (e) {
      if (e instanceof ApiError && [400,401,403,404].includes(e.status)) {
        if (pendingReads.get(id) === p) pendingReads.delete(id)
      } else p.retry++
    } finally {
      p.busy = false
      if (pendingReads.get(id) === p && p.retry <= 2) queueReceipt(id, p, [400, 1500, 5000][p.retry])
    }
  })
}

export function markRead(id: string, seq: number) {
  if (document.visibilityState !== 'visible' || routeGid() !== id || state.route.name !== 'chat') return
  if (!state.chats[id]?.loaded || !Number.isSafeInteger(seq) || seq <= 0) return
  const p = pendingReads.get(id) ?? {seq, retry: 0, busy: false}
  p.seq = Math.max(p.seq, seq)
  p.retry = 0
  pendingReads.set(id, p)
  queueReceipt(id, p, 400)
}

export function softSync() {
  for (const [gid, receipt] of pendingReads) {
    receipt.retry = 0
    queueReceipt(gid, receipt, 100)
  }
  refreshGroupsSoon()
  const id = routeGid()
  if (id && state.chats[id]?.loaded) {
    loadInfo(id).catch(() => {})
    catchUp(id)
      .catch(() => {})
  }
  // Task and decision events may have been missed while disconnected.
  // A pending cleanup refresh may have dropped the old list before
  // pagehide. Reload the panel on restore even when its cache is empty.
  if (id && (state.tasks[id] || taskLoads.has(id))) loadTasks(id).catch(() => {})
  loadDecisions()
  setState((s) => ({ taskTick: s.taskTick + 1, lastTaskEvent: null }))
}

export function fullSync() {
  chatLoads.clear()
  catchUps.clear()
  setState((s) => ({ chats: {}, info: {}, tasks: {}, taskTick: s.taskTick + 1, lastTaskEvent: null }))
  refreshGroupsSoon()
  const r = state.route
  if (r.name === 'chat') {
    openChat(r.gid).catch(() => {})
    loadTasks(r.gid).catch(() => {})
  }
}

// ---- tasks ----

const taskLoads = new Map<string, number>()
/** Invalidate stale reads and coalesce group-wide cleanup notifications. */
let taskRefresh: (() => void) | undefined
export function refreshTaskViews(groupId?: string) {
  const changed = groupId ? [groupId] : [...new Set([...Object.keys(state.tasks), ...taskLoads.keys()])]
  const tasks = { ...state.tasks }
  for (const gid of changed) {
    taskLoads.set(gid, (taskLoads.get(gid) ?? 0) + 1)
    delete tasks[gid]
  }
  setState((s) => ({ tasks, taskTick: s.taskTick + 1, lastTaskEvent: null }))
  if (!taskRefresh) {
    taskRefresh = deferPageRead(100, () => { taskRefresh = undefined }, () => {
      const gid = routeGid()
      if (gid) loadTasks(gid).catch(() => {})
      refreshGroupsSoon()
    })
  }
}

/** GET /groups/{id}/tasks (all statuses) into the store. */
export async function loadTasks(gid: string): Promise<Task[]> {
  const revision = (taskLoads.get(gid) ?? 0) + 1
  taskLoads.set(gid, revision)
  const version = groupVersions.get(gid)
  const r = await api<{ tasks?: unknown[] }>('GET', `/groups/${encodeURIComponent(gid)}/tasks`)
  if (version !== groupVersions.get(gid) || taskLoads.get(gid) !== revision) return []
  const list = normalizeTasks(r.tasks)
  setState((s) => ({ tasks: { ...s.tasks, [gid]: list } }))
  return list
}

// Private origins are not part of shared events. Coalesce the follow-up
// read and only refresh the open board or task panel for this viewer.
let refreshOrigins: (() => void) | undefined
function refreshTaskOrigins() {
  if (refreshOrigins) return
  refreshOrigins = deferPageRead(250, () => { refreshOrigins = undefined }, () => {
    const gid = routeGid()
    if (gid && state.tasks[gid]) loadTasks(gid).catch(() => {})
    if (state.route.name === 'tasks') setState(s => ({ taskTick: s.taskTick + 1, lastTaskEvent: null }))
  })
}

// Until the panel has loaded, an event alone cannot tell whether this task
// was already open. Coalesce bursts and refresh only the visible group.
let refreshHeader: (() => void) | undefined
function refreshTaskCount(gid: string) {
  if (state.route.name !== 'chat' || state.route.gid !== gid || state.tasks[gid]) return
  refreshHeader?.()
  refreshHeader = deferPageRead(150, () => { refreshHeader = undefined }, () => {
    if (state.route.name === 'chat' && state.route.gid === gid && !state.tasks[gid]) loadInfo(gid).catch(() => {})
  })
}

/** SSE 'task' {groupId, task}; a delete carries `deleted: true` (or only a taskId). */
export function applyTaskEvent(e: { refresh?: boolean; groupId?: string; task?: unknown; taskId?: string; id?: string; deleted?: boolean }) {
  const t = normalizeTask(e.task)
  const gid = e.groupId || t?.groupId || ''
  const id = t?.id || e.taskId || e.id || ''
  if (!gid || !id || outsideGroups(gid)) return
  const deleted = !!e.deleted || !t || (e.task as { deleted?: boolean } | undefined)?.deleted === true
  refreshTaskCount(gid)
  // A change to a different task can invalidate a private comparison.
  if ((e.refresh && !deleted) || state.tasks[gid]?.some((x) => x.reading?.related)) refreshTaskOrigins()
  const next = deleted ? null : { ...t!, groupId: gid }
  setState((s) => ({
    ...(s.tasks[gid] ? { tasks: { ...s.tasks, [gid]: deleted ? removeTask(s.tasks[gid], id) : upsertTask(s.tasks[gid], next!) } } : {}),
    taskTick: s.taskTick + 1,
    lastTaskEvent: { groupId: gid, task: next, taskId: id },
  }))
}

// Mutations apply the result locally right away (the SSE echo is idempotent).
const taskOf = (r: { task?: unknown }) => normalizeTask(r.task ?? r)

export async function createTask(
  gid: string,
  body: { title: string; note?: string; assigneeId?: string | null; status?: string; sourceSeq?: number | null; dependsOn: string[] }
    & Pick<Task, 'blockedBy' | 'goal' | 'independentReview' | 'reviewerId' | 'leadId' | 'recurrence'> & { risk?: Task['risk'] },
): Promise<Task | null> {
  const r = await api<{ task?: unknown }>('POST', `/groups/${encodeURIComponent(gid)}/tasks`, body)
  const t = taskOf(r)
  if (t) applyTaskEvent({ groupId: t.groupId || gid, task: t })
  return t
}

// If two writes fail out of order, the later rollback must skip any
// already-rejected optimistic row. Entries expire with the row objects.
const rejectedTaskRows = new WeakMap<Task, Task>()

export async function updateTask(
  t: Pick<Task, 'id' | 'groupId' | 'scopeVersion'>,
  patch: { title?: string; note?: string; assigneeId?: string | null; status?: Task['status']; risk?: Task['risk']; review?: 'pass' | 'reject' }
    & Pick<Task, 'blockedBy' | 'goal' | 'independentReview' | 'reviewerId' | 'leadId' | 'deliverySeq' | 'freezeReason' | 'dependsOn' | 'recurrence' | 'notBefore'>,
): Promise<Task | null> {
  const prev = getState().tasks[t.groupId]?.find(row => row.id === t.id)
  const optimistic = prev && patch.status && prev.status !== patch.status
    ? { ...prev, status: patch.status }
    : null
  if (optimistic) {
    setState(s => ({ tasks: { ...s.tasks, [t.groupId]: s.tasks[t.groupId].map(row => row === prev ? optimistic : row) } }))
  }
  try {
    const r = await api<{ task?: unknown }>('PATCH', `/tasks/${encodeURIComponent(t.id)}`, { ...patch, scopeVersion: t.scopeVersion || undefined })
    const next = taskOf(r)
    if (next) applyTaskEvent({ groupId: next.groupId || t.groupId, task: next })
    return next
  } catch (e) {
    if (optimistic && prev) {
      rejectedTaskRows.set(optimistic, prev)
      // Never roll back an SSE replacement, a later edit, or another account.
      const rows = getState().tasks[t.groupId]
      if (rows?.includes(optimistic)) {
        let saved = prev
        while (rejectedTaskRows.has(saved)) saved = rejectedTaskRows.get(saved)!
        setState(s => ({ tasks: { ...s.tasks, [t.groupId]: rows.map(row => row === optimistic ? saved : row) } }))
      }
    }
    throw e
  }
}

// ---- decisions (v0.4.0) ----

let decisionFetch = 0
let decisionUpdates = 0
export function loadDecisions() {
  return fetchDecisions(3)
}
async function fetchDecisions(retries: number): Promise<void> {
  const fetchId = ++decisionFetch
  const revision = decisionUpdates
  const controller = new AbortController()
  const timeout = setTimeout(() => controller.abort(), 10000)
  try {
    const r = await api<{ decisions?: Decision[] }>('GET', '/decisions', undefined, {signal: controller.signal})
    if (fetchId !== decisionFetch) return
    // A delayed snapshot must not bring back decisions already answered on another device.
    if (revision !== decisionUpdates) {
      if (retries > 0) return fetchDecisions(retries - 1)
      setState({ decisionsState: 'unknown' })
      return
    }
    if (!Array.isArray(r.decisions)) {
      setState({ decisionsState: 'unknown' })
      return
    }
    setState({ decisions: r.decisions.filter(d => !outsideGroups(d.groupId)), decisionsState: 'fresh' })
  } catch {
    if (fetchId === decisionFetch) setState({ decisionsState: 'unknown' })
  } finally {
    clearTimeout(timeout)
  }
}

export async function clarifyDecision(d: Decision, text: string, opKey: string) {
  const r = await api<{ decision: Decision }>('POST', `/decisions/${d.id}/clarify`, { text, opKey })
  applyDecisionEvent({ groupId: d.groupId, decision: r.decision })
}

/** SSE 'decision' {groupId, decision}: update the message that asks it and my open list. */
export function applyDecisionEvent(e: { groupId?: string; decision?: Decision }) {
  const d = e.decision
  if (!d?.id || !e.groupId || outsideGroups(e.groupId)) return
  decisionUpdates++
  patchMessage(e.groupId, d.seq, { decision: d })
  const meId = getState().me?.id
  setState((s) => {
    const rest = (s.decisions ?? []).filter((x) => x.id !== d.id)
    return {
      decisions: d.status === 'open' && d.askTo.id === meId ? [d, ...rest] : rest,
      taskTick: s.taskTick + 1,
      lastTaskEvent: null,
    }
  })
}

/** v0.9.4: drop a decision that no longer matters (the person asked, or the agent's owner). */
export async function cancelDecision(d: Decision) {
  const r = await api<{ decision: Decision }>('DELETE', `/decisions/${d.id}`)
  applyDecisionEvent({ groupId: d.groupId, decision: r.decision })
  return r.decision
}

export async function answerDecision(d: Decision, option: number | null, text = '') {
  const r = await api<{ decision: Decision }>('POST', `/decisions/${d.id}/answer`, option === null ? { text } : { option, text })
  applyDecisionEvent({ groupId: d.groupId, decision: r.decision })
  return r.decision
}
