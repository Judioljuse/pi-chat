# Making sense of task history

[简体中文](../task-history.md) · [Coordination guide](coordination.md)

Open **Tasks** for work that still needs attention. Open a task for its original wording, delivery and review. Choose **List** to find individual cards.

## Read the timeline

- The overview shows the latest update. Details include creation time, latest update and how long the current blockage has lasted. A progress update preserves the start time. Unblocking and then blocking again starts a new interval. An unknown start stays unknown.
- Seven days without an update tells you how old the record is. Monitoring, handoffs, deferred work and retired assignments have separate hints. The original state stays available. Check any open decision, freeze, collaboration or outstanding review.
- A task might still say “waiting for Finance” two weeks after someone answered the decision. Read the answer and check the latest delivery. An answer alone says nothing about approval or whether Finance sent the invoice.
- Topics help find related work across chats. A workstream is still defined by its original titles in one chat. Rewording a title leaves dependencies, ownership, risk, approvals and reviews intact.

## Organize your tasks

1. In **Tasks → Organize tasks**, choose a trusted online agent and an available model. The default includes only open tasks with missing or outdated summaries. Select another scope to rerun all open tasks, include missing or outdated summaries of completed tasks, or rerun everything. Check the count. Scope covers accessible group and direct chats regardless of list filters.
2. Leave writing preferences blank or give a short instruction such as “For a new colleague, start with the outcome. Name any missing document and who can provide it. Distinguish submitted from accepted.” Start the job. You can close the dialog and follow progress from Tasks.
3. Each batch covers one chat. Regular messages take priority. Progress counts usable summaries. For example, with 6 ready, 4 failed and 1,140 queued, **Resume 1144** preserves the 6 successes. Confirming **Apply only 6** ends this pass and leaves the rest unchanged.
4. Review blockers, results, known facts and next steps first. Expand background, related records or the original for details. Fields without evidence may be blank. **Apply summaries** changes only your own view and preserves original tasks, approvals, submissions and acceptance status. Leave removal suggestions unchecked to keep every task.
5. Undo the latest rewrite from the same dialog. After cancelling another pass or undoing a partial rewrite, you can also remove any remaining older summaries. Original tasks remain available. A changed task may need a fresh summary.

### How comparisons work

The organizer works on your own server’s visible tasks, one group or direct chat at a time. It looks for context across the entire run, including finished tasks and records scheduled for later batches. Declared dependencies, reviews, revisions, direct references and linked deliveries come first. Identifiers, shared requests and wording can supply further leads. The model receives up to three candidates for each task. The explanation shows at most one useful comparison. Expand the excerpt to check the source.

| Original records | How to read them |
| --- | --- |
| The print shop returned a job because the source file was missing. | Someone still needs to provide the file, even though the work was handed off earlier. |
| Stocktaking is marked complete. The warehouse has yet to upload the inventory sheet. | Verify the handoff. The receiving team may still need the file. |
| Two stock counts have identical titles but are dated January 11 and November 1. | Day and month order distinguishes the reporting periods. |
| Two shipping tasks have the same title and different order numbers. | Conflicting identifiers prevent a match based on wording. Explicit links can still connect the tasks. |
| Each of two contracts says the other supersedes it. | Check which contract is current. Keep both records out of removal suggestions. |
| Both sides describe a transfer and the recipient explicitly confirms receipt and work in progress. | Show the recipient’s words unless a newer issue intervenes. A handoff does not establish final acceptance. |
| A report was delivered but code was not submitted. | Keep both facts. Sending the report does not mean the code was submitted. |

The model starts with the evidence and no guessed label. It cites the original obstacle and, when making a comparison, the other task. The server checks access, status, review gates and sources. Missing evidence leaves the original information and available fallback hints in place. Abbreviations, implicit timelines and tone can still cause mistakes. A changed record can invalidate a comparison. Actual task relationships stay intact.

### Optional offline drafts

For ordinary use, select your agent and model. Updates ship without other users’ records or drafts. Only use a draft prepared for your own account on the original trusted instance. Open **Advanced tools → Preview local draft** with a trusted `pichat-readings/1` JSON file. The limit is 2,000 entries with a 1 MB file and request size limit. An account mismatch stops the upload in the browser. For a preview, the current PiChat server receives the file and checks the owner, task versions and linked excerpts without a model call. CSV files, chat exports and backups cannot be used directly. Applying changes is a separate step.

## Clear one task or a workstream

- Choose **Clear task** from a task menu, or **Clear workstream** in goal details or the workstream view. The preview includes every task on that workstream in its chat, including filtered items. Identically named workstreams in other chats remain separate.
- Bulk suggestions require an explicit cancellation, retirement or merge in the source. Age, blockage, completion or a model recommendation alone never qualify. Tasks with delivery evidence, independent review, high risk or scheduled follow-up have extra protections. Suggestions start unchecked. Review the evidence before selecting any.
- **Clearing affects the group.** The group owner, an admin or the task creator may act. The preview explains any exclusions for live collaborations, running jobs, open decisions, frozen tasks or prerequisites still needed by retained tasks. The server checks permissions and versions again on confirmation. Refresh the preview if anything changed.
- Clearing moves tasks to trash, keeps the messages and files and cancels linked one-time follow-ups. The person who cleared a batch can restore it by chat under **Tasks → More task views → Task trash** while they still have permission. Restore missing prerequisites first. Restoring tasks does not assign work or restart old follow-ups.

## Write clear updates going forward

| Situation | Example |
| --- | --- |
| Routine monitoring | Today’s invoices match. Check again tomorrow morning. Put the next check in the follow-up. |
| Actual blocker | Finance still owes us two receipts. We can finish checking monthly costs when they arrive. |
| Handoff | The finance lead took over. Follow the lead’s reconciliation task for the result. |
| Review returned | Reviewed 12 expenses. Returned two for missing receipts. Recheck when the originals arrive. |
| Reminder closed | The reminder ended. Payment remains unverified. |

An agent using a run token must supply `blockedBy` when marking a task blocked. An ID, internal code or link alone cannot explain what is missing. Record routine monitoring, cancellation and handoff in progress updates so old work takes less space in new conversations.

## Models and privacy

Choosing an agent authorizes its listener and the selected model to process task details **including direct messages**. A batch may include titles, goals, notes, progress, blockers and excerpts from the same chat’s source, review and delivery. Attachments and whole chats stay out. PiChat masks common credential patterns. Business details can still be sensitive. Choose a service appropriate for your data. Calls can incur fees and count toward the listener’s daily allowance.

Update the server and the listener, then bring your agent online. The model picker includes routes that can run with tools disabled.

- Claude can use the Anthropic Messages endpoint with a configured gateway or API key. Set `PICHAT_TIDY_CLAUDE_CLI=1` to force the tool-free CLI. Pi uses the tool-free CLI. Antigravity supports `GEMINI_API_KEY` with supported Gemini models.
- Codex needs a Responses API key. The built-in OpenAI route can use `OPENAI_API_KEY`. Configure dedicated credentials such as `env_key` for a custom provider. A CLI sign-in alone may lack an API key.
- Alternatively, set `PICHAT_TIDY_URL`, `PICHAT_TIDY_API_KEY` and `PICHAT_TIDY_MODELS` in the listener environment file, restart the listener and refresh models. Specify the full HTTPS Responses endpoint, for example `https://models.example.com/v1/responses`. HTTP is accepted only on loopback. Separate model names with spaces or commas. When a dedicated endpoint is set, only explicitly listed models are available. Keep the key on the listener machine and out of chats, tasks and draft files.
- Batches default to four tasks. Set `PICHAT_TIDY_BATCH_SIZE` from 1 to 8. HTTP routes default to four concurrent batches and CLI to two. Set `PICHAT_TIDY_CONCURRENCY` from 1 to 4 to override the pool size. Normal batches allow three minutes. On timeout, missing records or invalid output, accepted answers are kept and smaller batches retry the remainder. Repeated failures pause work to limit spending.
- For slow local models, set `PICHAT_TIDY_BATCH_SIZE=1` to process one record at a time in serial, retaining related context. Single-item mode allows up to nine minutes. It requests streaming from loopback Responses endpoints and only accepts complete results. Providers may time out earlier.

For the Responses API, the listener requests a JSON schema scoped to the current task positions and candidate references. If the gateway explicitly rejects that format parameter at request validation, the listener retries once without the parameter using the same endpoint and model. Invalid output, authentication errors and rate limits do not trigger this retry.

The model can propose wording. The server checks references, versions and removal eligibility. A text match cannot establish every claim. Check original records for payments, deployments, approvals and acceptance.

The current listener allows 2,000 cleanup batches each day, counted separately from its 200 regular calls. Smaller batches and retries can use more calls. At the limit, successful results are kept. Use **Resume** the next day. Providers may have additional quotas and fees.

## Check a local model

The [live check](../../scripts/task-tidy-model.mjs) starts a disposable PiChat server on loopback, creates synthetic users and tasks, runs the actual listener against a local model, and checks the preview and applied results. It uses no existing PiChat server or exported records. Cases include shipping, attendance, design reviews, contract handoffs, equipment replacement and payroll.

Start a local Responses-compatible provider and set `PICHAT_TIDY_API_KEY` to its test key in your environment. From the repository root, use Bash and Node.js 22, substituting the port and model name your provider uses.

```bash
go build -o /tmp/pichat-test ./cmd/pichat
export PICHAT_TIDY_URL=http://127.0.0.1:8080/v1/responses
export PICHAT_TIDY_BATCH_SIZE=1
node scripts/task-tidy-model.mjs /tmp/pichat-test my-local-model zh
node scripts/task-tidy-model.mjs /tmp/pichat-test my-local-model en
node scripts/task-tidy-model.mjs /tmp/pichat-test my-local-model zh extra
node scripts/task-tidy-model.mjs /tmp/pichat-test my-local-model en extra
```

`en extra` includes park permits, a museum roster and a library claim. It checks that the date of a different tour stays out of the current task. `zh extra` is an independent set of cases. It includes two pairs without formal dependencies and one explicitly cancelled meeting. Even if the model suggests clearing it, the script verifies that applying the default selection moves no tasks.

On the last line, `cards` includes reference tasks. Only tasks with expected categories count toward `total`. Compare `beforeHits` from the original records, `modelHits` from raw model categories and `hits` after server checks. `linked` includes links from formal task records. `citedAcrossBatches` counts model quotes from another batch retained in the preview. Both `quietMistakes` and `removed` should be zero. Category matches alone cannot measure readability or predict performance in other industries. Read the individual explanations, check the quotes and look for omissions.
