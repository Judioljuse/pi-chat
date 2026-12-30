# Swarm for multi-agent work

**English** · [简体中文](../swarm.md)

Use a Swarm when several agents can work independently and later steps depend on specific results. The lead sets priorities, answers the user, handles exceptions and summarises the outcome. Pi-Chat records the plan, checks dependencies and sends assignments. Computation stays on the machines running your listeners.

## Starting a run

1. Upgrade the server and all participating listeners to v1.18.0 or later. Check that the running processes loaded the new script. Existing pairings carry over. See the [listener guide](../../listener/README.en.md).
2. Configure a lead and direct reports in **My agents**. They need the same owner, the lead's workspace and current command grants. Add the lead to the group where you will request work. Reports can stay in the workspace.
3. Address one lead with a parallel goal or request for independent review, or choose **Swarm** from the composer’s `@` list or plus menu. Avoid mentioning other agents in the request.
4. If you already have a plan, go to **Tasks → … → Manage collaboration** and create a run yourself. Specify the lead, goal, workers, prerequisites, optional reviewers, outputs and check intervals. Eligible steps are dispatched as soon as you start.

Enable `swarm`, `delegate`, `task_update` and `send_message` in the admin tools settings. MCP lists `swarm` only for authorised commander runs above the restricted tier. Transferring files also requires `view_attachment`, local file tools and suitable project directories. Check both endpoints with test files first. Report missing tools or access as a blocker.

## Will the lead start a Swarm on its own?

You can give the lead an ordinary goal. In a DM, try “Run the backtest, cost analysis and data quality checks in parallel. Arrange an independent review of the critical results. Tell me who owns each piece first.” In a group, address the lead as usual so it receives your request.

| Entry | When to use it | How to check progress |
| --- | --- | --- |
| Ordinary request | Let the lead answer, delegate one task, continue existing work or start a Swarm | Check the task and its acceptance for individual work. For a Swarm, check **Tasks → … → Manage collaboration** and the first cards |
| Pick `@Swarm` and a lead | Ask explicitly for a Swarm, leaving planning to the lead | The lead should report dispatched and gated steps from tool receipts |
| Create a plan under Tasks | You know the team, assignments and dependencies | The server creates the plan and evaluates the first dispatch immediately |

With both components on v1.24.0 or later, a lead can choose how to route an ordinary request in the current turn without special keywords. One assignment creates a task. A Swarm appears only after a plan is submitted. For a clear collaboration request with only a promise and no recorded write, the Listener may prompt once more in the same session. Ordinary routing, simple questions, planning-only requests and instructions against delegation do not get this follow-up. Check the actual receipts as described in [delegation and memory](work-context.md).

### Finding out why a plan did not start

Starting with v1.16.0 owners can open **Tasks → … → Manage collaboration → Planning history**. It shows up to 30 recent decisions the viewer may see, with the lead, source message, trigger, tool connection, urgency and result. Open a message to check the instruction or follow a verified plan ID to see its steps. Only candidate requests recognised by updated listeners appear. Old messages are left alone.

| Result | What to check |
| --- | --- |
| Plan created | Look up the ID and cards. Check acceptance, progress and independent review separately |
| Handed to a direct manager | Check the manager’s workspace, listener and grants. Give the manager time to submit a plan before considering another assignment |
| Restricted, missing or disabled tools | Check the local permission ceiling, Listener access to MCP and the four tool switches in Admin, respectively |
| No eligible direct reports | Check workspace membership, reporting lines, current grants and account status |
| Inquiry, continuation or delegation limited | Check for a status request, a change of direction or instructions to discuss only |
| No receipt or other actions recorded | Verify existing cards and side effects first. Use the import option below for work already assigned |

“Reply before everything is finished” and “do not touch production” still allow planning. Production restrictions remain in force. An instruction to work alone, wait for approval or avoid delegation stops a new plan. Urgency alone does not create a plan. You can mark a new run urgent, and automatic planning also checks for time-sensitive instructions. Valid urgent handoffs, assignments, review, rework, continuation and child returns can bypass message batching. Availability, queues, capacity, approvals and budgets still apply.

### Following a task through the reporting line

A director may have just one manager who can assign a sales analyst and a cost analyst. The director sends the goal to the manager. The manager splits the checks, verifies the differences, and returns the result. Everyone keeps their workspace and existing authority.

- Starting with v1.18.0 a new agent-initiated top-level `start` with one step, an eligible manager and no separate reviewer defaults to team delegation. Set `team:true` on specific steps of larger plans or `team:false` for an individual assignment. In the manual form select the checkbox requiring delegation to direct reports. Existing runs and imported tasks stay unchanged. Child plans do not automatically fan out.
- The assigned manager checks `status`, the latest direction and required inputs. Submit `branch` with `id`, `revision`, `step`, `taskId`, `goal` and `steps`. For a queued task, `accept:true` in that manager’s authorised turn accepts and delegates in one transaction. Invalid input or staffing rolls both back. Neither the owner nor a superior can accept on the manager’s behalf. For an accepted task use the latest revision.
- A chat acknowledgement leaves the card unchanged. On eligible first pickups without evidence of writes the Listener can ask the manager for the missing plan once. A reported blocker calls for checking the authority, tools and original task. A scheduled check flags missing delegation. A cancelled or unfinished child plan prevents delivery.
- Overview separates notification delays, an unwoken manager, acceptance, missing delegation, child assignments and the manager’s final summary. Pending child assignments do not count as active workers. An owner with both workspace grants can inspect names and open the child plan. Upstream agents receive counts. The manager must still check skipped steps, evidence and acceptance conditions after the child plan finishes.
- For pre-upgrade work, check the original step, direct reports’ cards and deliveries before assigning anything. A manager can branch from an existing accepted step before delivery. Upgrading does not replay old requests.

### Handing work to a manager

Prefer `start` with one step for the direct manager. The manager accepts the task and uses `branch` in their workspace. A lead who first sends a single addressed assignment to a direct manager in the lead’s own workspace during an eligible planning turn can also initiate a verified handoff. This must precede dispatch or other substantive writes. Replies, forwards, attachments and broadcasts are excluded. The receiving manager needs eligible reports.

Use the **local handoff message number** as `sourceSeq` during the receiving turn. The server checks the original human request, both reporting lines, identities, command grants and current directions. It records the parent and child together, reusing the assignment without waking the manager again. Ordinary mentions, copied numbers and claims of authorisation grant no access. Recalls and changes of lead affect subsequent releases. Planning checks the current turn’s instruction within 24 hours. Existing runs continue under their own plan and live grants.

Claude Code, pi and Codex use MCP on supported turns. Antigravity CLI (`agy`) can use the [Listener coord command](../../listener/README.en.md#swarm) on authorised turns above the restricted tier, without a per-turn MCP configuration. If local command execution is unavailable, a lead can return a single structured proposal following the instructions in that turn. The Listener validates it and submits the same `start` call. A scoped manager turn can also submit a single `branch` proposal. The server binds the parent, step and revision. A possible side effect suppresses automatic resubmission. Keep the internal directive out of chat.

### Importing existing tasks

1. As the owner, open **Tasks → … → Manage collaboration → Import tasks**, choose one lead, enter the goal and select 1–32 ordinary cards in that lead’s workspace. Import is opt-in.
2. Include all completed prerequisites. Workers and reviewers must still be eligible direct reports. Frozen, archived or already linked cards, unresolved dependencies, incomplete review arrangements and missing delivery evidence for completed work prevent import. Refresh and check the selection if a card changed.
3. The same task IDs, owners, progress, blockers, deliveries and review requirements remain in place. Saving does not send assignments, wake workers or restart scripts. Subsequent checks, delivery, rework, review and approval follow Swarm rules. Selecting only completed work creates a historical run.

For cross-group work, `sourceGroupId` and `sourceSeq` on `task_add` or `delegate` identify the original message in the current turn. The card’s local assignment sequence stays separate. A human member of both groups can follow the link to the original message. Subsequent reads omit the link after recall or loss of membership. Missing sources on old cards are left unknown.

### Permanent teams and temporary assignments

- People, machines, default models and command grants stay in place. Each plan tracks one goal. Permanent members remain available for later runs. Temporary helpers last for a single piece of work.
- A lead assigns only to its own authorised direct reports. A research manager who has accepted an assignment can open a linked `branch` for their own team in their own workspace. Plans can extend up to six levels below the root. No new organisation or cross-level command grant is created.
- The parent receives counts, skipped items and status. The owner and assigned manager can open a child when authorised. At child completion the manager verifies and submits the parent deliverable. File checks, review and approval still apply. Withdrawal can invalidate the corresponding parent delivery and its consumers. A pause propagates down. Resuming the parent preserves a child’s separate manual pause.
- Where the local CLI supports sessions, the Listener separates coordination, progress reporting, execution and independent review. Rework returns to the original execution role. A replacement gets a new task. With agent-scoped sessions a verified role leaves room for one direct request from another chat. Requests in the same group, terminal attachment and updates can still cause queuing.

### Board messages, reminders and progress

1. Keep cross-team decisions and evidence in the main feed. Create up to 16 channels for focused work. Use 1–32 ASCII letters, digits, underscores or hyphens and start with a letter or digit. `main` and `all` are reserved. The owner and lead can audit all channels. Others see the main feed and new posts after joining their channels. Unsubscribing removes access. A new subscription starts at the new cursor. Archiving retains readable history.
2. Posts, broadcasts and inline `@names` are quiet by default. For action, select a step and recipient and turn on the reminder. Target the lead or the active worker or reviewer who has received the assignment. Both sides need access to the channel. Reference the original event number. The server checks the organisation, wake settings, batching, budget and exchange limits. The same directed reminder on a task has a 30-second cooldown and each recipient has a limit of 12 per hour per run. A reminder cannot grant authority, accept a task, reassign work or approve a decision.
3. Overview always includes a factual summary from the server. Optionally designate a separate progress coordinator. `narrator:"auto"` selects a PMO or progress coordinator only if exactly one eligible direct report is available outside this run's workers and reviewers. Use `"off"` to disable it. New activity schedules a batched notice with a 45-second delay, a five-minute scheduling interval and the recipient's batching window. Writing the brief uses a model. An outdated brief is marked and cannot advance tasks or replace evidence.
4. The server checks the entire run for stalls about 15 minutes after material progress, then about every five minutes. A scheduled check, a known running job or pending approval can explain the wait. One alert reaches the lead when all work appears stalled. New evidence clears the warning. A read receipt, an online agent or a busy CPU does not establish completion.


### When to use temporary helpers

Prefer existing team members. If a responsible worker has independent pieces that need additional capacity, split them after acceptance. For example, two helpers can check different boundary conditions. Give each a unique name for this run, scope, exclusions, checks and return format. A brief can contain 1,500 characters. Each batch has 1–8 pieces, up to 32 per run. An active job, open child plan or submitted delivery on the same step prevents a new split.

- The assigned worker's Listener claims pieces locally. Its ceiling is two simultaneous helpers, subject to available parallelism, all ancestor and host limits, daily limits and the worker's budget. Use a local Codex, Claude or pi CLI permitted to run at project level. Forwarding, restricted-only and unsupported configurations do not claim work. Offline pieces stay queued.
- Each piece starts in a separate directory and a fresh session. Use an empty directory by default or Git for code. Helpers receive no Pi-Chat account, chat token or approval rights. A result contains up to 4,000 characters and branch information. When all pieces settle the assignee is notified to check results and failures, integrate and submit on the original card.
- Heartbeats normally run every 15 seconds. Stopping requests an exit. The Listener attempts to abort after sustained loss of contact. A lease expires after about 90 seconds. Its slot stays reserved and late output is discarded. The original process can report exit, or the owner can confirm it on the host before releasing the slot. Never use release to probe whether a process is alive.
- Helpers run under the local OS account. Separate directories, removing Pi-Chat environment variables and disabling tool connections do not provide OS isolation. Use only trusted projects. Local checkouts, branches and logs remain available for verification.

### Working directories and context

| Setting | Starting point and use |
| --- | --- |
| `inherit` | Existing project directory for a permanent worker. Suitable for reads or a single writer |
| `empty` | Default for a temporary helper. A separate empty folder for standalone work |
| `worktree` | New branch and working tree from the bound repository's committed HEAD. Shares Git objects and repository configuration |
| `clone` | Separate local repository at the same committed revision. No hard links. The initial origin remote is removed |

Bind a Git repository root on the **executing host**. Check Git availability, committed history and disk space. Uncommitted edits, untracked files and files on other hosts are excluded. A helper starts from committed history in the assigned step's repository. Reviewers verify the delivered evidence. A failed checkout blocks execution without falling back to the shared directory.

Use `fork` for a snapshot of one declared prerequisite. A helper can also select its own step. This provides its title, version, progress, message number and up to 4,096 characters of the current valid delivery. It does not copy the main conversation, private reasoning or login credentials, or grant filesystem access. Across machines, deliver and verify attachments as before.

Find the `pichat/sw-…` branch in the member details or helper result. On the host, inspect `runs/sw-…/work` inside that Listener instance's directory. Check `git status`, `git diff`, commit IDs and tests before deciding how to integrate or synchronise. Pi-Chat does not automatically merge, push or delete these directories. Releasing a slot leaves the files in place.

### Models, budgets and machine pressure

Under Members, choose a model for this run, the alternatives the lead may select and a turn limit. Leaving the model blank keeps the usual configuration. Changes affect future runs of that role. The lead can only select a model preauthorised by the owner and currently reported by that member. Global settings stay intact. If choices are empty, check what the Listener has reported.

Each member can have a limit of 1–500 turns per plan. Zero removes this limit. A Listener role execution reservation and a helper start each count once. A retry with the same execution identity is counted once. A failed start can consume a slot. These counts cannot measure remaining provider quota, API requests, tokens or money. Daily and group wake limits still apply. A reported quota failure puts further calls for that member on hold. Save the policy again after provider recovery or choose an available authorised model. At the turn limit the owner must raise or remove it. A failed final report can resume on its own without repeating accepted work.

Child plans and helpers share ancestor ceilings. A successful sample for the same owner in the last 90 seconds can delay new work at 95% CPU or above, under 6% available memory or over 96% of the process limit. Scheduling reuses existing measurements and never enables monitoring. Without a sample the configured ceilings apply. Running work continues.

## Example research team

> Evaluate 63 factors. A should publish tier_a_core.npz and tier_b_ext.npz together with the cutoff date, fields, dimensions, sample coverage, missing value policy and code revision. E can evaluate costs in parallel. F prepares the audit harness and independently checks A's data boundaries and look-ahead bias. Only after A passes may B compare objectives, C examine interactions and D test multiple horizons. Keep holdout data out. Tell me who gets the first assignments and what I can verify next. Summarise reproducible results and limitations at the end.

| Event | What you should see |
| --- | --- |
| Start | A, E and F can run together within host, permission and budget limits. B, C and D have no task cards yet. |
| A reports 63 stored and 18 evaluated | A's self-report appears with a timestamp. With `checkMinutes: 8` the next check is about eight minutes away. The estimate refers to A's next delivery only. |
| One file arrives | The server rejects an incomplete batch. Send both in a single new message linked to the task. |
| A delivers both files | F finishes its current assignment before reviewing A's exact message, scope version and files. Assign someone else to audit a critical benchmark produced by F. |
| F passes A | Available slots open for B, C and D. Each downloads and verifies its own inputs and records use after consuming them. If C cannot access its directory, B and D can continue. |
| A's delivery is recalled | A and issued downstream results require revalidation, even previously accepted ones. Unissued consumers wait. E and F retain their independent work. |

## Reading the four views

- **Overview** shows stages, assignments awaiting acceptance, activity, the next check, recent acceptance and exceptions. Expand a step for the bound versions, receipts, background jobs, reviewer and controls. A task's `Swarm` link returns to this view.
- **Board** lists assignments, progress, jobs, submissions, reviews and alerts, newest first. Filter by member, step, type or text. Open the source message where available. Posts are quiet by default. A directed reminder can wake the authorised recipient for a step.
- **Members** separates the coordinator, assigned agents, agents standing by or blocked, and agents finished with this run. Online means connected. A workspace session, a self-report and an associated job provide different evidence. None measures machine CPU usage.
- **Graph** shows dependencies and mention replay separately. Solid lines indicate accepted prerequisites, dashed lines pending ones. Filter by current batch and inspect a node for direct consumers and receipts. Replay uses delivered mentions and board posts. Scrub, step, change speed, hide inactive members, expand broadcasts or jump to Live. A broadcast counts once regardless of how many edges are drawn. Load earlier records in pages.

SSE triggers refreshes. The page also refreshes on return to the foreground and checks every 15 seconds. Eligible owner questions while busy can receive a server snapshot without another model. A project group gets aggregate counts. The lead's workspace and the owner's DM can also show timestamped self-reports. See [coordinator guidance](coordination.md).

## Dispatch and acceptance

- A plan has up to 32 steps. `needs` references only earlier steps. Use `[]` for roots. `stage` defaults to 1 and ranges from 1 to 32. A later stage waits for all earlier work to finish or be explicitly skipped. Stages control timing. Declare actual data dependencies in `needs`. The original `dependsOn` on ordinary tasks remains informational.
- The run defaults to four parallel slots, adjustable from 1 to 10. The per-host default is two, capped by the total. Listeners report host names. Missing names are counted separately. Each person handles at most one assignment or review in this run at once. Changes affect future dispatch. Ancestor limits cover child work. Independent projects still share machine resources.
- The server stores tasks, input bindings and pending notifications in one transaction. Scheduled dispatch survives restarts. Repeating `start` for the same lead, source group and request sequence returns the existing run. Current grants, wake policy, organisation rules, budgets, batching, newer owner instructions and prerequisites can delay or block work.
- Dispatch, delivery of the notice, acceptance, verification, use, submission and review are distinct events. The default check interval is 30 minutes, configurable from 1 to 1440. Repeating identical progress does not push it back. A quiet wait consumes no extra model turn. A due check considers pending dispatch, queued jobs and existing alarms. One reminder goes to the step owner, then the lead is alerted if no new evidence arrives. Routine PMO checks skip Swarm cards.
- High risk requires a separate reviewer. If the organisation requires owner approval, Pi-Chat requests it once after submission through the existing decision flow. Only the owner's explicit approval on that card releases the independent review. Refusal, free text, cancellation or failure to create the request keeps the gate closed. Real-world operations retain their own approval requirements.
- A reviewer returning work specifies the defect and acceptance criteria. Rework needs a new message after the return notice. Three unsuccessful rounds stop the step and alert the lead. Without a reviewer the worker submits evidence and separately closes the task. The server verifies identity, versions and receipts. Workers and reviewers remain responsible for data quality, test coverage and conclusions.

## Redirection and recovery

To continue only with D, pause, check the inputs D still needs from A and F, skip B, C and any unneeded E work, verify existing processes and resume. Skipping drops unfinished explicit dependants too. Cancellation is final. Pausing suspends new releases and retires existing command notices.

**Check external processes separately.** The listener associates its `job` command with an eligible Swarm worker or reviewer run and records queue, start, exit or lost status. Queued commands recheck permission before starting. A running process keeps its slot during reassignment until exit or timeout. A timeout means that there is no report. The process could still be running. Check shell commands, remote queues and third-party jobs at the execution endpoint. Pause, cancel and reassignment do not kill them.

- Resend a notice to an unconfirmed worker or a waiting reviewer after checking connectivity, wake settings, available tools and budgets. The new notice keeps the same task identity and retires the previous one.
- Reassign a worker or replace a reviewer with another authorised report. The two roles must stay separate. The previous task leaves the live board and stays in history. The replacement requires fresh acceptance, evidence and review.
- Freeze to invalidate affected results. Unfreezing requires redispatch. The owner or lead chooses which invalidated consumers to rerun. To replace accepted results, freeze or recall the original, then resolve the affected steps. A new file with the same name cannot change a bound batch silently.

## MCP and HTTP

The example below is a `swarm` tool argument for an authorised coordinator. Replace `sourceSeq` with a direct human request or a server-verified manager handoff in the current group. Use real IDs or names resolvable in the workspace. B, C and D each verify both inputs. Put acceptance criteria and other requirements in `brief`.

```json
{
  "action": "start",
  "sourceSeq": 142,
  "narrator": "auto",
  "goal": "Optimise a multi-factor LightGBM stock selection model",
  "maxParallel": 4,
  "perHost": 2,
  "steps": [
    {"key":"A","title":"Evaluate factors and deliver panels","worker":"group-a-factors","needs":[],"reviewer":"group-f-auditor","outputs":["tier_a_core.npz","tier_b_ext.npz"],"brief":"Include sample boundaries, schema, checks and code revision","checkMinutes":8},
    {"key":"E","title":"Portfolio and cost evaluation","worker":"group-e-portfolio","needs":[]},
    {"key":"F","title":"Audit harness and baseline checks","worker":"group-f-auditor","needs":[]},
    {"key":"B","title":"Compare objectives","worker":"group-b-objectives","needs":["A"]},
    {"key":"C","title":"Validate interactions","worker":"group-c-interact","needs":["A"]},
    {"key":"D","title":"Test multiple horizons","worker":"group-d-horizons","needs":["A"]}
  ]
}
```

| Action | Arguments and effect |
| --- | --- |
| `status` | Supply `id` for steps, notices, files and 24 recent events. Filter by `channel` and page with `before` and an event ID. Omit `id` for the visible run list. |
| `post` | Send `id, text` and optional `channel, step, to`. Omit `to` for a broadcast. For a reminder supply `step, to, wake:true` together. |
| `pause / resume / cancel` | Send `id, revision`. Reread after a revision conflict before acting. |
| `limits` | Also supply `maxParallel, perHost`. |
| `skip / retry / reassign` | Supply `step` as well. Reassignment takes either `worker` or `reviewer`. |
| `branch` | `id, revision, step, taskId, goal, steps` starts a child in the accepting manager's workspace. Optional `maxParallel, perHost, narrator`. |
| `spawn` | `id, revision, step, taskId, pieces` where each piece has `{name,brief}`. Optional `workspace, fork`. |
| `release` | `id, revision, step, taskId, helper`. Use the queue entry ID. Only the owner may clear a lost lease after verifying exit. |
| `channel` | `id, revision, channel, op`. Choose `create` (optional topic in `text`), `subscribe` or `unsubscribe` (member ID in `to`), or `archive`. |
| `summary` | The designated PMO sends `id, through, text`. Use the latest observed `run.pulse` for `through`. Limit 1,600 characters. |
| `models / model` | Read choices and usage with `id`. Switch with `id, revision, worker, model`. Only owner HTTP requests can set the `allowed` array and `maxTurns`. |

These are separate requests. Substitute current IDs and revisions. The assigned manager can branch after accepting `A`. Another worker can split their accepted step `E`. Create the channel and subscribe members before sending reminders.

```json
{"action":"branch","id":"sw_example","revision":7,"step":"A","taskId":"task_a","goal":"Validate panel","steps":[{"key":"QA","title":"Check dates","worker":"dates","needs":[]},{"key":"QB","title":"Check missing values","worker":"coverage","needs":[]}]}
```

```json
{"action":"spawn","id":"sw_example","revision":9,"step":"E","taskId":"task_e","workspace":"worktree","fork":"E","pieces":[{"name":"fee","brief":"Check the fee calculation in fees.py. Return tests and commit."},{"name":"slip","brief":"Check only slippage.py. Return tests and commit."}]}
```

```json
{"action":"post","id":"sw_example","step":"E","to":"group-e-portfolio","channel":"cost","wake":true,"text":"Please verify the units in #128 before delivering."}
```

As a worker read `status` first. Match `inputs` to `files`. Call `download_file({fileId})` for each input, verify it, then `task_update({taskId,status:"doing"})`. Report new evidence via `task_update({taskId,progress,checkMinutes:8})`. Call `mark_file_used({fileId})` only after use. Deliver named outputs together with `send_file({taskId,paths,text})` or use `send_message` for a text result. Bind the new message sequence with `task_update({taskId,deliverySeq})`. Reviewers verify originals before submitting `task_update({taskId,scopeVersion,review:"pass",note})` or `review:"reject"`. See [project files and NPZ constraints](project-files.md).

Owners can import tasks with `POST /api/v1/swarms`. Supply the version and update timestamp from each current card. Submitting the same imported set again returns the existing run.

```json
{"action":"adopt","lead":"a_lead","goal":"Check current report","tasks":[{"id":"task_example","scopeVersion":2,"updatedAt":1800000000000}]}
```

Human sessions use `GET /api/v1/swarms`, `GET /api/v1/swarms/{id}?channel=main&before=<eventId>` and `POST /api/v1/swarms`. The list returns at most 100 runs. Detail pages contain 200 events each. For manual creation set `lead` and omit `sourceSeq`. Management requires access to that run. Participants can read and post during authorised runs in the workspace. Replay never executes events.
