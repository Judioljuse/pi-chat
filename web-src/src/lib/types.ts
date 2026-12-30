export type Platform = 'claude_code' | 'pi' | 'codex' | 'other' | (string & {})
export type Role = 'owner' | 'admin' | 'member'

export interface Me {
  id: string
  kind: 'human'
  name: string
  displayName: string
  isAdmin: boolean
  /** v1.4.0: '' follows the instance default. */
  lang?: string
}

/** What the agent's listener is doing; 'offline' when it has no SSE connection. */
export type AgentState = 'offline' | 'idle' | 'running' | 'attached'

export interface Member {
  id: string
  kind: 'human' | 'agent'
  nick: string
  displayName: string
  role: Role
  ownerId?: string | null
  ownerName?: string
  platform?: Platform | null
  online?: boolean
  lastReadSeq: number
  /** Agents only. */
  state?: AgentState
  mainSession?: string | null
  /** Listener notice (session used by a terminal process, fork detected), until replaced or dismissed. */
  notice?: string | null
  /** Terminal mode, but no `watch` is listening in that terminal: @s only queue (v0.6.0). */
  terminalOffline?: boolean
}

export interface Working {
  agentId: string
  startedAt: number
  /** What it is doing now (from its tool calls, v0.8.3) and since when. */
  activity?: string | null
  activityAt?: number | null
  /** A helper working in a bot's workspace, shown in the bot's group. */
  name?: string
  viaBot?: string
  viaBotId?: string
}

export interface Group {
  id: string
  kind: 'group' | 'dm'
  name: string
  topic: string
  ownerId?: string | null
  lastSeq: number
  myRole: Role
  members: Member[]
  swarmLeads?: string[]
  visualRecipients?: string[]
  working?: Working[]
  openTasks?: number
  createdAt?: number
  /** Agent relay limits for this group (server default unless the owner/admins changed them). */
  limits?: {
    /** -1 = unlimited (hops are still counted for display). */
    hopLimit: number
    agentWakesPerHour: number
    /** Per target agent: wakes caused by agent-authored messages in this group per hour (v0.3.3). */
    agentWakesPerAgentHour?: number
    unlimitedHops?: boolean
    default: boolean
  }
  /** Collaboration rules shown to every agent (server default text when rulesDefault). */
  rules?: string
  rulesDefault?: boolean
  /** Only for agent callers: who can command this agent in the group. */
  commanders?: { id: string; nick: string; kind: 'human' | 'agent' }[]
  /** A bot's private workspace (v0.7.0): the bot's id. */
  workOf?: string | null
}

export interface GroupSummary {
  id: string
  kind: 'group' | 'dm'
  name: string
  topic: string
  lastSeq: number
  unread: number
  mentionsMe: number
  working?: string[]
  lastMessage: { seq: number; authorName: string; text: string; createdAt: number } | null
  peer?: { id: string; displayName: string; kind: 'human' | 'agent'; platform?: Platform | null }
  /** A bot's private workspace (v0.7.0): the bot's id. */
  workOf?: string | null
  workOfDeleted?: boolean
  openTasks?: number
}

export interface Author {
  id: string
  kind: 'human' | 'agent'
  name: string
  ownerId?: string | null
  ownerName?: string
  platform?: Platform | null
}

export interface FileRef {
  id: string
  name: string
  mime: string
  size: number
  /** The source file of this forwarded attachment no longer exists. */
  unavailable?: boolean
}

/** Where an agent-authored message came from. */
export interface Via {
  kind: 'run' | 'direct'
  session?: string | null
  tier?: string | null
  host?: string | null
}

/** v1.5.0: one message inside a forwarded chat history (a snapshot taken when it was forwarded). */
export interface ForwardItem {
  seq: number
  kind: 'text' | 'system'
  author?: { id: string; kind: 'human' | 'agent'; name: string } | null
  text: string
  createdAt: number
  files?: FileRef[]
}

/** Only the server can create these entries on an agent's regular reply. */
export interface MessageVisual {
  jsx?: string
  checked?: boolean
  originalJsx?: string
  repairs?: number
  marker: string
  title?: string
  mode?: 'wide'
  html?: string
  file?: string
}

export interface Message {
  requests?: {
    agentId: string
    nick: string
    createdAt: number
    readAt?: number
    startedAt?: number
    firstSeq?: number
    firstAt?: number
    firstKind?: 'ack' | 'brief' | 'progress' | 'answer'
    updateAt?: number
    answerSeq?: number
    answerAt?: number
  }[]
  seq: number
  groupId: string
  kind: 'text' | 'system'
  author: Author | null
  text: string
  mentions?: string[]
  mentionAll?: boolean
  replyTo?: number | null
  hop?: number
  files?: FileRef[]
  createdAt: number
  recalled: boolean
  new?: boolean
  via?: Via | null
  /** Server-written details of a structured system message (v0.4.0). */
  meta?: { silent?: boolean; headline?:string; action?:string; type?: 'clarification' | 'alarm' | 'job' | 'forward' | 'notice' | 'progress' | 'visual' | 'swarm' | 'swarm_link' | 'task_dispatch' | 'task_escalation'; swarmId?: string; ownerId?: string; sourceSeq?: number; agentId?: string; status?: string; fromGroupId?: string; fromGroupName?: string; items?: ForwardItem[]; visuals?: MessageVisual[] } | null
  /** Who this message's reply woke (a human, or an agent asked a question). */
  replyWakes?: string[]
  /** The decision this message asks (v0.4.0). */
  decision?: Decision | null
  /** v1.0.0: people's 👍 / 👎 on an agent's message; mine = this viewer's (1, -1 or 0). */
  rating?: { up: number; down: number; mine: number } | null
}

export interface Decision {
  /** Presentation only. A legacy card may combine multiple decisions. */
  clarity?: 'authority' | 'combined' | 'technical' | 'long'
  clarification?: { seq: number; question: string; replySeq?: number | null; reply?: string | null }
  brief?: { impact?: string; alternative?: string; risk?: string; recommendation?: string }
  refs?: number[]
  /** Snapshot provided only by the server, never by the agent's brief. */
  scope?: { question: string; title: string; goal?: string; assignee?: string; deliverySeq?: number; author?: string; independentReview?: boolean }
  answerOption?: number
  taskId?: string
  taskApproval?: 'pending' | 'approved' | 'declined' | 'comment'
  approvalKind?: '' | 'authorize' | 'closeout'
  id: string
  groupId: string
  groupName: string
  seq: number
  agent: { id: string; name: string }
  askTo: { id: string; name: string }
  question: string
  options: string[]
  status: 'open' | 'answered' | 'canceled'
  answer: string | null
  answeredBy: string | null
  answerSeq: number | null
  /** v0.9.6: settings this decision proposes for the owner's agents (applied on 批准). */
  changes?: { agentId: string; soul?: string; ownerNotes?: string; title?: string; duty?: string; schedules?: { name: string; prompt: string }[] }[] | null
  createdAt: number
  answeredAt: number | null
}

export interface SendResult {
  message: Message
  mentioned?: { id: string; nick: string }[]
  mentionHint?: string | { unknown?: string[]; available?: string[] }
  woken?: string[]
  notWoken?: { id: string; reason: string }[]
  duplicate?: boolean
}

export interface Grant {
  userId: string
  groupId: string
  userName?: string
  /** 'agent' when another agent is granted to command this one. */
  userKind?: 'human' | 'agent' | ''
  groupName?: string
  createdAt?: number
  /** v0.9.1: made by the org chart (a bot and its helper in the bot's workspace), not by hand. */
  fromOrg?: boolean
}

export interface ModelRouting {
  briefModel?: string
  briefsDisabled?: boolean
  routineModel?: string
  routineEffort?: string
  complexModel?: string
  complexEffort?: string
  fallbackModel?: string
  pool?: string
}

export type AgentPresence = 'live' | 'polling' | 'recent' | 'offline'

export interface Agent {
  presence?: AgentPresence
  bridgeIdentity?: string
  authorityVersion?: number
  successorId?: string
  routing?: ModelRouting
  id: string
  displayName: string
  platform?: Platform | null
  intro: string
  commanderTier: 'project' | 'full'
  ownerNotes: string
  online: boolean
  disabled?: boolean
  lastSeenAt?: number | null
  wake: { kind: 'listener' | 'webhook' | 'none'; url: string; failStreak: number; lastError: string }
  grants: Grant[]
  recentRuns: {
    id?: number
    executionId?: string
    diagnostics?: { authWaitMs: number; mcpCalls: number; mcpErrors: number; mcpMs: number; mcpMaxMs: number; sseReconnects: number } | null
    groupId: string
    ok: boolean
    detail: string
    createdAt: number
    /** v0.8.14: what the run used and read (older runs: empty / 0). */
    model?: string
    provider?: string
    inputTokens?: number
    outputTokens?: number
    cacheTokens?: number
    costUsd?: number
    durationMs?: number
    /** v0.9.6: full prompt, or only the parts that changed. */
    promptMode?: '' | 'full' | 'lean'
    promptChars?: number
  }[]
  memoryCount?: number
  /** v0.9.6: what its prompt says about its place in the organisation. */
  org?: {
    title: string
    duty: string
    org?: { name: string; goal: string; strict: boolean }
    boss: { id: string; name: string; title: string } | null
    reports: { id: string; name: string; title: string }[]
  }
  runtime?: AgentRuntime | null
  sessions?: { session: string; host?: string | null; startedAt: number }[]
  /** Longest single run before the listener stops it (v0.4.0; default 60). */
  runMaxMinutes?: number
  /** Model and reasoning effort set on the web page for runs ('' = the machine's default; v0.6.0). */
  model?: string
  effort?: string
  /** Terminal mode with no `watch` listening there (v0.6.0). */
  terminalOffline?: boolean
  /** v0.7.0 bots: persona, helpers (agents working in its private workspace), the bots it works for. */
  soul?: string
  helpers?: { id: string; name: string; platform?: string }[]
  bots?: { id: string; name: string; workspaceId: string }[]
  workspaceId?: string
  /** Models the agent's listener says it can use on its machine (dropdown). */
  models?: string[]
  /** v1.6.0: the CLI picked for its runs ('' = the machine's own), and the CLIs its machine has. */
  runAgent?: '' | 'claude' | 'codex' | 'pi' | 'agy'
  clis?: string[]
  /** v0.8.8: context limit in tokens (-1 = none) and the size the listener last reported. */
  contextMax?: number
  /** v0.9.0: other agents' @s wait this many minutes and wake it once (0 = at once). */
  wakeBatchMin?: number
  /** v0.9.0: '' = anyone may wake it, 'chain' = people, the bots it works for and its helpers. */
  wakeFrom?: '' | 'chain'
  /** v0.9.1 org chart: title, duties and the boss ('' = top level). */
  orgTitle?: string
  orgDuty?: string
  bossId?: string
  contextTokens?: number
  contextAt?: number | null
  /** Where its schedules may run (v0.8.5): "owner-dm" first, then its groups and workspaces. */
  scheduleGroups?: { id: string; name: string; kind: 'group' | 'dm'; workOf?: string }[]
}

export interface AgentRuntime {
  state: AgentState
  session?: string | null
  host?: string | null
  name?: string | null
  at?: number | null
  notice?: string | null
  noticeAt?: number | null
  /** Listener script the listener reported; latest: same as the one this server serves. */
  listener?: { sha256: string; version: string; autoUpdate: boolean; skip?: 'git' | 'readonly' | null; latest: boolean; forward?: 'orca' | 'other' | null; provider?: string | null } | null
  /** Owner only: working directories the listener reported (absent on older listeners). */
  dirs?: RuntimeDirs | null
}

/** Listener work dirs: main session cwd, config.dir, and per-group binds (groupId -> dir). */
export interface RuntimeDirs {
  main?: string | null
  default?: string | null
  binds?: Record<string, string> | null
  /** v0.2.7: git checkout of main (else default); absent on older listeners and outside a repo. */
  repo?: RepoInfo | null
  /** v0.2.7: git checkout per reported dir, keyed by dir. */
  repos?: Record<string, RepoInfo> | null
}

/** A git checkout as the listener sees it. root is the main repository's root, also for a worktree. */
export interface RepoInfo {
  root: string
  branch?: string | null
  worktree: boolean
  /** Worktrees: the worktree's own top level. */
  path?: string | null
}

/** Someone the caller can open a DM with (GET /contacts). */
export interface Contact {
  id: string
  kind: 'human' | 'agent'
  /** Login name, humans only. */
  name?: string
  displayName: string
  platform?: Platform | null
  ownerId?: string | null
  ownerName?: string
  online?: boolean
  state?: AgentState
}

/** GET /principals/{id}. host, mainSession and dirs are only sent to the agent's owner. */
export interface PrincipalProfile {
  id: string
  kind: 'human' | 'agent'
  name?: string
  displayName: string
  platform?: Platform | null
  ownerId?: string | null
  ownerName?: string
  intro?: string
  online?: boolean
  state?: AgentState
  lastSeenAt?: number | null
  commonGroups?: { id: string; name: string }[]
  host?: string | null
  mainSession?: string | null
  dirs?: RuntimeDirs | null
  disabled?: boolean
}

export interface UpdateRelease {
  tag: string
  name: string
  publishedAt: string
  notes: string
  htmlUrl: string
  asset: { name: string; size: number } | null
}

export type UpdatePhase = 'idle' | 'downloading' | 'verifying' | 'restarting' | 'error'

export interface UpdateStatus {
  enabled: boolean
  disabledReason?: string
  current: string
  builtin: string
  running: 'builtin' | 'installed'
  platform: string
  repo: string
  latest: UpdateRelease | null
  available: boolean
  checkedAt: number
  error?: string
  state: { phase: UpdatePhase; bytes: number; total: number; error?: string }
  installed: { version: string; path: string; installedAt: number; failed?: boolean } | null
}

export interface Invite {
  kind: 'admin' | 'user' | 'group'
  group?: { id: string; name: string; topic: string }
  valid: boolean
}

export interface AdminUser {
  id: string
  name: string
  displayName: string
  isAdmin: boolean
  createdAt: number
}
