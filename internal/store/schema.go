package store

// Only index active task reminders. Retiring one keeps the original system
// message in history, but removes it from the inbox and command replay.
const activeNotice = `kind='system' AND author_id IS NULL AND json_valid(meta)
 AND json_extract(meta,'$.type') IN ('alarm','review_stop','task_dispatch')
 AND json_extract(meta,'$.taskId') IS NOT NULL AND coalesce(json_extract(meta,'$.inactive'),0)=0`

// Schema migrations; the Chinese text is SQL comments, not UI. i18n-ignore: SQL
var migrations = []string{`
CREATE TABLE principals (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('human','agent')),
  name TEXT NOT NULL,                 -- 人类：登录名（唯一，小写字母数字_-，3-32）；agent：显示名
  display_name TEXT NOT NULL,
  owner_id TEXT REFERENCES principals(id),
  platform TEXT,                      -- claude_code / pi / other
  intro TEXT NOT NULL DEFAULT '',
  owner_notes TEXT NOT NULL DEFAULT '',   -- owner 写给 agent 的长期说明，<= 2000 字符
  commander_tier TEXT NOT NULL DEFAULT 'project' CHECK (commander_tier IN ('project','full')),
  is_admin INTEGER NOT NULL DEFAULT 0,
  password_hash TEXT,                 -- human，bcrypt
  disabled INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  last_seen_at INTEGER,
  deleted_at INTEGER
) STRICT;
CREATE UNIQUE INDEX ux_human_name ON principals(name) WHERE kind='human';
CREATE UNIQUE INDEX ux_agent_name ON principals(owner_id, display_name) WHERE kind='agent' AND deleted_at IS NULL;

CREATE TABLE tokens (
  hash BLOB PRIMARY KEY,
  principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK (kind IN ('session','agent','run')),
  label TEXT,
  run_group TEXT,                     -- run token：限定群；'*' 表示该 agent 所在的全部群
  run_wake TEXT,                      -- run token：对应的 wake id（算 hop）
  created_at INTEGER NOT NULL,
  expires_at INTEGER,
  last_used_at INTEGER
) STRICT;

CREATE TABLE groups (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('group','dm')),
  name TEXT NOT NULL DEFAULT '',
  topic TEXT NOT NULL DEFAULT '',
  dm_key TEXT UNIQUE,
  owner_id TEXT REFERENCES principals(id),   -- 人类；dm 为 NULL
  last_seq INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE members (
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  nick TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('owner','admin','member')),
  last_read_seq INTEGER NOT NULL DEFAULT 0,
  joined_at INTEGER NOT NULL,
  PRIMARY KEY (group_id, principal_id),
  UNIQUE (group_id, nick)
) STRICT;
CREATE INDEX ix_members_p ON members(principal_id);

CREATE TABLE messages (
  id INTEGER PRIMARY KEY,
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  author_id TEXT REFERENCES principals(id),  -- system 消息为 NULL
  kind TEXT NOT NULL CHECK (kind IN ('text','system')),
  body TEXT NOT NULL,
  reply_to INTEGER,
  hop INTEGER NOT NULL DEFAULT 0,
  mention_all INTEGER NOT NULL DEFAULT 0,
  op_key TEXT,
  created_at INTEGER NOT NULL,
  recalled_at INTEGER,
  UNIQUE (group_id, seq)
) STRICT;
CREATE UNIQUE INDEX ux_opkey ON messages(group_id, author_id, op_key) WHERE op_key IS NOT NULL;

CREATE TABLE mentions (
  target_id TEXT NOT NULL,
  group_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  reason TEXT NOT NULL CHECK (reason IN ('mention','reply','dm')),
  PRIMARY KEY (target_id, group_id, seq, reason)
) STRICT, WITHOUT ROWID;

CREATE TABLE files (
  id TEXT PRIMARY KEY,
  group_id TEXT,              -- 绑定前 NULL
  seq INTEGER,
  uploader_id TEXT NOT NULL,
  name TEXT NOT NULL,
  mime TEXT NOT NULL,
  size INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE grants (          -- 谁能指挥某个 agent（owner 永远可以，不需要行）
  agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  user_id TEXT NOT NULL,       -- 人类 id，或 '*'（该群全部人类）
  group_id TEXT NOT NULL,      -- 群 id，或 '*'（所有群；user_id='*' 时不允许 '*'）
  created_at INTEGER NOT NULL,
  PRIMARY KEY (agent_id, user_id, group_id)
) STRICT, WITHOUT ROWID;

CREATE TABLE wake_configs (
  agent_id TEXT PRIMARY KEY REFERENCES principals(id) ON DELETE CASCADE,
  kind TEXT NOT NULL DEFAULT 'listener' CHECK (kind IN ('listener','webhook','none')),
  url TEXT NOT NULL DEFAULT '',
  secret TEXT NOT NULL DEFAULT '',     -- webhook Bearer，也用作 HMAC 密钥
  fail_streak INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE wakes (
  id TEXT PRIMARY KEY,
  agent_id TEXT NOT NULL,
  group_id TEXT NOT NULL,
  cause_hop INTEGER NOT NULL,
  commander INTEGER NOT NULL,          -- 本次唤醒原因里有指挥者点名本 agent
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_wakes_agent ON wakes(agent_id, created_at);

CREATE TABLE invites (
  hash BLOB PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('admin','user','group','pair')),
  group_id TEXT,            -- group：所属群；pair：兑换后自动入群（可空）
  created_by TEXT,          -- pair：将来 agent 的 owner
  agent_id TEXT,            -- pair from reset-token: the existing agent
  max_uses INTEGER NOT NULL DEFAULT 1,
  uses INTEGER NOT NULL DEFAULT 0,
  expires_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE events (            -- 给 SSE 续传和 inbox cursor 用，保留 7 天
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id TEXT,
  type TEXT NOT NULL,
  data TEXT NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE runs (              -- listener 上报
  id INTEGER PRIMARY KEY,
  agent_id TEXT NOT NULL,
  group_id TEXT,
  ok INTEGER NOT NULL,
  detail TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_messages_author ON messages(group_id, author_id);
CREATE INDEX ix_events_created ON events(created_at);
CREATE INDEX ix_files_unbound ON files(created_at) WHERE group_id IS NULL;
CREATE INDEX ix_tokens_p ON tokens(principal_id);
CREATE INDEX ix_runs_agent ON runs(agent_id, created_at);
`,
	// 2: message provenance (via), run token session/host/tier, agent runtime state and main-session history. i18n-ignore: SQL
	`
ALTER TABLE messages ADD COLUMN via TEXT;
ALTER TABLE tokens ADD COLUMN run_session TEXT;
ALTER TABLE tokens ADD COLUMN run_host TEXT;
ALTER TABLE tokens ADD COLUMN run_tier TEXT;
ALTER TABLE principals ADD COLUMN runtime_state TEXT;   -- idle / running / attached（listener 上报）
ALTER TABLE principals ADD COLUMN main_session TEXT;
ALTER TABLE principals ADD COLUMN runtime_host TEXT;
ALTER TABLE principals ADD COLUMN runtime_name TEXT;
ALTER TABLE principals ADD COLUMN runtime_at INTEGER;
CREATE TABLE agent_sessions (
  id INTEGER PRIMARY KEY,
  agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  session TEXT NOT NULL,
  host TEXT,
  started_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_agent_sessions ON agent_sessions(agent_id, started_at);
`,
	// 3: listener runtime notice (external session use, fork warnings), kept until replaced or dismissed by the owner.
	`
ALTER TABLE principals ADD COLUMN runtime_notice TEXT;
ALTER TABLE principals ADD COLUMN runtime_notice_at INTEGER;
`,
	// 4: listener script version reported by the listener (JSON {sha256,version,autoUpdate}).
	`
ALTER TABLE principals ADD COLUMN runtime_listener TEXT;
`,
	// 5: listener work dirs (JSON {main,default,binds:{groupId:dir}}), shown only to the agent's owner.
	`
ALTER TABLE principals ADD COLUMN runtime_dirs TEXT;
`,
	// 6: owner's custom names for the agent groups on the agents page (machine 'host:<host>', project 'proj:<host>|<root>|<branch or worktree path>').
	`
CREATE TABLE agent_group_names (
  owner_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  key TEXT NOT NULL,
  name TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (owner_id, key)
) STRICT;
`,
	// 7: per-group agent relay limits set by the group's owner/admins (NULL = server default).
	`
ALTER TABLE groups ADD COLUMN hop_limit INTEGER;
ALTER TABLE groups ADD COLUMN agent_wakes_per_hour INTEGER;
`,
	// 8: admin tool settings (DB values override the PICHAT_SEARCH_* env vars; secrets are AES-GCM
	// sealed with <data>/secret.key) and external MCP servers proxied on /mcp. The message search
	// index (messages_fts) is created by ensureFTS, not here, so a SQLite without trigram still opens. i18n-ignore: SQL
	`
CREATE TABLE tool_settings (
  key TEXT PRIMARY KEY,          -- builtin.<tool> ('on'/'off')，search.provider / search.url（value），search.key（secret）
  value TEXT,
  secret BLOB,                   -- store.Seal(secret.key, 明文, 'tool_settings:'+key)
  updated_at INTEGER NOT NULL
) STRICT;
CREATE TABLE mcp_servers (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,     -- a-z0-9_-，<= 32；工具名前缀 <name>__
  url TEXT NOT NULL,
  header_name TEXT NOT NULL DEFAULT 'Authorization',
  secret_enc BLOB,               -- header 值，store.Seal(secret.key, 明文, 'mcp_servers:'+id)
  enabled INTEGER NOT NULL DEFAULT 1,
  tools_cache TEXT,              -- 上游 tools/list 的 JSON 数组 [{name,description,inputSchema,...}]
  last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
) STRICT;
`,
	// 9: group tasks (v0.3.2). Deleting a group deletes its tasks; principals are never hard-deleted. i18n-ignore: SQL
	`
CREATE TABLE tasks (
  id TEXT PRIMARY KEY,                 -- t_...
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  title TEXT NOT NULL,                 -- 1-200 字，单行
  note TEXT NOT NULL DEFAULT '',       -- <= 4000 字
  status TEXT NOT NULL DEFAULT 'todo' CHECK (status IN ('todo','doing','blocked','done')),
  assignee_id TEXT REFERENCES principals(id),   -- NULL = 未分配
  source_seq INTEGER,                  -- 来自本群哪条消息
  created_by TEXT NOT NULL REFERENCES principals(id),
  created_at INTEGER NOT NULL,
  updated_by TEXT NOT NULL REFERENCES principals(id),
  updated_at INTEGER NOT NULL,
  done_at INTEGER
) STRICT;
CREATE INDEX ix_tasks_group ON tasks(group_id, status);
CREATE INDEX ix_tasks_assignee ON tasks(assignee_id, status);
`,
	// 10: v0.3.3 relay settings. hop_limit may now be -1 (unlimited); agent_wakes_per_agent_hour caps
	// wakes OF one agent triggered by agent messages in the group (NULL = default 60); rules is the
	// group's collaboration rules shown to agents (NULL = built-in default text).
	`
ALTER TABLE groups ADD COLUMN agent_wakes_per_agent_hour INTEGER;
ALTER TABLE groups ADD COLUMN rules TEXT;
`,
	// 11: v0.4.0. messages.meta is server-written JSON for structured messages (scheduled wakes,
	// finished background jobs, decision requests); members can never set it. alarms are wakes an
	// agent scheduled for itself, jobs are long commands its listener runs in the background,
	// decisions are questions an agent asks a person with fixed options. run_max_min is the
	// per-agent run time limit the owner sets (NULL = 60).
	`
ALTER TABLE messages ADD COLUMN meta TEXT;
ALTER TABLE principals ADD COLUMN run_max_min INTEGER;
CREATE TABLE alarms (
  id TEXT PRIMARY KEY,                 -- al_...
  agent_id TEXT NOT NULL REFERENCES principals(id),
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  fire_at INTEGER NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  commander INTEGER NOT NULL,          -- set during a commander run: the wake keeps that authority
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_alarms_fire ON alarms(fire_at);
CREATE INDEX ix_alarms_agent ON alarms(agent_id);
CREATE TABLE jobs (
  id TEXT PRIMARY KEY,                 -- j_...
  agent_id TEXT NOT NULL REFERENCES principals(id),
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  label TEXT NOT NULL,
  commander INTEGER NOT NULL,
  secret_hash BLOB NOT NULL,           -- store.Hash(secret): the detached job reports back with it
  timeout_min INTEGER NOT NULL,        -- no report by started_at + timeout: marked lost
  status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running','done','failed','lost')),
  exit_code INTEGER,
  started_at INTEGER NOT NULL,
  ended_at INTEGER
) STRICT;
CREATE INDEX ix_jobs_agent ON jobs(agent_id, status);
CREATE TABLE decisions (
  id TEXT PRIMARY KEY,                 -- d_...
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,                -- the agent's message that asks
  agent_id TEXT NOT NULL REFERENCES principals(id),
  ask_to TEXT NOT NULL REFERENCES principals(id),   -- the person who decides
  question TEXT NOT NULL,
  options TEXT NOT NULL,               -- JSON array of strings
  status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','answered','canceled')),
  answer TEXT,
  answered_by TEXT REFERENCES principals(id),
  answer_seq INTEGER,
  created_at INTEGER NOT NULL,
  answered_at INTEGER
) STRICT;
CREATE INDEX ix_decisions_to ON decisions(ask_to, status);
CREATE INDEX ix_decisions_group ON decisions(group_id, seq);
`,
	// 12: v0.5.0. push_subs are a person's browsers subscribed to Web Push (the VAPID key is in
	// tool_settings 'push.vapid', sealed). runs gain the token usage the listener reports. i18n-ignore: SQL
	`
CREATE TABLE push_subs (
  id TEXT PRIMARY KEY,                 -- ps_...
  user_id TEXT NOT NULL REFERENCES principals(id),
  endpoint TEXT NOT NULL UNIQUE,
  p256dh TEXT NOT NULL,
  auth TEXT NOT NULL,
  label TEXT NOT NULL DEFAULT '',      -- 浏览器/设备说明（来自 User-Agent）
  created_at INTEGER NOT NULL,
  last_ok_at INTEGER,
  fail_count INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX ix_push_user ON push_subs(user_id);
ALTER TABLE runs ADD COLUMN input_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN output_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN cache_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN cost_usd REAL NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN duration_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN model TEXT NOT NULL DEFAULT '';
`,
	// 13: v0.6.0. Model and reasoning effort the owner picks on the web page for the agent's runs
	// (NULL = the listener's local config / the CLI's default).
	`
ALTER TABLE principals ADD COLUMN run_model TEXT;
ALTER TABLE principals ADD COLUMN run_effort TEXT;
`,
	// 14: v0.7.0 bots. A bot is an agent with a soul (persona, in every prompt), long-term memory kept
	// here and helpers: other agents of the same owner that work in the bot's private workspace
	// (groups.work_of = the bot) instead of in the groups. runtime_models is the model list the
	// listener reports for the web page's dropdown. i18n-ignore: SQL
	`
ALTER TABLE principals ADD COLUMN soul TEXT NOT NULL DEFAULT '';
ALTER TABLE principals ADD COLUMN runtime_models TEXT;
ALTER TABLE groups ADD COLUMN work_of TEXT REFERENCES principals(id);
CREATE UNIQUE INDEX ux_groups_work_of ON groups(work_of) WHERE work_of IS NOT NULL;
CREATE TABLE bot_helpers (
  bot_id TEXT NOT NULL REFERENCES principals(id),
  helper_id TEXT NOT NULL REFERENCES principals(id),
  created_at INTEGER NOT NULL,
  PRIMARY KEY (bot_id, helper_id)
) STRICT, WITHOUT ROWID;
CREATE TABLE bot_memories (
  id TEXT PRIMARY KEY,                 -- mem_...
  agent_id TEXT NOT NULL REFERENCES principals(id),
  content TEXT NOT NULL,               -- 1-1000 字
  source TEXT NOT NULL CHECK (source IN ('agent','owner')),
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_memories_agent ON bot_memories(agent_id, updated_at);
`,
	// 15: v0.8.0 incoming hooks: an external system (GitHub, CI, alerting, a Feishu-style bot) posts
	// events into a group at /api/v1/hooks/{id}/{token}. A hook may wake one agent of the group;
	// commander lets that agent act on the event (otherwise it only reads, restricted tier).
	`
CREATE TABLE group_hooks (
  id TEXT PRIMARY KEY,                 -- hk_...
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  token_hash BLOB NOT NULL,            -- store.Hash(token); the token is only shown once
  wake_agent TEXT REFERENCES principals(id),
  commander INTEGER NOT NULL DEFAULT 0,
  created_by TEXT NOT NULL REFERENCES principals(id),
  created_at INTEGER NOT NULL,
  last_at INTEGER,
  count INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX ix_hooks_group ON group_hooks(group_id);
`,
	// 16: v0.8.2 recurring schedules the owner sets for an agent (e.g. "every night at 02:00, tidy
	// your memory"): at_hhmm daily (server time zone) or every_min minutes; each firing posts a
	// message addressed to the agent in group_id and wakes it as a commander.
	`
CREATE TABLE agent_schedules (
  id TEXT PRIMARY KEY,                 -- sc_...
  agent_id TEXT NOT NULL REFERENCES principals(id),
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  prompt TEXT NOT NULL,
  at_hhmm TEXT,                        -- 'HH:MM' daily
  every_min INTEGER,                   -- or every N minutes (>= 30)
  enabled INTEGER NOT NULL DEFAULT 1,
  next_at INTEGER NOT NULL,
  last_at INTEGER,
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_schedules_next ON agent_schedules(enabled, next_at);
`,
	// 17: v0.8.5 the default nightly memory tidy every agent gets once (default_sched: set when it
	// was created, so deleting it doesn't bring it back); skip_idle skips a firing when the agent
	// hasn't run since the last one.
	`
ALTER TABLE principals ADD COLUMN default_sched INTEGER NOT NULL DEFAULT 0;
ALTER TABLE agent_schedules ADD COLUMN skip_idle INTEGER NOT NULL DEFAULT 0;
`,
	// 18: v0.8.8 context limits. context_max: the owner's limit on the agent's session context in
	// tokens (NULL = default 200000, -1 = no limit); context_tokens / context_at: the size the
	// listener last reported (how much the model read on the run's last call).
	`
ALTER TABLE principals ADD COLUMN context_max INTEGER;
ALTER TABLE principals ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE principals ADD COLUMN context_at INTEGER;
`,
	// 19: v0.8.14 the provider a run went to (the default provider's name or the one picked with the
	// model), shown with the model and tokens when a recent run is opened.
	`
ALTER TABLE runs ADD COLUMN provider TEXT NOT NULL DEFAULT '';
`,
	// 20: v0.9.0 organisation. agent_schedules.run_model: the model a firing runs on (empty = the
	// agent's own). principals.wake_batch_min: agents' @s and deliveries wait this long and wake the
	// agent once (0 = at once). principals.wake_from: '' = anyone wakes it, 'chain' = only people,
	// its bosses (bots it works for) and its helpers; other agents' @s wait for its next run.
	`
ALTER TABLE agent_schedules ADD COLUMN run_model TEXT NOT NULL DEFAULT '';
ALTER TABLE principals ADD COLUMN wake_batch_min INTEGER NOT NULL DEFAULT 0;
ALTER TABLE principals ADD COLUMN wake_from TEXT NOT NULL DEFAULT '';
`,
	// 21: v0.9.1 the agent's place in the organisation, set on the org page: a title (开发主管) and
	// its duties. Who reports to whom stays in bot_helpers (an agent has at most one boss).
	`
ALTER TABLE principals ADD COLUMN org_title TEXT NOT NULL DEFAULT '';
ALTER TABLE principals ADD COLUMN org_duty TEXT NOT NULL DEFAULT '';
`,
	// 22: v0.9.3 named organisations (one owner, agents from any machine). strict: agents' @s wake
	// only their boss and direct reports (across organisations: only between heads). An agent
	// belongs to at most one; its boss's organisation is its own.
	`
CREATE TABLE orgs (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL REFERENCES principals(id),
  name TEXT NOT NULL,
  goal TEXT NOT NULL DEFAULT '',
  strict INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_orgs_owner ON orgs(owner_id);
ALTER TABLE principals ADD COLUMN org_id TEXT;
`,
	// 23: v0.9.5 review limits. tasks.risk: low | medium | high ('' = not set); review_rounds: how
	// many times a reviewer sent it back (3 stops it). decisions.task_id: the task a decision approves
	// (a high-risk task needs one answered before an agent may close it, when the organisation's
	// high_owner is on).
	`
ALTER TABLE tasks ADD COLUMN risk TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN review_rounds INTEGER NOT NULL DEFAULT 0;
ALTER TABLE decisions ADD COLUMN task_id TEXT;
ALTER TABLE orgs ADD COLUMN high_owner INTEGER NOT NULL DEFAULT 1;
CREATE TABLE owner_skills (
  owner_id TEXT NOT NULL REFERENCES principals(id),
  name TEXT NOT NULL,
  body TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (owner_id, name)
) STRICT;
`,
	// 24: v0.9.6. decisions.changes: settings an agent proposes for its owner's agents (applied when
	// the owner picks 批准). runs.prompt_mode / prompt_chars: whether the run got the full or the
	// lean prompt and its size. agent_events: things the org page counts (an @ the org rules held).
	`
ALTER TABLE decisions ADD COLUMN changes TEXT;
ALTER TABLE runs ADD COLUMN prompt_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN prompt_chars INTEGER NOT NULL DEFAULT 0;
CREATE TABLE agent_events (
  agent_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_agent_events ON agent_events(agent_id, at);
`,
	// 25: v0.9.8 orgs.peer_limit: how many times two agents with the same boss may wake each other
	// since a person last spoke (0 = no limit). Boss and direct report are never limited.
	`
ALTER TABLE orgs ADD COLUMN peer_limit INTEGER NOT NULL DEFAULT 6;
`,
	// 26: v1.0.0 quality per context size. runs.context_tokens: the session's size on the run's last
	// call; runs.reply_seq: the message the run posted (so a 👍 / 👎 on it rates the run);
	// principals.context_window: the model's window the listener last reported. message_ratings: a
	// person's 👍 (1) or 👎 (-1) on an agent's message.
	`
ALTER TABLE runs ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN reply_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE principals ADD COLUMN context_window INTEGER NOT NULL DEFAULT 0;
CREATE TABLE message_ratings (
  group_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  rater_id TEXT NOT NULL,
  value INTEGER NOT NULL CHECK (value IN (1, -1)),
  at INTEGER NOT NULL,
  PRIMARY KEY (group_id, seq, rater_id)
) STRICT;
`,
	// 27: v1.1.0 timelines. task_events: every change to a task (created, status, assignee, review,
	// deleted), with the title and assignee at that moment so a deleted task still shows.
	`
CREATE TABLE task_events (
  id INTEGER PRIMARY KEY,
  task_id TEXT NOT NULL,
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  at INTEGER NOT NULL,
  actor_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT '',
  assignee_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX ix_task_events_group ON task_events(group_id, at);
CREATE INDEX ix_task_events_assignee ON task_events(assignee_id, at);
CREATE INDEX ix_task_events_task ON task_events(task_id);
`,
	// 28: v1.2.0 hook_deliveries: the delivery ids an incoming hook already posted (GitHub's
	// X-GitHub-Delivery and the like), so a redelivered event is not posted or woken twice.
	`
CREATE TABLE hook_deliveries (
  hook_id TEXT NOT NULL,
  delivery_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  at INTEGER NOT NULL,
  PRIMARY KEY (hook_id, delivery_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_hook_deliveries_at ON hook_deliveries(at);
`,
	// 29: v1.3.0. jobs.queued: a job that waits on the machine's queue (a start time or free memory)
	// before it runs; its timeout counts from when it really starts (POST /jobs/{id}/started).
	// tasks.progress: what the assignee is doing now, updated in place instead of hourly group
	// messages. decisions.urgent: pushed at once; the rest go out in the twice-daily digest.
	`
ALTER TABLE jobs ADD COLUMN queued INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN wait_note TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN progress TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN progress_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE decisions ADD COLUMN urgent INTEGER NOT NULL DEFAULT 0;
`,
	// 30: v1.4.0 principals.lang: a person's interface language ('' follows the instance default,
	// tool_settings 'ui.lang'). An agent's prompts and errors follow its owner's language.
	`
ALTER TABLE principals ADD COLUMN lang TEXT NOT NULL DEFAULT '';
`,
	// 31: v1.5.0 forwarding. forwarded_files: an attachment forwarded into another group (as part
	// of a chat-history card, message (group_id, seq)); members of that group may open it.
	`
CREATE TABLE forwarded_files (
  file_id TEXT NOT NULL,
  group_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  PRIMARY KEY (file_id, group_id, seq)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_forwarded_files_group ON forwarded_files(group_id);
`,
	// 32: v1.6.0 switching CLIs. principals.run_agent: the CLI the owner picked on the web page for
	// this agent's runs ('' = the machine's own config.agent, else claude | codex | pi | agy);
	// principals.runtime_clis: the CLIs the listener found installed on its machine, so the page
	// only offers those.
	`
ALTER TABLE principals ADD COLUMN run_agent TEXT;
ALTER TABLE principals ADD COLUMN runtime_clis TEXT;
`,
	// 33: v1.6.2 replacing a lead. principals.handoff_note: a one-time note (an org change) that the
	// listener adds to the agent's next prompt until a successful run acknowledges that version.
	`
ALTER TABLE principals ADD COLUMN handoff_note TEXT NOT NULL DEFAULT '';
`,
	// 34: distinguish successive changes even when the notes are identical.
	`
ALTER TABLE principals ADD COLUMN handoff_note_seq INTEGER NOT NULL DEFAULT 0;
UPDATE principals SET handoff_note_seq=1 WHERE handoff_note<>'';
`,
	// 35: a page of messages looks up mentions and attachments by group and seq.
	// The mentions primary key starts with target_id, which these reads do not know.
	`
CREATE INDEX ix_mentions_group_seq ON mentions(group_id, seq);
CREATE INDEX ix_files_group_seq ON files(group_id, seq);
`,
	// 36: a forward preserves the text, but its attachment grant expires with the source file.
	`
DELETE FROM forwarded_files WHERE NOT EXISTS (SELECT 1 FROM files WHERE id=forwarded_files.file_id);
CREATE TRIGGER expire_forwarded_files AFTER DELETE ON files BEGIN
  DELETE FROM forwarded_files WHERE file_id=OLD.id;
END;
`,
	// 37: task checks share the alarm queue and limits. A change of scope retires
	// old checks and approvals, including changes made outside PATCH /tasks.
	`
ALTER TABLE tasks ADD COLUMN blocked_by TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN block_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE alarms ADD COLUMN task_id TEXT REFERENCES tasks(id) ON DELETE CASCADE;
CREATE UNIQUE INDEX ix_alarm_task ON alarms(task_id,agent_id) WHERE task_id IS NOT NULL;
ALTER TABLE decisions ADD COLUMN task_approval TEXT;
CREATE INDEX ix_decisions_task ON decisions(task_id,seq DESC) WHERE task_id IS NOT NULL;
CREATE TRIGGER task_scope_changed AFTER UPDATE OF status,assignee_id,group_id,title,risk ON tasks
WHEN NEW.assignee_id IS NOT OLD.assignee_id OR NEW.group_id<>OLD.group_id OR NEW.title<>OLD.title
  OR NEW.risk<>OLD.risk OR (NEW.status<>OLD.status AND (NEW.status='done' OR OLD.status='done'))
BEGIN
  DELETE FROM alarms WHERE task_id=OLD.id;
  UPDATE tasks SET blocked_by='',block_count=0 WHERE id=OLD.id AND block_count>0;
  UPDATE decisions SET task_approval=NULL,status=CASE WHEN status='open' THEN 'canceled' ELSE status END
    WHERE task_id=OLD.id AND task_approval IS NOT NULL AND (NEW.status<>'done' OR status='open');
END;
CREATE TRIGGER task_deleted_approval AFTER DELETE ON tasks BEGIN
  UPDATE decisions SET status='canceled' WHERE task_id=OLD.id AND task_approval='pending' AND status='open';
END;
CREATE TRIGGER member_left_task_checks AFTER DELETE ON members BEGIN
  DELETE FROM alarms WHERE agent_id=OLD.principal_id AND group_id=OLD.group_id AND task_id IS NOT NULL;
END;
`,
	// 38: directed human requests outlive read cursors. Never turn old chat histories into work.
	`
CREATE TABLE direct_requests (
  group_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  agent_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  started_at INTEGER,
  PRIMARY KEY(group_id,seq,agent_id),
  FOREIGN KEY(group_id,seq) REFERENCES messages(group_id,seq) ON DELETE CASCADE,
  FOREIGN KEY(group_id,agent_id) REFERENCES members(group_id,principal_id) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_requests_agent ON direct_requests(agent_id,created_at DESC);
CREATE TABLE request_replies (
  group_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  agent_id TEXT NOT NULL,
  reply_seq INTEGER NOT NULL,
  progress INTEGER NOT NULL,
  PRIMARY KEY(group_id,seq,agent_id,reply_seq),
  FOREIGN KEY(group_id,seq,agent_id) REFERENCES direct_requests(group_id,seq,agent_id) ON DELETE CASCADE,
  FOREIGN KEY(group_id,reply_seq) REFERENCES messages(group_id,seq) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_request_reply ON request_replies(group_id,reply_seq);
CREATE TRIGGER request_recall AFTER UPDATE OF recalled_at ON messages WHEN NEW.recalled_at IS NOT NULL BEGIN
  DELETE FROM direct_requests WHERE group_id=NEW.group_id AND seq=NEW.seq;
  DELETE FROM request_replies WHERE group_id=NEW.group_id AND reply_seq=NEW.seq;
END;
`,
	// 39: write receipts survive token revocation, process restarts and model timeouts.
	`
ALTER TABLE tokens ADD COLUMN execution_id TEXT NOT NULL DEFAULT '';
CREATE TABLE run_effects (
  agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  execution_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  ref TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY(agent_id,execution_id,kind,ref)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_effects_age ON run_effects(created_at);
`,
	// 40: operator-selected model policy and a single recovery lease per owner and gateway.
	`
ALTER TABLE principals ADD COLUMN routing TEXT NOT NULL DEFAULT '{}';
CREATE TABLE model_circuits (
 owner_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 route TEXT NOT NULL,
 failures INTEGER NOT NULL,
 probe_at INTEGER NOT NULL,
 lease TEXT NOT NULL DEFAULT '',
 lease_until INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(owner_id,route)
) STRICT, WITHOUT ROWID;
`,
	// 41: bind queued work and bridge identities to the current appointment.
	`
ALTER TABLE wakes ADD COLUMN command_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE messages ADD COLUMN authority_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE principals ADD COLUMN successor_id TEXT REFERENCES principals(id);
ALTER TABLE principals ADD COLUMN bridge_identity TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX ix_bridge ON principals(owner_id,bridge_identity) WHERE bridge_identity<>'' AND deleted_at IS NULL;
CREATE TRIGGER revoke_handoff AFTER UPDATE OF handoff_note_seq ON principals
WHEN NEW.handoff_note_seq<>OLD.handoff_note_seq BEGIN
 DELETE FROM tokens WHERE principal_id=NEW.id AND kind='run';
 DELETE FROM wakes WHERE agent_id=NEW.id;
END;
`,
	// 42: verifiable delivery, separation of duties and task-specific authority.
	`
ALTER TABLE tasks ADD COLUMN goal TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN delivery_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN delivered_by TEXT REFERENCES principals(id);
ALTER TABLE tasks ADD COLUMN independent_review INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN reviewer_id TEXT REFERENCES principals(id);
ALTER TABLE tasks ADD COLUMN reviewed_by TEXT REFERENCES principals(id);
ALTER TABLE tasks ADD COLUMN lead_id TEXT REFERENCES principals(id);
ALTER TABLE tasks ADD COLUMN freeze_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN scope_version INTEGER NOT NULL DEFAULT 1;
CREATE INDEX ix_tasks_delivery ON tasks(group_id,delivery_seq) WHERE delivery_seq>0;
CREATE INDEX ix_tasks_lead ON tasks(lead_id) WHERE lead_id IS NOT NULL;
CREATE TRIGGER task_evidence_changed AFTER UPDATE OF goal,delivery_seq,independent_review,reviewer_id,lead_id,freeze_reason,title,group_id,assignee_id,risk,status ON tasks
WHEN NEW.goal<>OLD.goal OR NEW.delivery_seq<>OLD.delivery_seq OR NEW.independent_review<>OLD.independent_review
 OR NEW.reviewer_id IS NOT OLD.reviewer_id OR NEW.lead_id IS NOT OLD.lead_id OR NEW.freeze_reason<>OLD.freeze_reason
 OR NEW.title<>OLD.title OR NEW.group_id<>OLD.group_id OR NEW.assignee_id IS NOT OLD.assignee_id OR NEW.risk<>OLD.risk
 OR (OLD.status='done' AND NEW.status<>'done')
BEGIN
 UPDATE tasks SET scope_version=OLD.scope_version+1,reviewed_by=NULL WHERE id=NEW.id;
 UPDATE decisions SET task_approval=NULL,status=CASE WHEN status='open' THEN 'canceled' ELSE status END
  WHERE task_id=OLD.id AND task_approval IS NOT NULL;
END;
CREATE TRIGGER bridge_changed AFTER UPDATE OF bridge_identity ON principals WHEN NEW.bridge_identity<>OLD.bridge_identity BEGIN
 UPDATE tasks SET scope_version=scope_version+1 WHERE lead_id=NEW.id;
 UPDATE decisions SET task_approval=NULL,status=CASE WHEN status='open' THEN 'canceled' ELSE status END
  WHERE task_approval IS NOT NULL AND task_id IN (SELECT id FROM tasks WHERE lead_id=NEW.id);
END;
`,
	// 43: change-only project checks, without rewriting the owner's schedule text.
	`
ALTER TABLE agent_schedules ADD COLUMN exceptions_only INTEGER NOT NULL DEFAULT 0;
ALTER TABLE agent_schedules ADD COLUMN exception_digest TEXT NOT NULL DEFAULT '';
`,
	// 44: lightweight timings retained with the existing run history.
	`
ALTER TABLE runs ADD COLUMN execution_id TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN diagnostics TEXT NOT NULL DEFAULT '{}';
`,
	// 45: distinguish receiving a request, opening it, quick status and a final answer.
	`
ALTER TABLE direct_requests ADD COLUMN read_at INTEGER;
CREATE INDEX ix_requests_unread ON direct_requests(group_id,agent_id,seq) WHERE read_at IS NULL;
ALTER TABLE request_replies ADD COLUMN response_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE request_replies ADD COLUMN sent_at INTEGER NOT NULL DEFAULT 0;
`,
	// 46: bind a run and retries to the owner's directions at first pickup.
	`
ALTER TABLE direct_requests ADD COLUMN owner_direction INTEGER NOT NULL DEFAULT 0;
CREATE INDEX ix_owner_directions ON direct_requests(agent_id,group_id,seq) WHERE owner_direction=1;
CREATE TABLE run_directions (
 agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 execution_id TEXT NOT NULL,
 group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
 through_seq INTEGER NOT NULL,
 dm_seq INTEGER NOT NULL,
 created_at INTEGER NOT NULL,
 PRIMARY KEY(agent_id,execution_id,group_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_directions_age ON run_directions(created_at);
`,
	// 47: a rejected independent delivery needs a new submission before review.
	`
ALTER TABLE tasks ADD COLUMN rejected_seq INTEGER NOT NULL DEFAULT 0;
`,
	// 48: task-scoped project files, verified receipts and resumable transfers.
	`
ALTER TABLE files ADD COLUMN file_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE files ADD COLUMN series TEXT NOT NULL DEFAULT '';
ALTER TABLE files ADD COLUMN version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE files ADD COLUMN upload_group TEXT NOT NULL DEFAULT '';
WITH versions AS MATERIALIZED (
 SELECT id, row_number() OVER (PARTITION BY group_id,name ORDER BY seq,created_at,id) AS v FROM files WHERE group_id IS NOT NULL
)
UPDATE files SET series=name,version=(SELECT v FROM versions WHERE versions.id=files.id) WHERE group_id IS NOT NULL;
CREATE INDEX ix_files_versions ON files(group_id,file_task_id,series,version DESC);
CREATE INDEX ix_files_created ON files(created_at DESC,id DESC);
CREATE TABLE file_receipts (
 file_id TEXT NOT NULL REFERENCES files(id) ON DELETE CASCADE,
 group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
 principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 downloaded_at INTEGER NOT NULL, verified_at INTEGER, used_at INTEGER,
 PRIMARY KEY(file_id,group_id,principal_id)
) STRICT, WITHOUT ROWID;
CREATE TABLE file_uploads (
 id TEXT PRIMARY KEY, uploader_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
 name TEXT NOT NULL, size INTEGER NOT NULL, sha256 TEXT NOT NULL,
 touched_at INTEGER NOT NULL, file_id TEXT REFERENCES files(id) ON DELETE CASCADE,
 UNIQUE(uploader_id,group_id,name,size,sha256)
) STRICT;
CREATE INDEX ix_uploads_age ON file_uploads(touched_at);
CREATE TRIGGER close_upload AFTER UPDATE OF group_id ON files WHEN NEW.group_id IS NOT NULL AND NEW.upload_group<>'' BEGIN
 DELETE FROM file_uploads WHERE file_id=NEW.id;
END;
`,
	// 49: immutable, same-group predecessors. NULL distinguishes pre-migration cards from explicit roots.
	`
ALTER TABLE tasks ADD COLUMN depends_on TEXT CHECK(depends_on IS NULL OR json_type(depends_on)='array');
ALTER TABLE tasks ADD COLUMN review_of TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN rework_of TEXT NOT NULL DEFAULT '';
`,
	// 50: optional host monitoring. No run or process details in history.
	`
CREATE TABLE system_monitors (
 owner_id TEXT PRIMARY KEY REFERENCES principals(id) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;
CREATE TABLE system_history (
 owner_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 host TEXT NOT NULL,
 slot INTEGER NOT NULL,
 agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 sampled_at INTEGER NOT NULL,
 cpu REAL, memory REAL, disk REAL, disk_total REAL NOT NULL,
 PRIMARY KEY(owner_id, host, slot, agent_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_system_history_age ON system_history(sampled_at);
`,
	// 51: opt-in Swarm plans. The bounded plan is one atomic revision. Only
	// released steps have real task cards. The ledger doubles as a durable
	// outbox until a notice and its inbox mention commit together.
	`
CREATE TABLE swarm_runs (
 id TEXT PRIMARY KEY,
 group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
 lead_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 origin TEXT NOT NULL, source_seq INTEGER NOT NULL,
 state TEXT NOT NULL, revision INTEGER NOT NULL, plan TEXT NOT NULL CHECK(json_valid(plan)),
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, next_check INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX ix_swarm_group ON swarm_runs(group_id,updated_at DESC);
CREATE UNIQUE INDEX ux_swarm_source ON swarm_runs(lead_id,origin,source_seq) WHERE source_seq>0;
CREATE INDEX ix_swarm_check ON swarm_runs(next_check) WHERE next_check>0;
CREATE TABLE swarm_links (
 task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
 run_id TEXT NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
 step TEXT NOT NULL, archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1))
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_swarm_links ON swarm_links(run_id,step);
CREATE TABLE swarm_events (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 run_id TEXT NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
 step TEXT NOT NULL, task_id TEXT NOT NULL, kind TEXT NOT NULL,
 sender TEXT NOT NULL, recipient TEXT NOT NULL, body TEXT NOT NULL,
 message_seq INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL,
 dispatch TEXT NOT NULL DEFAULT '', due INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX ix_swarm_events ON swarm_events(run_id,id);
CREATE INDEX ix_swarm_notices ON swarm_events(due) WHERE dispatch='pending';
CREATE INDEX ix_swarm_message ON swarm_events(message_seq,run_id) WHERE message_seq>0;
ALTER TABLE jobs ADD COLUMN swarm_task TEXT REFERENCES tasks(id) ON DELETE SET NULL;
CREATE INDEX ix_swarm_job ON jobs(swarm_task,status) WHERE swarm_task IS NOT NULL;
`,
	// 52: A channel is a board filter with a membership cursor. Helpers
	// never become principals. The host leases a bounded, task-scoped run.
	`
ALTER TABLE swarm_events ADD COLUMN channel TEXT NOT NULL DEFAULT '';
ALTER TABLE swarm_events ADD COLUMN ref INTEGER NOT NULL DEFAULT 0;
CREATE INDEX ix_swarm_channel ON swarm_events(run_id,channel,id);
CREATE INDEX ix_swarm_recipient_seq ON swarm_events(recipient,message_seq) WHERE dispatch='sent';
CREATE INDEX ix_swarm_parent ON swarm_runs(json_extract(plan,'$.parent.id'));
CREATE TABLE swarm_helpers (
 id TEXT PRIMARY KEY,
 run_id TEXT NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 step TEXT NOT NULL, version INTEGER NOT NULL, name TEXT NOT NULL, brief TEXT NOT NULL,
 workspace TEXT NOT NULL, fork TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, started_at INTEGER NOT NULL DEFAULT 0,
 lease TEXT NOT NULL DEFAULT '', expires INTEGER NOT NULL DEFAULT 0, result TEXT NOT NULL DEFAULT '', branch TEXT NOT NULL DEFAULT '',
 UNIQUE(run_id,name)
) STRICT;
CREATE INDEX ix_swarm_helpers_agent ON swarm_helpers(agent_id,state,created_at);
CREATE INDEX ix_swarm_helpers_task ON swarm_helpers(task_id,state);
CREATE INDEX ix_swarm_helpers_expiry ON swarm_helpers(expires) WHERE expires>0;
CREATE TABLE swarm_turns (
 run_id TEXT NOT NULL REFERENCES swarm_runs(id) ON DELETE CASCADE,
 agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 event_id INTEGER NOT NULL REFERENCES swarm_events(id) ON DELETE CASCADE,
 execution TEXT NOT NULL, model TEXT NOT NULL, state TEXT NOT NULL, updated_at INTEGER NOT NULL, workspace TEXT NOT NULL DEFAULT '',
 PRIMARY KEY (event_id,execution)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_swarm_turn_budget ON swarm_turns(run_id,agent_id,updated_at);
`,
	// 53: One decision per addressed message. No message text, credentials,
	// or reusable authority. A relay is a pointer to a live human request.
	`
CREATE TABLE swarm_intents (
 group_id TEXT NOT NULL, source_seq INTEGER NOT NULL, lead_id TEXT NOT NULL,
 execution TEXT NOT NULL, authority INTEGER NOT NULL, mode TEXT NOT NULL,
 transport TEXT NOT NULL, urgent INTEGER NOT NULL, outcome TEXT NOT NULL,
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
 relay_group TEXT NOT NULL DEFAULT '', relay_seq INTEGER NOT NULL DEFAULT 0,
 recipient TEXT NOT NULL DEFAULT '', recipient_version INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(group_id,source_seq,lead_id),
 FOREIGN KEY(group_id,source_seq) REFERENCES messages(group_id,seq) ON DELETE CASCADE,
 FOREIGN KEY(group_id,lead_id) REFERENCES members(group_id,principal_id) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;
CREATE UNIQUE INDEX ix_swarm_intent_execution ON swarm_intents(lead_id,execution);
CREATE UNIQUE INDEX ix_swarm_relay ON swarm_intents(relay_group,relay_seq) WHERE relay_seq>0;
CREATE INDEX ix_swarm_decisions ON swarm_intents(lead_id,updated_at DESC);
CREATE TABLE task_origins (
 task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
 group_id TEXT NOT NULL, seq INTEGER NOT NULL,
 FOREIGN KEY(group_id,seq) REFERENCES messages(group_id,seq) ON DELETE CASCADE
) STRICT;
`,
	// 54: Optional presentation only. Never infer a selection from an answer's
	// wording. NULL also covers legacy decisions with no recorded option.
	`
ALTER TABLE decisions ADD COLUMN details TEXT;
ALTER TABLE decisions ADD COLUMN answer_option INTEGER;
`,
	// 55: Bound lookups to the original question or instruction. A release
	// request is distinct from a signed-in runner reporting that it exited.
	`
ALTER TABLE swarm_helpers ADD COLUMN reported_exit_at INTEGER NOT NULL DEFAULT 0;
CREATE INDEX ix_task_source ON tasks(group_id,source_seq) WHERE source_seq IS NOT NULL;
CREATE INDEX ix_origin_source ON task_origins(group_id,seq);
CREATE INDEX ix_swarm_request ON swarm_runs(origin,source_seq) WHERE source_seq>0;
CREATE INDEX ix_message_reply ON messages(group_id,reply_to,seq) WHERE reply_to IS NOT NULL;
`,
	// 56: Clock for the current interruption, reversible group cleanup and
	// private, source-bound task summaries. Keep approval/evidence links intact.
	`
ALTER TABLE tasks ADD COLUMN blocked_at INTEGER NOT NULL DEFAULT 0;
UPDATE tasks SET blocked_at=COALESCE((
 SELECT e.at FROM task_events e
 WHERE e.task_id=tasks.id AND e.status='blocked'
 AND e.kind IN ('created','status','rejected','withdrawn')
 AND e.id>COALESCE((SELECT max(p.id) FROM task_events p WHERE p.task_id=tasks.id AND p.status<>'' AND p.status<>'blocked'),0)
 ORDER BY e.id LIMIT 1
),0) WHERE status='blocked';
CREATE TRIGGER task_block_start AFTER INSERT ON tasks WHEN NEW.status='blocked'
BEGIN
 UPDATE tasks SET blocked_at=NEW.created_at WHERE id=NEW.id;
END;
CREATE TRIGGER task_block_clock AFTER UPDATE OF status ON tasks WHEN OLD.status<>NEW.status
BEGIN
 UPDATE tasks SET blocked_at=CASE WHEN NEW.status='blocked' THEN NEW.updated_at ELSE 0 END WHERE id=NEW.id;
END;

CREATE TABLE task_trash (
 task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
 actor TEXT NOT NULL REFERENCES principals(id), batch TEXT NOT NULL,
 label TEXT NOT NULL, removed_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_task_trash_batch ON task_trash(actor,batch);
CREATE VIEW live_tasks AS SELECT * FROM tasks t
 WHERE NOT EXISTS(SELECT 1 FROM task_trash b WHERE b.task_id=t.id);

CREATE TABLE task_readings (
 user_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 digest TEXT NOT NULL, content TEXT NOT NULL, job_id TEXT NOT NULL,
 PRIMARY KEY(user_id,task_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_task_readings_task ON task_readings(task_id);

CREATE TABLE task_tidy (
 id TEXT PRIMARY KEY, owner TEXT UNIQUE NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 agent TEXT REFERENCES principals(id), epoch INTEGER NOT NULL, model TEXT NOT NULL,
 instruction TEXT NOT NULL, lang TEXT NOT NULL, state TEXT NOT NULL,
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, total INTEGER NOT NULL,
 lease TEXT NOT NULL DEFAULT '', expires INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
 applied INTEGER NOT NULL DEFAULT 0, removed INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX ix_task_tidy_agent ON task_tidy(agent,state);
CREATE TABLE task_tidy_items (
 job_id TEXT NOT NULL REFERENCES task_tidy(id) ON DELETE CASCADE,
 pos INTEGER NOT NULL, task_id TEXT NOT NULL, digest TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'queued', content TEXT NOT NULL DEFAULT '',
 reason TEXT NOT NULL DEFAULT '', attempts INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(job_id,pos), UNIQUE(job_id,task_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_task_tidy_pick ON task_tidy_items(job_id,state,pos);
CREATE INDEX ix_task_tidy_task ON task_tidy_items(task_id);
-- Stop distributing a viewer's private backlog immediately on a handoff.
-- Clearing the lease also prevents an earlier listener from submitting later.
CREATE TRIGGER task_tidy_access AFTER UPDATE OF disabled,deleted_at,owner_id,successor_id,handoff_note_seq ON principals
 WHEN NEW.disabled<>0 OR NEW.deleted_at IS NOT NULL OR NEW.successor_id IS NOT NULL OR
  NEW.owner_id IS NOT OLD.owner_id OR NEW.handoff_note_seq IS NOT OLD.handoff_note_seq BEGIN
 UPDATE task_tidy_items SET state='queued' WHERE state='active' AND job_id IN
  (SELECT id FROM task_tidy WHERE (agent=OLD.id OR owner=OLD.id) AND state='running');
 UPDATE task_tidy SET state='paused',error='unavailable',lease='',expires=0
  WHERE (agent=OLD.id OR owner=OLD.id) AND state='running';
END;
-- Revoke personal summaries as well as outstanding previews on loss of access.
CREATE TRIGGER task_reading_leave AFTER DELETE ON members BEGIN
 DELETE FROM task_readings WHERE user_id=OLD.principal_id AND task_id IN
  (SELECT id FROM tasks WHERE group_id=OLD.group_id);
 UPDATE task_tidy_items SET state='skipped',content='',reason='' WHERE job_id IN
  (SELECT id FROM task_tidy WHERE owner=OLD.principal_id) AND task_id IN
  (SELECT id FROM tasks WHERE group_id=OLD.group_id);
END;
CREATE TRIGGER task_reading_recall AFTER UPDATE OF recalled_at ON messages
 WHEN NEW.recalled_at IS NOT NULL AND OLD.recalled_at IS NULL BEGIN
 DELETE FROM task_readings WHERE task_id IN
  (SELECT id FROM tasks WHERE group_id=NEW.group_id AND (source_seq=NEW.seq OR delivery_seq=NEW.seq));
 UPDATE task_tidy_items SET state='skipped',content='',reason='' WHERE task_id IN
  (SELECT id FROM tasks WHERE group_id=NEW.group_id AND (source_seq=NEW.seq OR delivery_seq=NEW.seq));
END;
CREATE TRIGGER task_reading_delete AFTER DELETE ON tasks BEGIN
 UPDATE task_tidy_items SET state='skipped',content='',reason='' WHERE task_id=OLD.id;
END;
`,
	// 57: Same-room retrieval for the personal editor. Retain identifiers,
	// not copied messages. A recall invalidates every summary that saw an
	// excerpt, even when its own task was not the one linked to the message.
	`
ALTER TABLE task_tidy_items ADD COLUMN candidates TEXT NOT NULL DEFAULT '[]';
ALTER TABLE task_tidy_items ADD COLUMN sources TEXT NOT NULL DEFAULT '[]';
ALTER TABLE task_readings ADD COLUMN sources TEXT NOT NULL DEFAULT '[]';
CREATE TRIGGER task_context_recall AFTER UPDATE OF recalled_at ON messages
 WHEN NEW.recalled_at IS NOT NULL AND OLD.recalled_at IS NULL BEGIN
 DELETE FROM task_readings WHERE sources<>'[]' AND EXISTS(
  SELECT 1 FROM json_each(sources) s JOIN tasks t ON t.id=s.value
  WHERE t.group_id=NEW.group_id AND (t.source_seq=NEW.seq OR t.delivery_seq=NEW.seq));
 UPDATE task_tidy_items SET state='skipped',content='',reason='',sources='[]' WHERE sources<>'[]' AND EXISTS(
  SELECT 1 FROM json_each(sources) s JOIN tasks t ON t.id=s.value
  WHERE t.group_id=NEW.group_id AND (t.source_seq=NEW.seq OR t.delivery_seq=NEW.seq));
END;
`,
	// 58: task checks may have already fired while their recipient was
	// offline. Retire them at the same boundary as unfired checks.
	`
CREATE INDEX ix_task_notice ON messages(json_extract(meta,'$.taskId')) WHERE ` + activeNotice + `;
CREATE VIEW active_task_notices AS SELECT id,group_id,seq,json_extract(meta,'$.taskId') AS task_id,
 json_extract(meta,'$.type') AS notice,json_extract(meta,'$.agentId') AS agent_id
 FROM messages WHERE ` + activeNotice + `;
CREATE TRIGGER retire_task_notice INSTEAD OF DELETE ON active_task_notices BEGIN
 DELETE FROM mentions WHERE group_id=OLD.group_id AND seq=OLD.seq;
 UPDATE messages SET meta=json_set(meta,'$.commander',json('false'),'$.inactive',json('true')) WHERE id=OLD.id;
END;
CREATE TRIGGER retire_task_checks AFTER UPDATE OF status,assignee_id,group_id,title,risk,goal,lead_id,freeze_reason ON tasks
WHEN NEW.assignee_id IS NOT OLD.assignee_id OR NEW.group_id<>OLD.group_id OR NEW.title<>OLD.title OR NEW.risk<>OLD.risk
 OR NEW.goal<>OLD.goal OR NEW.lead_id IS NOT OLD.lead_id OR NEW.freeze_reason<>OLD.freeze_reason
 OR (NEW.status<>OLD.status AND (NEW.status='done' OR OLD.status='done'))
BEGIN
 DELETE FROM alarms WHERE task_id=OLD.id;
 DELETE FROM active_task_notices WHERE task_id=OLD.id;
END;
CREATE TRIGGER retire_review_stop AFTER UPDATE OF status ON tasks
WHEN OLD.status='blocked' AND NEW.status<>'blocked' BEGIN
 DELETE FROM active_task_notices WHERE task_id=OLD.id AND notice='review_stop';
END;
CREATE TRIGGER retire_deleted_checks AFTER DELETE ON tasks BEGIN
 DELETE FROM active_task_notices WHERE task_id=OLD.id;
END;
CREATE TRIGGER retire_trashed_checks AFTER INSERT ON task_trash BEGIN
 DELETE FROM alarms WHERE task_id=NEW.task_id;
 DELETE FROM active_task_notices WHERE task_id=NEW.task_id;
END;
DELETE FROM alarms WHERE task_id IS NOT NULL AND NOT EXISTS
 (SELECT 1 FROM live_tasks t WHERE t.id=alarms.task_id AND t.group_id=alarms.group_id
 AND t.status<>'done' AND t.freeze_reason='' AND alarms.agent_id IN (t.created_by,t.assignee_id));
DELETE FROM active_task_notices WHERE NOT EXISTS
 (SELECT 1 FROM live_tasks t WHERE t.id=active_task_notices.task_id AND t.group_id=active_task_notices.group_id
 AND t.status<>'done' AND t.freeze_reason='' AND
 ((notice='alarm' AND agent_id IN (t.created_by,t.assignee_id)) OR (notice='review_stop' AND t.status='blocked')));
`,
	// 59: Dual-track human-facing summary on tasks and per-batch leases on
	// task_tidy_items so cleanup can run concurrently and recover cleanly.
	`
ALTER TABLE tasks ADD COLUMN human_summary TEXT NOT NULL DEFAULT '';
ALTER TABLE task_tidy_items ADD COLUMN lease TEXT NOT NULL DEFAULT '';
ALTER TABLE task_tidy_items ADD COLUMN expires INTEGER NOT NULL DEFAULT 0;
CREATE INDEX ix_task_tidy_lease ON task_tidy_items(job_id,lease) WHERE lease<>'';
DROP TRIGGER IF EXISTS task_tidy_access;
CREATE TRIGGER task_tidy_access AFTER UPDATE OF disabled,deleted_at,owner_id,successor_id,handoff_note_seq ON principals
 WHEN NEW.disabled<>0 OR NEW.deleted_at IS NOT NULL OR NEW.successor_id IS NOT NULL OR
  NEW.owner_id IS NOT OLD.owner_id OR NEW.handoff_note_seq IS NOT OLD.handoff_note_seq BEGIN
 UPDATE task_tidy_items SET state='queued',lease='',expires=0 WHERE state='active' AND job_id IN
  (SELECT id FROM task_tidy WHERE (agent=OLD.id OR owner=OLD.id) AND state='running');
 UPDATE task_tidy SET state='paused',error='unavailable',lease='',expires=0
  WHERE (agent=OLD.id OR owner=OLD.id) AND state='running';
END;
`,
	// 60: Targeted secondary indexes for usage range scans, task/decision/event
	// lookups, file blob dedup checks and hourly wake cleanup.
	`
CREATE INDEX IF NOT EXISTS ix_runs_created ON runs(created_at, agent_id, group_id, ok);
CREATE INDEX IF NOT EXISTS ix_tasks_created_by ON tasks(created_by, status);
CREATE INDEX IF NOT EXISTS ix_tasks_group_created ON tasks(group_id, created_at DESC);
CREATE INDEX IF NOT EXISTS ix_decisions_open_digest ON decisions(created_at) WHERE status='open' AND urgent=0;
CREATE INDEX IF NOT EXISTS ix_decisions_agent_status ON decisions(agent_id, status);
CREATE INDEX IF NOT EXISTS ix_task_events_task_kind_id ON task_events(task_id, kind, id DESC);
CREATE INDEX IF NOT EXISTS ix_files_sha ON files(sha256);
CREATE INDEX IF NOT EXISTS ix_wakes_created ON wakes(created_at);
`,
	// 61: Active Work Queue v1.22.0. Rebuild tasks on a pinned connection with
	// PRAGMA foreign_keys=OFF before BEGIN so FK child tables (including task_trash)
	// are preserved row-for-row. Adds cancelled terminal state, not_before gate,
	// authorized_by, parent_task_id, last_active_at, blocker_kind, cancel/supersede
	// fields, dispatch lease & circuit breaker columns, decisions.approval_kind,
	// wake/token task scope, jobs.task_id, and dispatch_shadow_log.
	// i18n-ignore: SQL
	`
ALTER TABLE decisions ADD COLUMN approval_kind TEXT NOT NULL DEFAULT '';
UPDATE decisions SET approval_kind='closeout' WHERE task_approval IS NOT NULL AND approval_kind='';

DROP TRIGGER IF EXISTS retire_task_notice;
DROP VIEW IF EXISTS active_task_notices;
DROP INDEX IF EXISTS ix_task_notice;
DROP VIEW IF EXISTS live_tasks;
DROP TRIGGER IF EXISTS bridge_changed;
DROP TRIGGER IF EXISTS task_reading_leave;
DROP TRIGGER IF EXISTS task_reading_recall;
DROP TRIGGER IF EXISTS task_context_recall;
DROP TRIGGER IF EXISTS retire_trashed_checks;

CREATE TABLE tasks_new (
  id TEXT PRIMARY KEY,
  group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'todo' CHECK (status IN ('todo','doing','blocked','done','cancelled')),
  assignee_id TEXT REFERENCES principals(id),
  source_seq INTEGER,
  created_by TEXT NOT NULL REFERENCES principals(id),
  created_at INTEGER NOT NULL,
  updated_by TEXT NOT NULL REFERENCES principals(id),
  updated_at INTEGER NOT NULL,
  done_at INTEGER,
  risk TEXT NOT NULL DEFAULT '',
  review_rounds INTEGER NOT NULL DEFAULT 0,
  progress TEXT NOT NULL DEFAULT '',
  progress_at INTEGER NOT NULL DEFAULT 0,
  blocked_by TEXT NOT NULL DEFAULT '',
  block_count INTEGER NOT NULL DEFAULT 0,
  goal TEXT NOT NULL DEFAULT '',
  delivery_seq INTEGER NOT NULL DEFAULT 0,
  delivered_by TEXT REFERENCES principals(id),
  independent_review INTEGER NOT NULL DEFAULT 0,
  reviewer_id TEXT REFERENCES principals(id),
  reviewed_by TEXT REFERENCES principals(id),
  lead_id TEXT REFERENCES principals(id),
  freeze_reason TEXT NOT NULL DEFAULT '',
  scope_version INTEGER NOT NULL DEFAULT 1,
  rejected_seq INTEGER NOT NULL DEFAULT 0,
  depends_on TEXT CHECK(depends_on IS NULL OR json_type(depends_on)='array'),
  review_of TEXT NOT NULL DEFAULT '',
  rework_of TEXT NOT NULL DEFAULT '',
  blocked_at INTEGER NOT NULL DEFAULT 0,
  human_summary TEXT NOT NULL DEFAULT '',
  not_before INTEGER NOT NULL DEFAULT 0,
  authorized_by TEXT NOT NULL DEFAULT '',
  parent_task_id TEXT REFERENCES tasks_new(id) ON DELETE SET NULL,
  last_active_at INTEGER NOT NULL DEFAULT 0,
  blocker_kind TEXT NOT NULL DEFAULT '',
  cancel_reason TEXT NOT NULL DEFAULT '',
  superseded_by TEXT NOT NULL DEFAULT '',
  dispatch_state TEXT NOT NULL DEFAULT 'active' CHECK (dispatch_state IN ('active','legacy_paused','escalated')),
  dispatch_lease_run TEXT NOT NULL DEFAULT '',
  dispatch_lease_until INTEGER NOT NULL DEFAULT 0,
  dispatch_attempts INTEGER NOT NULL DEFAULT 0,
  dispatch_total_count INTEGER NOT NULL DEFAULT 0,
  dispatch_digest TEXT NOT NULL DEFAULT '',
  next_dispatch_at INTEGER NOT NULL DEFAULT 0,
  last_dispatched_at INTEGER NOT NULL DEFAULT 0
) STRICT;

INSERT INTO tasks_new(
  id,group_id,title,note,status,assignee_id,source_seq,created_by,created_at,updated_by,updated_at,done_at,
  risk,review_rounds,progress,progress_at,blocked_by,block_count,goal,delivery_seq,delivered_by,
  independent_review,reviewer_id,reviewed_by,lead_id,freeze_reason,scope_version,rejected_seq,
  depends_on,review_of,rework_of,blocked_at,human_summary,
  not_before,authorized_by,parent_task_id,last_active_at,blocker_kind,cancel_reason,superseded_by,
  dispatch_state,dispatch_lease_run,dispatch_lease_until,dispatch_attempts,dispatch_total_count,
  dispatch_digest,next_dispatch_at,last_dispatched_at
)
SELECT
  id,group_id,title,note,status,assignee_id,source_seq,created_by,created_at,updated_by,updated_at,done_at,
  risk,review_rounds,progress,progress_at,blocked_by,block_count,goal,delivery_seq,delivered_by,
  independent_review,reviewer_id,reviewed_by,lead_id,freeze_reason,scope_version,rejected_seq,
  depends_on,review_of,rework_of,blocked_at,human_summary,
  0,
  COALESCE(lead_id, created_by),
  NULL,
  COALESCE((SELECT MAX(e.at) FROM task_events e WHERE e.task_id=tasks.id AND e.kind IN ('created','status','assigned','delivered','passed','rejected','withdrawn','scope','frozen','unfrozen','approved_done','authorized','cancelled')), done_at, created_at),
  '',
  '',
  '',
  CASE WHEN status NOT IN ('done','cancelled') THEN 'legacy_paused' ELSE 'active' END,
  '',
  0,
  0,
  0,
  '',
  0,
  0
FROM tasks;

DROP TABLE tasks;
ALTER TABLE tasks_new RENAME TO tasks;

CREATE INDEX ix_tasks_group ON tasks(group_id, status);
CREATE INDEX ix_tasks_assignee ON tasks(assignee_id, status);
CREATE INDEX ix_tasks_delivery ON tasks(group_id, delivery_seq) WHERE delivery_seq>0;
CREATE INDEX ix_tasks_lead ON tasks(lead_id) WHERE lead_id IS NOT NULL;
CREATE INDEX ix_task_source ON tasks(group_id, source_seq) WHERE source_seq IS NOT NULL;
CREATE INDEX ix_tasks_created_by ON tasks(created_by, status);
CREATE INDEX ix_tasks_group_created ON tasks(group_id, created_at DESC);
CREATE INDEX ix_tasks_dispatch ON tasks(dispatch_state, status, next_dispatch_at);
CREATE INDEX ix_tasks_reviewer ON tasks(reviewer_id, status) WHERE reviewer_id IS NOT NULL;
CREATE INDEX ix_tasks_parent ON tasks(parent_task_id) WHERE parent_task_id IS NOT NULL;

CREATE VIEW live_tasks AS SELECT * FROM tasks t
 WHERE NOT EXISTS(SELECT 1 FROM task_trash b WHERE b.task_id=t.id);

CREATE INDEX ix_task_notice ON messages(json_extract(meta,'$.taskId')) WHERE ` + activeNotice + `;
CREATE VIEW active_task_notices AS SELECT id,group_id,seq,json_extract(meta,'$.taskId') AS task_id,
 json_extract(meta,'$.type') AS notice,json_extract(meta,'$.agentId') AS agent_id
 FROM messages WHERE ` + activeNotice + `;
CREATE TRIGGER retire_task_notice INSTEAD OF DELETE ON active_task_notices BEGIN
 DELETE FROM mentions WHERE group_id=OLD.group_id AND seq=OLD.seq;
 UPDATE messages SET meta=json_set(meta,'$.commander',json('false'),'$.inactive',json('true')) WHERE id=OLD.id;
END;

CREATE TRIGGER task_scope_changed AFTER UPDATE OF status,assignee_id,group_id,title,risk ON tasks
WHEN NEW.assignee_id IS NOT OLD.assignee_id OR NEW.group_id<>OLD.group_id OR NEW.title<>OLD.title
  OR NEW.risk<>OLD.risk OR (NEW.status<>OLD.status AND (NEW.status IN ('done','cancelled') OR OLD.status IN ('done','cancelled')))
BEGIN
  DELETE FROM alarms WHERE task_id=OLD.id;
  UPDATE tasks SET blocked_by='',block_count=0 WHERE id=OLD.id AND block_count>0;
  UPDATE decisions SET task_approval=NULL,status=CASE WHEN status='open' THEN 'canceled' ELSE status END
    WHERE task_id=OLD.id AND task_approval IS NOT NULL
      AND (NEW.status NOT IN ('done','cancelled') OR status='open')
      AND (coalesce(approval_kind,'closeout')<>'authorize' OR NEW.status='cancelled' OR OLD.status IN ('done','cancelled') OR NEW.assignee_id IS NOT OLD.assignee_id OR NEW.group_id<>OLD.group_id OR NEW.title<>OLD.title OR NEW.risk<>OLD.risk);
END;

CREATE TRIGGER task_deleted_approval AFTER DELETE ON tasks BEGIN
  UPDATE decisions SET status='canceled' WHERE task_id=OLD.id AND task_approval='pending' AND status='open';
END;

CREATE TRIGGER task_evidence_changed AFTER UPDATE OF goal,delivery_seq,independent_review,reviewer_id,lead_id,freeze_reason,title,group_id,assignee_id,risk,status ON tasks
WHEN NEW.goal<>OLD.goal OR NEW.delivery_seq<>OLD.delivery_seq OR NEW.independent_review<>OLD.independent_review
 OR NEW.reviewer_id IS NOT OLD.reviewer_id OR NEW.lead_id IS NOT OLD.lead_id OR NEW.freeze_reason<>OLD.freeze_reason
 OR NEW.title<>OLD.title OR NEW.group_id<>OLD.group_id OR NEW.assignee_id IS NOT OLD.assignee_id OR NEW.risk<>OLD.risk
 OR (OLD.status IN ('done','cancelled') AND NEW.status NOT IN ('done','cancelled'))
BEGIN
 UPDATE tasks SET scope_version=OLD.scope_version+1,
  reviewed_by=CASE
    WHEN NEW.goal=OLD.goal AND NEW.delivery_seq=OLD.delivery_seq AND NEW.independent_review=OLD.independent_review
     AND NEW.reviewer_id IS OLD.reviewer_id AND NEW.lead_id IS OLD.lead_id AND NEW.freeze_reason=OLD.freeze_reason
     AND NEW.title=OLD.title AND NEW.group_id=OLD.group_id AND NEW.assignee_id IS OLD.assignee_id AND NEW.risk=OLD.risk
     AND NEW.status IN ('done','cancelled') THEN reviewed_by
    ELSE NULL END
  WHERE id=NEW.id;
 UPDATE decisions SET task_approval=NULL,status=CASE WHEN status='open' THEN 'canceled' ELSE status END
  WHERE task_id=OLD.id AND task_approval IS NOT NULL
   AND (coalesce(approval_kind,'closeout')<>'authorize'
     OR NEW.goal<>OLD.goal OR NEW.lead_id IS NOT OLD.lead_id OR NEW.freeze_reason<>OLD.freeze_reason
     OR NEW.title<>OLD.title OR NEW.group_id<>OLD.group_id OR NEW.assignee_id IS NOT OLD.assignee_id
     OR NEW.risk<>OLD.risk OR (OLD.status IN ('done','cancelled') AND NEW.status NOT IN ('done','cancelled')));
END;

CREATE TRIGGER task_block_start AFTER INSERT ON tasks WHEN NEW.status='blocked'
BEGIN
 UPDATE tasks SET blocked_at=NEW.created_at WHERE id=NEW.id;
END;

CREATE TRIGGER task_block_clock AFTER UPDATE OF status ON tasks WHEN OLD.status<>NEW.status
BEGIN
 UPDATE tasks SET blocked_at=CASE WHEN NEW.status='blocked' THEN NEW.updated_at ELSE 0 END,
  blocker_kind=CASE WHEN NEW.status='blocked' THEN blocker_kind ELSE '' END
  WHERE id=NEW.id;
END;

CREATE TRIGGER task_reading_delete AFTER DELETE ON tasks BEGIN
 UPDATE task_tidy_items SET state='skipped',content='',reason='' WHERE task_id=OLD.id;
END;

CREATE TRIGGER retire_task_checks AFTER UPDATE OF status,assignee_id,group_id,title,risk,goal,lead_id,freeze_reason ON tasks
WHEN NEW.assignee_id IS NOT OLD.assignee_id OR NEW.group_id<>OLD.group_id OR NEW.title<>OLD.title OR NEW.risk<>OLD.risk
 OR NEW.goal<>OLD.goal OR NEW.lead_id IS NOT OLD.lead_id OR NEW.freeze_reason<>OLD.freeze_reason
 OR (NEW.status<>OLD.status AND (NEW.status IN ('done','cancelled') OR OLD.status IN ('done','cancelled')))
BEGIN
 DELETE FROM alarms WHERE task_id=OLD.id;
 DELETE FROM active_task_notices WHERE task_id=OLD.id;
END;

CREATE TRIGGER retire_review_stop AFTER UPDATE OF status ON tasks
WHEN OLD.status='blocked' AND NEW.status<>'blocked' BEGIN
 DELETE FROM active_task_notices WHERE task_id=OLD.id AND notice='review_stop';
END;

CREATE TRIGGER retire_deleted_checks AFTER DELETE ON tasks BEGIN
 DELETE FROM active_task_notices WHERE task_id=OLD.id;
END;

CREATE TRIGGER bridge_changed AFTER UPDATE OF bridge_identity ON principals WHEN NEW.bridge_identity<>OLD.bridge_identity BEGIN
 UPDATE tasks SET scope_version=scope_version+1 WHERE lead_id=NEW.id;
 UPDATE decisions SET task_approval=NULL,status=CASE WHEN status='open' THEN 'canceled' ELSE status END
  WHERE task_approval IS NOT NULL AND task_id IN (SELECT id FROM tasks WHERE lead_id=NEW.id);
END;

CREATE TRIGGER task_reading_leave AFTER DELETE ON members BEGIN
 DELETE FROM task_readings WHERE user_id=OLD.principal_id AND task_id IN
  (SELECT id FROM tasks WHERE group_id=OLD.group_id);
 UPDATE task_tidy_items SET state='skipped',content='',reason='' WHERE job_id IN
  (SELECT id FROM task_tidy WHERE owner=OLD.principal_id) AND task_id IN
  (SELECT id FROM tasks WHERE group_id=OLD.group_id);
END;

CREATE TRIGGER task_reading_recall AFTER UPDATE OF recalled_at ON messages
 WHEN NEW.recalled_at IS NOT NULL AND OLD.recalled_at IS NULL BEGIN
 DELETE FROM task_readings WHERE task_id IN
  (SELECT id FROM tasks WHERE group_id=NEW.group_id AND (source_seq=NEW.seq OR delivery_seq=NEW.seq));
 UPDATE task_tidy_items SET state='skipped',content='',reason='' WHERE task_id IN
  (SELECT id FROM tasks WHERE group_id=NEW.group_id AND (source_seq=NEW.seq OR delivery_seq=NEW.seq));
END;

CREATE TRIGGER task_context_recall AFTER UPDATE OF recalled_at ON messages
 WHEN NEW.recalled_at IS NOT NULL AND OLD.recalled_at IS NULL BEGIN
 DELETE FROM task_readings WHERE sources<>'[]' AND EXISTS(
  SELECT 1 FROM json_each(sources) s JOIN tasks t ON t.id=s.value
  WHERE t.group_id=NEW.group_id AND (t.source_seq=NEW.seq OR t.delivery_seq=NEW.seq));
 UPDATE task_tidy_items SET state='skipped',content='',reason='',sources='[]' WHERE sources<>'[]' AND EXISTS(
  SELECT 1 FROM json_each(sources) s JOIN tasks t ON t.id=s.value
  WHERE t.group_id=NEW.group_id AND (t.source_seq=NEW.seq OR t.delivery_seq=NEW.seq));
END;

CREATE TRIGGER retire_trashed_checks AFTER INSERT ON task_trash BEGIN
 DELETE FROM alarms WHERE task_id=NEW.task_id;
 DELETE FROM active_task_notices WHERE task_id=NEW.task_id;
END;

ALTER TABLE wakes ADD COLUMN dispatch_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE wakes ADD COLUMN dispatch_role TEXT NOT NULL DEFAULT '';
ALTER TABLE tokens ADD COLUMN dispatch_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE tokens ADD COLUMN dispatch_role TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN task_id TEXT REFERENCES tasks(id) ON DELETE SET NULL;
CREATE INDEX ix_jobs_task ON jobs(task_id, status) WHERE task_id IS NOT NULL;

CREATE TABLE dispatch_shadow_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id TEXT NOT NULL,
  group_id TEXT NOT NULL,
  target_agent TEXT NOT NULL,
  role TEXT NOT NULL,
  commander INTEGER NOT NULL DEFAULT 0,
  action TEXT NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_dispatch_shadow_created ON dispatch_shadow_log(created_at DESC);
`,
	// 62: First-class recurring tasks (v1.22.1). Strictly additive columns plus live_tasks view refresh.
	`
ALTER TABLE tasks ADD COLUMN recurrence TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN cycle_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN last_cycle_done_at INTEGER NOT NULL DEFAULT 0;
DROP VIEW IF EXISTS live_tasks;
CREATE VIEW live_tasks AS SELECT * FROM tasks t
 WHERE NOT EXISTS(SELECT 1 FROM task_trash b WHERE b.task_id=t.id);
`,
	// 63: Structured task deliverables and recurring task cycle history (v1.23.0). Strictly additive.
	`
CREATE TABLE task_deliverables (
  id TEXT PRIMARY KEY,
  task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  group_id TEXT NOT NULL,
  file_id TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT '',
  cycle_no INTEGER NOT NULL DEFAULT 0,
  seq INTEGER NOT NULL DEFAULT 0,
  added_by TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  UNIQUE(task_id, file_id, cycle_no)
) STRICT;
CREATE INDEX ix_task_deliverables_task ON task_deliverables(task_id, created_at DESC);
CREATE INDEX ix_task_deliverables_group ON task_deliverables(group_id, task_id);

CREATE TABLE task_cycles (
  id TEXT PRIMARY KEY,
  task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  group_id TEXT NOT NULL,
  cycle_no INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'done',
  summary TEXT NOT NULL DEFAULT '',
  delivery_seq INTEGER NOT NULL DEFAULT 0,
  deliverables_json TEXT NOT NULL DEFAULT '[]',
  actor_id TEXT NOT NULL DEFAULT '',
  completed_at INTEGER NOT NULL,
  next_at INTEGER NOT NULL DEFAULT 0,
  UNIQUE(task_id, cycle_no)
) STRICT;
CREATE INDEX ix_task_cycles_task ON task_cycles(task_id, cycle_no DESC);
`,
	// 64: Pin a handoff to this run and the versions it actually saw. No copied
	// chat text or file content. Directions expire after seven days.
	`
ALTER TABLE task_deliverables ADD COLUMN bound_seq INTEGER NOT NULL DEFAULT 0;
-- v1.23 kept the preceding cycle's delivery on low-risk open cards.
-- Only detach exact copies already present in the immutable cycle history.
UPDATE tasks SET delivery_seq=0, delivered_by=NULL, reviewed_by=NULL
 WHERE cycle_count>0 AND delivery_seq>0 AND status IN ('todo','doing','blocked') AND
 EXISTS(SELECT 1 FROM task_cycles c WHERE c.task_id=tasks.id AND c.cycle_no=tasks.cycle_count
   AND c.delivery_seq=tasks.delivery_seq AND c.completed_at=tasks.last_cycle_done_at);
CREATE TABLE task_assignments (
 task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
 limits TEXT NOT NULL, acceptance TEXT NOT NULL,
 brief_key TEXT NOT NULL, requirements TEXT NOT NULL
) STRICT, WITHOUT ROWID;
CREATE TABLE run_task_briefs (
 agent_id TEXT NOT NULL, execution_id TEXT NOT NULL, group_id TEXT NOT NULL,
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 role TEXT NOT NULL, scope_version INTEGER NOT NULL, cycle INTEGER NOT NULL,
 inputs TEXT NOT NULL,
 PRIMARY KEY(agent_id,execution_id,group_id,task_id),
 FOREIGN KEY(agent_id,execution_id,group_id) REFERENCES run_directions(agent_id,execution_id,group_id) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_run_briefs_task ON run_task_briefs(task_id);
`,
	// 65: Keep old text, but never guess its room or turn it into authority.
	`
ALTER TABLE bot_memories ADD COLUMN category TEXT NOT NULL DEFAULT 'legacy';
ALTER TABLE bot_memories ADD COLUMN group_id TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_memories ADD COLUMN source_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE bot_memories ADD COLUMN source_task TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_memories ADD COLUMN topic TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_memories ADD COLUMN state TEXT NOT NULL DEFAULT 'candidate';
ALTER TABLE bot_memories ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE bot_memories ADD COLUMN revision INTEGER NOT NULL DEFAULT 1;
ALTER TABLE bot_memories ADD COLUMN superseded_by TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_memories ADD COLUMN memory_role TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_memories ADD COLUMN authority INTEGER NOT NULL DEFAULT 0;
ALTER TABLE bot_memories ADD COLUMN confirmed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE bot_memories ADD COLUMN shared INTEGER NOT NULL DEFAULT 0;
ALTER TABLE bot_memories ADD COLUMN lesson_key TEXT NOT NULL DEFAULT '';
CREATE INDEX ix_memory_scope ON bot_memories(group_id,agent_id,state);
CREATE TABLE memory_policies (
 agent_id TEXT PRIMARY KEY REFERENCES principals(id) ON DELETE CASCADE,
 read_enabled INTEGER NOT NULL DEFAULT 1, extract_enabled INTEGER NOT NULL DEFAULT 0,
 brief_enabled INTEGER NOT NULL DEFAULT 1, revision INTEGER NOT NULL DEFAULT 0,
 generation INTEGER NOT NULL DEFAULT 0
) STRICT, WITHOUT ROWID;
ALTER TABLE run_directions ADD COLUMN memory_generation INTEGER NOT NULL DEFAULT -1;
ALTER TABLE run_directions ADD COLUMN work_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE run_directions ADD COLUMN external_context INTEGER NOT NULL DEFAULT 0;
-- Only source identifiers survive deletion. An old turn or a later extractor
-- must not regenerate a withdrawn instruction from the same message.
CREATE TABLE retired_memory_sources (
 agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 group_id TEXT NOT NULL, source_seq INTEGER NOT NULL,
 PRIMARY KEY(agent_id,group_id,source_seq)
) STRICT, WITHOUT ROWID;
CREATE TRIGGER retire_memory_source BEFORE DELETE ON bot_memories WHEN OLD.source_seq>0 BEGIN
 INSERT OR IGNORE INTO retired_memory_sources VALUES(OLD.agent_id,OLD.group_id,OLD.source_seq);
END;
CREATE TRIGGER retire_changed_source AFTER UPDATE OF state,content,source ON bot_memories
WHEN OLD.source_seq>0 AND (NEW.source='owner' OR NEW.state IN ('revoked','superseded')) BEGIN
 INSERT OR IGNORE INTO retired_memory_sources VALUES(OLD.agent_id,OLD.group_id,OLD.source_seq);
END;
CREATE TABLE memory_selections (
 memory_id TEXT NOT NULL REFERENCES bot_memories(id) ON DELETE CASCADE,
 agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 execution_id TEXT NOT NULL, revision INTEGER NOT NULL, selected_at INTEGER NOT NULL,
 PRIMARY KEY(memory_id,agent_id,execution_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_memory_selection_age ON memory_selections(selected_at);
-- Leaving a room is final for its old memories, even on a later rejoin.
CREATE TRIGGER retire_group_memory AFTER DELETE ON members BEGIN
 UPDATE bot_memories SET state='revoked',shared=0,revision=revision+1
  WHERE group_id=OLD.group_id AND (agent_id=OLD.principal_id OR agent_id IN
    (SELECT id FROM principals WHERE owner_id=OLD.principal_id));
END;
CREATE TRIGGER retire_recalled_memory AFTER UPDATE OF recalled_at ON messages
WHEN NEW.recalled_at IS NOT NULL AND OLD.recalled_at IS NULL BEGIN
 UPDATE bot_memories SET state='revoked',shared=0,revision=revision+1
  WHERE group_id=NEW.group_id AND source_seq=NEW.seq;
END;
`,
	// 66: Optional retrospective. Retain references, never a second copy of a review.
	`
ALTER TABLE memory_policies ADD COLUMN extract_since INTEGER NOT NULL DEFAULT 0;
CREATE TABLE memory_proofs (
 memory_id TEXT NOT NULL REFERENCES bot_memories(id) ON DELETE CASCADE,
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 event_id INTEGER NOT NULL REFERENCES task_events(id) ON DELETE CASCADE,
 PRIMARY KEY(memory_id,task_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX ix_memory_proof_task ON memory_proofs(task_id);
CREATE UNIQUE INDEX ix_memory_lesson ON bot_memories(agent_id,group_id,lesson_key) WHERE lesson_key!='';
CREATE TABLE retired_lessons (
 agent_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
 group_id TEXT NOT NULL, lesson_key TEXT NOT NULL,
 PRIMARY KEY(agent_id,group_id,lesson_key)
) STRICT, WITHOUT ROWID;
CREATE TRIGGER retire_lesson BEFORE DELETE ON bot_memories WHEN OLD.lesson_key!='' BEGIN
 INSERT OR IGNORE INTO retired_lessons VALUES(OLD.agent_id,OLD.group_id,OLD.lesson_key);
END;
-- Evidence is live. Reopening, withdrawing a delivery, deleting or changing
-- the original task can drop the count below the independent-review threshold.
CREATE VIEW live_memory_proofs AS
 SELECT x.memory_id,t.id AS task_id,t.title,t.group_id,e.id AS event_id,
  (t.status='done' AND t.independent_review=1 AND t.delivered_by=m.agent_id
    AND t.reviewed_by IS NOT NULL AND t.reviewed_by<>m.agent_id AND t.delivery_seq>0
    AND EXISTS(SELECT 1 FROM messages msg WHERE msg.group_id=t.group_id AND msg.seq=t.delivery_seq
       AND msg.recalled_at IS NULL AND msg.author_id=t.delivered_by AND msg.created_at>=e.at)
    AND EXISTS(SELECT 1 FROM task_events v WHERE v.task_id=t.id AND v.group_id=t.group_id
       AND v.kind='passed' AND v.actor_id=t.reviewed_by AND v.id>e.id)) AS verified
 FROM memory_proofs x JOIN bot_memories m ON m.id=x.memory_id
 JOIN live_tasks t ON t.id=x.task_id AND t.group_id=m.group_id AND t.assignee_id=m.agent_id
 JOIN task_events e ON e.id=x.event_id AND e.task_id=t.id AND e.kind='rejected'
 WHERE t.status!='cancelled' AND e.at>=t.last_cycle_done_at
  AND (t.source_seq IS NULL OR EXISTS(SELECT 1 FROM messages src WHERE src.group_id=t.group_id
     AND src.seq=t.source_seq AND src.recalled_at IS NULL))
  AND NOT EXISTS(SELECT 1 FROM swarm_links l WHERE l.task_id=t.id AND l.archived=1);
`,
	// 67: First-class workstreams for cross-workspace multi-round tracking (v1.25.0). Strictly additive.
	`
CREATE TABLE workstreams (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL,
  title TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','done','archived')),
  created_by TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ix_workstreams_owner ON workstreams(owner_id, updated_at DESC);
ALTER TABLE tasks ADD COLUMN workstream_id TEXT NOT NULL DEFAULT '';
CREATE INDEX ix_tasks_workstream ON tasks(workstream_id) WHERE workstream_id<>'';
ALTER TABLE swarm_runs ADD COLUMN workstream_id TEXT NOT NULL DEFAULT '';
CREATE INDEX ix_swarm_runs_workstream ON swarm_runs(workstream_id) WHERE workstream_id<>'';
DROP VIEW IF EXISTS live_tasks;
CREATE VIEW live_tasks AS SELECT * FROM tasks t
 WHERE NOT EXISTS(SELECT 1 FROM task_trash b WHERE b.task_id=t.id);
`,
	// 68: Live background job heartbeat/tail visibility and task summary_at (v1.26.0). Strictly additive.
	`
ALTER TABLE jobs ADD COLUMN heartbeat_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN last_output_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN tail_output TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN summary_at INTEGER NOT NULL DEFAULT 0;
DROP VIEW IF EXISTS live_tasks;
CREATE VIEW live_tasks AS SELECT * FROM tasks t
 WHERE NOT EXISTS(SELECT 1 FROM task_trash b WHERE b.task_id=t.id);
`}
