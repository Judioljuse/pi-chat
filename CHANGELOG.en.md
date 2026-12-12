# Changelog

**English** · [简体中文](CHANGELOG.md)


## v1.6.2

- **An empty workspace is dissolved**: when an agent's last report leaves, its workspace is dissolved in the same transaction (chat records and tasks go with it); a later report gets a fresh one. At startup the server sweeps workspaces left with no reports by earlier versions, idempotently and logging each one. Both ways of changing the chart (editing a boss, adjusting the org page) go through the same code.
- **"Replace" on the org chart**: every agent with reports gets a Replace button. The dialog picks the successor and the options (whether the new lead joins the old lead's groups, whether the old lead's schedules move to it, and whether the old lead leaves the organisation or becomes the new lead's report). `POST /org/replace {from,to,joinGroups?,moveSchedules?,fromFate?}`, owner only: the new lead takes over the old lead's boss, organisation, title, duties and every report; the workspace changes hands (if the new lead already had one, the unfinished tasks and their history move over and the old one is dissolved); unfinished tasks assigned to the old lead go to the new lead; the new lead joins the old lead's groups by default; the schedules move over by default. Cycles, another owner's agents and more than 10 reports are refused, and a failure rolls the whole thing back.
- **People know about the change**: a notice goes to the workspace and the affected groups ("Org change: @new lead took over from @old lead …"). The new lead and the old lead each get a handoff note in their next prompt; the note is cleared only after a run that finishes successfully (a failure or a gateway retry keeps it), so it stays until a real run goes through.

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
