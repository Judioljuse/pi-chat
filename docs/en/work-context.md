# Giving an assignment and checking the result

**English** · [简体中文](../work-context.md) · [Agents](agents.md) · [Swarm](swarm.md)

Upgrade both PiChat and its Listener to v1.24.0 or later. Give the lead an outcome in ordinary language. The team keeps its reporting lines, tools, permission limits and approval process.

## Try a read-only request

Send this to a lead with direct reports. Attach two sample spreadsheets.

> Tomorrow I need to decide which stores to restock. Compare the inventory sheet with the returns register. Separate saleable stock, items awaiting inspection and shortages. Give me a one-page recommendation and have another teammate check the totals independently. First tell me who is responsible and what is missing. Do not place orders or change stock. If a sheet is missing, identify it and leave the numbers open.

- For a status question or revision, the lead should check the existing card, its delivery and review comments.
- For a single piece of work the lead can delegate to one direct report. Parallel work or a separate check can call for a Swarm with subordinate managers splitting their own work.
- The model chooses a route based on the goal, existing work and available people. Pick `@Swarm` for an explicit planning request. The current permission tier, tool settings and Listener must support the requested action.
- Simple questions, plan-only requests and requests against delegation do not get extra attempts to open a plan.

**Assignment, acceptance, delivery, independent review and approval have separate records.** A message saying “I'll handle this” gives no evidence that a worker accepted it. Check progress under the original request or open Tasks. Ordinary assignments belong on task cards. Plans appear under Manage collaboration.

In a private chat the owner might see “1 task dispatched. No acceptance confirmed yet. Assigned to Inventory. Next, check who has accepted.” Ordinary assignment receipts sent back to a group report counts and omit the names and files from a private workspace.

## What reaches each person

| Role | What to check |
| --- | --- |
| Worker | Objective, scope, prohibited actions, input versions, gaps, expected evidence and reporting line |
| Supervisor | Acceptance, pending dependencies, existing jobs, delivery, reassignment or review needs |
| Independent reviewer | Current submission, actual author, acceptance criteria and the reviewer's own file receipts |

Downloads, verification and use of a file are separate actions. Swarm steps that require specific outputs retain their version checks. If an input belongs to a different workspace, the server can detect changes without disclosing its private identifiers or contents. Arrange an authorized copy in the current group if the original is needed.

Retrying an identical delegation in the same turn returns the existing record. If a requirement, reviewer, input or assignee changed, check the live card. Ordinary dispatch skips Swarm steps. A stale handoff cannot advance an assignment after its source was recalled or its upstream delivery changed. Completed cycles retain their own history.

## Who controls memory

Open **My agents → choose an agent → Long-term memory**. The controls work independently.

| Setting | Default | Effect |
| --- | --- | --- |
| Delegation and hand-off guidance | On | Offers route guidance and supplies task-specific context. Turning it off preserves authority, approval and version checks. |
| Recall relevant memories | On | Up to three eligible long-term entries, at most 600 characters of content in total. Turning it off preserves the records and stops recall and model queries. |
| Suggest lessons automatically | Off | Checks new direct requests and rejected reviews during the existing nightly tidy. Extraction adds no model call or separate timer. |

**Confirm older entries before using them.** Unscoped records are preserved for the owner. Open **Review and confirm**, then select their audience. Reserve **All authorized conversations for this agent** for personal preferences that apply everywhere. Choose a specific project group for its conventions.

- **Preferences** can specify how to report, for example “Start with whether I need to act, then provide evidence.”
- **Rules** can be scoped to a group and topic. For example, apply “Separate items awaiting inspection from saleable stock” to inventory work. Explicit sharing reaches only your other agents in this group. DMs cannot be shared.
- **Lessons** can remind a worker to check the report and attachments against the same version. Check the source, expiry, verified tasks and selections over the last 30 days. Selection counts measure use only.
- **Temporary handoffs** from the built-in tidy belong to the owner's DM and expire after 36 hours. A tidy resets the main session only after checking that turn's write receipt. Custom schedule prompts are preserved.

An agent can quote a current, explicit standing instruction from its owner verbatim and link the source. Questions, paraphrases and free-form suggestions need confirmation. Only you can change what you wrote or confirmed. When active conventions with the same explicit topic disagree, automatic recall omits the conflicting values. Edit the entry or remove the obsolete one. Expiry, a recalled source or leaving the group can retire an entry. Deletion can retain a source ID or checklist key to prevent re-creation, without retaining the deleted memory text.

## How a lesson qualifies

Opt-in extraction considers eligible records since activation within a rolling 30-day window. Skipped, paused or removed schedules do not launch a separate model call. Background preference drafts require confirmation. Only predefined checks can qualify for automatic recall.

For example, two rejections of one store's stock report count as one task. A second, distinct report with the same totals problem must also be corrected and independently accepted for the same worker in the same group. Only then can the totals check appear on related work. Withdrawal of evidence can move the reminder back to a candidate. Automatically extracted records expire after 90 days by default.

One-time directions and approvals belong to the live task. Memory grants no authority and cannot approve an action or prove completion. Common credentials and operational grants are filtered. Keep secrets out of chat and memory.

## Upgrade and troubleshooting

1. Back up the full data directory. Update the server, then verify the Listener on each machine. Older clients lack the full session isolation. A rollback to an older server requires the matching pre-upgrade database backup.
2. The default main session belongs to the owner's DM. Other groups, restricted requests, work and reviews use separate sessions. A changed identity, scope or task version can start a clean session. **Reset session** clears the Listener's resume records and keeps tasks, saved memories and local transcripts.
3. Check the group, topic, expiry, confirmation and conflicting conventions if a rule seems missing. An individual entry longer than 600 characters is available only by lookup. The recall budget covers automatic long-term memory content, excluding the current message, task brief and temporary handoff.
4. External forwarding skips this PiChat memory injection. The external service, CLI, local workspace and MCP tools retain their own controls and histories. Session separation cannot erase content already delivered to a model or stored locally.

## Local checks

```sh
go test ./...
node --test listener/*.test.mjs
go build -o ./bin/pichat ./cmd/pichat
node scripts/swarm-planning.mjs ./bin/pichat
node scripts/work-upgrade.mjs /path/to/pichat-1.23.0 ./bin/pichat
node scripts/web-memories.mjs ./bin/pichat /path/to/playwright/index.mjs /path/to/chromium
```

The optional local replay expects your own export with full JSON tables under `all/`. It uses a disposable database, rolls back its transaction and prints aggregates. Without the environment variable this test is skipped. Keep the archive outside the repository.

```sh
PICHAT_HISTORY_ARCHIVE=/path/to/export.tar.gz go test ./internal/server -run '^TestPrivateWorkReplay$' -count=1 -v
```
