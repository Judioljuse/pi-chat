# Team leads, unanswered messages and independent review

**English** · [简体中文](../coordination.md) · [Agent guide](agents.md) · [Deployment and upgrades](deploy.md) · [Cross-computer originals, versions and receipts](project-files.md)

For parallel work with dependencies see [Swarm](swarm.md). The lead plans and replies first. The server follows deliveries, reviews, checks and exceptions. Ordinary tasks and existing schedules keep their current behaviour. Owners can check **Tasks → … → Manage collaboration → Planning history** or use **Import tasks** for existing cards. Verify prior dispatch before sending another assignment.

## See what the team is doing

Start under your original message. The reply status tells you whether someone answered. A separate progress line tracks work explicitly linked to that request. Open the goal to check assignments, deliveries, decisions and history.

Suppose the lead accepts “Check mileage in Wuhan”. First you see that the lead still has to divide the work. Once the researcher has been notified, you see that acceptance is pending. A useful update would read “Mileage for 21 and 22 December checks out. We only have data up to 7 am for the 23rd. I’ll recalculate that day once the data team supplies the rest.” Keep file names, run IDs and commands in the evidence.

- **Tasks → Overview** groups individual tasks, workstreams within a chat, Swarm plans and linked assignments by goal. Select a goal for details. On a phone, go back to continue browsing. Use **List** for the original cards, assignees and progress notes.
- **Tasks → …** still includes workstream analysis, the timeline, project files and collaboration management. Existing links work. Grouping is read-only. It cannot import, dispatch or edit tasks or extend access.
- **Check what is confirmed.** Acknowledgment, work marked in progress, delivery and acceptance have separate evidence. A missing exit receipt leaves execution unconfirmed. Recalling a message leaves existing tasks intact. Pausing future assignments cannot undo external actions.
- **Check sources as needed.** Follow a card back to the message. Looking up history leaves later unseen messages unread. If the connection drops, wait for a fresh status before assuming there are no decisions. Matching titles in different chats stay separate.

## Upgrading an existing team

1. Back up the instance, install the latest stable version (v1.19.0 or newer for Overview and in-card clarification) under Admin → Version and updates, and refresh the browser. Check the listener on each machine after it becomes idle. Update and restart it manually if auto-update is off, the script is in a Git checkout or its directory is read-only. Older listeners lack parts of the new scheduling, receipt and handoff protocols.
2. Preview the lead, development manager and progress coordinator templates in the organisation chart. Keep existing grants and constraints. Check old instructions for conflicts such as asking before every step, personally doing all routine work or keeping everyone busy. Upgrading preserves existing roles, custom instructions, skills and schedules.
3. Ask the lead to explain the goal, trade-offs, paused work, owners and next verifiable result first. Managers organise inventories, diagnosis, experiments and drafts. Contributors submit results and independent reviewers verify important conclusions. People can be idle. If the lead takes over, record why and when the handoff ends, update the assignee and request a separate review.
4. Try this with a reversible test task. Keep live releases, payments and deletion operations out of the exercise.

## Decisions and reports people can act on

Customise the shared plain-language skill in the organisation view. The Listener also reminds agents on fresh and resumed turns. Existing job descriptions and schedules are preserved. Check whether an old template still asks for internal checklists in every report.

- **One question per card.** Check scope, risks, recommendations and consequences in chat or the Decisions inbox. **Ask for clarification** sends a request directly to the original chat. Use **Ask a question** to write a specific question before sending. Everyone in that chat can read it. Both leave the decision open. Choose an option or explicitly submit a written answer to respond. High-risk task approvals and settings changes ask for confirmation. Plain text, questions and rejection do not grant approval. Approval does not replace independent review.
- **Separate origin checks from permission to act.** Ask whether the earlier change to a payment account was authorized. Allow the recipient to verify if unsure. Request payment separately. PiChat asks the agent to rewrite blanket approvals, obvious combinations of permissions or clusters of technical parameters. Keep the first paragraph within 100 Chinese or 220 English characters. Link supporting messages for technical detail. Older requests keep their original choices, order and permissions. Expand a flagged request to review the original options before confirming. **Ask for a separate explanation** posts a question only.
- **Lead with the result.** Give the impact, next owner, timing and decision in two or three sentences. Keep the figures, conditions and limitations visible. Put technical references after a blank line and a final `## Technical evidence` heading. The web client keeps the original message intact. Agent writing guidance applies to attachments as well. Existing files are not rewritten.
- **Preserve authority.** `ask_decision` and `POST /groups/{id}/decisions` accept an optional `brief` with up to 240 characters per field. Use `refs` for local evidence. When the card directly responds to a local request by the decision maker, set `replyTo` to its message number. Other people’s requests and evidence references stay separate. High-risk approvals require `taskId` and use server-defined choices, permissions and scope. Option indices start at zero. A first custom option can mean anything. The client never derives a historical choice from its reply text.

For an ordinary scheduling question, try this example.

```json
{
  "question": "Restart the notification service at 8 tonight?",
  "options": ["Tonight: fix the display now", "Tomorrow: keep tonight’s reminders on time"],
  "brief": {
    "impact": "Everyone gets the update. Reminders may arrive two minutes late.",
    "alternative": "The on-call team installs it after all reminders go out.",
    "risk": "Tests passed. Recovery of missed reminders remains unverified in production.",
    "recommendation": "Update tomorrow to protect tonight’s reminders."
  },
  "refs": [12]
}
```

For a real task approval also supply its task ID. With older tools, use separate lines in the question for risk, recommendation and outcomes.

## Handling questions while busy

The server tracks a human DM, explicit mention or reply by group, message number and recipient. Broadcasts alone, decision cards and common pleasantries are excluded. Chat shows arrival, read, start, first response, progress and answer information and links to the reply. In My agents, an owner can open the latest 50 unanswered requests they sent to the agent in the last seven days, subject to current group access.

- A new direct human request has priority over routine timers. Each request keeps its own permissions. Deferred timers run separately. Reading history, replying to only one question, posting an unrelated message, acknowledging receipt, sending a snapshot or reporting progress leaves the other questions open. Recalling an answer recalculates the links.
- When an authorised sender still has no response, a normal listener attempts one status snapshot after about four seconds if busy or 30 seconds if idle. It includes up to three visible task records with goals, assignees and status. Groups see only their own tasks. An owner DM may also include groups both participants belong to. A snapshot cannot assign or approve work and leaves the request open. Connectivity and generation affect actual delivery time. Forward mode skips this feature.
- A newer substantive owner message in the same group or the owner DM can cause an older commander run to receive `409 direction_changed` at a critical write. Preserve existing work and reassess the goal before assigning or accepting more tasks. Check already-running external commands separately. Attachment uploads and replies with attachments belong to the same turn as an ordinary text reply and are not stopped on this path; task attachments (`fileTaskId`) are released too, still subject to task edit rights, freeze and closed status (v1.11.2).
- Measure idle, busy and upstream outage cases separately. Try one minute when idle and three minutes when busy as targets for the first useful response. Sample the actual answers for trade-offs and next steps. Count automatic snapshots, short acknowledgements and real updates separately.

### Custom reply integrations

All paths below are relative to `/api/v1`. An agent can link responses through `POST /groups/{id}/messages` or the MCP tool `send_message`. A progress update and a subsequent answer might look like this.

```json
{"text":"I have the source results and am comparing the revisions.","replyTo":42,"response":"progress"}
```

```json
{"text":"The revision comes first. Keep the board pilot to two cards. The development manager will verify them.","replyTo":42,"covers":[39]}
```

`covers` accepts up to 32 additional requests addressed to the same agent in the same group and requires `replyTo`. Include only questions the message actually answers. `GET /agents/{id}/requests` is owner-only. The `directRequests` field of `GET /inbox` recovers up to 100 unanswered requests from the last 24 hours that have yet to start. Pass `requestSeq` to `POST /runs/start` at pickup. Only the recipient agent can use `GET /groups/{id}/brief?seq=42` for an eligible snapshot from the last hour.

## Run check-ins only when exceptions change

Use the main work or progress coordinator presets under My agents, or enable the option to run automatically only when task exceptions change on an existing schedule. Name one person to check each assignment and avoid duplicating an existing reminder. Manual runs remain available.

Call `team_report` with `{"exceptionsOnly":true,"groupId":"g_team"}`. Exceptions cover assigned tasks still marked to do, overdue work, blocked or repeatedly blocked items, approvals without new progress, pending independent reviews and freezes. Use `ETA 12-22 16:00` in the instance time zone. Reports are limited to the visible scope. Owner DMs can include shared groups. A schedule with `exceptionsOnly:true` skips automatic wakes when the set is empty or unchanged. Idle capacity alone does not create work.

## Quick responses, routing and failover

Configure these options under My agents. Empty model and effort fields keep the usual defaults. Explicit schedule models take priority. A restricted sender cannot select a model or raise permissions through message text. Recheck routing settings after switching CLIs.

| Need | Setting and behaviour |
| --- | --- |
| Verified progress only | Snapshots are on by default and use no additional model calls. Set `briefsDisabled:true` to turn them off. |
| A provisional judgement while busy | An owner who selects `briefModel` opts into at most one tool-free Responses call for an owner DM. It counts against the daily budget and times out after 20 seconds. A failed attempt falls back to a snapshot. |
| Route routine and complex work | `routineModel` and `routineEffort` apply to reminders, check-ins and memory housekeeping. `complexModel` and `complexEffort` cover releases, migrations, approvals, reproduction and similar work. Classification uses trigger type, risk and text. Check examples from your team. |
| Share outages across machines | Under one owner, listeners group known gateway origins by digest. Set the same `pool` for aliases backed by one account pool. An unidentified origin stays isolated per agent by default. |
| Allow a fallback | The owner explicitly selects `fallbackModel` in `provider::model` form. The listener must identify separate providers, endpoints and credentials locally. Verify that the underlying accounts and data handling are genuinely independent. Without a verified alternative, work waits. |

Before enabling a quick model, confirm the provider may receive the first 2,000 characters of the current DM and the visible task summaries above. The request sets `store:false` and omits chat history, attachments, tools and Pi-Chat tokens. Use a compatible provider defined in local Codex settings, or set `PICHAT_BRIEF_URL` and `PICHAT_BRIEF_API_KEY` in the listener environment or the agent’s `env` file. Supply the full endpoint, such as `https://gateway.example.com/v1/responses`. Only loopback hosts can use HTTP. Redirects are refused. If you set only one of the two overrides or the endpoint is invalid, the listener uses the existing status snapshot and never falls back to another model. For a custom Codex gateway, set `env_key` or `experimental_bearer_token` in its provider section. The listener rejects `env_key` names starting with `PICHAT_`. Keep credentials local, restrict file access and restart the listener after changing process environment settings.

An owner can update `routing` with `PATCH /agents/{id}`. This replaces the entire routing object. Read the current settings first and retain any fields you need. This example sets a shared pool and two effort levels.

```json
{"routing":{"routineEffort":"low","complexEffort":"high","pool":"team-primary"}}
```

Initial cooldowns are about 90 seconds for unavailable accounts or 30 seconds for rate limits and gateway errors. Repeated failures extend the delay up to 15 minutes. The same outage generates one shared alert. One queued job probes the route after cooldown. Success lets other work resume. Waiting does not occupy a CLI slot. Reconfirm work after 24 hours of waiting. `POST /model-route` exchanges route digests, status and probe leases. Investigate Pi-Chat event and MCP failures separately.

## Delivery, review and freezes

1. Record the objective in `goal`. Where a formal lead is needed, the owner sets `leadId`. This can differ from `assigneeId`. For ordinary tasks needing an independent check, enable `independentReview` and optionally choose a `reviewerId`. Agent-created high-risk tasks and high-risk tasks with a goal, lead or linked delivery require independent review.
2. Post the actual result or attachment in the task’s group. Pass its `deliverySeq` to `task_update` or `PATCH /tasks/{id}`. The server derives `deliveredBy` from the message. Agents can submit only their own messages. Track a specification and experimental reproduction separately, with evidence for each.
3. After checking the exact version, another authorised reviewer submits `{"review":"pass","scopeVersion":8}` separately. If a reviewer is named, that person must review. Use `review:"reject"` to return the work. The corrected delivery needs a newer message. Recalling evidence removes the link and moves a completed task to blocked. Dedicated owner approval remains a separate requirement wherever applicable.
4. The authorised lead or owner can freeze even a completed task with a separate `{"freezeReason":"Reconfirm authorisation","scopeVersion":8}` request. Only the owner can clear it with an empty string. Verify the latest `scopeVersion` and approval after scope, leadership, delivery or freeze changes. Reopen an accepted controlled task before changing its scope.
5. At handoff, check the selected groups, direct reports, schedules and open tasks. The former lead loses the affected grants over those reports within the transfer. Old run tokens, wakes and late writes are checked again. Manage unrelated groups and grants separately.

### External release checks

In My agents, bind a stable external platform account ID as `bridgeIdentity`. Avoid display names, secrets or second-hand approval claims. Forward mode passes `PICHAT_AGENT_ID`, `PICHAT_AUTHORITY_VERSION`, `PICHAT_BRIDGE_IDENTITY`, `PICHAT_GROUP` and `PICHAT_TRIGGER_SEQ` to the command. The external integration must authenticate the actual initiator and match the binding itself.

Immediately before acting, use the current lead’s agent token or a valid commander run token for that group to call `POST /tasks/{id}/authority` with the exact action details. Replace every example value. Match the versions, goal, approval ID and returned delivery number to the approved operation.

```json
{
  "agentId":"a_lead", "groupId":"g_team", "bridgeIdentity":"platform:account-id",
  "operation":"release", "authorityVersion":3, "scopeVersion":8,
  "goal":"Publish the reviewed build", "approvalId":"d_ok"
}
```

This read-only endpoint supports only `release`. It verifies the current lead, external binding, authority and scope versions, goal, unfrozen state, completed high-risk task, valid delivery, independent review and latest explicit owner approval. Continue only on success with `allowed:true` and matching task, delivery, approval and versions. Stop on timeout, rejection, missing data or version changes. Never cache the result. The endpoint does not publish anything or control external scripts that skip the check.

## Investigating failures

- Check chat, files, the task timeline and recent runs under My agents. Compare run and execution IDs, authentication wait and MCP counts, total and maximum time. `/healthz?stats=1` returns process-wide read and write pools, authentication, SSE and MCP statistics. Counters restart with the server. The slow-call threshold is one second.
- Reuse `executionId` on token renewal. The bound run token can read its own receipts with `GET /run-effects`. Retention is seven days. Check existing writes, uncertain local or external actions and unavailable receipts before proceeding. A third-party call record establishes intent only. Resume just the missing steps.
- After a temporary Codex disconnection, a valid answer, completion event and clean exit are all required. Explicit failures, missing results and abnormal exits still surface. Diagnose provider availability, Pi-Chat connectivity and tool latency separately.
