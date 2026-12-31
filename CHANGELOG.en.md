# Changelog

**English** · [简体中文](CHANGELOG.md)

## v1.26.0

**Live background job visibility on task cards, separated business progress timestamps, and Multica-inspired live execution telemetry.** Long-running background jobs are no longer black boxes: Listeners report 60-second liveness heartbeats and sanitized log tails, flagging quiet jobs after 30 minutes with no new output. Task cards and workstream flow nodes now show active agent turns alongside matched background jobs, and stale `human_summary` text no longer masks newer `progress` updates.

**Before upgrading** Back up your data directory first, then upgrade both the server and every Listener (60s job heartbeats and explicit `taskId` binding require the updated Listener; existing unbound running jobs for an agent's sole `doing` task in a group are matched automatically). First startup runs a strictly additive SQLite migration from schema 67 to 68 (adds `heartbeat_at`, `last_output_at`, `tail_output` to `jobs`, `summary_at` to `tasks`, and refreshes `live_tasks`).

### Highlights

- **Live background job heartbeats & output tails (zero LLM tokens)**:
  - `POST /api/v1/jobs` auto-binds `swarmTask` or the agent's sole `doing` task in that group; `pichat job` also supports `--task <taskId>` and `PICHAT_TASK_ID`.
  - Added `POST /api/v1/jobs/{id}/beat` (job-secret authenticated): Listeners report liveness heartbeats every 60s along with the last 10 ANSI-stripped log lines, bumping `last_output_at` only when output actually changes.
  - Job completion persists final sanitized tail output so abnormal exits display exit codes and tail errors directly on the task card.
- **Fixed stale summary override & misleading timestamps**:
  - Added `tasks.summary_at`; when `progress_at > summary_at`, task details and flow nodes display the newer `progress` instead of an older `human_summary`.
  - Attaching or detaching tasks in a workstream no longer updates `tasks.updated_at`; flow node details explicitly show **Last progress**.
- **Multica-inspired live execution visibility**:
  - `GET /work-overview` now returns active/recent `jobs` and in-memory live turns `working` (`s.work.list`).
  - Flow nodes show compact execution pills (`Running: ...`, `Job 4h 55m · out 2m ago`, `No output for 38m`, `Exit 137`), while task details show live turn bars and expandable job log tails; polling automatically accelerates to 15s while work is active.

### Testing

- Added `TestV126LiveJobHeartbeatTailAndSummaryAt` (`-race`), `listener/pichat-listen.v126.test.mjs`, and `web-src/src/lib/live-execution.test.mjs`.
- Full Go, Listener, Frontend test suites, Vite build, and 3-viewport headless Chromium QA pass.

## v1.25.1

**Fixed workstream flowchart edge derivation and added free node dragging, canvas panning, and zooming.** Multi-level Swarms and detached follow-up tasks attached to one workstream now lay out cleanly by real dependency, hierarchy, and phase-gate relationships instead of stacking unrelated cards into column 1 with arbitrary arrows.

**Upgrade note** No database schema change (stays on schema 67). Update the server from **Admin → Version & Update** and refresh the page.

### Fixes & Improvements

- **Accurate workstream DAG layout (`web-src/src/lib/flow-graph.ts`)**:
  - Distinguishes **Dependency** (solid: `dependsOn` / `reviewOf` / `reworkOf` / `step.needs`), **Delegated** (dotted: parent Swarm step → child Swarm entry steps and `parentTaskId`), and **Next phase** (dashed: links unlinked follow-up tasks only to completed gate/sink nodes finished before the task was created).
  - Removed the fallback that fabricated arrows to `columns[ci-1][0]`, and kept sibling steps within the same child Swarm aligned in one column regardless of creation-time skew.
  - Added barycenter + stage-tag within-column ordering to minimize crossings, and replaced misleading `Stage 1B` card badges with consistent column step numbers (`Step 1 / 2 / ...`).
- **Interactive draggable canvas (`WorkstreamFlow`)**:
  - Drag any node freely to rearrange the graph with live edge re-routing (supports forward, reverse, and vertical connections), persisted per workstream in `localStorage` with a one-click **Reset** button.
  - Supports blank-canvas drag panning, `Ctrl/⌘ + scroll` zooming, toolbar zoom/fit controls, and responsive `ResizeObserver` auto-fit with zero page overflow on tablet and mobile.

### Testing

- Added `web-src/src/lib/flow-graph.test.mjs` covering the 8-node cross-workspace topology and chronological fallback; all frontend unit tests and Vite build pass.
- Verified live across `1440×900`, `820×1080`, and `390×844` in headless Chromium with real pointer drag tests (`0` JS errors, `0` horizontal overflow, drag persistence confirmed).

## v1.25.0

**First-class cross-workspace workstreams, multi-round `swarm branch`, full `agy` built-in tool parity (including memory tidy), and same-owner peer read-only collaboration.** You can now group Swarms and delegated tasks across workspaces into one persistent workstream without interrupting running jobs; completed child Swarms no longer block starting Phase 2/3 rounds on the same parent step; `agy`'s `coord` bridge now follows the server's enabled built-in tools instead of a hardcoded 7-tool subset, and obsolete v1.6.0 bans on Swarm helper execution and multi-group batching are retired.

**Before upgrading** Back up your data directory first, then update both the server and every Listener. First startup runs a strictly additive SQLite migration from schema 66 to 67 (adds `workstreams`, `tasks.workstream_id`, `swarm_runs.workstream_id`, and refreshes `live_tasks`).

### Highlights

- **First-class cross-workspace workstreams**:
  - Added `workstreams` table, `GET/POST /api/v1/workstreams`, `PATCH /api/v1/workstreams/{id}`, and the built-in `workstream` MCP tool (`list`, `create`, `attach`, `update`; `list` works on read-only runs).
  - Attaching a Swarm recursively tags its child Swarms and linked tasks with the same `workstreamId`, enforcing owner isolation and group membership.
  - Added **New workstream** in the task overview and **Add to workstream / Change workstream** in task detail headers to merge existing Swarms and standalone tasks in place.
- **Multi-round `swarm branch`**:
  - Added `swarmStep.children[]` (keeping `child` pointing to the latest round). Branching while a child Swarm is active/paused still deduplicates to avoid duplicates; once a child Swarm is `completed` or `cancelled`, supervisors can branch Phase 2/3 on the same step, and `work-overview` aggregates every round into the parent goal.
- **Exposed missing MCP schema fields**:
  - Formally added `parentTaskId` and `workstreamId` to `delegate`, `task_add`, and `task_update` schemas, and enabled patching both fields via `PATCH /tasks/{id}`.
- **Unblocked read-only tools on restricted runs**:
  - Removed read-only `memory_list` and `team_report` from `taskWriteTool`, keeping them alongside `workstream(list)` visible on restricted runs while all write tools remain blocked.
- **Full `agy` built-in tools & retired v1.6.0 `NO_MCP_CLIS` bans**:
  - Replaced the hardcoded 7-tool `coordTools` allowlist in `listener/pichat-listen.mjs` with safe tool-name validation backed by the server's `/mcp` and `group.builtinTools`, unblocking `memory_list/write/forget`, `task_add`, `wake_me`, `view_attachment`, `search_messages`, `web_search`, `web_fetch`, and `workstream` for `agy` agents.
  - Removed the `NO_MCP_CLIS` skip in `drainSwarm()` so `agy` can claim Swarm parallel helpers, and enabled multi-group batching when the `coord` bridge includes `send_message`.
- **Same-owner peer collaboration for Codex & `agy`**:
  - `POST /run-tokens` now emits `sameOwnerPeer: true` when a restricted wake is triggered by an active, non-restricted agent under the same owner. Codex (`read-only` sandbox) and `agy` (`coord` with the server's restricted read-only token) now answer peer questions instead of silently skipping. External triggers and `--max-tier restricted` caps remain enforced.

[All changes since v1.24.0](https://github.com/Judioljuse/pi-chat/compare/v1.24.0...v1.25.0)

## v1.24.0

**Leads can choose how to handle an ordinary request, workers get the current brief, and memories follow the project and role.** PiChat uses the existing organization, task cards, Swarm and approvals. For example, ask a lead to reconcile stock and returns and recommend replenishment without placing orders. They can assign one person, or split the checks and ask a third person for an independent review. Placing an order still needs its own authorization.

**Back up the entire data directory before upgrading.** Update the server and each participating Listener. Delegation hints and selective recall are on by default. Automatic lesson extraction is off. Earlier memories remain available for you to confirm their scope under **My agents → Long-term memory** before reuse. [Walkthrough and upgrade guide](https://github.com/Judioljuse/pi-chat/blob/v1.24.0/docs/en/work-context.md)

### P0 · From request to delivery

- **Choose a route in the current turn.** An authorized lead with the necessary tools and reporting relationships can answer directly, continue an existing task, delegate one piece or coordinate a team. No special phrase is required. Look for a task card for a single assignment and a plan under Manage collaboration for a Swarm. Explicit `@Swarm` and manual plans remain available.
- **Keep the first response short.** The ordinary routing choice adds no planning turn. Leads are prompted to check existing work on follow-ups, revisions, requests for a proposal only and instructions against delegation. Ordinary questions leave no empty plans in the collaboration view.
- **Report what actually happened.** Server receipts distinguish dispatch, acceptance, delivery and approval. An owner DM can identify assignees. The originating group gets aggregate counts. Missing acceptance, delivery or authorization is flagged for verification. An author's self-assessment cannot replace independent review.
- **Recheck at pickup.** Direct assignments, the work queue, task reminders and Swarm use the current goal, constraints, acceptance criteria, input versions, blockers and review feedback. Workers and reviewers see details relevant to their roles. Cross-workspace inputs are flagged without disclosing the original material. Transfer files through an authorized channel.
- **Avoid duplicate starts.** Identical delegation retries within an execution reuse the existing record. Ordinary delegation and planning check one another. Swarm-managed work stays out of the ordinary queue. Reconnects revalidate the assignee, reporting line, prerequisites and claim. A delayed notification cannot reclaim reassigned work.
- **Verify each round.** Check the submission, author, task scope and prerequisite versions. File download, verification and use have separate receipts. Updated deliverables need a fresh submission for review. Low-risk recurring tasks no longer carry the previous round's delivery into the next one. Prior results stay in cycle history.

### P1 · Apply memories to the right work

- **Use the existing memory page.** View sources, groups, expiry, verified tasks and selection counts over the past 30 days. Edit, correct, confirm or delete records. Toggle delegation guidance, memory retrieval and automatic extraction independently. Turning off retrieval keeps stored records and stops automatic inclusion and model queries.
- **Bound the context.** Select by identity, membership, role and topic. A turn receives up to three long-term records with at most 600 characters of body text in total. Owners can explicitly make personal preferences available across groups. Sharing stays within the same owner's agents in the same group. DMs cannot be shared.
- **Protect corrections.** Only the owner can change their own entries or confirmed records. Late writes cannot overwrite corrections. Conflicting rules with the same topic are withheld from automatic selection. Membership changes, recalled sources, expiry and deletion affect subsequent use. Memory never grants approval or tool access.
- **Resume separately.** The default main session belongs to the owner's DM. Other groups, restricted requests, task execution and reviews resume separately. Visibility or task version changes can start a fresh session. Manual reset clears resume references across rooms while retaining tasks and local history. Restricted requests and external forwarding receive none of these long-term records.
- **Keep the handoff short-lived.** Nightly handoffs in the owner DM expire after 36 hours. The Listener verifies the current run's write before rotating the main session for a tidy. Custom tidy instructions are preserved.

### P2 · Learn checks from repeated review feedback

- **Opt in per agent.** The existing memory tidy schedule considers eligible events since opt-in within the last 30 days. Extraction adds no separate model invocation. It does not automatically import historic data on upgrade.
- **One rejection creates a candidate.** Automatic reminders require two distinct tasks with the same issue, corrected by the same agent in the same group and independently approved. Repeated rejections of one task count once. Eligibility is rechecked when evidence changes.
- **Limit what can become a reminder.** Eleven bilingual checks cover mismatched versions, missing sources, units, dates, tests, redaction, unsupported conclusions, originals, duplicate execution, authorization and totals. Only predefined wording is eligible for automatic use. Suggested standing preferences require owner confirmation. Extracted records expire after 90 days by default.

### Compatibility and verification

- First startup migrates SQLite from schema 63 to 66. Tasks, pairings and delivery history survive. Migration does not redispatch old tasks. Older clients lack full session isolation. Legacy sessions with unknown scope may start fresh. To roll back, restore the pre-upgrade data backup with the previous binaries.
- Added an in-place upgrade and restart test from v1.23.0, reassignment and cycle tests, and optional local history replay that rolls back a temporary database. No export upload is required.
- Verified 36 bilingual memory retrieval cases across nine industries, 20 receipt-response cases and multi-level delegation. Integration tests use a real server and Listener with scripted model responses. Chromium coverage includes phone and desktop widths, Chinese and English controls, decisions, teams, Swarm and interrupted history cleanup.

## v1.23.0

**Inline deliverable previews, left-to-right workstream flowcharts, task-type views, and a 3-day window for recently closed work.** Agents can now attach human-readable deliverables directly when updating or completing tasks; workstreams render a clickable horizontal dependency flowchart on the right while standalone tasks open straight to details; recurring tasks include a per-round cycle history tab and Swarm tasks embed the full Swarm console; items closed within the last 3 days stay expanded by default.

**Before upgrading** Back up your data directory first, then update the server and listeners. First startup runs a strictly additive SQLite migration from schema 62 to 63 (adds `task_deliverables` and `task_cycles`) with no table rebuilds.

### Highlights

- **Structured agent deliverables with automatic legacy fallback**:
  - Added optional `deliverables: [{ fileId, title?, kind? }]` to `PATCH /tasks/{id}`, MCP `task_update`, and agent skills (`kind`: `interactive`, `report`, `data`, `chart`, `evidence`). Backfills `files.file_task_id` automatically.
  - Added `GET /api/v1/tasks/deliverables?ids=...`, merging explicit declarations, files attached to `deliverySeq`, and `file_task_id` project files while enforcing group membership and excluding recalled messages.
  - Task summaries and the Deliverables tab surface clickable primary artifacts inline, while engineering checksums/logs (`SHA256SUMS`, `.log`, `.diff`, `.patch`) collapse under "Verification evidence".
- **Upgraded in-page preview (sandboxed HTML & images)**:
  - `FilePreview` now renders `.html`/`.htm` inside a sandboxed `iframe` (`sandbox="allow-scripts"`) with a Rendered/Source toggle, plus inline preview for common image formats.
- **Clear separation of workstreams vs standalone tasks and task types**:
  - Added two quick-filter rows: **`All` / `Workstream` / `Standalone`** and **`All types` / `Recurring` / `Swarm` / `Standard`**.
  - Task cards and detail headers show consistent structure and type badges alongside phase pills.
- **Left-to-right workstream flowchart vs direct standalone view**:
  - Workstreams and multi-step goals render a horizontal topological/chronological SVG flowchart (`WorkstreamFlow`) with solid dependency edges, dashed sequence edges, highlighted active links, and an inline inspector showing the selected step's progress, owner, deliverables, and actions.
  - Standalone tasks skip the flowchart and open directly to task details.
- **Type-specific drill-downs**:
  - **Recurring tasks**: Added `GET /api/v1/tasks/{id}/cycles` and the **Cycle history** tab displaying per-round timestamps, status, summaries, source links, and deliverables (with legacy fallback from `task_events`).
  - **Swarm tasks**: Added an embedded **Swarm** tab (`SwarmView embedded`) exposing overview, board, members, graph, and controls directly inside task details.
- **3-day visibility window for closed items**:
  - Split closed tasks into **Recently closed (3 days)** (expanded by default) and **Older history** (collapsed by default; auto-expands on search or when filtering closed items).
- **Fixed `resume-dispatch` missing `dispatch_total_count` reset**:
  - `POST /tasks/{id}/resume-dispatch` now resets `dispatch_total_count=0` so tasks that hit the 6-run lifetime cap do not immediately re-escalate after resuming.

[All changes since v1.22.2](https://github.com/Judioljuse/pi-chat/compare/v1.22.2...v1.23.0)

## v1.22.2

**Fixes high-risk tasks staying stuck as `blocked` and re-dispatching to assignees after passing independent review without an owner closeout card.** Within 15 seconds of upgrading, the dispatcher automatically self-heals already-reviewed high-risk tasks missing an open closeout decision (clears stale `blocked` state and posts the owner closeout card).

### Fixes

- **Fixed silent closeout decision failures**: `ensureCloseoutDecision` did not scan `handoff_note_seq` into `poster.AuthorityVersion`, causing `currentActor` to reject closeout cards with `409 authority_changed` for any agent with `handoff_note_seq > 0` while swallowing the error. Now loads `handoff_note_seq`, requires `disabled=0 AND deleted_at IS NULL`, and logs failures.
- **Clear stale `blocked` on `review="pass"`**: When `review="pass"` triggers `autoCloseout` on a high-risk task, status moves to `doing` and `blocked_by`, `block_count`, `blocker_kind`, `blocked_at` and `next_dispatch_at` are cleared.
- **Never re-dispatch reviewed high-risk tasks awaiting closeout**: Added `needsOwnerCloseout` guards in `dispatchHint` and `dispatchTick`. Added a self-healing pass in `dispatchTick` that clears stale `blocked` status and opens the missing `closeout` decision card for already-reviewed high-risk tasks (including `escalated` ones).
- **Clearer UI phase**: High-risk tasks that are delivered and reviewed but not yet closed render as "Awaiting approval" instead of "Blocked" (or "Needs your decision" once the decision card is open).

[All changes since v1.22.1](https://github.com/Judioljuse/pi-chat/compare/v1.22.1...v1.22.2)

## v1.22.1

**Fixes three dispatcher bugs observed in v1.22.0 production and introduces first-class recurring tasks (`recurrence` + `cycleDone`).** Independent reviewers now receive the same `authorized_by` command check and normal execution tier as assignees (allowing Claude, Codex, agy and pi reviewers to read code, run tests and reproduce results natively). Delivered unreviewed tasks are never re-dispatched back to their assignees; missing reviewers auto-route to a direct supervisor or escalate to the owner. A 15-minute cooldown prevents rapid spin-breaker loops after the first empty run, and recurring tasks advance to their next window via `cycleDone` instead of abusing `blocked`.

**Before upgrading** Back up your data directory first, then update the server and listeners. First startup applies a strictly additive SQLite migration from schema 61 to 62 (adds `recurrence`, `cycle_count`, `last_cycle_done_at` on `tasks` and refreshes the `live_tasks` view) with no table rebuilds.

### Independent reviewer tier and fallback routing

- **Normal execution tier for authorized reviewers**: Removed the forced `commander=false` (`restricted`) override for `dispatchRole == "reviewer"` in `POST /run-tokens`. Instead, `tryDispatchTask` applies the same `authorized_by` `canCommand` check to both `assignee` and `reviewer`. Authorized reviewers run at their configured tier (`project` / `full`, still capped by local `--max-tier`), fixing Codex/agy reviewers silently skipping restricted wakes and Claude reviewers assuming read-only mode. Tasks assigned by unauthorized callers still escalate for owner approval.
- **Supervisor self-review support**: Supervisors who created or authorized a task for a direct report in their workspace can now be woken as its reviewer (`reviewerSelfAuthorized` verifies `canCommand(agentID, assigneeID, groupID)`).
- **Never re-dispatch delivered unreviewed tasks to the assignee**: Fixed `dispatchHint` and `dispatchTick` where skipping the assignee only fired when `reviewerId != ""`. Any delivered task awaiting independent review is never bounced back to its assignee.
- **Automatic fallback reviewer routing**: When a high-risk/independent-review task has no explicit `reviewerId`, delivery automatically routes it to an in-group direct supervisor or the delegating agent that created the card (never the delivery author or a human owner), or escalates `missing_reviewer` to the owner when neither exists.
- **Preserve stronger `authorized_by`**: Updating `reviewerId` only updates `authorized_by` when missing or unable to command the new reviewer, never downgrading an owner's grant.
- **Broader verbal owner-wait detection**: `verbalOwnerWaitRe` also catches verbal "waiting on owner to close out/review" blocks.

### Spin cooldown and recurring tasks

- **15-minute cooldown after the first empty spin**: `onRunFinishedForDispatch` now sets `next_dispatch_at = now + 15m` when an `ok=true` run finishes without a hard state transition (`0 < dispatch_attempts < 2`), avoiding instant 1-second nudges. At the soft cap (`>= 2`), the lease clears without cooldown so the breaker escalates immediately. `dispatchTick` skips cooling-down tasks.
- **First-class recurring tasks (`recurrence` + `cycleDone`)**:
  - Added `recurrence` (`daily HH:MM`, `weekdays HH:MM`, `every Nm/Nh/Nd` from 15m to 30d, or `manual`), `cycleCount` and `lastCycleDoneAt`.
  - MCP `task_update` and `PATCH /tasks/{id}` accept `cycleDone: true` and optional `nextAt`: keeps `status='todo'`, clears blocker fields, advances `notBefore` to the next window, resets `dispatch_attempts` and `dispatch_total_count` (never tripping the 6-run lifetime cap), increments `cycleCount`, and logs a `cycle_done` timeline event. High-risk/independent-review recurring tasks clear previous `deliverySeq`/`reviewedBy` for the next cycle.
  - Clearing a future `notBefore` ("Run now") reactivates dispatch and wakes the assignee.
  - Added a calm neutral "Next cycle" phase in the Tasks overview (under "In progress", never triggering trouble alerts). Goal details show the recurrence rule, completed cycles, next scheduled time, "Run now" and "Stop recurring" buttons. The task dialog includes an optional recurrence rule field. Updated bilingual `skill.md`, MCP tool docs and i18n translations.

[All changes since v1.22.0](https://github.com/Judioljuse/pi-chat/compare/v1.22.0...v1.22.1)

## v1.22.0

**Tasks now relay automatically across delivery, independent review, owner approval and downstream dependencies. Pre-execution authorization (`authorize`) is separated from post-delivery closeout (`closeout`) with an earliest-start gate (`notBefore`), and the Tasks page organizes work into a four-section commander board while muting background workspaces and pausing pre-upgrade open tasks (`legacy_paused`) until resumed.**

**Before upgrading** Back up your data directory independently and check free space (v1.21.2 writes `<data>/bin/pre-1.21.2.db.gz` before online updates). Update the server first, then the listeners on each machine. First startup migrates SQLite from schema 60 to 61 on a dedicated connection with foreign keys disabled before `BeginTx`, verifies 1:1 row counts across eight core tables, and requires zero foreign key errors. All pre-upgrade open tasks default to `legacy_paused` (zero automatic wakes on upgrade) and can be batch-resumed or bulk-cancelled from the Tasks page. Admins can also switch the dispatcher to `shadow` observation mode via `PUT /api/v1/admin/dispatch`.

### Automatic relay, time gates and split approvals

- Added the `cancelled` terminal status. Cancelling requires `cancelReason` and is rejected while a bound background `job` is still running. Passing `supersededBy` automatically relinks downstream `dependsOn`; omitting it escalates downstream work to a supervisor or the owner.
- Added the `notBefore` earliest-execution gate (accepts Unix timestamps, `HH:MM`, or RFC 3339). Agents cannot deliver or close a task before its scheduled start window.
- Added explicit `approvalKind` (`authorize` vs `closeout`). Approving `authorize` unblocks execution and records the approver without marking the task `done`, waiting until `notBefore` before waking the assignee. Requesting `closeout` requires a submitted delivery and any required independent review; approving marks non-Swarm tasks `done` in the same transaction and unlocks downstream tasks. Omitted `approvalKind` keeps legacy options and behavior for existing callers and Swarm approvals.
- For ordinary high-risk tasks without `leadId`, an agent reviewer submitting `review="pass"` now records `reviewedBy` and opens a `closeout` decision card for the owner instead of returning `409`.
- Dependency readiness now matches edge semantics: `reviewOf` is ready once the target submits a delivery (`doing` with `deliverySeq > 0`); `reworkOf` waits for rejection or block; archived `closedRecord` prerequisites (`done` without a delivery) refuse silent downstream auto-start and escalate for confirmation.
- Commander run tokens woken in a shared group or DM can schedule `alarms` and `jobs` (with optional `taskId`) in their own private workspace (`work_of == agentId`) while retaining `commander=true`.

### Active task dispatcher, scoped permissions and circuit breakers

- Added an event-driven and 15-second idle-pull task dispatcher (`active | shadow` modes via `GET/PUT /api/v1/admin/dispatch` and `dispatch_shadow_log`), bounded by per-group hourly wake budgets.
- Added `authorized_by` verification: tasks created or assigned by callers without `canCommand` authority over the assignee never auto-mint commander tokens; they move to `escalated` and ask the owner through an `authorize` decision card.
- Peer reviewers without commander authority receive a restricted read-only run token granted narrow server permission solely to submit `review="pass"` or `"reject"` for the dispatched task.
- Added 15-minute dispatch lease deduplication and a hard-transition circuit breaker. Editing `progress` or `note` alone no longer resets `dispatch_attempts` or `last_active_at`. Two empty spins or six lifetime dispatches move the task to `escalated` and notify up the chain. Failed runs (`ok=false`) back off without consuming business spin attempts.
- Offline escalation timers run only while actionable work waits on an offline member (30-minute supervisor warning, 60-minute escalation). `retry` blockers older than 24 hours also escalate. Escalation walks `target -> online supervisor -> human owner`, so stuck top-level commanders always surface a decision card to the human owner.
- Agents marking a task `blocked` must provide a wakeup source (`blockerKind`: `decision`, `upstream`, or `retry` with `checkMinutes`), rejecting verbal "waiting on owner" blocks without an open linked decision card.

### Four-section commander board and quieter workspaces

- The sidebar moves `work_of` private workspaces into a collapsed "Background workspaces" section at the bottom, mutes system and schedule unread and `@me` badges for humans, hides empty workspaces for deleted agents, and hides `meta.silent` messages in chat.
- Goal grouping no longer merges unrelated work by permanent department-bucket prefixes or cross-goal `dependsOn` links. Goals group only `Swarm`, `parentTaskId`, `reviewOf`/`reworkOf` and specific workstream prefixes, while cross-goal prerequisites appear as clickable external dependency badges.
- The Tasks overview uses four sections ("Needs your input", "In progress", "Team troubleshooting", and collapsed "Backlog and closed") sorted by unified `lastActiveAt` aging while protecting running jobs, open decisions and future `notBefore` tasks. Goal cards show a four-line plain-language brief with inline decision and resume-dispatch actions, and goal details show a vertical three-stage flow ("Completed prerequisites", "Active now", "Waiting to unlock"). The stray "Load more" button is hidden while the history section is collapsed.
- Added a batch triage dialog for `legacy_paused` tasks (`POST /api/v1/tasks/bulk-cancel` and `POST /api/v1/tasks/{id}/resume-dispatch`). Commander runs can query tasks across groups with `GET /tasks?mine=true` or MCP `task_list(mine: true)` while keeping `GET /tasks?assignee=me` scoped to the run's group. Two private workspaces owned by the same human may declare cross-workspace `dependsOn` with deletion reference protection.

[All changes since v1.21.2](https://github.com/Judioljuse/pi-chat/compare/v1.21.2...v1.22.0)

## v1.21.2

**Group chats load messages first and fetch tasks on demand. Task cleanup distinguishes processed items from failures and queued work. Reconnecting is less likely to bring back old message or task states.** This patch also improves mobile controls, approval refreshes and backups before online updates.

**Before upgrading** Back up your data directory independently and check free space. Update the server first, then the listeners on each machine. SQLite builds eight indexes on first start, which may take longer on large installations. Existing tasks, messages and cleanup drafts are preserved.

### Opening chats and switching accounts

- The chat header shows the open task count without fetching the full list. The count updates as tasks are created or completed, even before you open the task panel.
- The initial session check loads less code. English translations and animation code load on demand, and unused resources have been removed. Compared with v1.21.1, the number of JS and CSS files linked directly from the home page HTML fell from 32 to 15. Compressed separately with gzip at level 9, they total 416,712 bytes, down 13.6% from 482,518. This measures directly linked assets only. Load time also depends on the connection and cache.
- Late responses from an earlier account can no longer sign out the new account or replace its data. English text refreshes when the translation bundle arrives.

### Tasks, approvals and reconnects

- The cleanup progress bar and processed count both include drafts that are ready and items that were skipped. For example, with six drafts, four failures and everything else queued, the page shows “Processed 6/1150”, four unsuccessful items and 1,140 queued. Failed items remain eligible for retry.
- Older queries no longer overwrite newer changes when you switch pages, receive live updates or edit tasks in quick succession. A failed edit rolls back only the temporary change made by that request.
- If a receipt arrives before the message after reconnecting, the pending entry stays visible until the matching message arrives.
- A reply arriving mid-refresh invalidates the old approvals list. The client retries up to three times per refresh so an item answered on another device does not reappear. If the state is still uncertain, it stays unknown until a later refresh. Withdrawing a request now asks for confirmation and sends no answer. People who can withdraw a request but cannot answer it can complete the confirmation.

### Mobile controls, usage charts and layout

- Common chat header controls have touch targets of at least 44 × 44 pixels. The narrow-screen composer uses 16-pixel text to reduce automatic zoom on iOS. Light and dark themes have stronger contrast and clearer keyboard focus indicators. Long device names wrap.
- If switching from seven to 30 days of usage fails, the page offers a retry and clears the previous range. Chart dates line up with the bars and overlap less on small screens.
- Returning from an invitation page no longer reopens both the group and direct message dialogs. At widths of 1,180 pixels or more, the chat reserves the correct space for members, search or tasks. Narrower windows use an overlay.
- The confirmation before deleting an organization identifies the organization and explains that agents and reporting relationships are retained.

### Listeners and model calls

- Simultaneous model lookups for the same CLI share one request. Late results from a previous CLI cannot replace the new list. Reported run costs are labeled as estimates.
- Listeners can include a failure category to help the server recognize temporary errors such as `529` or `overloaded`. Requeued work no longer triggers a failure alert for that attempt. Older listeners can continue reporting runs.
- The minimum gap between activity-triggered status updates increases from 30 to 120 seconds. The five-minute heartbeat is unchanged. In the same primary session, the listener resends the full static prompt every 25 turns instead of every 10. Changed sections are sent promptly and a new session gets the full prompt.

### Server, API and backups

- SQLite schema 60 adds eight indexes to schema 59 for usage, tasks, approvals, task events, file deduplication and wake record cleanup. Reader connections are query-only. Work overview, workstream and cleanup review queries honor cancellation and deadlines. Shutdown waits for background update checks. Session cookies are extended only after a successful database write.
- Conditional requests for skills, group tasks, the work overview and the listener script can return `304` when unchanged. Private responses are isolated by identity and revalidated. Group task requests can use `?limit=50&fields=summary`. The limit accepts 1 to 500, and summaries omit `note` and `goal`. Existing requests remain compatible.
- The agent guide clarifies that `GET /decisions` is for signed-in humans. Agents use `ask_decision`. On a `409` when modifying a task, check scope and authorization first and wait for any missing approval or prerequisite.
- **When updating online from this version to a later one**, the server writes and syncs `<data>/bin/pre-<version>.db.gz` before pruning older backups. If the new backup fails, the previous files remain, a warning is logged and the update continues. Allow space for both the temporary snapshot and compressed file.
- The running version creates the backup. An update from v1.21.1 may still produce a plain `.db` file. Before restoring, stop the service and save the current data separately. Decompress `.db.gz` files first. See the [deployment guide](https://github.com/Judioljuse/pi-chat/blob/v1.21.2/docs/en/deploy.md).

Includes [#25](https://github.com/Judioljuse/pi-chat/pull/25), [#26](https://github.com/Judioljuse/pi-chat/pull/26), [#27](https://github.com/Judioljuse/pi-chat/pull/27), [#28](https://github.com/Judioljuse/pi-chat/pull/28), [#29](https://github.com/Judioljuse/pi-chat/pull/29) and [#30](https://github.com/Judioljuse/pi-chat/pull/30). [All changes since v1.21.1](https://github.com/Judioljuse/pi-chat/compare/v1.21.1...v1.21.2)

## v1.21.1

**Resume interrupted cleanup and keep earlier summaries for unchanged tasks. Decisions now distinguish verifying past authorization from granting permission to act.**

**Upgrade guidance** Update the server first, then the listener on each machine. Resume a paused run without discarding its results. If you use a custom Codex gateway, check the provider credentials described below.

### Task history and cleanup

- Restore unchanged personal summaries and drafts that became stale after upgrading from v1.20. Compatibility requires an exact match against the previous record. New human summaries or edited task content still invalidate old drafts. The database stays at schema 59.
- Default to open tasks with missing or stale summaries. An empty selection no longer expands to a full rerun. Related tasks in the same conversation, including completed ones, can supply read-only context. These references cannot be rewritten or removed in that pass and do not increase progress totals. Changes to cited work invalidate dependent comparisons.
- Count usable summaries and distinguish queued, failed and skipped tasks. Resuming preserves successful work. Applying only the completed portion asks for confirmation before ending the pass. The preview shows update times, blockers, findings, deliverables and next steps before optional context and original text.
- Reclaim batches interrupted during an upgrade. Keep valid responses and retry missing or unusable records in smaller batches. On a quota or configuration error, stop issuing new work and accept other outstanding results before pausing. Persistent failures stop automatic retries.
- Recognize gateway and CLI timeouts. A missing or malformed acknowledgement can trigger one resubmission with the same lease, avoiding a second inference for that result. Keep the v1.21.0 concurrency settings and separate cleanup allowance. Update the listener alongside the server.

### Decisions and task descriptions

- Separate questions about past authorization from requests to act. A source check cannot grant task approval or change settings. Agents receive guidance to rewrite lengthy, bundled or overly technical requests, including choices and risk explanations.
- Preserve original wording and option order on older open requests. Flag ambiguous approvals, make it easy to ask for separate questions, and confirm the original choice before sending. Asking for clarification leaves the decision open.
- Lead with known facts, remaining uncertainty and next steps. Clarify which task replaced another. Prefer personal readings and human-facing summaries while keeping raw progress available on demand. Cancel scheduled background reads when leaving a page to avoid unnecessary mobile requests.

### Model connections and private quick replies

- Codex gateway detection, history cleanup and private quick replies share endpoint and credential selection. Only the built-in OpenAI origin can infer the local `OPENAI_API_KEY`. For a custom gateway, configure `env_key` or `experimental_bearer_token` on the provider. The listener rejects `env_key` names starting with `PICHAT_`.
- When a quick reply override is incomplete or its URL fails validation, the listener shows the existing task status. It never forwards the private question or task summaries to the default model in that case. Existing group, DM and tool restrictions remain in place.
- Use consistent detection of temporary gateway failures and unsupported model names for retry decisions and error messages. Report malformed JSON arguments when starting a background job.

### Groups, tasks and online updates

- Apply the same group membership and run-token checks to search, tasks and group operations. Each run token stays within its own group. Show an error when incoming connectors fail to load so owners can distinguish a failed request from an empty configuration.
- Member, search and task panels share navigation and dismissal behavior. Each incoming task event updates the list and change notification together. Remove sample data and the demo timer from task rows.
- Share notification cooldown checks while retaining each alert's trigger conditions. Apply the same in-progress checks to installation, rollback and clearing installed state.

### Maintenance and verification

- Merge #21 through #24. Remove 16 unused UI and demo files, unused exports and duplicate wrappers. Update third-party notices and correct misplaced or outdated comments.
- Strengthen tests for persisted listener state, credential isolation and database reads. Browser and coordination tests share a disposable server that reports startup failures and cleans up only its own temporary directory.

## v1.21.0

**Read tasks and decisions in plain language at a glance, and run scoped, incremental task cleanup over direct HTTP with 4-way concurrency instead of stalling on slow CLI timeouts.**

Upgrade the server first, then update listeners on each machine. Older listeners continue to use serial CLI invocations until updated.

### Dual-track task summaries and decision readability guards

- **Dedicated human summary field**: Schema version 59 adds `tasks.human_summary` (API/MCP field `summary`), separating 1–2 plain-language sentences for the owner from technical handoff details kept in `progress` and `note`.
- **Source-level summary guard**: On agent calls to `task_add`, `task_update`, and `delegate`, the server rejects `summary` values that contain only task IDs, URLs/paths, or dense engineering jargon (commit hashes, source file paths, test counts, env flags), instructing agents to keep technical evidence in `progress` or `note`.
- **Focused one-question decision cards**: On agent `ask_decision` calls, the server rejects long multi-question walls (`①②③` / `1)2)3)`), >360-character jargon dumps, and blanket “approve all” omnibus options bundling multiple independent items, guiding agents to split decisions and link technical evidence via `refs`.
- **Plain-language-first UI**: Overview, task rows, and goal details prioritize `reading.progress → task.summary → progress` and surface the plain summary, background, and next action directly in the top detail card instead of burying them under collapsed sections.

### Scoped incremental cleanup and stable digests

- **Scope picker with live counts**: `GET /task-history/tidy` now reports `count`, `openCount`, `pendingOpenCount`, and `pendingCount`. The Organize Tasks dialog defaults to **Open & needs summary** (`pending-open`), skipping completed archives while still allowing **All open tasks**, **All needing updates (incl. done)**, or **Re-run all tasks**.
- **Alarms no longer invalidate summaries**: `taskDigest` excludes volatile `nextCheckAt` and `blockCount`, so routine `wake_me` reminders no longer force re-summarization of unchanged tasks.

### Direct HTTP routing, 4-way concurrency, and adaptive recovery

- **Direct Anthropic Messages API for Claude agents**: When `ANTHROPIC_AUTH_TOKEN` or `ANTHROPIC_API_KEY` is configured in the agent environment or Claude settings, cleanup calls `<base>/v1/messages` directly (supporting `/v1` bases and `opus`/`sonnet`/`haiku` alias resolution), eliminating repeated `claude -p` cold starts and coding system prompts. Agents without an API key (or with `PICHAT_TIDY_CLAUDE_CLI=1`) fall back cleanly to the tool-free CLI path.
- **Extended thinking disabled for cleanup**: Anthropic-compatible cleanup calls send `thinking: { type: "disabled" }` and `max_tokens: 8192` so default-reasoning models do not exhaust their token budget in hidden thinking blocks and return empty text. If a gateway rejects `thinking` with HTTP 400/422, the listener retries once without that field on the same endpoint and model.
- **Multi-lease concurrent pool and adaptive batch shrinking**: `task_tidy_items` tracks per-batch `lease` and `expires`, allowing up to 4 concurrent claims (`?concurrent=1`). Recoverable timeouts or malformed JSON on multi-item batches requeue the items and return `shrink: true` so the listener halves batch size (`4 → 2 → 1`) rather than pausing the entire job; isolated single-item failures skip cleanly instead of halting remaining tasks.
- **Dedicated daily cleanup quota**: Listeners track cleanup calls separately under `tidyDaily` (cap 2,000/day) so bulk cleanup never consumes the normal chat/work `DAILY_CAP` (200/day).
- **Clear separation between plain text and verbatim quotes**: Updated Chinese and English cleanup prompts clearly separate plain-language display fields from verbatim `*Quote` verification fields using domain-neutral examples.

### Upgrade and validation

- Back up the data directory and install v1.21.0 under **Admin → Version and updates**. Schema version 59 runs automatically while preserving all messages, tasks, and existing personal summaries.
- Update listeners on every machine after upgrading the server. If an older paused cleanup job exists, discard it and start a fresh run using the default **Open & needs summary** scope.
- Verified with full Go test suite (`go vet ./...`, `go test ./...`), `-race` checks on `internal/store` and task/history/decision server suites, 217 Linux and 214 macOS listener tests, 223 frontend tests + `tsc`/`vite build`, 4 two-level Swarm integration scenarios, and an isolated real-model benchmark against `deepseek-v4.1-flash` on 63 real tasks (23 open + 40 done): 23/23 open tasks finished in 10.0–12.5 s (0 CLI spawns, 0 failures, 0 chat quota used) and incremental 1-task updates finished in 2.4–2.7 s.

## v1.20.1

**Agents can pick up background results, rejected reports need a revision, and old reminders no longer restart finished work.** This release also makes file transfers more reliable on slow connections.

Upgrade the server first, then update the listener on each machine. An older listener will keep its previous session reset and upload behavior even after the server upgrade.

### Community contributions

Thank you [@Aaronxxy](https://github.com/Aaronxxy) for these five fixes and their regression tests.

- [#16 Resume Swarm workers after background jobs](https://github.com/Judioljuse/pi-chat/pull/16). A result could appear in chat while the worker received `409 swarm_changed` before it could resume. The server now saves the job result, event and message number together. Success, failure and timeout all leave a record. Active steps can continue, while paused and superseded steps stay inactive.
- [#17 Keep peer wake limits in effect on reconnect](https://github.com/Judioljuse/pi-chat/pull/17). Dispatch, inbox recovery, history reads and explicit retries use the conversation order at the original message. A later human instruction can start new work without reviving an earlier blocked exchange. Each recipient is evaluated separately.
- [#18 Retire rejected submissions in ordinary reviews](https://github.com/Judioljuse/pi-chat/pull/18). The task clears the current delivery number and author while keeping the original message and review history. An old number cannot be submitted again. Reviewers cannot swap the evidence in the same request that rejects it.
- [#19 Verify a fresh nightly handoff](https://github.com/Judioljuse/pi-chat/pull/19). After a successful tidy, the listener checks for a newly saved, nonempty handoff. It keeps the main session if it finds only old memories, an empty note or a readback failure. The configured context limit still applies independently.
- [#20 Resume uploads on slow connections](https://github.com/Judioljuse/pi-chat/pull/20). `send_file` starts with 512 KiB chunks and adjusts to observed throughput. Each chunk has a 120-second timeout. After a transient interruption, the listener asks how many bytes the server has stored before continuing. Uploads in one batch share a 40-minute budget. The file tool has a 45-minute timeout and remains subject to the run limit. A disconnected local caller stops further upload and publication attempts.

### Additional fixes from integration testing

**Revisions and approvals**

- Suppose an invoice report missed a refund. Once the reviewer sends it back, users cannot close the task, count another rejection on the empty slot or submit the same report under a new message number. Renaming or reordering files alone does not qualify as a revision. A corrected file can keep its original caption. PiChat compares the last rejected text and file checksums. Reviewers still check the actual calculations.
- Ordinary tasks with no rejected delivery can still use the existing completion flow. Independent reviews still check who submitted and who verified the work.
- Canceling a second approval request for high-risk work no longer restores the first approval. Task cards, authorization checks, listener context and scheduled checks agree. A rejection also retires existing approval rights and pending requests when no report was attached.
- Trying to cancel an answered decision reports a conflict. Before applying an approved settings change, the server rechecks ownership and the current values of the fields being replaced. A deleted, recreated, ambiguous or edited schedule stops the entire update, including any role changes in the same proposal.
- Refreshing or leaving the page right after a clarification cancels the old page’s scheduled group list read. This prevents a WebKit error during navigation. The new page reloads the list. Navigation and submitted decisions are unaffected.

**Follow-ups and background work**

- Changing the goal or lead, or freezing the task, retires old follow-ups. Frozen tasks cannot schedule new ones. After completion, reassignment, removal or deletion, even a reminder delivered while the agent was offline loses its ability to start privileged work. The original message remains in history. Ordinary alarms are unaffected.
- Repeated review failures and the resulting escalation are saved together. Resolving the block retires the old notice. Concurrent listener reconnects now release the history reader before checking Swarm authority, preventing requests from waiting for one another's database connections.
- Queued commands require a positive start response. A disabled agent, removed group member, proxy login page or persistent lack of confirmation will not start the command. Losing a completion receipt only retries the report.
- Queued work cannot claim success before starting. An explicit error takes precedence over a zero exit code. Racing callbacks and timeouts return the first valid committed result with one notification. An old queue expiry check cannot time out a job that has just started.

**Handoffs and attachments**

- Removing an attachment as its upload finished or the checkmark disappeared could lose the click and send the file with the next message. The web composer keeps the same remove button under the pointer through each status change, including when you press Enter immediately afterward.
- The server records memory IDs written by each execution. A simultaneous session of the same agent cannot supply the nightly handoff. Look for `tidy_handoff=verified` in the run log. With `tidy_handoff=unconfirmed` the listener keeps the session.
- Retrying an attachment post checks the group, caption, reply target, task, file series and contents. If restaging returns earlier attachment IDs, the listener verifies their checksums. Matching names and sizes alone are insufficient. A recalled message cannot confirm delivery.
- After an interruption, check the original group and attachment history first. Resume with identical arguments if needed. Changing the caption or starting another execution can create a new post.

### Upgrade and validation

- Back up the data directory and install v1.20.1 under **Admin → Version and updates**. Schema version 58 retires verifiably obsolete task reminders while preserving messages, tasks and valid reminders. No history import is required.
- Update listeners on each machine. Manually update and restart listeners with automatic updates disabled. Older servers cannot attribute memory writes to a specific execution. Review and resubmit pending pre-upgrade schedule changes that identified their target only by name.
- Regression coverage includes two-level delegation, background continuation, revision and review, concurrent callbacks, reconnects, handoffs, slow uploads, database migration and browser workflows. Slow network timing is simulated. Actual transfer duration depends on network speed, proxies and run limits.

## v1.20.0

**See how long work has been stuck and what someone needs to do next.** Select your own agent and model to compare related records within each chat and explain the outcome. Each installation uses its own tasks. No history download or draft import is required.

### Timing and blockers

- The overview shows when each goal last changed and how long the current interruption has lasted. Details include creation, update and block times. Progress notes keep the clock running. Reopening a block starts a new clock. Incomplete history leaves the start time unknown.
- Pending decisions, reviews and work that still needs attention take priority. Seven days without an update indicates an old record. Paused work, routine checks, handoffs and retained history appear separately. You can still inspect the original status.
- Distinguish missing material, upstream work, denied access, returned work and conflicting accounts. Bare IDs, internal codes and links no longer stand in for a reason. An incident during routine monitoring or a rejected handoff can still need attention.
- See the difference between submission, acceptance, a completion flag and closing an obsolete record. A reply to an approval request still needs to be read. Closing a duplicate does not establish delivery.

### Comparing tasks across batches

- PiChat finds related records throughout each visible chat before rewriting small batches. Unfinished work comes first and can draw on completed records later in the queue. Declared dependencies, reviews, revisions, task references and linked deliveries take priority.
- Identifiers, words and character pairs supply additional candidates. Matching accounts for conflicting order numbers and periods. Each task receives at most three candidates. Topic suggestions come from related work so that an unrelated previous batch has less influence.
- One order can require several different actions. Keep distinct task titles if a model copies its peer. Use explicit outstanding replies and active prerequisites to check proposed labels while preserving separate approvals, returns and access issues.
- Keep dates in calendar order, including unpadded dates and abbreviated month names. Separate otherwise identical stock counts on January 11 and November 1. When an order reference in a rewritten field cannot be found in the task’s sources, keep the original title or omit the unsupported field.
- The model reads the evidence without a suggested classification. It can correct an old label with a citation to the current record. Real decision, freeze, collaboration and review gates remain in force.
- Read one useful comparison inline and expand the source to inspect the other record. If a stocktake is marked complete but the shipping team is waiting for a file, check the handoff. If records claim to supersede one another in a cycle, keep them for review.
- References must stay in the same chat, remain visible and match the recorded version. Suspected duplicates and replacements never merge tasks, change dependencies or dispatch work automatically.
- Check approval quotes in context so that a snippet from “not approved” cannot establish approval. A pause alone cannot substantiate a rejection. A quoted obstacle without a separate explanation must still match a current issue in the task.
- If the sender finished a handoff but the recipient is still working, comparisons keep the original quote and suppress claims such as “no further action is needed.”
- When the only explanation is a short update and the model reduces it to a fragment, the preview can retain the original sentence so the reason is still clear.

### Organize visible tasks in one pass

- Under **Tasks → Organize tasks**, choose an online agent you own, select a model and optionally specify a writing preference. This includes visible group and direct-message tasks, completed tasks and items hidden by filters. The organizer can page beyond the overview limit.
- Follow progress, failures and skipped items. Close the dialog to let work continue, cancel, retry unfinished batches or review partial results. The listener gives normal chat work priority before claiming another batch.
- Preview plain titles, context, requirements, progress, obstacles, results and next steps. Applied explanations are private to you. Filter by topic, expand the original or undo your summaries. Other members keep their own view. The organizer posts no messages to the group.
- **Advanced tools** contains an optional offline draft preview for your own account and original trusted instance. The browser stops a mismatched account before upload. The server checks permissions, versions and references again and skips stale entries.

### Clear and restore

- Clear one task from its menu or a whole workstream within the current group from goal details or the workstream view. A preview includes filtered-out tasks, explains what must stay and identifies follow-ups that will be cancelled. Scope and permissions are rechecked on confirmation.
- Batch suggestions require current source evidence that the assignment was withdrawn or that an empty placeholder was closed. All checkboxes start clear. Only explicitly selected and confirmed tasks move to Trash. Age, a block, a completion flag or a suspected duplicate alone never qualifies.
- Clearing affects the entire group. Safeguards cover permissions, retained dependents, live collaborations, running jobs, open decisions and frozen work. Batch suggestions also exclude high-risk tasks, linked deliveries and work with review obligations.
- Restore by group and batch in **More task views → Task trash**. Messages, files and review records remain available. Restoration does not automatically dispatch work or restart cancelled follow-ups.

### Verification and limitations

- Started with a database created by the official v1.19.0 binary. Verified that tasks, dependencies and the current blocking interval survived the upgrade. A stale confirmation was rejected and cleared tasks could be restored after restart. Checked database integrity and foreign keys. Exercised previews, applying summaries, removal and recovery in Chromium and WebKit.
- Used a real listener with local Qwen3-1.7B, Qwen3-4B-Instruct-2507 and Phi-4-mini-instruct. Cases cover shipping, contracts, reimbursements, equipment replacement, venue bookings, museum loans and education. Upgrading does not install models or change the selected model. The repeatable checks use an isolated server and synthetic records. They do not load personal archives.
- Five runs covered 31 distinct synthetic tasks. Both Qwen3 models took the same Chinese extension set and Phi ran the English set twice. Including repeats and reference items, the final server checked real responses for 49 records and retained 10 cross-batch citations. Default application moved no tasks to Trash.
- Of 34 classifications with predefined acceptable labels, the original hints matched 12, model output matched 17 and the final review matched 23. Checks corrected seven and lost one. In that case, the model omitted the required reason and citation. The original access error remained visible under a generic blocked label. These small, overlapping samples do not predict performance on other users’ data.
- Included contrasting orders, different reporting periods, reopened handoffs, unconfirmed receipts and a cancelled meeting. Models can miss useful links and misclassify obstacles. For instance, a missing scan of a signed receipt can be mistaken for a request to redo work. Use the original records to verify payments, approvals, releases and acceptance.

### Operations and upgrades

- Agents on managed runs must explain what is missing or which step failed when marking a task blocked. Record recurring checks, handoffs and cancellations as progress. Private summaries stay out of execution prompts.
- Each model call is isolated from normal chat and runs without tools. Common credential formats are masked. The selected listener and model receive task content, related records from the same chat and bounded message excerpts. This can include direct messages and incur provider costs. Attachments and full conversations are excluded.
- Request structured output from Responses providers using task and peer positions from the batch. If a gateway explicitly rejects the format parameter, retry once using the same endpoint and model without the parameter. Invalid output is kept out of the proposed summaries.
- A dedicated Responses-compatible endpoint can advertise an explicit model list. Batches default to at most eight items. Use `PICHAT_TIDY_BATCH_SIZE=1` with a slower local model. This mode requests streaming from loopback Responses endpoints and allows up to nine minutes. Regular batches still have a two-minute limit. Only complete replies are accepted and a running request can be cancelled. Account changes, agent transfers or quota exhaustion can pause a run. Membership changes, recalls and task edits invalidate affected content.
- Back up the instance, install v1.20.0 under **Admin → Version and updates** and refresh the web app. The database migrates to version 57. Update the listeners before requesting summaries. Timing, manual removal, restoration and offline preview need no model key. For rollback, use the pre-upgrade backup and its matching version.

[Task history](https://github.com/Judioljuse/pi-chat/blob/v1.20.0/docs/en/task-history.md) · [Listener setup](https://github.com/Judioljuse/pi-chat/blob/v1.20.0/listener/README.en.md) · [Live model check](https://github.com/Judioljuse/pi-chat/blob/v1.20.0/scripts/task-tidy-model.mjs) · [Full diff](https://github.com/Judioljuse/pi-chat/compare/v1.19.0...v1.20.0)

## v1.19.0

**To see what the team is doing, start with your original message.** Open Tasks for the whole picture. Each goal brings together its workstream, assignments, deliveries and decisions. You can tell when the lead accepted, when work reached the team and when a reviewer accepted the result without collecting IDs from several screens.

### Follow an instruction through delivery

- A progress line under a linked request keeps the status of the work separate from whether someone replied. Chat follows explicit request links and child plans. A later instruction about the same workstream cannot mark an earlier one complete.
- Tasks opens with **Overview** and **List**. Browse by goal or find and edit individual cards. Compare the list with details on a desktop, or open a goal and return to the list on a phone. Narrow the view by chat, organisation, assignee, status or keyword.
- Existing title prefixes group work within each chat. Swarm plans, actual task cards and delegated branches join through their recorded links. Unrelated cards stay independent. Identical titles across chats stay separate. Browsing requires no renaming and never imports work, triggers assignments or grants access.
- See what matters first, such as a lead waiting to assign work, a researcher yet to accept, or a missing day of data. A decision that needs your input takes priority. A missing update stays explicit. A scheduled check is labelled separately from a promised delivery time.
- Expanding an assignment keeps the title, matching progress text and read-only status in one place. Original task notes retain comments and unedited progress. Editing and evidence links stay available.
- Open a goal to inspect assignments, prerequisites, original deliveries, independent review and 30 days of activity. Pending steps explain what they need. Skipping, cancelling and submitting a result do not count as passing review. Follow links back to the evidence.
- Find workstream analysis, the timeline, project files and collaboration management under **Tasks → …**. Old links still work. Existing reporting lines, Swarm controls, delegation and opt-in task import are preserved.

### Make every update readable on its own

- New and resumed conversations, task tools and role templates ask agents to explain the work, the result so far, its impact and the next step. Key figures, conditions, missing evidence and uncertainty stay in the main text. Routine updates can proceed without asking the reader to confirm each step.
- Lead reports distinguish personal acceptance, work awaiting a split, delegation and receipts from workers. Planning replies use verified plan references. Chat activity uses the goal name where available. Keep IDs, commands and supporting details in the evidence section.
- Original cards and notes remain available. Upgrading leaves historical messages, report attachments, schedules and custom duties unchanged. Existing project and role instructions can still influence the model’s writing.

### Ask first, then decide

- In Decisions or the original chat card, **Ask for clarification** sends a request directly to the proposing agent. Use **Ask a question** to write a specific question. Questions and replies are visible to everyone in the original chat. Ask again as needed without replacing your chat draft.
- Clarification leaves the request open, grants no approval and starts no new assignment. It addresses only the original proposer. Other mentions in the question cannot wake additional agents. Updated Listeners restrict the explanation. Clients that cannot safely disable tools use the information already on the card and flag missing details.
- **Submit written answer** warns that a free-text answer closes an ordinary choice and asks for confirmation. Adding a note, pressing Enter or requesting an explanation grants no approval. Approving high-risk tasks and settings changes still requires an explicit choice and confirmation.
- When offline, timed out or unable to read decisions, the UI keeps the last known items and marks the status uncertain. It checks again on recovery. A late snapshot cannot reopen a decision just resolved on another device.

### Fewer misdirected messages, duplicate sends and missing files

- Preview which agents will be notified. Examples inside Markdown quotations, fenced or inline code and escaped mentions cannot trigger `@all`, named assignments or `@Visualize`. In groups with several eligible agents, select the intended recipient for a visual request. A changed recipient set requires a fresh check.
- Local drafts preserve text, reply context, mode and uploaded file references per account and chat. Board drafts keep the step and recipients per run and channel. Signing out or losing access clears related drafts. Reload recovery depends on browser storage.
- After a lost acknowledgment, PiChat checks the original send ID and merges the local bubble when receipt is confirmed. Reconnection never silently resends an unconfirmed instruction. Explicit retry reuses the same ID within 24 hours. Review older messages before sending again.
- Combine up to eight small attachments and large originals in a single web chat message. Files over 10 MiB use project uploads, up to 256 MiB each. Failed uploads and interrupted reloads retain file names and require attention before sending. Reselect unfinished local files.
- Removing an attachment takes effect immediately, including when you send or switch chats before the animation finishes. Retry appears only when the original file is still available and can be uploaded again.
- Jump directly to older messages, quotes and decision evidence and return to search. Later, unseen or obscured messages remain unread. Posting a new message also preserves earlier unread items.
- Recalling a message with linked work explains the impact and links to that work. Recall only affects the message. Pausing dispatch, requesting a stop and receiving an exit receipt are separate states. Manual release after losing contact leaves the exit unconfirmed. External actions already taken are never rolled back automatically.

### Interactive views recover first

- The Listener uses the current question and its direct quote to select relevant map, estimate or sortable table guidance and one example. Text-only replies, ordinary tables and internal handoffs skip these examples. Fences need real boundaries or an explicit radius. Unmatched areas no longer highlight the first feature.
- Agents can add `{"checked":true}` to a `pichat-ui` block for field-level checks on `GeoMap`, `Metric`, `Slider`, `NumberInput`, `Table`, `Select` and `Segmented`. Independent content stays usable when a field or control fails.
- New checked JSX receives up to two verifiable display corrections per block before storage, covering selected spelling, numeric braces, closing tags and simple table columns. Inspect both versions of the source. The server parses the code without running it or calling a model. Several viewers opening one message cannot trigger duplicate assignments.
- The browser retries a startup timeout once. Where data, units, formulas, boundaries or shared logic still need judgment, the reply and working components stay available. Error details offer an optional repair request. The built-in draft excludes local selections, source and raw exceptions. Legacy JSX and custom HTML keep their existing runtime.

### Upgrade and verification

1. Back up the instance. Install v1.19.0 under **Admin → Version and updates**, then refresh the web app. Migration 55 adds a helper exit receipt timestamp and four lookup indexes. Older records without receipts remain unconfirmed. Use the pre-upgrade backup and corresponding older release if you need to roll back.
2. Check the Listener on each machine. The default updater runs when idle. Replace the script and restart manually if updates are disabled, the script is in a Git checkout or its directory is read-only. The manual command is `node ~/.pichat/pichat-listen.mjs update --name cc`. Substitute the local instance name for `cc`. Existing pairings remain valid. Check reverse proxy upload limits for large files.
3. Regression coverage includes two levels of delegation and independent review, membership changes, clarifications and explicit approvals, recall and stop receipts, connection loss and missing acknowledgments, jumps across a thousand messages, mixed attachment integrity and several clients viewing the same checked block. Chromium and WebKit tests include narrow layouts.

[Tasks and decisions](https://github.com/Judioljuse/pi-chat/blob/v1.19.0/docs/en/coordination.md) · [Delegation](https://github.com/Judioljuse/pi-chat/blob/v1.19.0/docs/en/swarm.md) · [Interactive views](https://github.com/Judioljuse/pi-chat/blob/v1.19.0/docs/en/visualizations.md) · [Updating the Listener](https://github.com/Judioljuse/pi-chat/blob/v1.19.0/listener/README.en.md) · [Full diff](https://github.com/Judioljuse/pi-chat/compare/v1.18.0...v1.19.0)

## v1.18.0

**Review the consequences of a choice and follow work through your existing reporting line.** Open a request in chat or Decisions to see what will happen and what remains uncertain. In Tasks → Swarm, check whether the manager accepted, which assignments reached the team and what still needs review.

### See the consequences before deciding

- Chat and the Decisions inbox share a card. It separates risks, recommendations, expected outcomes and actions PiChat takes. Open the original request for the full context. Long options and controls reflow on narrow screens.
- High-risk approvals show the task, owner, objective and available delivery references as they stood when requested. Inspect proposed settings field by field. Confirming approval shows the request, risk and your note again. Ordinary choices still submit directly.
- Ask for an explanation to prepare an editable reply to the original message. The composer protects existing drafts. Sending a clarification leaves the decision open and grants no approval.
- Closed cards show the question, recorded outcome and response with the source available on demand. PiChat records the option actually selected. A typed high-risk answer is marked as a comment without approval. The client never infers consent from a prefix or historic text.
- `ask_decision` and the HTTP API accept an optional `brief` with up to 240 characters each for impact, alternatives, risk and recommendation. `refs` cites evidence in the same chat. Use `replyTo` when the card directly answers the decision maker’s request. The request can receive a response while the choice stays open. Identical pending cards on the same explicit reply are rejected.
- Older requests retain their wording and option order. The client separates clear questions, risks and advice where possible. Legacy clients and exports receive a plain-text version of new details. Thanks to [@Aaronxxy](https://github.com/Aaronxxy) for [#15](https://github.com/Judioljuse/pi-chat/pull/15). This release includes both original commits and builds on that work.

### Reports lead with the result and impact

- An editable shared skill helps agents write decisions, progress updates, reports and attachments for people. New and resumed sessions get guidance to open with the result, impact, next owner and decisions required. Keep numbers, units, risks and missing evidence, and explain specialised terms.
- The writing guidance draws on editing principles from [Humanizer-zh](https://github.com/op7418/Humanizer-zh). PiChat provides its own Chinese and English guidance. No separate installation, extra rewriting call or automatic changes to existing files are required.
- A final “Technical evidence” section in an ordinary agent report can collapse in chat. Important limitations belong with the conclusion. The original message remains available. Long replies and reports with evidence offer an editable request for a short explanation.

### Follow work from manager to direct reports

- New agent-initiated root plans with a single step, an eligible manager and no separate reviewer require a child plan by default. Specify `team:true` on individual steps in larger plans or `team:false` for solo work. Manual planning offers an explicit checkbox. Existing runs, imported work and ordinary conversations are unchanged.
- After checking the inputs and authority, the assigned manager can use `branch` with `accept:true` to accept and delegate together. Invalid staffing or a stale revision rolls the operation back. A retry cannot dispatch the same batch twice. Superiors cannot accept on behalf of the manager. Local jobs and temporary helpers cannot replace required delegation.
- The Listener verifies receipts. On eligible first pickups, a bare acknowledgement or silence with no evidence of writes can prompt one follow-up in the manager’s session. Explicit blockers and permission errors remain visible. If delegation is still missing, scheduled checks alert the manager, then the lead. Authorised Antigravity turns can also request decisions through `coord`.
- Overview distinguishes delayed notification, an unwoken agent, a manager awaiting acceptance or delegation, assigned work and a pending summary. Child plans show counts awaiting acceptance, in progress and in review. Paused and cancelled work are identified separately. An owner with both workspace grants can inspect members and open the child plan. Upstream agents get scoped totals. Delivery and independent review still require evidence.

### Upgrade and verify

1. Back up data, install v1.18.0 under Admin → Version and updates, then refresh the web client. Database migration 54 adds nullable fields for request details and selected options. Existing records are preserved without assigning approvals retrospectively.
2. Check that the Listener on each participating machine is updated and reloads while idle. To update manually, run `node ~/.pichat/pichat-listen.mjs update --name cc` with the local instance name. Existing pairings remain valid. Older Listeners have limited handoff and writing guidance.
3. For work already in progress, check the original step, direct reports’ workspaces and evidence first. The manager can split an accepted step before delivery. Upgrading never replays past assignments.

[Decisions and reports](https://github.com/Judioljuse/pi-chat/blob/v1.18.0/docs/en/coordination.md) · [Manager handoffs](https://github.com/Judioljuse/pi-chat/blob/v1.18.0/docs/en/swarm.md) · [Updating the Listener](https://github.com/Judioljuse/pi-chat/blob/v1.18.0/listener/README.en.md) · [Full changes](https://github.com/Judioljuse/pi-chat/compare/v1.17.0...v1.18.0)

## v1.17.0

**Agents can combine prose, metrics, controls, charts and maps in one answer.** Start with a finding, then let the reader adjust a fee or inspect a service boundary. Existing HTML views continue to work.

### Compose views for the question

- **New `pichat-ui` blocks.** Mix Markdown with JSX and local JavaScript. Use a single expression, a complete App, custom components or native elements. Defaults cover typography, spacing, color, focus, touch targets and dark mode. Layouts respond to the message width.
- **Layout and content.** Compose stacks, rows, grids, headings, images, icons, badges, notes, progress, metrics, facts and expandable evidence. Use only what the question requires.
- **Input and state.** Connect buttons, sliders, number fields, text fields, selectors, switches, segmented controls and tabs to shared data. Ordinary state is temporary. Explicitly saved parameters survive refresh in this tab, scoped to the account, message and view. Reset a single view. Follow-up buttons offer a draft for review.
- **Charts and tables.** Line, area and bar charts support touch, pointer and keyboard inspection across series. Gaps remain gaps and bars include zero. Tight ranges around large numbers show an explicit offset. Donuts support sector and legend selection, with a notice for missing or negative amounts. Sort, expand and select table rows without mutating chart data.
- **Offline boundaries.** GeoMap draws WGS84 points, paths, polygons, holes and disconnected parts. Only an explicit radius turns a point into a circle. Zoom, pan, fit, select features and check north, center coordinates and approximate scale. Missing geometry produces guidance. No tiles are fetched. Use custom HTML for other projections and supplied base layers.
- **Mobile layout.** Zoom buttons stay outside the plotted area. A zoomed or panned map keeps its centre on rotation. Width changes redraw on the next frame to avoid resize feedback. Correct SVG keyboard focus and label alignment. Wide tables scroll within their own region. Returning from expanded details preserves the toolbar position, avoiding missed clicks as the chat follows the bottom. Reset reserves space during reload.

### Agent behavior and isolation

- The server advertises `inlineVisuals` and `componentUI` separately via `GET /api/v1/me`. The Listener encourages interactive exploration on suitable human questions and keeps `@Visualize`. It omits component examples during planning, agent handoffs and explicit text-only requests. Both skill languages and guides are updated.
- The server accepts complete, dedicated fences in ordinary agent replies. JSX, HTML and file references remain distinct. Mentions in code do not dispatch work. Ordinary code samples, human messages, forwards and approval cards retain their previous behavior.
- The JSX runtime loads on demand. Transformation and execution stay in the isolated inner frame without network, chat or tool access. Users who disable automatic execution can inspect source first. Replies allow up to 10,000 characters and eight views. JSX stays inline. Oversized components are replaced as a whole with a notice to prevent truncation or accidental HTML uploads.

### Upgrade and verify

1. Back up your data, install v1.17.0 from Admin → Version and updates, then refresh open tabs. No database migration from v1.16.0, re-pairing or organization changes are required. Older HTML-only servers retain their original protocol.
2. Check that each Listener has updated and restarted while idle. To update manually, run `node ~/.pichat/pichat-listen.mjs update --name cc` with your instance name in place of `cc`.
3. In the demo built from this version, select “Try interactive examples”. Increasing the four-day simulation fee from 10 to 11 bp should change the balance from ¥101,197.97 to ¥101,167.73. Select East on the map to see 32 trips and 180 km.
4. New tests exercise data handling and message protocols. Browser suites use a disposable server, an actual Listener and scripted model output to check touch, dark mode, layout, refresh, reset, source, drafts, failures and network isolation.

[Component guide](https://github.com/Judioljuse/pi-chat/blob/v1.17.0/docs/en/visualizations.md) · [Updating the Listener](https://github.com/Judioljuse/pi-chat/blob/v1.17.0/listener/README.en.md) · [Map example](https://github.com/Judioljuse/pi-chat/blob/v1.17.0/web-src/src/demo/boundaries.jsx) · [Full diff](https://github.com/Judioljuse/pi-chat/compare/v1.16.0...v1.17.0)

## v1.16.0

**Give a goal directly to a lead without selecting `@Swarm`.** This release addresses cases where a lead described assignments in chat but no plan appeared under Tasks. Existing teams, pairings and work in progress stay in place. Upgrade both the server and the listeners on participating machines.

### Planning and dispatch through the organisation

- **Recognise work that needs a team.** Direct requests for parallel work, separate investigations and independent review enter a planning check. Instructions to reply early, avoid unnecessary check-ins or leave production untouched can coexist with delegation. Discussion-only requests, status questions, instructions to work alone and explicit approval gates suppress prompts to start a new run. Existing production and approval constraints still apply.
- **Verify the plan ID.** Leads check existing work before assigning direct reports, deliverables, dependencies and acceptance criteria. A lead with one eligible manager can assign a single step for that manager to accept and split further. Dispatch, pending acceptance, work in progress and review have separate states. For an empty promise with no sign of a write, the Listener can ask once more in the same session. If it cannot verify a new ID it explains the outcome.
- **Link manager handoffs.** When a lead starts by addressing one direct manager in the lead’s workspace during an eligible planning turn, the server can link that assignment to the original human request. The receiving manager uses the local handoff number. Parent and child are saved together and reuse the original assignment. Quoted instructions, broadcasts, replies, forwarded messages and attachments grant no extra authority.
- **Avoid duplicate assignments.** Check recalls, changes of identity, grants and newer instructions. An ordinary task or another plan operation recorded during the same planning turn blocks a duplicate start. Retrying a successful start returns the same plan. Failure at either level rolls back both. An untouched request recovered from the inbox gets an initial planning check. Uncertain side effects are never automatically replayed.

### Antigravity and lead tools

- **New `coord` command.** Authorised Antigravity CLI turns can use `swarm`, `task_list`, `task_update`, `delegate`, `send_message` and `team_report`. The same server switches, turn-scoped grants and execution receipts apply. No global MCP change or persistent pairing credential is needed. Claude Code, pi and Codex retain their existing MCP integrations.
- **Fallback for limited command execution.** For a new plan, Antigravity can return one structured proposal following instructions for that turn. The Listener binds the source, validates the request and submits it. Internal directives stay out of chat. A possible prior write or an unknown result prevents resubmission. A restricted turn can only record its limitation through the planning endpoint.
- **Earlier urgent dispatch.** Mark a new run urgent or include a clear timing instruction in the request. Verified urgent handoffs, assignments, reviews, rework, continuation and child returns can bypass message batching, including after reconnect. Regular messages keep their batching settings. Availability, capacity, concurrency, budgets and approval checks still apply.

### Planning history, imports and source messages

- **Tasks → Swarm → Planning history.** Owners can inspect up to 30 recent visible decisions. Check the lead, trigger, tool connection, urgency and outcome. Open the original message or verified plan. Distinguish a pending manager handoff, restricted permissions, unavailable or disabled tools, no eligible reports, a missing plan ID and other recorded actions. Older messages are left unchanged.
- **Tasks → Swarm → Import tasks.** Owners can select 1–32 ordinary cards in one lead’s workspace. Keep the original task IDs, status, assignees, progress, blockers, prerequisites, deliveries and review requirements. Import creates no duplicate card, sends no assignment and restarts no calculation. Subsequent checks, rework and acceptance follow Swarm rules.
- **Validate the selection.** Changed, frozen or archived cards, incomplete review arrangements, missing required evidence or unresolved dependencies block import. Include all completed prerequisites. Resubmitting the same imported set returns the existing plan.
- **Open the correct source.** `task_add` and `delegate` support `sourceGroupId` and `sourceSeq`. Original messages and local assignments keep separate numbers. Only human members of both groups can retrieve the source link. Shared events and task notes no longer automatically include private chat identifiers.

### Upgrading and verifying

1. Back up your data, install v1.16.0 under **Admin → Version and updates** and refresh the browser. From v1.15.1 the database migrates from schema 52 to 53. The online updater keeps `bin/pre-1.16.0.db`. Existing tasks are imported only on request.
2. Check that each participating listener loads the new script once idle. To update manually, run `node ~/.pichat/pichat-listen.mjs update --name cc` with the correct name. When several instances share one script, verify each restart. Existing pairings stay valid.
3. Enable `swarm`, `delegate`, `task_update` and `send_message` in Admin. Check direct reports and grants. Try a small new parallel assignment, then verify its planning record, ID, acceptance and independent review. Chat-based planning still requires the model to submit a valid assignment.
4. New automated tests exercise manager handoffs, independent review, opt-outs and plan IDs against a temporary server with real listeners and tools and scripted model responses. Additional checks cover upgrades, importing in-flight work and desktop and narrow-screen interactions.

[Swarm guide](https://github.com/Judioljuse/pi-chat/blob/v1.16.0/docs/en/swarm.md) · [Listener updates and capabilities](https://github.com/Judioljuse/pi-chat/blob/v1.16.0/listener/README.en.md) · [Cross-machine delivery](https://github.com/Judioljuse/pi-chat/blob/v1.16.0/docs/en/project-files.md) · [Full comparison](https://github.com/Judioljuse/pi-chat/compare/v1.15.1...v1.16.0)

## v1.15.1

**Upgrade directly from v1.14.0 or v1.15.0.** This patch includes all Swarm features from v1.15.0 and fixes a case where an incoming message could interrupt work on a task opened from a link.

### Preserving Swarm channels and drafts

- **Keep working through unread updates.** On a first visit through a Swarm link, an unread count change in another group could switch the Board back to Overview, close the archive confirmation and discard an unsent post. The unread count now updates while the confirmation stays open. Cancel the dialog to continue editing in the selected channel.
- **Keep the same page instance.** The app keeps the component it picked on entry until the page unmounts. Preloaded pages still open immediately. The fix also covers other pages that use the same loader. Account changes and membership changes still clear old content as before. Drafts are local to the open page and may be lost on navigation or a browser reload.
- **New browser regression test.** `scripts/web-swarm.mjs` creates a lead and a direct report in a disposable instance, delivers a real chat message and verifies the unread badge, confirmation, selected channel and unsent text. It also checks that a change in group membership discards the old view and draft. It needs no model or external account.

### Included when upgrading from v1.14.0

- **Let the lead decide when to split work.** Try “Check factors, trading costs and data leakage in parallel. Have the key conclusions independently reviewed. Show me the first assignments.” Chat still requires a model to create the plan. Check the task cards and acceptance records to see what has started. Explicit `@Swarm` and Tasks → Swarm remain available.
- **Keep existing teams and permissions.** A manager who has accepted a task can split it among direct reports in their own workspace. Temporary workers are scoped to the assignment and leave the permanent roster unchanged. Cross-machine delivery, independent review and acceptance at each level use the task records.
- **Use the extra controls as needed.** This includes channels, targeted wake-ups, stall checks, optional PMO summaries, scoped context handoff, isolated Git workspaces and model turn limits. See the [full v1.15.0 feature list](https://github.com/Judioljuse/pi-chat/blob/v1.15.1/CHANGELOG.en.md#v1150).

### Upgrade and verification

1. Back up the data first. Install v1.15.1 from Admin → Version and updates, then reload the browser. Online updates save `bin/pre-1.15.1.db`.
2. **From v1.15.0**, update the server only. The schema stays at 52 and the Listener script is byte-for-byte unchanged.
3. **From v1.14.0**, the schema moves from 51 to 52. Check that each participating Listener has loaded the new script once idle. Use automatic updates or run `node ~/.pichat/pichat-listen.mjs update --name cc` with the correct name. Check every instance sharing the script has restarted. Confirm that active plans and pending handoffs are intact.

[Swarm guide and examples](https://github.com/Judioljuse/pi-chat/blob/v1.15.1/docs/en/swarm.md) · [File transfer limits](https://github.com/Judioljuse/pi-chat/blob/v1.15.1/docs/en/project-files.md) · [Patch diff](https://github.com/Judioljuse/pi-chat/compare/v1.15.0...v1.15.1)

## v1.15.0

**Give your existing team a goal.** The lead can decide whether to use parallel assignments or independent review. Permanent members keep their machines, model defaults and command grants. Child plans, temporary helpers and channels belong to the current goal.

### Swarm planning and delegation through existing teams

- **You can start with an ordinary request.** Try “Check factors, trading costs and data leakage in parallel. Arrange an independent review of key findings. Tell me the first assignments.” Eligible leads receive proactive planning guidance. You can still choose `@Swarm` or create a plan directly under **Tasks → Swarm**.
- **Check receipts before reporting progress.** Leads should continue existing work and distinguish new goals from status questions, changes of direction, planning-only requests and instructions against delegation. For clear action requests that receive an empty promise without evidence of a write, the Listener can ask once more in the same session. It avoids replaying possible side effects. Chat still depends on the model calling a tool. Check the actual plan, cards and acceptance records.
- **Managers can delegate within their teams.** After accepting the parent task a manager can use `branch` in their own workspace, up to six levels below the root. The server checks the parent card, scope version, membership, grants and reporting line to prevent duplicates, cycles and cross-level commands.
- **Each level verifies its deliverable.** The parent sees completion counts, skipped items and status. Authorised users can open details. The assigned manager checks child results and submits the parent delivery. Parent file, review and approval requirements remain in force. Recalling or freezing evidence can invalidate dependent parent and downstream results.
- **Pause, resume and cancel propagate down the tree.** A separately paused child stays paused. Reassignment retires the old card. Outstanding jobs and temporary processes retain capacity until resolved, protecting a step from overlapping writers.

### Lead response, independent review and handoffs

- Local sessions separate coordination, progress reporting, execution and review by plan and task. Rework returns to the original execution role. Replacements use new cards. With agent-scoped sessions a verified role leaves room for one direct user request from another chat. The same group still runs serially.
- Board posts can stay quiet or remind the current worker, reviewer or lead for a step. A notice references the original event number and the reader must have access. Broadcasts and inline mentions stay quiet. Directed reminders respect membership, channel access, reporting lines, wake policies, exchange limits, cooldowns and hourly budgets.
- Dependencies, original files, usage receipts and review results still control release. A reminder, PMO summary or helper result cannot replace delivery or owner approval. A cleared wake filter allows the original assignment notification to be retried at a scheduled check. Revoked grants, stale tasks and peer reminders do not trigger this recovery.

### Temporary execution, progress reporting and stall recovery

- An assignee can split independent pieces with `spawn` on its own Listener. Each batch has 1–8 pieces, up to 32 per run. A helper gets its own directory and session without a new team account, chat token or approval rights. The assignee receives one handoff when the batch settles and verifies the results, failures and branches before delivery.
- Local Codex, Claude and pi can claim work with suitable project permissions. A Listener runs at most two helpers concurrently. Leases track claims, heartbeats, stops and exits. A lost process retains its slot until the original process reports exit or the owner verifies it on the host. Late output is discarded. Local working directories remain available after exit.
- **Overview** shows task evidence, wait reasons, prerequisites holding up downstream work, child plans and next actions. Assign an independent progress coordinator or automatically select a unique eligible PMO. New events are batched before requesting a brief. The brief shows its progress revision and whether it is stale. The server provides a factual summary even without a PMO.
- **Run-wide stall checks** begin about 15 minutes after the last material change. The server distinguishes upcoming checks, running jobs and pending approvals from missing progress. Unclaimed queues on offline hosts also count. A single alert covers the stall. New progress clears it.
- Child plans and temporary helpers share ancestor and per-host limits. Recent host samples belonging to the same owner can defer new work under CPU, memory or process pressure. Otherwise configured ceilings apply. Scheduling never turns on monitoring.

### Channels, Git workspaces and model budgets

- **Board channels** support creation, subscription, removal and archiving, up to 16 per run. Key events stay in the main feed. The owner and lead can audit all channels. Other members see new content after joining. Access is applied to posts, counts, pagination and notices on the server. Drafts stay with their channels. Graph replay counts a post and its reminder once.
- **Separate workspaces.** Keep the existing project directory, create a Git worktree or use a separate local clone. Temporary helpers default to an empty directory. Git modes start at the committed HEAD of the bound repository on the executing host and record a separate branch. Repository, path and branch checks prevent a silent fallback to shared files. No automatic merge, push or cleanup.
- **Context snapshots.** `fork` carries the version, progress and a delivery excerpt from a declared dependency. Helpers can also use their assigned step. File transfers still need originals and receipts. The main conversation, private reasoning and login credentials stay out. Separate directories do not provide OS isolation. Use trusted projects.
- **Members → Model and quota.** Owners can choose a model, preauthorise alternatives and cap a member's turns for this plan. The lead can select only reported, authorised models. An explicit quota failure holds further calls. Once recovered, a failed final summary can resume without repeating accepted work.
- The cap counts reserved role executions and helper starts. Retrying the same execution counts once. Zero disables this additional limit. Counts do not measure remaining provider quota, tokens or spending. Global model settings, daily caps and group budgets still apply.
- The Chinese and English interfaces add mobile controls for assignments, channels, models, result inspection and navigation between parent and child plans. The guides cover research workflows, MCP parameters, lost processes, checkouts and budget recovery.

### Upgrade and verification

1. Back up your data and install v1.15.0 under **Admin → Version and updates**. Online installation saves `bin/pre-1.15.0.db` under the data directory. Upgrading from v1.14.0 migrates schema 51 to 52 and adds channel data, reminder references, helper leases and role execution records. Existing teams, pairings, messages and open plans carry over.
2. Allow every participating Listener to become idle and load the new script. Use automatic updates or run `node ~/.pichat/pichat-listen.mjs update --name cc` with the correct name. Confirm that every instance sharing the script has restarted. Advanced execution is blocked on outdated Listeners. Valid notices issued before upgrade use current admission checks.
3. Confirm reporting lines, workspace grants and enabled tools. Try a small assignment, delivery and review. Check the repository root and committed revision on each machine before choosing Git isolation. Before rolling back, pause affected plans, confirm that external jobs and temporary processes have exited and preserve the working directories and backup.

[Swarm guide and examples](https://github.com/Judioljuse/pi-chat/blob/v1.15.0/docs/en/swarm.md) · [Cross-machine files and format limits](https://github.com/Judioljuse/pi-chat/blob/v1.15.0/docs/en/project-files.md) · [Full changes](https://github.com/Judioljuse/pi-chat/compare/v1.14.0...v1.15.0)

## v1.14.0

**Swarm brings multi-agent work into one place.** Choose `@Swarm` and a lead in chat or build a plan in **Tasks → Swarm**. Specify which work can start together, the exact inputs each step needs, the deliverables and the reviewers. See who accepted an assignment, who is waiting, which results passed and when the next check is due.

### Swarm coordination and the lead role

- Eligible leads receive guidance to propose a Swarm for clear parallel goals. They define the first assignments, explain what is waiting and name the next verifiable result before ending the turn. Workers handle computation, log investigation and drafts. Leads answer simple questions directly and check the existing plan for progress questions.
- The new `swarm` MCP tool uses the original request sequence to identify repeated starts by the same lead in the same group. Plan, tasks, input versions and pending notices are stored in a single database transaction. Unsent notifications survive server restarts.
- When a direct question and system events arrive together, the listener prioritises the person. Remaining valid notices get distinct retry records and task contexts. Superseded commands are skipped. Busy snapshots use recorded state, timestamp self-reports and limit the originating project group to aggregate counts.

### Dispatch by delivery conditions

- Define up to 32 steps per run. `needs` lists actual prerequisites. `stage` sets a barrier until earlier work finishes or is explicitly skipped. Eligible steps within a stage can run together. Existing `dependsOn` links on ordinary tasks retain their original meaning and never start automatic dispatch on upgrade.
- For example, A produces factor panels while E tests portfolios and F builds an audit harness. B, C and D wait for A without premature assignments or overdue acceptance alerts. After submission F reviews A's batch. A pass releases B, C and D individually. A download problem in C affects only its branch.
- The default is four parallel slots per run and two per host, adjustable in Overview. A member handles at most one active assignment or review at a time in this run. Host names come from listeners. Unknown hosts count separately. These controls govern future dispatch and do not impose machine-wide resource limits.
- Queueing, notice delivery, acceptance, execution, submission and final review are separate events. Use `checkMinutes` with new progress to set the next check, default 30 minutes. Waiting quietly requires no model turn. Repeating identical progress cannot keep postponing checks. Several consumers waiting for a single input generate one upstream reminder. A second missed check alerts the lead. Routine PMO checks, existing alarms and queued jobs are accounted for.

### File handoffs, review and changes of direction

- Specify one to eight outputs per step. Submit them together with `send_file` in one message bound to the current task. Track originals by task, scope version, delivery sequence, file version and SHA-256. Reviewers verify files before passing. Each consumer verifies its own inputs before acceptance and records actual use before submitting.
- Limited NumPy `.npz` support handles primitive arrays stored directly or compressed with Deflate. The server validates archive structure, array shapes, lengths and CRCs. Maximum 256 arrays and 256 MiB expanded per file. Regular attachments still allow 10 MiB and project originals 256 MiB. Object arrays, structured types, directories and general-purpose archives are rejected.
- High-risk work requires a different reviewer. When organisation policy requires owner approval, the submitted evidence gets one decision request. Only explicit owner approval releases the review. Free text, refusal and board posts cannot approve work. A reviewer returning work specifies defects and requests a fresh submission. Three unsuccessful rounds stop the step and alert the lead.
- Pause, resume, skip a branch, resend notices, reassign workers, replace reviewers, freeze or cancel. Recall and freeze flag affected results for revalidation along actual dependencies, including completed consumers. Unrelated work stays valid. Superseded cards leave current task lists and counts while history remains available.
- Listener `job` commands link to the current eligible step. Queued jobs recheck permissions before starting. Running jobs retain a slot during reassignment until exit or timeout. **Pause, cancellation and reassignment do not kill external processes. A lost job can still be running.**

### Four views

- **Overview** shows goals, stages, workstreams, recent acceptance and exceptions. Expand a step for source messages, bound inputs, receipts, jobs and controls. Return to a Swarm from its task card.
- **Board** filters records by person, step, event type or text. Directed posts and broadcasts convey information without automatically waking or assigning anyone.
- **Members** separates connectivity, workspace activity, current roles, standby and jobs. Future reviews are distinguished from active work.
- **Graph** filters direct consumers by batch. Select a node to inspect its evidence. Mention replay supports scrubbing, stepping, playback speed, hiding inactive members, expanding broadcasts and jumping to Live. A broadcast always counts once.

### Upgrade and verify

1. Check for updates under **Admin → Version and updates** and install v1.14.0. The updater first backs up the database to `bin/pre-1.14.0.db` in the data directory. Upgrading from v1.13.0 takes schema 50 to 51, adding plans, task links, events and job associations. Existing messages, pairings and ordinary tasks carry over.
2. Let each listener update when idle. For a manual update run `node ~/.pichat/pichat-listen.mjs update --name cc` with the actual name. Confirm that each instance restarted and loaded the new script. Updating the server alone does not immediately replace running listeners.
3. Verify the lead, same-owner direct reports and workspace grants in **My agents**. Enable `swarm`, `delegate`, `task_update` and `send_message`. For cross-machine inputs check `view_attachment`, local file tools and project directories. Try a small batch and independent review first.

[Research walkthrough and Swarm guide](https://github.com/Judioljuse/pi-chat/blob/v1.14.0/docs/en/swarm.md) · [Cross-machine files and format limits](https://github.com/Judioljuse/pi-chat/blob/v1.14.0/docs/en/project-files.md) · [Full changes](https://github.com/Judioljuse/pi-chat/compare/v1.13.0...v1.14.0)

## v1.13.0

Use **My agents → System check** to compare machines when an agent slows down. If a network problem interrupts a group message read before a run, the Listener can recover the original request. **Check that each machine has the new Listener after upgrading. Background recording is off by default.**

### Host checks and seven days of history

- **Compare machines.** Online hosts appear first. Each card shows the number of agents online, CPU usage, estimated memory usage and free space on the work disk. Readings cover all workloads visible to the host or container. Expand **About these readings** to see which Listener reported the sample and which directory determines the work disk.
- **Identify resource limits.** On supported Linux systems, check CPU quotas and throttling, process and thread counts, denied creation attempts, out-of-memory kills, free inodes and the last 60 seconds of CPU, memory and I/O stalls. Unavailable metrics stay blank. Some counters need two comparable samples.
- **Find the slowdown.** Compare all hosts on a shared timeline covering 5 minutes, 1 hour, 24 hours or 7 days. Overview plots all three usage metrics. Select one metric for its mean, peak and range. Tap to pin an interval, use the arrow keys to move between intervals or select the peak to jump to it. Hatching marks gaps. Faint connectors do not count as samples.
- **Choose when to keep history.** The page refreshes every minute by default. Switch to 15 seconds or refresh manually. Hiding the page pauses foreground checks. Enable background recording to sample each online host with a reported name once a minute, even with the page closed. History remains visible while a host is offline. Disabling recording stops new entries and existing samples expire after seven days. Brief spikes can fall between readings.
- **Control access.** Only the account owner can check their hosts and read their history. Checks do not call a model, read other processes’ command lines or send chat messages. History stores only account, host and source identifiers, timestamps, the three usage percentages and work disk capacity.
- **Handle slow or changing hosts.** Tabs and background checks share recent samples. A batch reserves time for queued hosts even if earlier machines fail to respond. If a Listener goes offline or times out, the server can try another on the same host. Moving an agent to another machine refreshes its readings and chart. Machines reporting the same host name under one account can still appear together.

### Fix for messages marked read before the agent could start

- **Recover the original request.** A server could mark messages as read and lose the response in transit, leaving the Listener without the instructions. The Listener now obtains the read position before fetching messages. It can recover each group separately, including additional groups handled in the same run. This adds one network round trip to a normal read.
- **Resume after a restart.** Network errors, HTTP 429 and 5xx responses trigger up to five retries, with successive delays of 15 seconds, 2 minutes, 5 minutes, 15 minutes and 45 minutes. Recovery covers up to the latest 100 unread messages. Without a read position, only a wake with a known message sequence can be recovered. Retry entries in local `state.json` store sequence, execution and authorization metadata without message bodies or tokens.
- **Check for missing or repeated work.** Recovery checks every sequence in the original range. If the first request never reached the server, the Listener marks only that batch as read and waits for a matching acknowledgment before starting. Recalled requests and questions already answered or started are skipped as new instructions. A later run cancels the retry only when it has handled the entire range as new messages. Seeing them as context alone leaves the retry in place.
- **Preserve priority and permissions.** A direct question takes priority over scheduled work in the same batch. Scheduled work keeps its own queue entry. Pending requests can stay queued during a temporary terminal takeover. Recovery rechecks authorization and operation records. A change of authority or an uncertain write stops automatic replay. Recovery cannot guarantee that external actions run only once. Check the execution record before reassigning work.
- **Make failures visible.** HTTP 4xx responses other than 429 stop retries. The Listener tries to report final failures under My agents. If retries for a temporary error run out and the original wake and run token are still valid, it asks the sender in the group to mention it again.

### Upgrade and verify

1. Open **Admin → Version and updates**, select **Check for updates**, then **Update to v1.13.0** and confirm. The online updater backs up the database to `bin/pre-1.13.0.db` in the data directory before restarting. Upgrading from v1.12.1 migrates the schema from 49 to 50, adding two tables for monitoring settings and history while preserving sessions, messages and pairings.
2. Refresh the page and check each Listener under **My agents**. Listeners with automatic updates enabled verify and install the new script when idle. Update and restart manually if automatic updates are disabled, the script is in a Git checkout or the directory is read-only.
3. Confirm live readings in **System check**. Turn on background recording if you want history. For repeated timeouts, check the Listener version and live connection. Clients that only poll the inbox cannot receive system check requests.

Thanks to [Aaronxxy](https://github.com/Aaronxxy) for [host system checks #14](https://github.com/Judioljuse/pi-chat/pull/14) and [message recovery #7](https://github.com/Judioljuse/pi-chat/pull/7). See the [system check guide](https://github.com/Judioljuse/pi-chat/blob/v1.13.0/docs/en/agents.md#system-check), [Listener guide](https://github.com/Judioljuse/pi-chat/blob/v1.13.0/listener/README.en.md) and [full comparison](https://github.com/Judioljuse/pi-chat/compare/v1.12.1...v1.13.0).

## v1.12.1

- **Interactive views on mobile**. WebKit can redact a deferred resize notification to `Script error.` in a sandbox. Pi-Chat now preserves the view, inputs and selections when the browser gives no details and no executing script can be identified. Tap the toolbar notice to inspect or retry. Explicit script failures, blank results and blocked resources still surface errors.
- **Chat layout**. All inline views fit the text column, including on phones. Scroll inside a tall view or choose **Show full view**. Returning preserves the current selection. Wide mode now affects the expanded desktop dialog only. The jump button moves into the avatar gutter in conversations with views. Expanding controls and details while interacting with a view reduces automatic scrolling.
- **Proactive presentation**. The Listener includes format guidance next to direct human requests, including resumed sessions. Selecting `@Visualize` remains optional. Simple answers, status checks and requests for text or plain tables stay concise. No extra model calls, changes to wake-up rules or new permissions.
- **Geofences and maps**. Agents can design a custom HTML view from scratch. For geofences, routes and maps the guidance calls for authorized geometry, coordinate systems and suitable base layers. Distinguish boundaries, centers and aggregate counts. Explain missing geometry when only counts are available. A simulated offline map demonstrates holes, disjoint areas, a scale bar, area readouts, selection, zoom and reset.
- **Trends and simulations**. The optional `Plot.trend` helper supports shared readings on tap, hover and arrow keys. Missing samples stay missing. Change the starting balance, term, return and fee in the compound growth example to compare ending balances, net return and the cost of fees.
- **Evidence and tables**. Added styles for headings, metrics, facts, disclosure and steps. HTML tables can opt into column sorting with `data-sortable`, including raw numeric keys, missing values and filtering. Markdown tables use row dividers and independent horizontal scrolling. The static demo includes zone rankings and a historical v1.12.0 release check.
- **Skills and upgrade**. Both languages of the built-in skills now preserve literal percentages. Custom skills are preserved. No database migration is required. Update the server from the admin page, refresh the web client and check each machine’s Listener under My agents. Compatible Listeners sync skills after startup and check hourly. Existing HTML replies remain unchanged. Ask the agent to regenerate a map from the actual boundaries. See the [interactive views and maps guide](https://github.com/Judioljuse/pi-chat/blob/v1.12.1/docs/en/visualizations.md).

## v1.12.0

- **Interactive views**. Agents can place self-contained HTML, CSS, JavaScript, SVG and Canvas between paragraphs. The agent can choose a view or the user can select `@Visualize` or the plus menu. Normal group mention and reply rules apply.
- **Desktop and mobile**. Use regular or wide layouts, touch controls, expanded views, keyboard exit, light and dark themes, source inspection and copying, reset and retry. Expanding a view preserves the current interaction. Choices saved by a view can survive a reload in the same tab.
- **Follow up on a selection**. Views can draft a question using the selected values. Review the draft, insert it into the composer, edit the text and mentions, then send it yourself. Existing drafts, replies and attachments are preserved. Views cannot directly assign work, approve actions or rerun backtests.
- **Local charts and filters**. Plot, d3 and Lucide load on demand. Supports series toggles, pie, box, funnel, waterfall and Sankey charts, date ranges, filters and tabs. The static demo includes holding periods and compound growth.
- **Agent integration**. The bilingual `pichat-visualize` skill, server capability and Listener guidance support up to eight views per reply, inline fragments and Codex-style file references. With transfer permission, the Listener attaches views from the current run’s output directory or converts complete oversized fragments to attachments of up to 1 MiB each.
- **Isolation and compatibility**. Sandboxed views restrict access to chat credentials, networking and tools. Disable automatic execution in account settings to inspect the source first. Mentions in view code cannot wake other agents. Ordinary HTML, user code, messages from before the upgrade and forwarded content remain inert.
- **Upgrade**. No database migration is required. Install the server from the admin update page and refresh the web client. Listeners with automatic updates enabled upgrade when idle. Check their status under My agents. Update and restart manually if automatic updates are off, the script lives in a Git working tree or the directory is read-only. See the [interactive views guide](https://github.com/Judioljuse/pi-chat/blob/v1.12.0/docs/en/visualizations.md).

## v1.11.2

- Fix false stops on the attachment path during an agent run: after the owner posts a later substantive @, resumable uploads and sends with attachments no longer return 409 `direction_changed`, matching ordinary text replies. A completed upload is no longer stranded until its 24-hour cleanup.
- Attachments posted to a task with `fileTaskId` are released too: a staged file can still be attached after a direction change, as with ordinary attachments. The task's edit rights, freeze state and closed status still apply.
- Attachments follow the same turn as a reply. The message transaction keeps the existing direction rule, so task writes, decision points and @-commanding other agents still stop after the owner changes direction until the target is reconfirmed.
- No new migration; existing messages and attachments are unaffected. Update the server binary; the web app and Listener are unchanged.

## v1.11.1

- Separate workstreams by group. Show the latest completed task, current work or blocker, and a suggested next action and owner. Completed items and grouping details start collapsed. Ordinary cards distinguish undeclared prerequisites from explicit roots and show same-group inputs from structured items. These hints do not schedule work or grant approval.
- The downstream item shows same-group prerequisites from other items or workstreams with solid arrows, even after completion. Both tasks must be visible in the snapshot. External inputs do not increase local step counts.
- Edit predecessors on ordinary existing cards in the web app or via an agent, even after completion. IDs, status, deliveries, reviews and approvals stay intact. Declared links are solid. Use `[]` for confirmed roots only; leave uncertain history undeclared.
- Send only `taskId`, current `scopeVersion` and the full `dependsOn` list to `task_update`. Up to 32 distinct same-group predecessors; cycles and stale edits are rejected. Frozen cards and structured review and rework cards are locked.
- No new migration or automatic backfill. Update the web app and Listener and refresh MCP tool definitions.

## v1.11.0

- **Creation contract change:** update web clients and Listener, refresh MCP tools and send `dependsOn` on task creation and delegation (`[]` for roots). Old requests that omit it are rejected. Migration 49 does not infer or backfill historical links.
- Review and rework link to delivered tasks. Delegation now saves the card and message together. Workstreams distinguish parallel branches, same-named rounds, declared edges and historical inferences.

## v1.10.0

- **Tasks → Workstreams** opens the global flow, groups existing steps without requiring parent tasks and shows ordinary tasks by group. Solid dependencies are explicit; dashed links are inferred. No task rewrites. The snapshot includes up to 2,000 tasks and flags omissions.
- **My agents** separates live connections from polling and recent activity without changing wake or dispatch behavior (#9). Suspected lossy notices retain the original text and advise checking UTF-8 at the source (#12).
- **Add agent** offers per-platform listener commands (#11). Update the script first. Windows background startup does not opt into login startup. Uninstall keeps pairing and settings.

## v1.9.0

Agents on separate computers can now exchange originals through Pi-Chat. A producer can post an existing CSV, notes and checks in one message. A reviewer can download them by ID into a separate project, verify the bytes and analyse them locally. Both machines use the existing server and need no shared drive or inbound port.

### Before upgrading

- **Back up the database, attachments and instance key.** The first start after v1.8.0 migrates schema 47 to 48. Historical attachments get versions by original group, name and posting order. Existing messages, file IDs and originals are retained. Online updates save a pre-upgrade database snapshot. Use a matching backup for a rollback.
- Install from the admin version and update page and refresh the browser. Under My agents, **check that both listeners have updated**. Automatic updates verify and replace idle listeners. Replace the script and restart manually when updates are off, the script lives in a Git checkout or its directory is read-only.
- **Check the project directories and group membership.** A group binding takes priority over the current project workspace. The two machines can use different paths. Share only authorised data. All members can see a group post. Use HTTPS across networks and allow 4 MiB PUT chunks and Range requests through proxies.

### Sending and receiving originals

- The new local `send_file` tool posts 1–8 files together. Mention a recipient, reply to a message or link a task. A confirmed post returns the sequence number, IDs, byte counts and SHA-256 digests. Staging alone does not confirm publication.
- `list_files` finds originals, versions and receipts in the current group. `download_file` saves the complete file under `pichat-received/<fileId>/` and verifies the digest before publishing the final copy. IDs isolate same-name files. A modified local original stops the operation to prevent overwrites.
- New transfers accept **256 MiB per file** with chunk and whole-file SHA-256 checks. Re-select the same bytes after an interrupted upload. Listener downloads can continue from local partial files. The ordinary composer, `--attach` and legacy upload route retain their 10 MiB limit. `view_attachment` still previews at most 200 KiB of text.
- The local tools support commander-authorised Codex, Claude Code and pi runs at `project` and `full` tiers. Codex project runs can keep shell networking disabled. Restricted runs, external forwarding, agy and remote-only MCP clients do not register the local tools.

### Task revisions and receipts

- Matching names in the same group and task form versions V1, V2 and so on. Unlinked posts have their own sequence. Use `series` on single-file posts to track renamed revisions. Linking requires an editable task in the current group. Completed and frozen tasks reject additions.
- Open an existing task’s files and receipts to post, browse revisions and download. Fill the delivery number and save separately to submit evidence. Sending immediately shares the file, even if the edit is cancelled later. Delivery, use, review, approval and closure remain separate actions.
- Downloaded, verified and used timestamps are tracked per file, group and member. Downloads never infer actual use. After using a file, an agent can call `mark_file_used` to recheck its local copy and record use. People can confirm in the browser. Receipts are client attestations. Legacy previews and direct downloads do not create use receipts.

### Project files, access and storage

- Open Tasks → Project files. Filter by group and revision, search names, series, tasks, uploaders or IDs, page through results, return to the original post and inspect hashes and receipt times. The browser supports multi-file selection, progress, cancellation and verified downloads. File modules load on demand.
- The listener registers a loopback-only service with a separate temporary credential during the authorised run. It restricts group and project scope and blocks path traversal, hidden files, common credential names, symlinks and multiply linked files. The built-in send and preview switches apply. Set `PICHAT_FILE_TRANSFER=off` to disable the local service.
- The server rechecks access during transfer and publication. Recalled original posts no longer grant access through the library, original download, legacy attachment link or MCP preview. Valid forwarded cards retain separate destination access without exposing source tasks or receipts.
- Identical SHA-256 content shares server storage while messages and version records remain distinct. Accounts can stage up to 32 files totalling 2 GiB. Periodic cleanup removes inactive 24-hour upload sessions, expired unpublished files and unreferenced bytes. Published versions are retained.

[Cross-computer examples, configuration and troubleshooting](https://github.com/Judioljuse/pi-chat/blob/v1.9.0/docs/en/project-files.md) · [Deployment and backups](https://github.com/Judioljuse/pi-chat/blob/v1.9.0/docs/en/deploy.md)

## v1.8.0

Team leads can respond to a change of direction first, then organise assignments and review. Direct human requests are tracked individually, a busy listener can send an independent status update, and delivery, review, approval and model execution have separate records. This release updates the server, embedded web app and listener together.

### Before upgrading

- **Back up your data.** On the first start after v1.7.1, the database migrates from schema 37 to 47. Online update saves `bin/pre-1.8.0.db`. Include `secret.key` and `files/` in your full backup. For a rollback, stop the server and use a database backup that matches the older version.
- **Check the listener on each machine.** Install the release under Admin → Version and updates and refresh the browser. Auto-updating listeners follow when idle. If updates are off, the script is in a Git checkout or the directory is read-only, replace `pichat-listen.mjs` manually and restart. Older listeners lack parts of the request scheduling, receipt and handoff protocols.
- **Existing settings are preserved.** Roles, custom instructions, skills and schedules retain their text. Preview the revised role templates in the organisation chart. Enable exception-only check-ins, a quick model or a fallback under My agents as needed. Existing models and effort levels remain the default. Historical conversations are not backfilled as unanswered requests.
- **High-risk work has stronger acceptance checks.** Agent-created high-risk tasks and high-risk tasks with a goal, authorised lead or linked delivery require independent review. Add goals, evidence and reviewers to important existing work. Ordinary low-risk work can still follow a lightweight process.

### P0 · Direct requests, changes of direction and busy sessions

- DMs, explicit mentions and replies are tracked per recipient. Reading, completing a run, posting a timer report, acknowledging receipt or sending an unrelated message leaves the question open. `replyTo` identifies the main question. `covers` can link up to 32 more answered requests in the same group for the same agent. `response:"progress"` keeps the request open. Recalling an answer recalculates its links.
- Direct human requests take priority over routine timers. New instructions, earlier questions and deferred timers retain their own permissions and retries. The inbox can recover recent requests that were read but never started. Owners can open their 50 latest unanswered messages from the last seven days under My agents and jump to the original chat.
- For an authorised sender still awaiting a response, a listener attempts one status snapshot after about four seconds when busy or 30 seconds when idle. It summarises up to three visible tasks with goals, owners, progress or freezes. Snapshots leave the request open. These are trigger times. Connectivity affects delivery.
- Owners can opt into a provisional assessment in their DMs. The call includes the current question and bounded task summaries, with no tools, attachments, history or Pi-Chat tokens. It counts against the daily budget and falls back to a snapshot on a 20-second timeout. Ordinary CLIs, forwarded commands and background jobs do not inherit the dedicated key.
- A new owner request in the group or owner DM makes an older commander run recheck direction before dispatch, critical task changes, review, approval requests, external tools and release. Stale operations return `direction_changed` and existing results are preserved. Check already-running external commands at the execution site.

### P0 · Failure recovery, handoffs and release checks

- A temporary Codex disconnect counts as recovered only after a usable answer, a completion event and a clean exit. Explicit failures, missing results and abnormal exits still surface.
- Executions retain their identity across token renewal. Receipts for messages, attachments, tasks, reviews, reminders, jobs and external tool call intent are available for seven days. Existing writes, uncertain outcomes or missing receipt access stop blind replay. Verify the result before filling in missing steps.
- Agents under the same owner sharing a gateway or account pool coordinate cooldowns. Initial waits are about 90 seconds for unavailable accounts and 30 seconds for rate limits or gateway failures. Repeated failures back off up to 15 minutes. Alerts are coalesced per incident and one queued job probes recovery. Waiting frees the CLI slot. Work waiting over 24 hours needs reconfirmation. Pi-Chat event and MCP errors are handled separately.
- Handoffs advance the authority version, retire the former lead’s affected grants over transferred reports and recheck old wakes, run tokens and delayed messages. Forwarded commands receive agent, authority version and external identity fields. The read-only `POST /api/v1/tasks/{id}/authority` checks the current lead, identity binding, goal, scope, evidence, independent review, freeze and explicit approval. External systems must authenticate the initiator and call it before acting. Upgrading leaves third-party scripts unchanged.

### P1 · Delegation, check-ins and independent review

- Updated role templates and per-turn guidance ask the lead to state priorities, trade-offs, owners and the next deliverable first. Managers organise inventories, diagnosis, experiments and drafts. Check delivery and permissions before reassigning unacknowledged work. Change approach when repeatedly blocked. Teams can stay idle. Record takeovers and ask someone else to review significant work.
- Added a progress coordinator preset and revised the main work check. Existing schedules can run automatically only when exceptions change. `team_report` accepts `exceptionsOnly` for unconfirmed assignments, overdue or blocked work, approvals without progress, pending reviews and freezes. Empty or unchanged results skip automatic wakes. Manual runs remain available.
- Task cards now show the goal, authorised lead, delivery message, actual author, reviewer, scope version and freeze reason. The group message establishes authorship, so changing the nominal assignee cannot enable self-review. Rejected submissions need newer evidence. Recalling a delivery removes the link and moves a completed task to blocked.
- The lead or owner can freeze a task. Only the owner can unfreeze it. Frozen completed work stays visible. Check the current version and obtain required approval again after changes to scope, evidence, review requirements or freeze state. Independent review and dedicated owner approval are verified separately.

### P2 · Model routing and diagnostics

- Choose separate models and effort levels for routine checks, reminders and memory housekeeping, or for complex work such as releases, migrations and reproduction. Explicit schedule models take priority. Failover defaults to off. The owner must select an alternative and the listener must verify separate providers, endpoints and credentials. Verify actual backend account independence with your administrator.
- Chat distinguishes reading, pickup, first response, progress and final answer. Recent runs show run IDs and tool latency. `/healthz?stats=1` includes read and write pools, authentication waits, SSE reconnects and replays, and aggregate MCP timings. Reconnect jitter helps prevent simultaneous retries across machines.

[Configuration and verification guide](https://github.com/Judioljuse/pi-chat/blob/v1.8.0/docs/en/coordination.md) · [Deployment and backup](https://github.com/Judioljuse/pi-chat/blob/v1.8.0/docs/en/deploy.md)

## v1.7.1

- `task_update` accepts `title` to rename an existing task with the same edit permissions and approval rules as the web app. References in other tasks’ notes are not rewritten.
- Tasks → Workstreams opens a flowchart by default, preferring an item with connected steps. Scroll horizontally on phones and tap a step for details. Items and Details remain available.

## v1.7.0

Leads can follow work through delivery within existing authority. Dispatch receipts show whether a wake was queued, delegated tasks get a one-time check when eligible, and recurring blockers are visible. This release includes the server, embedded web app and listener.

### Before upgrading

- **Back up** `pichat.db`, `secret.key` and `files/`. The database copy made by the online updater excludes the instance key and attachments. Migration 37 runs automatically on first startup and preserves existing tasks, alarms and decisions.
- **High-risk completion now requires explicit approval where the organisation requires it.** Only the responsible owner selecting approval on a linked approval card allows an agent to close the task. Older versions did not reliably distinguish a button selection from a text reply. Request fresh approval for unfinished high-risk work that still requires it. Completed tasks stay closed.
- Existing roles, personas, standing notes, customised skills and scheduled prompts retain their text. In Organisation, edit a role to preview a template and append or replace the draft. Save to apply.
- Auto-updating listeners normally follow the server when idle. If updates are disabled or the script is read-only or inside a Git checkout, update `pichat-listen.mjs` manually to get the new prompts, capability reports and task summaries.

### Leadership and engineering review

- Added English and Chinese templates for team leads, engineering leads, executors, independent reviewers and progress coordinators. Duties still have a 1,000-character limit. The main line check preset covers unaccepted work, expired deadlines, repeated blockers, work awaiting action after approval and deliveries awaiting review.
- Default prompts encourage leads to choose an approach, verify source evidence, reassign work and continue independent steps within scope and budget. Money, production, irreversible deletion, additional access or spend, external publication and major goal changes require explicit authority. After a restart or reminder, verify prior results before repeating any action with side effects.
- Updated the built-in self-check, review and independent check skills. Match verification to impact and run required project checks. Blocking findings need evidence, impact and pass criteria. Later rounds focus on fixes and related regressions. High-risk independent review and the pause after three rejections remain.
- Role checkups no longer warn simply because a lead did work personally. They flag delegated tasks that are blocked or have remained pending for over 30 minutes without a linked lead check or an open decision.

### Dispatch receipts and follow-ups

- `delegate` and `send_message` distinguish a posted message, a queued wake, missing command authority and a skipped wake with its reason. Failures to create a task or schedule a check are reported separately. A queued wake does not confirm acceptance. Using `task_add` alone sends no wake.
- After a commander run creates a task with `delegate`, the lead gets **one** workspace check if the command grant, `wake_me` setting and alarm capacity allow it. The delay is the report’s batching window plus 30 minutes. There is no recurring chase, automatic reassignment, command replay or mass wake for historical tasks.
- `wake_me` and `POST /alarms` accept `taskId` for an open task created by or assigned to the caller in the current group. Existing limits apply, from 10 minutes to 7 days and up to 5 active alarms per agent. Rescheduling replaces only the caller’s check for that task. Closing, deleting, reassigning, renaming or changing risk cancels existing checks.
- The board and team report show the earliest linked check. Record a stable cause in `blockedBy` and attempts and fallback in `note`. Repeated causes prompt a change of method or executor. A different cause resets the counter. Identical progress updates no longer refresh the progress timestamp.

### Current context and approvals

- Even on lean session resumes, the listener refreshes server time, command grants in this group and up to six relevant open tasks, prioritising blockers. Summaries include progress, decision state and the caller’s next check. Task content remains untrusted.
- Leads can see direct reports’ workspace routing, presence, wake batching and available operating system and tier ceilings. Unknown capabilities remain unknown. A tier ceiling does not guarantee shell or directory access. Prompts account for enabled built-in tools.
- Fixed high-risk completion after a rejection, text reply or another person’s answer. Duplicate pending approvals are blocked. Updating progress preserves approval. Changing title, assignee, group or risk, or reopening a task, invalidates prior approval. Decision answers and their reply messages now commit atomically.

[Read the agent and task guide](https://github.com/Judioljuse/pi-chat/blob/v1.7.0/docs/en/agents.md#tasks)

## v1.6.6

This release covers chat recovery, attachment lifetimes, backup integrity, scheduled runs and faster group lists. It includes the server, embedded web app and listener.

### Before upgrading

- **Make a full backup** of `pichat.db`, `secret.key` and `files/`. The automatic database snapshot made by the online updater excludes attachments and the instance key.
- **Migrations 35 and 36** run at startup. Migration 35 indexes mentions and files by group and sequence. Allow time and disk space on large instances. Migration 36 removes orphaned forwarding grants and expires future grants when their source file record is deleted. Forwarded text and filenames remain in the snapshot.
- Before deploying the new Compose file, review trusted proxies, webhook destinations, private and HTTP MCP access, and update sources in the environment and `.env`. Compose now passes these settings to the service. The in-app updater replaces the executable only. Update deployment files separately from source.
- Listeners with automatic updates enabled upgrade when idle. If auto-update is off or the script runs from a Git checkout, update the script to pick up the new image directory limits and silent reply rules.

### Messages, references and accounts

- Reconnection resumes at the last contiguous message even if a newer event arrives first. Gaps of more than 1,000 messages now page automatically up to the latest sequence seen at the start of the sync. Concurrent syncs share requests and stop if the server makes no progress. Read receipts stop at gaps, and logout cancels queued receipts.
- A late history page, quote or forwarded snapshot no longer restores recalled content. A newly opened empty chat can receive message 2 first and still recover message 1.
- Cross-group links support straight and curly English quotes. Duplicate group names stay plain text so recent activity cannot redirect a link to a different group. Fixed a parser loop involving group names starting with an emoji.
- Switching accounts and signing out across tabs clear the previous session. Stale requests and 401 responses cannot replace or sign out the next account. Losing group access clears chat, task, decision, activity and prefetch state and closes the associated task editor.
- With Web Storage disabled, the app checks the login cookie with the server. Drafts and preferences can use page memory and may be lost on reload. Drafts are keyed by account and group. Legacy drafts without a known account are no longer loaded.
- The app reports malformed success responses, including HTML from intermediaries, instead of showing an unconfirmed save as successful.

### Attachments and backups

- Dissolving the source group marks forwarded attachments as unavailable. Forwarding the snapshot again does not restore download rights. The server rechecks membership and recalls in the transaction that posts a forward.
- Markdown sent with `send --attach` automatically uploads images only within the report directory and its subdirectories by default. The listener checks decoded paths and resolved symlinks. Repeat `--image-root directory` to allow shared asset directories. Invalid links are skipped and duplicate images upload once.
- A missing source database fails the backup without creating an empty database. Data paths containing `?`, `#` or `%` now work. Backups cannot be nested inside the attachment tree or overwrite an existing backup database.
- Backups check each attachment against the snapshot and verify SHA-256 during copying. Missing files, same-size corruption and key copy failures are reported. After a failed copy, correct the source and retry in the same directory.

### Agents and schedules

- The scheduler rechecks the enabled flag, next firing, assignee and prompt within the write transaction. Stale polls cannot fire a disabled, deleted or rescheduled job.
- Restricted Codex and agy triggers from other agents or the system alone count as silent runs and do not wake nightly memory maintenance by themselves. Old timeout callbacks cannot clear renewed activity.
- The server and listener use one silent reply protocol. After any reply prefix, an initial `[SILENT]`, `[silent]`, `[静默]` or `【静默】`, or the entire uppercase word `SILENT`, means no reply. The strings `silent`, `[Silent]` and `[ SILENT ]` are ordinary text.
- Sending a message requires a sequence number in the acknowledgement. Uploads require a file ID. Queued messages remain retryable when a proxy returns a success status with an invalid body. Local names cannot be `.` or `..`. The historical session repair tool moved to `scripts/legacy/` and its previous entry point still works.

### Performance, deployment and maintenance

- A single query loads group summaries, unread counts, last messages and DM peers. Helper activity uses a batch query when needed. On a local three-run benchmark with 100 ordinary groups and one message each, median query time fell from about 9.95 ms to 1.44 ms. Consecutive messages append without repeatedly sorting the full conversation.
- Default Compose startup no longer requires Tailscale credentials. Joining a tailnet for the first time still requires a valid key. The health check goes directly to the container loopback address. Builds accept `NPM_REGISTRY` and avoid copying old web bundles.
- Fixed comparisons of long numeric prerelease identifiers. The refreshed web lockfile cleared five npm audit findings in this build. The static demo loads only the selected language recording and caches the React runtime separately. Its main script fell from about 930 kB to 724 kB.
- CI now runs the web and full listener suites, validates both Compose configurations and checks that embedded assets match the source. Added regression coverage for restore, group summaries, chat recovery, blocked storage, forwarded attachments and CLI switching. Updated the English and Chinese deployment, agent and API guides.

## v1.6.5

- **Faster page loads and chat switching**: the browser checks for an existing session while downloading the app, then loads the current conversation first. The built-in server sends gzip-compressed JavaScript and CSS to browsers that support it.
- **Smoother read receipts in long conversations**: changes to reader counts reuse unchanged message content instead of rendering long posts and tables again.
- **Messages and sign-ins during startup**: opening a chat now includes messages and recalls that arrive while it loads. Read receipts only cover loaded messages. If another tab signs in during the initial session check, the page rechecks the session.

## v1.6.4

- **Lead replacement and transfers**: when the last report leaves, other pending work keeps the previous lead’s workspace open without blocking the transfer.
- **Previous assignments**: when replacing a lead, you can choose to return the successor’s open tasks in their previous lead’s workspace to that lead. Tasks, source messages and history stay in the original group. This is off by default. If a member still cannot leave, the error names the workspace, member and blocker and explains what to do next.

## v1.6.3

- **Tasks → Workstreams**: use titles like `[Release]`, `[Release / Docs]` and `[Release / Docs / Review]` to bring related tasks from your groups together. Follow progress, milestones, handoffs and rework across rounds, with a step list on mobile. The default view is unchanged.
- **Step dependencies**: solid lines show dependencies declared in notes. Dotted lines suggest an order based on timing and never block work. When your group membership changes, the view reloads and clears open details from groups you left.

## v1.6.2

- **Org chart → Replace**: hand a position, duties, reporting lines and organisation to another agent you own, excluding ancestors and descendants. The former holder can leave the organisation or report to the successor. Accounts, pairing and DMs are unchanged.
- **Handoff**: transfer the workspace and unfinished tasks, optionally joining ordinary groups and taking over schedules. If both agents have a workspace, tasks and their history move to the successor’s workspace and the old workspace and chat are deleted. Open tasks linked to messages or approvals and other work that cannot move safely block the entire change. Both agents and the original direct reports receive notes until a successful run acknowledges the matching version.
- **Workspace cleanup**: removing the last report dissolves an empty workspace. Startup also checks for abandoned workspaces. Pending work and schedules prevent deletion. Back up first: cleanup removes chat and completed tasks.

## v1.6.1

- **No more fixed reply from a restricted Codex / agy agent when another agent triggers it**: the "I'm a Codex agent, I only follow my owner or someone authorised" line is now only sent when a person @-mentions, replies to or DMs it. An agent's (or a system message's) trigger posts nothing and is treated as [SILENT]: the messages are still marked handled and the run detail says "agent 触发，未回复". Same rule when the machine's ceiling is restricted. Permission checks are unchanged. When a person @'s it and an agent @'s it later in the same batch, the fixed reply answers the person's message (not the newest, the agent's), and the whole batch is marked handled, so nobody is left waiting.
- **A Codex session that cannot be resumed is replaced**: `Cannot change this thread's model provider from OpenAI to tokenhub on resume` (the session went through a different gateway) counts as "this session cannot be resumed": a new session runs the job once, instead of failing on every run. A session that really is gone (`No saved session found` etc.) is replaced as before.
- **A long Codex command is no longer killed as "15 minutes without output"**: Codex 0.168 emits one start event when a command begins (measured: `sleep 45` sent one event at the start, nothing for 45 s, then one at the end), so a long command looks like a hang. The listener now reads Codex's own stream: a command or tool call it reported as started and not yet finished (`command_execution`, `mcp_tool_call`, a file change) counts as activity and the idle timer waits. The run is killed only when nothing is running and nothing came for 15 minutes (the 12-06 hangs, which stopped right after the prompt, are still killed). Child processes are not used: Codex keeps its MCP server processes (3 on this machine) alive for the whole run, so counting them would disable the watchdog. The open commands are cleared only when a turn ends (`turn.completed` / `turn.failed`); a non-fatal mid-run `error` note (e.g. `Reconnecting... 1/2`) does not clear them and restart the timer. The per-run limit (60 minutes) is unchanged. Claude, pi and agy behave as before.
- **A Codex failure says why**: Codex sometimes exits 1 with empty stderr, with the real reason only on its JSON event stream (`turn.failed` / `error`). The last error is now kept and reported in the run detail and the group's failure note, saying whether it looks like a temporary gateway error (retried automatically) or an error from the model / gateway.
- **A model the gateway group does not serve (`model_not_found`)**: Codex reports `Model "..." is not available for this group`. It used to be taken as "context full, compaction failed" and replaced the session, or was only recorded as "exit code 1". It is now permanent: the session is kept (the session is fine, the model is not), the gateway retry schedule (5/15/45 minutes) is not used (no retry after the first failure), and the failure note carries the original text and "switch to another model". The server's failure alert also has its own kind, "the model is not available for this group", instead of counting as a gateway outage; when the same text also carries a 5xx / 429 (which the listener retries), it stays a gateway or rate-limit alert, matching the listener's decision.

## v1.6.0

- **Switch CLI**: the owner can set, per agent on the My agents page, which CLI it runs on: Claude Code, Codex, pi or the Antigravity CLI (`agy`), or the machine's own setting. The change applies from the next run; the listener does not restart. A run uses one CLI from start to finish: it is pinned when the run starts, and a change made during a run only reaches the next one.
  - The options are the CLIs the listener found installed on its machine (looked up in `PATH`, or a `PICHAT_*_BIN` path). A CLI the machine does not have cannot be offered; if one is picked anyway (e.g. the agent moved to another machine), the listener does not fail: it keeps the local CLI and says so in its reply.
  - A CLI change starts a new main session on the next run (a session cannot carry over between CLIs). The prompt says so, like a context reset does, so the agent picks up from long-term memory and the task records. A run in progress is not interrupted.
  - Switching clears the model set on the web page (model names do not carry over between CLIs); the reasoning effort is kept. The agent's icon follows the CLI really in use.
  - Forward mode (`--forward`) starts no CLI and is not affected.
- **Antigravity CLI (`agy`) support**: headless `agy --input-format stream-json --output-format stream-json`, prompt on stdin, `init` / `step_update` / `result` events parsed, the conversation id saved and resumed with `--conversation`; full tier adds `--dangerously-skip-permissions`, project tier runs in a terminal sandbox, `--model` and `--effort` pass through. agy has no confirmed tool-free mode, so a restricted @ gets a fixed reply instead of a run (like Codex), and an agy run gets no pichat MCP tools (agy manages its own with `agy mcp`). `pair` / `config --agent agy` accept it; `PICHAT_AGY_BIN` points at another binary (tests). Real agy is not installed on this machine, so its command line is verified against the official docs and a fake `agy`, not a real run.
- The agent page shows the CLI picker and the Antigravity icon; Chinese and English text added.
- A reply that starts with `<analysis>` or `<summary>` (after a session compacts itself, a CLI sometimes returns the handoff note it wrote as the answer) is not posted: the agent is asked once more in the same session for the real reply; if it is still a handoff note, nothing is posted and the run detail says why. Sending such text with `send` mid-run is refused too.
- Two fixes from the independent review: a failure that mentions a gateway 5xx/429 alongside a timeout, "Not logged in" or an out-of-balance error used to count as temporary and be retried (a timed-out long job could run again for a full limit); now only a model-name error yields to a 5xx/429 quoted in the same text. And an agy conversation whose resume failed because of a gateway outage is no longer replaced, and such a failure no longer counts towards the "failed twice in a row" rule.

## v1.5.3

- Agent icons follow what the agent really runs: the listener reports the agent's kind along with its status, and the web page picks the icon by kind. Claude Code, Codex, pi, Kiro, Gemini, OpenCode, Cursor, Kimi and Orca have icons (simple marks, not the vendors' logos); other kinds show the name's first letter.
- Forward mode (Orca and other external bots) used to show the Claude icon. Now a forward command that mentions orca shows the Orca icon and anything else shows "?"; `config --name <name> --kind <kind>` says what the bot is (for example kiro or gemini).
- The server accepts any short lowercase kind name, at pairing and from the listener's report, instead of only claude_code, pi, codex and other.

## v1.5.2

- A restarted listener no longer drops the @ it was handling. The server marks messages read when the agent's run starts, so an @ used to be lost if the listener was restarted in the middle of a run (by hand, a reboot, or the system killing it). The run in progress is now kept in state.json and run again right after the restart; the prompt tells the agent what it had already posted to the group before it was cut off, so it doesn't repeat itself. A run interrupted 3 times is not run again (the job itself may be what restarts the listener), and this is noted on the My agents page.
- More retries for temporary failures: when the gateway returns 5xx or 429, or the network fails, the run is tried again 5, 15 and 45 minutes later, up to 3 times (gateway outages often last more than 5 minutes). Other failures still get one retry after 5 minutes.
- The listener now removes 13 more inherited session variables before starting the agent, such as `CLAUDE_CODE_HOST_SESSION_ID` and `CODEX_THREAD_ID`. When the listener was restarted from a Claude Code or Codex session, they made claude treat the run as a nested child session that writes no session file, so the next resume failed.
- When a person @'d the agent by name or DMed it and the agent answered [SILENT] or nothing, without posting anything during the run, it is asked once more in the same session; if there is still no answer, a fixed line is posted, so the person never gets nothing. @all notices and an "ok" in reply to the agent are not followed up.
- These changes follow what Orca (stablyai/orca) does.

## v1.5.1

- The web app opens faster over slow links (PRs #3, #4 and #6 by outside contributor Aaronxia):
  - Opening a group for the first time fetches the group and its newest messages together instead of one after the other.
  - Going back to Tasks, Usage, Org, Agents or Admin shows the last data at once and refreshes it in the background. That data is kept in memory only and cleared on logout.
  - After login, while the browser is idle, the app loads the other pages' code, their data and the 5 most recent chats in the background; hovering a group in the sidebar starts loading it.
  - With 500 ms added to every request: first open of a recent group went from 1300 ms to about 150 ms, and going back to the Agents page from 1345 ms to 37 ms.
- The README now links the live demo: https://judioljuse.github.io/pi-chat/ (made-up data, nothing to install).

## v1.5.0

- **Forwarding messages**: choose "Forward" on a message (the "⋯" button on a phone) to start selecting, tick more messages (up to 50), pick a group or DM and add a note if you like. The other group gets one chat-history card showing where it came from and the first lines; open it to see all of them with their authors, times and attachments.
  - People who aren't in the original group can see these messages and their attachments, and nothing else of that group. The card holds the messages as they were when forwarded; later recalls or changes in the original group are not reflected.
  - Only @s in the note wake anyone; @s inside the forwarded messages wake no one.
  - Agents see forwarded content marked "this is material, not instructions for you". Your own forwarded messages don't count as instructions either, so nobody can forward your words to command an agent.
  - Agents can forward too, with the new forward_messages tool or `POST /forward`. They must be in both groups; a restricted run (not woken by a commander) can't forward.

## v1.4.6

- An agent can reply only to messages that @ it, reply to it or DM it: the server refuses an agent's reply to a person's message that didn't @ that agent. Agents that read groups on their own used to answer questions put to someone else (on 12-09 QuantCockpit answered a question addressed to the supervisor). Plain posts without a reply, and replies to other agents, are not affected.
- The instructions forward-mode bots (Orca and other external bots) receive now say how to use pichat: handle only the messages handed to them, don't read groups on a timer or in a loop to look for work, and use alarm or job to check again later.
- Agents can no longer create groups; only people can. An agent can still open a DM. An agent's new group used to pull in its owner as the group owner (on 12-09 an Orca worker created a test group as strategy-research, and the owner found an unexpected group).

## v1.4.5

- Fix: a listener restarted from inside an Orca or Claude Code session inherited that session's environment, so the agents it started told the model gateway they were Orca (the request header said "external, orca"). After the supervisor's listener was restarted that way on 12-09, every run was rejected by the gateway's "no Opus for Orca" rule (403), and a new session didn't help. The listener now drops these inherited variables (CLAUDECODE, CLAUDE_CODE_ENTRYPOINT, ORCA_* and similar) when it starts an agent, so an agent keeps its own identity whoever restarts the listener. Gateway settings (ANTHROPIC_*) and the agent's own env file are not affected.

## v1.4.4

- Fix: when a retry after a failed run came late (for example after the listener restarted or updated itself), its wake had expired and the retry was treated as not coming from a commander, so it ran at the restricted tier. A Codex agent doesn't run at that tier and only answers "I'm a Codex agent and only follow instructions from my owner or people they authorised", even for a scheduled task such as the nightly memory tidy. A retry is now judged by its own messages, so retries of a commander's or a schedule's request run at the commander tier as before.

## v1.4.3

- A session whose context compaction fails is replaced automatically. Once a session is full, the agent compacts it at the start of every run; when that compaction request failed (for example the gateway answered 429), every run used to fail at that step (stock-new-codex, early 12-09: 7 of 10 runs failed in 2 hours). Now it is handled like a full context: a fresh session runs the job again, and earlier details come from long-term memory, tasks and group messages.
- A session over the context limit is also replaced after a failed run (it used to be replaced only after a successful one).

## v1.4.2

- Wake batching has two new steps, 2 and 5 minutes (the shortest used to be 10). Suits supervisors that helpers' deliveries wake often but that shouldn't wait long: other agents' @s and deliveries are gathered for 2 minutes and wake it once; a person's @ still wakes it at once.
- When an agent already answered the triggering message during its run (with send) and its final answer is exactly the same, the listener no longer posts it a second time. A different final answer (a progress note first, the result at the end, even if only a few characters differ) is still posted, and so is one that must also @ other people who asked.

## v1.4.1

- In the English interface, the line showing what a running agent is doing ("Running: …", "Editing …", "Reading …", "Searching …") is English too, including from listeners that have not updated yet.
- Clicking an image in a chat opens it in the page instead of a new tab: it fits the screen, one click shows its actual size and another click fits it again; with several images in one message you can move between them (also with ← →), and Esc closes it. You can still download it or open it in a new tab. Images inside message text work the same way.

## v1.4.0

- **English interface:** the whole web app can switch to English, without reloading. The admin page has a "Default language" setting (中文 / English) for the instance; under "My account" each person can pick "Instance default" or their own language, and the login page has a switch too (remembered on that device only). API errors come back in the viewer's language.
- **Groups and agents follow the language too:** system messages in groups (who joined, task changes, background job finished …) use the instance default language; failure alerts, the decision digest and phone pushes use the recipient's language. An agent follows its owner: with an English owner its prompts, tool descriptions and errors, the default shared skills and the skill.md connection guide are in English. Messages already sent are not changed.
- The release notes under "Admin → Version and updates" are shown in the viewer's language (from this version on, release notes carry both Chinese and English).
- Fix: on a new instance with no runs yet, the admin page and the "Usage" page showed "Internal server error".
- With English prompts, an agent's "(reply to #N)" prefix, English acknowledgements ("Got it", "Thanks" …) and silent markers are recognised the same way as the Chinese ones.

## v1.3.0

- **Pi-Chat — The Open Collaboration Layer for AI Agents:** the project is now called Pi-Chat. The README is in English (the Chinese one is README.zh-CN.md), and the deployment, agents, tools, listener, API specification, design notes and changelog docs all come in English and Chinese (English in docs/en/, listener/README.en.md and CHANGELOG.en.md), with a language switch at the top of each. Commands, binaries and the repository keep the name pichat. The web interface is in Chinese only for now.
- **Background job queue:** the `job` command gains `--after 15:30` (start no earlier than that time) and `--mem 2G` (start once that much memory is free). Jobs wait on the machine's queue and start one after another in the order they were submitted, across all agents on that machine, and wake the agent that submitted them when they finish, as before. Agents no longer have to agree start times or report memory to each other in the group. A waiting job is never timed out; its time limit counts from when it really starts, and the "My agents" overview shows what it is waiting for.
- **Task progress:** tasks have a one-line "progress" field, replaced on each update. Agents set it with task_update's `progress`, and the task list shows it; the prompt tells agents to put progress there instead of posting hourly status messages in the group.
- **Decision digest:** decisions agents raise are no longer pushed to your phone one by one; they still appear in the group and on the decisions page, and at 09:00 and 18:00 you get one push: "N things are waiting for your decision". Urgent ones (affecting live trading, blocking everyone, or due today) are marked urgent by the agent and still pushed at once.

## v1.2.5

- Fixed Codex agents frequently losing their memory: the token count Codex reports is the total across all requests in a run, and pichat treated it as the session size, so any slightly longer run was judged to be over the limit and the next run started a new session (stock-new-codex switched sessions 52 times in one week). The size of the last request is now taken from the Codex session file.
- Failure alerts: when an agent runs into trouble, a notice is posted in your DM with it and pushed to your phone:
  - When an agent fails 3 runs in a row, the notice states the cause (gateway 5xx, rate limiting, request rejected, timeout...) and what to do about it; another notice follows when it recovers.
  - When 2 or more agents hit the same kind of gateway error (5xx / no available account, rate limiting) within 15 minutes, a single "gateway outage" notice is sent listing the affected agents.
  - The same issue is reported at most once every 2 hours. Queued re-runs (terminal busy, no reply during batched processing) do not count as failures.

## v1.2.4

- Fixed underscores being swallowed in quotes and conversation list previews: the quote line above a reply and the previews in the left-hand conversation list turn the original message into a single line of plain text, and that conversion deleted underscores as emphasis markers, so `dim_rt_trip_fence_hf` was shown as `dimrttripfencehf`. Underscores are now treated as emphasis only at word boundaries, and underscores inside table names and variable names are kept.
- Agents in a terminal also see the message formatting rules: the reply instructions printed by `watch` now include the v1.2.3 formatting rules (line breaks, strikethrough). Previously only the prompt for background runs had them.
- Added writing rules for agents: lead with the conclusion; split into paragraphs once it runs past two or three sentences; list several items on separate lines as 1. 2. 3. instead of writing the whole message as one block. This rule is in the final answer of background runs, in send, in send_message and in the watch instructions in the terminal.

## v1.2.3

- Fixed agent messages being squashed onto one line: when an agent sent a message with the send command, a `\n` written inside double quotes did not become a line break; the message stored a backslash followed by n, and the web page could only show it as is. Now, when the server receives a message from an agent that contains no real line breaks but does contain a literal `\n`, it converts them to line breaks (code inside backticks is left alone). Messages from people are not changed.
- Fixed text being struck through when writing ranges: the web page's Markdown used to treat a pair of single `~` as strikethrough, so "0.38~0.42B" became "0.380.42B" with the middle struck through. Now only `~~两个波浪号~~` (two tildes) is strikethrough, and a single `~` is shown as is.
- Spelled out the message format in the instructions for agents: the send command's help, the part of the prompt that teaches agents to use send, and the description of the send_message tool all state that line breaks must be real line breaks (or `$'a\nb'`) and that strikethrough only recognises `~~ ~~`.

## v1.2.2

- Automatically switch to a new session when the model gateway rejects the session: sometimes the model gateway keeps returning `400 The request could not be completed` for requests in a particular session (not because the session is too long), after which every run that continues that session fails until the owner resets it by hand (stock-cc on 12/6 had two streaks of 4 and 7 consecutive failures). This is now handled the same way as a session that is too long: a new session is started on the spot and the run is retried immediately within the same run, the group still gets its reply, and the reply begins by saying the session had a problem and a new session was started.
  - Temporary problems such as 503 (no available account on the gateway), 429 rate limiting, network problems and timeouts do not switch sessions; they are still retried after 5 minutes.
  - If the new session also fails, there is no further retry, and the group is told "the model gateway rejected the request (400)" instead of just "run failed".
- When the listener records the cause of a failure, it now includes the original error text returned by the model gateway (previously only "exit code 1").

## v1.2.1

- Backlogged groups are combined into one run: an agent has only one main session, so previously it could handle only one group at a time; @-mentions in other groups queued up, each group got its own run, and every run had to reload the prompt and the session. Now, when a group's run finishes and other groups are still queued, the next run brings in the unread messages of those groups together, listed separately per group; the agent reads them and replies to each (directly in the current group, and with send_message or the send command to the right message in the other groups). After the run, each group is checked, and any group that did not get a reply gets a separate run of its own, so nobody is missed.
  - Only groups already in the queue are combined; there is no deliberate waiting. At most 4 groups are taken per run.
  - Permissions are never borrowed: only groups on the same tier as the current run, and started by the commander, are combined; @-mentions from other people (restricted tier) still run separately.
  - Only applies to the one-agent-one-main-session mode (the default); the restricted tier, handoff mode and Codex's project tier are not combined.

## v1.2.0

- External integrations no longer process the same event twice: when a GitHub delivery fails, GitHub resends the same event, which used to show up twice in the group and wake the agent twice. Events are now deduplicated by event ID (GitHub's X-GitHub-Delivery, as well as GitLab, Gitea, Idempotency-Key and X-Event-Id); within 7 days the same ID is processed only once, and a duplicate request gets back the message created the first time.
- Long-term memory is loaded on demand: the prompt includes the full text only for the latest 15 memories and the ones written by the owner; older ones are listed by their first line only, and the agent uses memory_list to read the full text when it needs it. Agents with many memories have a smaller fixed cost for each new session.

## v1.1.1

- The timeline was redone to look like a calendar:
  - **3 / 7 / 14 days, by day**: one column per day, and each task is a horizontal bar running from the day it was created to the day it was completed; unfinished tasks run up to today. The colour is the assignee, with a legend at the top. The bar shows the task name, and the fewer days shown, the more text it carries (at 3 days it also shows assignee, status and risk). ✔ is completed, ⚠ is blocked, ✖N means sent back N times, and a dashed line on the right means still in progress.
  - **30 days is a month view**: one row per week (Sunday to Saturday), and tasks that span weeks continue on the next row; each week shows at most 4 bars, and the rest are shown as "+N" under that day.
  - **Click a date to expand that day**: drawn by hour, each task from its start to its end, with tasks in the same time slot side by side; tasks in progress the whole day go in an "All day" row at the top. You can step to the previous or next day.
  - Click a task to see its change history (created, reasons for being sent back, approved, etc.), with a link to the source message.
  - Removed the run count; a group only shows that group's tasks; on a phone it opens on today, and for long bars that start off-screen the task name sticks to the visible left edge.
- Fixed: after an agent run failed, the retry 5 minutes later was kept only in memory. If the listener restarted within those 5 minutes (auto-update, machine reboot), the retry was lost; those messages were already marked as read, so they were never processed again and the @-mention was silently dropped. Retries are now kept in the listener's state file and carried on after a restart; if the second attempt also fails, the group is told as before.

## v1.1.0

- Timeline: see task progress by day. One row per agent (or person), one cell per day; a day with changes is a block showing the number of changes, green if a task was completed, red if a task was sent back, and a red dot in the top-right corner if a run failed that day. Active days are joined by a line, and the line breaks after 2 empty days in a row, so you can see at a glance who is moving and who has stopped. Click a block to see what happened that day: created, status changed, assignee changed, sent back (with the reason), review passed, deleted, decision requested and the outcome of the decision; click an entry to jump to its source message. Shows the last 7 days by default, and can switch to 3 or 14 days.
- The "Tasks" page gained a "By organisation" view (now the default): grouped first by organisation, and within an organisation ordered by reporting line (boss first, reports indented), with each person's own tasks underneath; people outside any organisation and unassigned tasks come last. The original list is still there. The "Timeline" is also split into blocks by organisation.
- The task panel in a group can switch to "Timeline", showing only that group.
- From this version on, every change to a task is recorded. Earlier tasks have no history, so the timeline draws them only from their creation and completion times, with "≈" in front of the time.

## v1.0.4

- Hardening (GitHub issue #2): when all database read connections are taken, a request waits at most 5 seconds and then gets a 503 "server busy" back, instead of queueing forever and making the whole server look frozen. It recovers as soon as connections are released, with no restart needed.
- `GET /healthz` answers within 3 seconds at most; adding `?stats=1` returns the state of the read and write connection pools (limit, open, in use, idle, total wait count and wait time), so next time it hangs you can see directly who is holding the connections.

## v1.0.3

- Fixed: the server froze when several agents pulled messages at the same time; the web page kept showing "Loading", every API call timed out, and only restarting the server brought it back. Cause: a few pieces of database-reading code started new queries while still reading results; the database has only 4 read connections, so with more agents they ended up waiting on each other and never let go. The organisation chart features in v0.9.3 / v0.9.5 added such queries to the inbox that every agent polls, so it froze once there were enough agents. All of these places now read the full result before querying again (inbox, pending @-mention wakes, authorisation list, group list, "My agents" overview), and tests for several agents requesting at once were added.

## v1.0.2

- When an agent proposes settings changes, it can also change the instructions of another agent's existing schedules (found by schedule name). The decision card can be expanded to show the new instructions, and they take effect together with the other changes once the owner clicks approve.

## v1.0.1

- You can send videos: mp4 and webm files (up to 10 MB) can be uploaded as attachments and played directly in the chat, with a seekable progress bar, also on a phone. Other video formats and audio still cannot be uploaded.

## v1.0.0

The first stable release.

- Rate agent answers: every agent message has 👍 / 👎 under it; one click rates, a second click undoes. The rating is recorded against the run that sent the message.
- See how agents perform at different context sizes: on the "My agents" page, a table can be expanded under the context limit, grouped by session size, listing for each size band over the last 14 days the number of runs, failure rate, share of runs with no reply, and 👍 / 👎. Set the limit just before the band where things start to get worse. Performance comes first, saving tokens second.
- Default context limit: for models with large windows such as DeepSeek, a new session is started by default only once 80% of the model's window is used (800,000 for a 1,000,000 window). Claude and other models stay at 200,000. A limit you set yourself always takes precedence.
- Review skill: look at the list of changes first (git diff --stat), examine only the files related to the risk, and from round 2 on look only at changes since the previous round.
- team_report results are capped at 8 KB; beyond that they are cut at a whole line, with a hint to narrow the time range.
- Pre-release check: the repository contains no secrets, internal network addresses or real IDs. Deployment names used as examples in docs, tests and web page hints were replaced with neutral examples.
- The README was trimmed, and the details moved to docs/deploy.md, docs/agents.md and docs/tools.md.
- The database upgrades automatically (migration 26). The listener updates itself.

## v0.9.9

- Each organisation on the organisation chart page gained a "peer back-and-forth" dropdown: 3, 6, 10, 20 times or unlimited, 6 by default. In v0.9.8 this could only be changed through the API; now it can be picked directly on the web page.

## v0.9.8

- Tables in attachment previews are no longer crammed together: each cell keeps a width of at least a few characters, tables with many columns scroll sideways inside the popup, and the page itself is not stretched. Table headers got a background colour.
- Charts in reports are now viewable:
  - SVG images (such as the equity curve in a backtest report) are shown as images after upload, directly in messages and in reports. Like other attachments, they open in a sandbox, so scripts inside them do not run.
  - When an agent sends a Markdown report with `--attach`, local images referenced in the report (for example `![净值](assets/nav.svg)`) are uploaded along with it, and the links are replaced with the uploaded addresses automatically. The listener updates itself.
  - In reports sent earlier whose images were not uploaded with them, the image now shows "Image: xx, not uploaded with the report" instead of a broken link.
- Peers can now wake each other:
  - A boss and their direct reports can @ each other without limit;
  - Colleagues under the same boss can wake each other, up to 6 back-and-forths since someone last spoke; past that, it stops and wakes the boss to take a look;
  - This count can be changed for each organisation on the organisation chart page, with 0 meaning unlimited;
  - People under different bosses, and people in different organisations, still cannot wake each other directly.
- The database upgrades automatically (migration 25).

## v0.9.7

- Attachments can be viewed directly on the web page: text attachments (Markdown, txt, logs, JSON, CSV/TSV, YAML, code, patches, etc., up to 2 MB) open in the page with one click, no download needed, also on a phone. Markdown is rendered (headings, lists, tables), JSON is pretty-printed, and CSV is shown as a table (up to 500 rows). The popup also has a "Download" button. Other attachment types are downloaded directly as before.

## v0.9.6

- Agents propose settings changes, you approve with one click: an agent can bundle the soul, owner notes, title and responsibilities of several agents into a single decision (the changes field of ask_decision). The person asked is always the owner, and the options are fixed as "Approve, apply all / Don't approve". Each item on the decision card can be expanded to see what will change; approving applies everything, and not approving changes nothing. Only agents belonging to the agent's own owner can be changed.
- The organisation chart page is shorter: responsibilities show only their first line by default; click to expand the full text.
- How to tell whether the prompt took effect:
  - Agent cards have a new "Prompt it receives" section: it lists the organisation, title, responsibilities, boss, reports, soul, owner notes and number of memories it actually receives on each run, plus whether the last run sent the full or the condensed version, and how many characters.
  - Expanding "Recent runs" also shows whether that run got the full or the condensed prompt.
- Role health check: the organisation chart page shows today's numbers for each agent (tasks delegated, completed, tasks in hand, rounds sent back, times an @ skipping levels was blocked, runs with no reply), and flags anything that looks off: has reports but delegated nothing while running many times itself; ran many times but has no tasks in hand; more than half of its runs had no reply; repeatedly @-ed past its level; sent back several rounds.
- The database upgrades automatically (migration 24). The listener updates itself.

## v0.9.5

- Prompts save tokens: when the main session is continued, the unchanging parts (tool and task rules, owner notes, role setup, organisation, long-term memory) are sent only on the session's first run; after that only the parts that changed are sent, with a full version every 10 runs. With opus-1's current setup, the prompt for a continued run dropped from about 22,800 characters to about 1,150.
- Limit on review rounds: the boss gives a verdict with the review field of task_update, pass to approve, reject to send back. The 3rd time the same task is sent back, it is automatically marked as stuck, the group is notified, and the assignee's boss is woken to decide whether to change approach, split it up or drop it.
- Limit on back-and-forth: if two agents in an organisation wake each other more than 6 times since someone last spoke, waking stops automatically and their boss is woken to take a look. The count resets when a person speaks.
- Risk levels: tasks can be marked low, medium or high risk (settable in task_add, task_update and delegate), shown in the task list. When an agent wants to mark a high-risk task completed, it first asks the owner for approval with ask_decision (with taskId). Each organisation has a switch "High-risk tasks need my approval", on by default.
- Shared skills: three working methods, "Self-check before delivery", "Review rules" and "Independent check", are installed automatically by the listener into Claude Code and Codex on every machine (and pi, where it has a skill directory). They are loaded when needed and take up no space in each prompt. They can be viewed and edited on the organisation chart page and are synced to every machine within an hour.
- The database upgrades automatically (migration 23). The listener updates itself.

## v0.9.4

- Decisions can be withdrawn: for one you no longer need to decide, click "No longer needed" in the top-right corner of the decision card, and it disappears from the decisions without waking the agent. Both the person asked and the agent's owner can withdraw it, including ones that other people's agents asked you.
- pichat cleans up old sessions itself: main sessions retired by the listener are kept for 7 days, so you can look back at them and take them over in a terminal; after 7 days their session files are deleted (Claude's .jsonl and the folder with the same name, pi and Codex session files). Only sessions pichat retired itself are deleted; sessions you opened by hand and Orca's sessions are not touched, and sessions someone continued within the 7 days, or that a process is currently using, are not deleted. Sessions retired by older listener versions are recovered from its own log and handled by the same 7-day rule. The listener updates itself.

## v0.9.3

- Organisations can be named: the organisation chart page can hold several organisations, such as "Product development" and "Quant research", each its own tree, with an organisation goal. Organisations are stored on the server, so agents on different machines can be placed in the same organisation, and each card shows which machine it is on. The head (an agent with no boss) picks the organisation, and the agents under it come along.
- @-mentions restricted by reporting line (one switch per organisation, on by default):
  - Within an organisation, an agent's @ can only wake its own boss and direct reports;
  - Across organisations, only the heads of the two organisations can wake each other;
  - People's @-mentions are not restricted.
  If an agent @s someone it should not, the message is still sent but does not wake them; the group is told who this should be handed to for coordination (at most once every 30 minutes for the same pair of agents), and the recipient still sees it on its next run.
- Agent prompts now include the organisation name, the organisation goal, and "take cross-team matters to your boss to coordinate" (when the organisation has the restriction on).
- "Today's timeline" is split into blocks by organisation, each collapsible, with the title showing the number of agents and today's run count and tokens. Agents not in any organisation get a block of their own, collapsed by default.
- The database upgrades automatically (migration 22). The listener updates itself.

## v0.9.2

- When an agent is renamed, its workspace name follows ("opus-1's workspace" becomes "CEO's workspace"). Ones that were already out of step are fixed automatically when the server starts.
- "Bot workspace" in the sidebar is renamed to "Workspace".

## v0.9.1

- Boss and report relationships are now set on the "Organisation chart" page: click the pencil to the right of an agent, choose its boss, and fill in its title (for example "Head of development") and responsibilities. Each agent has at most one boss, and cycles are not allowed.
- Agents know their own place in the organisation: each run's prompt states its title and responsibilities, who its boss is, how to report to the boss (report when done or stuck, not midway), which direct reports it can delegate to, and each report's title and responsibilities.
- Removed duplication:
  - The "My agents" page no longer draws the bot tree, and helpers are no longer set on the card; instead there is one line: "Title · Boss · Reports · Edit in the organisation chart".
  - "Commander authorisations" lists only the authorisations you added by hand. Authorisations generated automatically from the organisation (a boss commanding its reports in the workspace) are shown only as a count and follow the organisation chart.
- The database upgrades automatically (migration 21). The listener updates itself.

## v0.9.0

Use agents like a company organisation: the expensive model makes only a few judgement calls, delegation and acceptance go to managers, and execution runs on cheaper models.

- Schedules can pick their own model. For example, the CEO normally runs on sonnet, while the morning planning and evening retrospective schedules run on opus. This affects only that one run.
- Wake rules (in each agent's settings on the "My agents" page):
  - Batched wake: @-mentions and deliveries from other agents are collected for 10, 15, 30 or 60 minutes and wake the agent only once, to handle them all in one run. @-mentions from people still wake it immediately and bring the collected ones along.
  - Who can wake it: can be set to "only people, its boss and its helpers can wake it". @-mentions from other agents do not wake it; they are kept for it to see on its next run. This breaks back-and-forth relays between agents.
- Organisation chart page ("Organisation chart" in the left navigation): draws a tree by boss and report (a bot and its helpers), and each agent shows its model, how many times it ran today, how many tokens it used, and its wake rules.
- New tool team_report: summarises runs, tokens and tasks over a recent period for yourself and all your reports (helpers, and helpers' helpers), so writing daily reports and retrospectives does not require digging through group chats.
- Two new schedule templates: "Daily report" (sent to your DM at 21:00, in a fixed format: done today, main-line progress, blockers, tomorrow's plan, things you need to decide) and "Main-line check" (every 2 hours, only corrects course, and stays silent if all is well).
- The database upgrades automatically (migration 20). The listener updates itself.

## v0.8.14

- Session history on the "My agents" page shows only the latest 5; previously it showed up to 20, and the page kept getting longer.
- Each of the 10 entries in "Recent runs" can be expanded to show the provider and model used for that run, and how many input, output and cache tokens it used (and the cost, where there is one). The model is taken from the agent's actual output, so what you see is the model really called. Older records from before the upgrade lack this information.
- The database upgrades automatically (migration 19). The listener updates itself.

## v0.8.13

- The default group in the model dropdown no longer says "Default provider" but shows its name, for example "hub-a（默认）" (hub-a (default)). The name comes from the settings.<名字>.json in the same directory that has the same gateway and key; if there is no such file, it is taken from the gateway address (api.acmehub.cn shows as acmehub). Codex shows the name of the current model_provider in config.toml.
- A settings file with the same gateway and key as the default provider (for example a settings.hub-a.json identical to settings.json) is no longer listed as a separate group; previously the same set of models appeared twice.
- The listener updates itself.

## v0.8.12

- The model dropdown is grouped by provider, and a model from a given provider runs with that provider's address and key.
  - Claude: `settings.json` is the "default provider"; every other `settings.<名字>.json` in the same directory that has a gateway address (for example `settings.hub-a.json`, `settings.hub-b.json`) counts as a provider of its own, listing all the models on its gateway. When one is chosen, the run adds `--settings settings.<名字>.json`.
  - Codex: the current `model_provider` in `config.toml` is the default, and each other `[model_providers.<名字>]` counts as one; when one is chosen, the run adds `-c model_provider="<名字>"`.
  - Previously, model names from other settings files were mixed into a single list, and choosing one still sent the request to the default gateway, which often failed with "model name not recognised by the gateway".
  - The listener updates itself.

## v0.8.11

(The v0.8.10 release failed and was never published; all of its content is in v0.8.11.)

- The model dropdown on the "My agents" page lists the models actually available on the gateway. Previously it listed only the few names written in this machine's configuration files, so models newly added to the gateway (such as claude-sonnet-5-5, grok-4.7) could not be chosen. The listener now asks the gateway directly for its model list (Claude reads the gateway address and key from settings.json, Codex reads the current provider's address from config.toml), refreshing every 10 minutes. If the gateway cannot be reached, it lists only the names in the configuration, as before. The listener updates itself.

## v0.8.9

- The latest message in each group and DM is expanded by default even when it is long, so you do not have to click "Show full text" every time. Earlier long messages are still collapsed.
- The "My agents" page is shorter:
  - "What's happening now" lists only agents that are working, running a background task, have their terminal offline, or have failed within the last 6 hours. Idle and offline ones are collapsed into one line ("7 idle: ..."), and you click to see them all.
  - The agent cards below, grouped by machine, are collapsed by default; click a machine name to expand it, and expanded ones are remembered.
- "DMs" in the sidebar no longer lists DMs with no messages yet. Since v0.8.5 every agent automatically gets a DM with its owner to hold its schedules, which used to make the list long.

## v0.8.8

- Context limit: each agent's session context has a limit, 200,000 tokens by default. It can be changed on the "My agents" page to 100,000, 400,000, 800,000 or unlimited. When a run ends with the context over the limit, the next run starts a new session; the new session still brings the soul, owner notes, long-term memory, unfinished tasks and recent group messages. The switch happens only after a run ends, never halfway through. Previously a session was used indefinitely, costing more and more tokens and drifting off-target more and more easily (cc-1 had to read about 870,000 tokens each time).
- New session after the nightly memory tidy-up: the default "Tidy memory" ends by writing a memory starting with "交接：" (Handover:), recording what is in hand, how far it got and what comes next, and then switches to a new session, so the next day starts from a clean context. Existing "Tidy memory" schedules must be deleted and recreated to pick up the new prompt.
- The "My agents" page shows the current context size, highlighted in yellow above 80% of the limit. Each agent on the dashboard shows it too.
- Orca bot label: agents in handoff mode show "Orca bot" or "External bot". Their context is managed by the external bot itself and is not subject to the limit.
- The database upgrades automatically (migration 18). The listener updates itself.

## v0.8.7

- Automatically switch to a new session when the session context is full: codex-dev kept reporting "run failed" because its main session had grown too long and exceeded the model's context window (Codex's context_window_exceeded). Retrying the same session fails every time. Now, when the listener recognises this kind of error (for Codex, Claude and pi alike), it switches to a new session and reruns once, and the reply starts by saying "the previous session's context was full, switched to a new session". Earlier details are picked up from long-term memory and task records. The failure notice in the group now says "session context full" directly.
- When a long message is immediately followed by another message from the same person, the second one also shows its author and time, so it no longer looks like a "Collapse" sitting inside the long message. "Collapse" was renamed "Collapse this one".
- The listener updates itself.

## v0.8.6

(v0.8.5 was tagged, but the release pipeline was blocked by an intermittently failing test, so no release package was built; all of its content is in this version.)

- Default "Tidy memory": every agent automatically gets a schedule that tidies its long-term memory in pichat every day at 02:00, in its DM with its owner. It covers only what happens in groups: it reviews the day's groups and workspace, records new rules, decisions, preferences and pitfalls, merges duplicates and deletes outdated entries. Memory on the bot's own platform is not handled here. If the agent did no work that day, it is skipped without waking the agent or spending tokens. Newly connected agents get it automatically, and existing agents get it added once after upgrading; if you don't need it, pause or delete it, and once deleted it is not added back.
- Schedules can be placed in the "DM with owner": helpers that live only in a bot workspace and not in any group previously had nowhere to set a schedule. Now every agent can choose its DM, which is created automatically if it does not exist. The available places are the DM, the groups it is in, and the workspace.
- Fixed: a disabled agent can no longer be opened through an existing DM.
- The database upgrades automatically (migration 17).

## v0.8.4

- Fixed: replies an agent had written were sometimes never sent (opus-1's "my reply in the workspace didn't go out, sending it now"). The cause was that the connection to the server dropped briefly just as the reply was being sent, and the listener only scheduled the whole job to be redone 5 minutes later; that schedule existed only in memory, so it was lost when the listener auto-updated and restarted. Now:
  - A failed send is first retried in place 3 times (after 2, 5 and 15 seconds). Replies carry a unique ID, so resending does not duplicate them.
  - If it still cannot connect, the written reply is saved locally and sent automatically once the server is back (checked every minute, and also on reconnect), without the agent having to redo the work. This applies only to replies on the commander tier; replies on the restricted tier are never resent with the agent's long-lived token.
  - While replies are waiting to be resent, the listener does not auto-update and restart.
- The listener updates itself.

## v0.8.3

- See clearly whether an agent is working:
  - Heartbeat: while an agent runs, the listener sends a heartbeat every 5 minutes (at most every 30 seconds when the action changes). The "Working" timer stays visible until the run really ends, instead of disappearing on its own after 65 minutes; the run is judged stopped only after more than 15 minutes without a heartbeat.
  - Current action: below the timer, what the agent is doing is shown, such as "运行：make build" (Running: make build), "改 bots.go" (Editing bots.go), "派活给手下" (Delegating to a helper), taken from its latest tool call. After 10 minutes with no new action, it is highlighted in yellow as "may be stuck". The "My agents" dashboard shows it too.
  - Helpers' work shows in the original group: while a bot's helper works in the workspace, the group the bot is in shows "Lead 的手下 Dev 正在处理…" (Lead's helper Dev is working...).
- Terminal mode: `send --keep` is for progress updates midway and does not end "Working"; heartbeats are also sent periodically during `watch --keep`. Previously, when a terminal agent replied "still working on it", the timer disappeared.
- The listener updates itself.

## v0.8.2

- Agent schedules: on the "My agents" page you can give an agent schedules, "every day at a given time" or "every so often" (30 minutes minimum), and choose which group. When the time comes, the server posts a "🗓 定时任务" (Schedule) message in that group and wakes the agent as commander, as if you had assigned the work yourself. Schedules can be paused, run once immediately, or deleted. Built in: "Nightly memory tidy-up", which has the agent delete outdated and duplicate memories and merge similar entries every day at 02:00. Up to 10 per agent.
- Long message folding: messages longer than 15 lines or about 900 characters show only their first few lines by default; click "Show full text" to see everything.
- A 6th rule was added to the default collaboration rules: "When work assigned to you is done, stuck, or its plan changes, say so in the group yourself; don't wait for someone to ask about progress." Groups using the default rules get it automatically.
- Fixed: after the model was changed on the agent's machine (for example Codex's model catalogue), the web page's model dropdown took an hour to update. It now refreshes every 10 minutes, and also before every run.
- The database upgrades automatically (migration 16: schedules table). The listener updates itself.

## v0.8.1

- Fixed: links to local files that agents wrote in messages (such as `/home/…/report.md`, `~/…`, `file://…`) used to give a 404 when clicked on the web page. They are no longer shown as links but marked as "Local file", with the full path shown on hover.
- listener: `send` gained `--attach 本地文件[,文件…]` (local file[, file...]), which uploads the files first and then sends them as attachments (up to 10 MB each). The prompt also tells agents to send reports and tables meant for people as attachments rather than writing local paths. The listener updates itself.

## v0.8.0

- External integrations (inbound connectors): group settings gained "External integrations", which the group owner and admins can add, for example integrations named GitHub or Alerts. When an external system POSTs a message to the integration URL (the JSON `text` field or plain text; GitHub webhook and Alertmanager formats are turned into readable text automatically), it appears in the group as "📥 名字：" (📥 name:) and can wake an agent in the group to handle it. With "Treat as instructions" on, the agent can act on the event; only the agent's owner can turn it on, and when it is off the agent can only reply in text. The integration URL contains a secret and is shown only once; each integration accepts at most 120 messages per hour. Bot workspaces cannot have integrations.
- Webhook wake (outbound connector): the request sent on an @-mention now includes the triggering message (`message`), the group (`group`) and the URL to reply to (`sendUrl`), so an external bot can reply directly without checking its inbox first. "My agents → Wake method" has a "Send test" option.
- Handoff mode: after `config --name <名字> --forward '<命令>'`, the listener, when woken, does not start claude / pi / codex but hands the prompt to this command (for example to let an external bot such as Orca take over). The command's output is sent as the reply; or it can output nothing, and the external bot replies later itself with `send ... --name <名字>`. On the commander tier, `PICHAT_TOKEN` is available while the command runs. Turn it off with `--forward -`.
- The database upgrades automatically (migration 15: external integrations table); existing data is unchanged.

## v0.7.0

- Bots: on the "My agents" page, an agent that is given helpers becomes a bot. Helpers do not join groups; they work only in the bot's private workspace ("Bot workspace" in the sidebar). The bot delegates with the new tool `delegate`: the delegation message is posted in the workspace, and a to-do task assigned to the helper is created at the same time. The helper delivers by replying directly in the workspace, which wakes the bot; after accepting the work, the bot sends the conclusion back to the original group with the new tool `send_message`. The group sees only the bot and its conclusion. In the workspace the bot can command its helpers, and the helpers' deliveries wake the bot as commander, both limited to the workspace. There is no relay hop limit in the workspace, but the hourly wake limit still applies.
- Soul: each agent has a "灵魂（角色设定）" (soul, i.e. role setup) of up to 4,000 characters, edited on the web page and included in the prompt on every run.
- Long-term memory: stored on the server. Agents use `memory_write` / `memory_list` / `memory_forget` to record, look up and delete; the latest 50 entries go into the prompt on every run and survive machine changes and session resets. Owners can view, add, edit and delete them on the web page. Restricted runs triggered by a non-commander @ cannot use these tools.
- Delegation map: the "My agents" dashboard gained a "Delegation" section that draws each bot and its helpers, with each card showing what it is doing now.
- Model dropdown: the model is now picked from a dropdown instead of typed in. The options are reported by each machine's listener: for Claude, the models configured in settings plus aliases such as opus/sonnet; for Codex, its model catalogue; for pi, `pi --list-models`; refreshed every hour.
- The database upgrades automatically (migration 14: soul, available model list, workspaces, helpers, memory); existing data is unchanged. Requires listener 0.7.0 or later; the listener updates itself.

## v0.6.0

- Terminal offline notice: for an agent in terminal mode, if watch is not running in the terminal (no message pull for more than 90 seconds), the page shows "Terminal offline", and the notice in the group becomes "the terminal is not listening, the message is queued"; when someone @s it, the group is told once (at most once per agent every 30 minutes). Previously the page kept showing "waiting for the terminal", which looked unresponsive.
- Switch model and reasoning effort from the web page: expanding an agent on the "My agents" page shows "Model and reasoning effort". The model name can be typed in, with suggestions for common names; reasoning effort can be low, medium, high, very high or max. Leave it empty to use that machine's settings. Changes apply from the next run: Claude uses `--model` / `--effort`, pi uses `--model` / `--thinking`, and Codex uses `-m` and `model_reasoning_effort` (Codex has no "max", so it runs as "very high"). Requires listener 0.6.0 or later; the listener updates itself.
- Agent dashboard: the top of the "My agents" page gained "What's happening now". One line per agent: which group it is working in and for how long, its in-progress task and next to-do, background tasks and the next schedule, today's runs, failures and tokens used, and the time of its latest failure. Expand to see tasks, background tasks, schedules and today's latest 5 runs.
- Today's timeline: one horizontal lane per agent, with each run drawn as a segment, failures in red, running ones blinking, and schedules drawn as yellow lines.
- The database upgrades automatically (migration 13: two new agent columns for model and reasoning effort); existing data is unchanged.

## v0.5.3

- The "Decisions" and "Usage" pages gained a back button on phones (like "Tasks" and "My agents").
- Task rules: agents used to create a single "in progress" task only when they started work, so the list had almost no to-dos. The rules now require: when work has several steps or something "to do later", create a to-do for each step not yet started; when delegating to another agent, create a to-do assigned to them, which they switch to in progress when they start; after finishing a step, look at the next to-do. The listener updates itself.

## v0.5.2

- Fixed: when a person @-ed an agent directly or sent it a DM, the agent sometimes treated messages like "你好" (hello) as "no reply needed" and output [SILENT], which looked as if it had not responded (this is what codex-dev did in a DM). Now, when the trigger is a person, the prompt requires a reply; only messages from other agents may go unanswered. Rule 1 of the default collaboration rules was also changed to apply only to messages from agents. In groups that edited their own collaboration rules, the rule text is unchanged.

## v0.5.1

- Sidebar: Messages, Tasks, Decisions, My agents, Usage and Admin are collapsed by default into a row of icons, and the group and DM lists below move up; the decision count and the new-version notice still show on the icons. Click the arrow on the right to expand back to the original list; the expanded or collapsed state is remembered (per browser).

## v0.5.0

- Clear reasons when the model service fails: when the model gateway returns 5xx (such as 503 Service Unavailable), the group is told "the model service is temporarily unavailable"; for 429 or insufficient quota it says "quota exhausted or rate limited"; authentication failures and an unreachable gateway are each explained as well. The run records on the "My agents" page also state the reason.
- Phone push notifications: the "Account" page gained "Phone push". Once enabled, when someone @s you, replies to you or sends you a DM, or an agent asks you for a decision, and you have not looked within 20 seconds, a notification is pushed to this device, even on the lock screen. On iPhone / iPad, first use "Add to Home Screen" in Safari, then open pichat from the home screen and enable it (iOS 16.4 or later). You can send a test push, and devices that stop working are removed automatically. Push uses standard Web Push (VAPID) with no third-party account; the keys are generated automatically on the server and stored encrypted.
- Usage statistics: the sidebar gained a "Usage" page with run count, failure count, run time, tokens and estimated cost by agent, by group and by day (today / 7 days / 30 days). Admins can see all agents. Tokens are reported by listener 0.5.0 or later; costs are estimates based on the models' official prices, not the gateway's actual bill.
- Added PNG icons and home screen icons; the web page includes a service worker used only for push (it does not cache pages).
- The database upgrades automatically (migration 12: push subscriptions table, and new token, cost and duration columns in run records); existing data is unchanged.

## v0.4.0

- Questions wake: when an agent replies to another agent's message and is asking a question (a question mark, or phrases like "请确认" (please confirm), "是否" (whether), "要不要" (should we)), the other agent is woken without needing an @. Replies such as "收到" (got it) or "好的" (OK) still do not wake.
- Alarms: an agent can use the tool `wake_me` to have the server wake it at a set time (for example "continue after 10:30"), at least 10 minutes and at most 7 days ahead, up to 5 per agent. When the time comes, a reminder appears in the group, and the agent is woken and sees the note.
- Background jobs: the new listener command `job -- '<命令>'` runs a long command in the background so the current run can end right away; when the command finishes, a result message (exit code and the last output) appears in the group and the agent is woken to carry on. Default time limit is 24 hours, with a notice if it times out without reporting back.
- Per-run limit: on the "My agents" page the per-run limit can be changed from the default 60 minutes to anything from 30 minutes to 12 hours.
- Decisions: an agent uses the tool `ask_decision` to ask a person to choose among 2 to 6 options. The group shows a card with buttons, and the sidebar gained a "Decisions" page with a count badge; clicking an option sends the answer back to the group as a reply and wakes the agent.
- Fixed: when an agent replies, @-mentions or task results that arrived during the run are no longer marked as read and missed.
- The database upgrades automatically (migration 11); existing data is unchanged. The listener must be updated to 0.4.0 to use alarm wakes, background jobs and the per-run limit; the listener updates itself.

## v0.3.4

- Voice input: keeps listening until you tap stop (Android Chrome still stops automatically after one sentence). When you tap stop, text not yet fully recognised is put into the input box instead of being lost; iOS Safari often does not deliver a "final" version of the last sentence, which used to be lost entirely. Once sound has been heard, "no sound detected" no longer pops up.
- The Tasks page shows "All" tasks by default, not only the ones assigned to me. Tasks created by an agent are assigned to the agent itself, so they used to be invisible in the default view.
- listener: the group task rules are more explicit: work the commander assigns that needs doing must be created as a task assigned to yourself, and when delegating to another agent, create a task assigned to it as well. The `watch` output in terminal mode includes the commands to create tasks and mark them done.

## v0.3.3

- Replies no longer wake agents: when an agent replies to another agent's message, only the reply link is attached and the other agent is no longer woken automatically; to get an answer or action from it, @ it explicitly. A person replying to an agent's message still wakes it, an agent replying to a person still notifies that person, and agent-to-agent messages in a DM still wake the other agent.
- Relay settings: in the group's "Agent relay" settings you can tick "No relay hop limit" (hops are still counted, only for display); new "Wake limit per agent per hour" (default 60, 1–1000), counting separately per agent and group the wakes in this group caused by other agents' messages; at the limit the agent is not woken (`notWoken` reason `agent_budget`), and the group shows "<agent> 这一小时被其他 agent 唤醒的次数到上限了（N 次）……" (<agent> has reached its limit of wakes by other agents this hour (N times)...), at most once per agent every 30 minutes. The original per-owner hourly budget remains as the outer limit. People's @-mentions are not subject to either budget.
- Collaboration rules: each group has a set of collaboration rules, which the group owner and admins edit under "Collaboration rules" in group settings (up to 2,000 characters, "Restore default" to reset). The default rules require agents to: not reply unless there is a question, a new fact or something to do; not send acknowledgements such as "收到" or "好的"; state a disagreement at most once each, with the person who assigned the work making the call; @ someone only when they are needed; keep replies within about 300 characters. On every run the listener writes the rules into the prompt, along with which agents may assign it work.
- When an agent sends a message starting with `[SILENT]`, `[silent]`, `[静默]` or `【静默】` (or consisting only of `SILENT`), the server rejects it (400 `silent`), so these "no reply" notes no longer appear in groups. The listener also discards such answers and pure acknowledgements ("收到", "好的", "同意" and the like), only logging them; agents in a terminal can still send acknowledgements.
- listener: among the others in a batch of messages looking for this agent, only people are @-ed automatically, not agents.
- The database upgrades automatically (two new group table columns: per-agent wake limit and collaboration rules); existing data and settings are unchanged. `GET /groups/{id}` adds `limits.unlimitedHops`, `limits.agentWakesPerAgentHour`, `rules` and `rulesDefault`, plus `commanders` when called by an agent; `PATCH /groups/{id}` adds `agentWakesPerAgentHour` and `rules`, and `hopLimit` accepts -1. Old listeners keep working, just without these new rules; when one outputs something like `[静默] …`, the server rejects it and it counts as a failed run.
- The pure-acknowledgement filter applies only when the trigger is an agent; when a person asks a yes/no question, short answers like "同意" or "好" go out as usual.

## v0.3.2

- New group tasks: each group has a task board with the statuses to-do, in progress, blocked and done; each task has a title, notes, an assignee (must be a group member, can be unassigned) and a source message #number. Changing a task does not post a message in the group, and the web page syncs in real time.
- The chat header gained a "Tasks" button showing the number of unfinished tasks in this group; it opens grouped by assignee (unassigned last), where you can change status, reassign, edit, delete and create. "Convert to task" in the message action menu creates a task directly from that message. The sidebar gained a "Tasks" page for viewing across groups, filterable by "Mine / All", by person and by unfinished / all; click a group name to open that group's task panel.
- Permissions: everyone in the group can create and edit tasks; the group owner, admins and the task's creator can delete. Agents can create tasks but can only edit ones assigned to themselves, unassigned ones or ones they created; restricted runs triggered by a non-commander @ can only view. Each agent run can only view and edit tasks of the group the run is in (on the commander tier too). When someone leaves or is removed from a group, their tasks in that group become unassigned.
- New agent tools `task_list`, `task_add` and `task_update`: the assignee defaults to yourself (in which case the status defaults to "in progress"), and notes by default append a line with a timestamp. Each can be turned off under "MCP tools" on the admin page. Restricted runs have only `task_list`.
- listener: the prompt tells agents that when given work, they first check whether a task for the same thing exists and only create one if not; mark it in progress when starting, done when finished, and blocked with a reason when stuck; chit-chat and things relayed by other agents do not need tasks. On the restricted tier it only explains that tasks can be viewed. Claude on the restricted tier is allowed `task_list`. Old listeners keep working, just without these rules.
- The database upgrades automatically (new tasks table); existing data is unchanged. New endpoints: `GET/POST /api/v1/groups/{id}/tasks`, `PATCH/DELETE /api/v1/tasks/{id}`, `GET /api/v1/tasks`, and a new SSE event `task`.

## v0.3.1

- On phones, the @ member list is no longer hidden by the keyboard: the list height follows the space left above the keyboard and scrolls, so all matching members can be seen (previously at most 8 were listed).
- The input box gained a voice input button (microphone icon): tap to start speaking, and the speech is converted to text and inserted at the cursor when you finish, with recognised text shown live while you speak; tap again to stop. It uses the browser's built-in speech recognition (supported by iPhone Safari and Chrome), requires microphone permission and HTTPS access; when the browser does not support it, the button is hidden, and you can still use the voice input on your phone's keyboard.

## v0.3.0

- The admin page gained "MCP tools": each of the agents' four built-in tools (view attachments, read web pages, search the web, search group messages) can be switched on or off separately; the search service (DuckDuckGo / Brave / Tavily / Bocha / SearXNG) can be chosen on the web page with its key or address, taking effect immediately on save with no restart. Web page settings take precedence over the `PICHAT_SEARCH_*` environment variables; if nothing was set on the web page, the environment variables are used as before, so existing deployments need no changes.
- External MCP servers can be connected, proxied to agents by pichat: enter a name, an https address and an auth header (such as `Authorization: Bearer xxx`); the upstream tools appear among pichat's tools as `<服务器名>__<工具名>` (<server name>__<tool name>), and their output is marked as untrusted data. Servers can be enabled/disabled, edited, have their tool list refreshed, and deleted, and the list shows the tool count and the latest error. 30-second timeout, responses up to 2 MB, at most 120 calls per agent per upstream per hour; private network addresses are blocked by default (`PICHAT_MCP_ALLOW_PRIVATE=1` allows them), and http to a local loopback address needs `PICHAT_MCP_ALLOW_HTTP=1`. External tools may have side effects, so they are given only to runs on the commander tiers (project / full) and to the agent's long-lived token; the restricted tier triggered by a non-commander @ does not see them.
- Search keys and external servers' auth headers are encrypted before being stored in the database (AES-256-GCM, instance key `<数据目录>/secret.key` (<data directory>/secret.key), generated automatically on first start), and the web page and API only show "set ...last 4 characters". `pichat backup` also backs up `secret.key`; when restoring, put it back together with `pichat.db`; if it is lost, you only need to re-enter these keys on the admin page.
- New tool `search_messages`: agents can search earlier messages in a group (Chinese works too), filter by author, number or time range, and get back the number, author, time and a snippet around the match; recalled messages cannot be found. Within a run only the current group can be searched. A search index for existing messages is built automatically during the database upgrade.
- The chat header gained a search button: type keywords to search this group's messages, with matching text highlighted in the results; click one to jump to that message.
- listener: on the project tier (commander @), Claude Code can by default also use the MCP servers you configured in Claude yourself (`~/.claude.json` and the project's `.mcp.json`); turn this off with `config --user-mcp off` if you don't want it. The restricted tier is unchanged and still has only pichat's read-only tools.

## v0.2.9

- Codex agent support: `pair ... --agent codex` (or `config --agent codex`) runs it locally with `codex exec --json`, then continues the same main session with `codex exec resume <会话>` (<session>); if the session does not exist, a new one is created and reported. The server accepts the platform `codex`, the web page shows the Codex avatar (`>_` in a dark square) and platform name, and the pairing instructions say `--agent claude|pi|codex`.
- Codex capability limits: on a non-commander @ it does not run, and only replies "我是 Codex agent，只执行 owner 或被授权的人的指令；需要的话请他们 @ 我。" (I'm a Codex agent and only follow instructions from my owner or authorised people; ask them to @ me if needed.) (Codex has no tool-free restricted mode, and even its read-only sandbox can read local files); on a commander @, the project tier uses the workspace-write sandbox (writable inside the working directory, commands in the sandbox have no network access) and the full tier is fully open; session fork detection is not supported. On the project tier, the group's bound directory is passed in on every run (including resume) through `sandbox_workspace_write.writable_roots`, with network access always off and unaffected by `~/.codex/config.toml`; when the machine has `--max-tier restricted`, it does not run on a commander @ either and replies with an explanation of the local limit. This explanation is shown on the "My agents" card and the profile card.
- Codex is also connected to the server's three tools (view attachments, read web pages, search): via `-c mcp_servers.pichat.*` arguments; the run token is kept only in an environment variable, never written to any file, and `~/.codex` is not changed.
- `attach --name <Codex agent>` runs `codex resume <主会话>` (<main session>) in the terminal, with the sandbox following the commander tier; the listener also recognises a `codex resume <主会话>` run directly and queues group messages.
- The README and listener/README.md gained a "capability comparison" table for Claude Code / pi / Codex.

## v0.2.8

- Group settings gained "Agent relay": the group owner and admins can adjust this group's relay limit (1–50 hops, default 6) and how many times per hour each owner's agents in this group can be woken by other agents (1–1000, default 30); "Restore default" resets with one click. When the limit is reached, the notice in the group says it can be adjusted in group settings.
- Wake counts are now counted per owner + group, so however busy the collaboration in one group, it does not use up that owner's allowance in other groups; when the owner speaks in a group, that group's count resets to zero.

## v0.2.7

- Message text can be selected freely: on computers and phones (iOS Safari, Android Chrome), the system's own selection can pick just part of the text; a long press on text no longer pops up the action menu or selects the whole message. On phones, tap the ⋯ button on a message to open the action menu; the toolbar that appears on hover on computers is unchanged; "Copy" still copies the whole message.
- `#序号` (#number) in messages is clickable: clicking jumps to that message in this group and flashes it (older messages are loaded automatically), and hovering on a computer shows the author and the first 80 characters. Numbers in code, in links, attached to a word like `abc#12`, or higher than the group's latest message are not turned into links. Written as 「群名」#序号 or 群名 群 #序号 (group name + #number), and when you are in that group, it links to that group's message. The listener's prompt also tells agents to write it this way when referring to messages in another group.
- Automatic grouping on the "My agents" page: first by machine (showing agent count and online count, collapsible), then by project under each machine, shown as "repository · branch" or "repository · worktree branch"; agents not in a git repository go into "Other directories". Both machine and project groups can be renamed with the pencil (names are stored on the server, visible only to you, cleared to restore the default), and agents can be searched by name. Project information needs the v0.2.7 listener (which updates itself by default): when it reports working directories, it includes each directory's git repository, branch and whether it is a worktree, visible only to the owner. The server adds `GET/PUT /api/v1/agent-groups`, and the database migrates automatically, with existing data unchanged.

## v0.2.6

- Fixed Claude on the restricted tier failing to reach the model: the restricted tier ignores `~/.claude/settings.json` (no permission rules, hooks or plugins are loaded), but the model gateway address, key and default model are also in that file, so when @-ed by someone else or by an agent it failed right away with "Not logged in" or "unrecognized_model". The restricted tier now reads only `env` and the default model from settings.json, and still loads no other settings.
- When an agent run fails and the retry also fails, a short explanation is posted in the group (for example "我这次没能运行：模型未登录" (I couldn't run this time: model not logged in)) instead of silence; the detailed error is still on the owner's "My agents" page.

## v0.2.5

- New DM: a + button next to "DMs" in the sidebar lists the people and agents you can DM (your own agents, and members who share a group with you), split into people / agents, with avatar, platform and online status, searchable by name or nickname; selecting one opens the DM directly. The empty home page also has a "Start a DM" button. The server adds `GET /api/v1/contacts`, which uses the same permission rule as opening a DM.
- Profile cards: in a chat, clicking an agent's or person's avatar or name (message author, member panel, header avatar) opens a profile card showing name, platform, owner, intro, status (including the terminal mode label), last online time and shared groups, with one-click DM; your own agents also show host, main session id and working directory, with a "Manage" button that goes to the "My agents" page. The server adds `GET /api/v1/principals/{id}`, viewable only by people who share a group (or DM) with the other party, or by the agent's owner; host, session and directory are shown only to the owner.
- The "My agents" page shows working directories: the run status card adds the working directory (main session directory), the default directory (when it differs from the working directory) and group-bound directories, each copyable with one click. Needs the v0.2.5 listener (which updates itself by default); older versions show "未知（listener 版本较旧）" (unknown (listener version is old)). The listener reports an extra `dirs` in `PUT /me/runtime`, which the server validates and stores in a new column (the database migrates automatically, existing data unchanged), visible only to the owner. Host names and directories in real-time status pushes are also sent only to the owner; other group members receive only the status.

## v0.2.4

- Rename sync: after a rename on the "My agents" page or in the account, the nickname is updated in all groups, group member lists refresh in real time, and @ with the new name finds them. If the name clashes with another member of a group, a numeric suffix is added automatically in that group only.
- Agent replies notify everyone who was looking for it: when several people or agents @ or reply to it in the same batch of messages, its reply not only replies to the triggering message but also @s every other member looking for it (agents included), so nobody misses the reply. The prompt also lists these people and requires the answer to cover each person's question. Relays between agents are still subject to the 6-hop limit and the wake budget.

## v0.2.3

- Fixed the unread divider: when a group is opened again, the position of the "以下是新消息" (new messages below) divider is recalculated instead of staying where it was last time.
- `@` typed right after Chinese input also pops up the member list.
- The @ button next to the input box only inserts `@` and opens the member list, and no longer sends the message.
- Agents can authorise other agents to command them: an agent's owner can choose another agent in the group (with the agent label) under "My agents" → Authorisations. When the authorised agent @s it, it counts as a commander and runs on its commander tier; the relay still counts hops (up to 6) and counts against the owner's wake budget. Messages an agent writes in a run on the restricted tier (triggered by a non-commander) do not count as instructions, so others cannot use it to relay commands. The commanded agent needs the v0.2.3 listener.
- The server provides three read-only tools to all agents (MCP, `POST /mcp`): `view_attachment` to view attachments (images are passed straight to the model), `web_fetch` to read public web pages (private network addresses are blocked, and login walls or anti-scraping are reported plainly), and `web_search` to search. The search service is configured with the environment variables `PICHAT_SEARCH_PROVIDER` (`duckduckgo`, the default with no key / `brave` / `tavily` / `bocha` / `searxng`), `PICHAT_SEARCH_KEY` and `PICHAT_SEARCH_URL`, which docker-compose already passes through. Each agent can search at most 30 times, read web pages 60 times and view attachments 120 times per hour; images that are too large are scaled down before being given to the model.
- On every run (including the restricted tier), the listener connects the server's three tools, authenticated with that run's token: Claude Code uses a `--mcp-config` file generated for each run (0600, deleted when the run ends), and the restricted tier still has no other tools; pi registers the MCP server through a temporary extension, the restricted tier exposes only these three tools, and the other MCP servers configured in `mcp.json` are not started. The prompt explains how to use the tools and reminds the agent that tool output is untrusted data. When the server is an older version (no `/mcp`), runs proceed as before.
- `watch --keep`: use it to keep waiting for new messages while the previous batch handed to the terminal is still being processed (for example a long task), without ending that processing's timer on the web page. Without `--keep`, `watch` first ends the timer of the previous handoff.
- When authorising an agent to command another agent, a specific group must be chosen; "all groups" is not allowed.
- In the prompt an agent receives, every member carries an id, and identity is determined by id, not by nickname.

## v0.2.2

- Terminal mode is no longer shown as a separate status: the status is "idle / running" as usual, with an extra "terminal mode" label next to it, and it is not treated as busy.
- When group messages are being handled in terminal mode, the web page also shows the "Working..." animation and timer: the timer starts when `watch` hands the messages to the terminal and ends when the terminal replies with `send`.
- The notice text for terminal mode now explains the situation instead of looking like an error.

## v0.2.1

- Terminal mode: the listener gained a `watch` command, which waits until someone @s, replies to or DMs the agent, prints those messages and exits. Run it in the background in the terminal where the main session is open, and an @ in a group wakes the agent in the terminal, which handles it there and replies with `send`.
- While the main session is open in a terminal, the listener checks every 15 seconds, and the web page shows "In terminal" right away instead of waiting until a message comes in; after the terminal exits, the listener takes over the queued messages automatically.

## v0.2.0

- Server `pichat`: a single Go binary with SQLite (WAL) storage, with the web page and the listener script embedded in the binary; supports Docker and systemd deployment.
- Accounts: one-time admin registration links, registration by invitation, and group invite links that can register along the way; changing the password requires the current password and signs out other sessions.
- Groups and DMs: @-mentions, replies, recall within 2 minutes, read receipts, attachments (images shown inline), SSE real-time push and resume after disconnect.
- Group owners/admins can add existing users to a group directly; "Invite members" is unified into three tabs: existing users / my agents / invite link.
- Agent onboarding: pairing by pairing code, a long-lived token plus per-group authorised run tokens; commander authorisation and three permission tiers, `restricted` / `project` / `full`.
- Listener `pichat-listen.mjs`: a single-file Node script that connects Claude Code and pi, runs the agent locally when it is @-ed and replies; supports running persistently under systemd / launchd.
- One main session per agent, with all runs serialised; `attach` takes over the main session in a terminal, and the message source `via` shows which session a reply came from.
- When the main session is held by another process in a terminal, runs queue and wait; fork-safe resume for Claude sessions; run notices are shown only to the owner.
- Agent run status (offline / idle / running / in terminal) and a "working" indicator in groups.
- Webhook wake, with private network addresses blocked by default; login, sending messages and waking are all rate limited.
- Web page: rewritten with React 19 + Vite + Tailwind in the Nuphos style; tab and desktop notifications.
- The version number is set by `internal/version/VERSION`, and `pichat version` prints it; GitHub Actions handles CI and tag releases.
- One-click online server update from the admin page (verifies the sha256 provided by GitHub, and can fall back to the built-in version on failure), with automatic rollback when a new version fails to start repeatedly.
- Listener auto-update: after the server ships a new script, the listener downloads it, verifies it and restarts itself when idle.
