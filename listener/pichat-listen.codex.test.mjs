// node --test listener/pichat-listen.codex.test.mjs
// A restricted Codex/agy trigger from an agent stays silent instead
// of posting the fixed "I'm a Codex agent" line. Real runs are driven against a stubbed server and
// a fake codex, the same way the run-switch test does it.
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'pccodex-'));
const bin = path.join(tmp, 'bin');
fs.mkdirSync(bin, { recursive: true });
const log = path.join(tmp, 'argv.log');

// Fake codex: records its argv, then behaves by env FAKE_CODEX_MODE:
//   provider - `exec resume` refuses with the real provider-mismatch error (code -32600); a fresh
//              session (no resume) answers normally
//   fail     - exit 1 with nothing on stderr (a failure that says nothing about the session)
//   silent   - exit 1 with nothing on stderr, the reason only on the JSON stream (item c)
//   model    - the gateway group does not serve the model, real 0.168 wording (item d)
//   ok       - a normal answer
fs.writeFileSync(path.join(bin, 'codex'), `#!/bin/sh
printf '%s\\n' "$0 $*" >> ${log}
cat > /dev/null
case "$FAKE_CODEX_MODE" in
  provider)
    if [ "$1" = exec ] && [ "$2" = resume ]; then
      echo 'Error: thread/resume: thread/resume failed: failed to load configuration: Cannot change this thread'\\''s model provider from \`OpenAI\` to \`tokenhub\` on resume. (code -32600)' >&2
      exit 1
    fi
    echo '{"type":"thread.started","thread_id":"44444444-4444-4444-8444-444444444444"}'
    echo '{"type":"item.completed","item":{"type":"agent_message","text":"[codex] fresh session"}}'
    echo '{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}'
    ;;
  fail)
    echo '{"type":"thread.started","thread_id":"99999999-9999-4999-8999-999999999999"}'
    exit 1
    ;;
  model)
    echo '{"type":"thread.started","thread_id":"88888888-8888-4888-8888-888888888888"}'
    echo '{"type":"turn.started"}'
    echo '{"type":"error","message":"Error running remote compact task: Model \\"gpt-6.3-astra\\" is not available for this group"}'
    echo '{"type":"turn.failed","error":{"message":"Error running remote compact task: Model \\"gpt-6.3-astra\\" is not available for this group"}}'
    echo '2026-12-12T02:35:31.000Z ERROR codex_core::session::turn: Failed to run pre-sampling compact: Model "gpt-6.3-astra" is not available for this group' >&2
    exit 1
    ;;
  silent)
    echo '{"type":"thread.started","thread_id":"55555555-5555-4555-8555-555555555555"}'
    echo '{"type":"turn.failed","error":{"message":"{\\"error\\":{\\"code\\":\\"server_error\\",\\"message\\":\\"The requested tool is not supported for this model.\\"}}"}}'
    exit 1
    ;;
  *)
    echo '{"type":"thread.started","thread_id":"33333333-3333-4333-8333-333333333333"}'
    echo '{"type":"item.completed","item":{"type":"agent_message","text":"[codex] hi"}}'
    echo '{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}'
    ;;
esac
`, { mode: 0o755 });
fs.writeFileSync(path.join(bin, 'agy'), `#!/bin/sh
cat > /dev/null
echo '{"event":"init","conversation_id":"cv-1","init":{"model":"fake-agy"}}'
echo '{"event":"result","conversation_id":"cv-1","status":"SUCCESS","result":{"conversation_id":"cv-1","response":"[agy] hi","status":"SUCCESS"}}'
`, { mode: 0o755 });

process.env.PICHAT_CLAUDE_BIN = path.join(bin, 'claude-not-installed');
process.env.PICHAT_CODEX_BIN = path.join(bin, 'codex');
process.env.PICHAT_AGY_BIN = path.join(bin, 'agy');
process.env.PICHAT_PI_BIN = path.join(bin, 'pi-not-installed');
// A failed run always schedules one retry 5 minutes later; those timers would hold the test process
// open. Timers created while this file runs must not keep the event loop alive.
const realSetTimeout = globalThis.setTimeout;
globalThis.setTimeout = (fn, ms, ...args) => {
  const t = realSetTimeout(fn, ms, ...args);
  t?.unref?.();
  return t;
};

const m = await import('./pichat-listen.mjs');
const { Listener, outputParser, codexResumeUnusable, CODEX_PROVIDER_MISMATCH, codexFailHint } = m;

// One listener on a stubbed server. author.kind / author.canCommandYou drive what the run is:
// a non-commander person, an agent that @'d it (commander by canCommandYou), or a commander person.
function makeListener(author, opts = {}) {
  const dir = opts.dir || path.join(tmp, `agent-${Math.random().toString(16).slice(2)}`);
  fs.mkdirSync(path.join(dir, 'runs'), { recursive: true });
  const cfg = { server: 'http://127.0.0.1:9', agentId: 'a_me', agent: opts.cli || 'codex', maxTier: opts.maxTier || 'full', dir: opts.proj || path.join(tmp, 'proj') };
  fs.writeFileSync(path.join(dir, 'config.json'), JSON.stringify(cfg));
  const runs = { replies: [], runs: [], details: [], sent: [] };
  const gid = opts.gid || 'g_1';
  const l = new Listener({ name: 'codex', dir, token: 'tok', config: JSON.parse(fs.readFileSync(path.join(dir, 'config.json'), 'utf8')) });
  l.gid = gid;
  l.log = () => {};
  l.mcpAvailable = async () => false;
  let seq = 0;
  l.call = async (method, p, body) => {
    if (method === 'POST' && p === '/run-tokens') return { token: 'run-tok', expiresAt: Date.now() + 3600e3, commander: true, tier: opts.tier || 'full' };
    if (method === 'GET' && /^\/groups\/g_[0-9a-z]+\/messages/.test(p) && !p.includes('after=')) {
      seq++;
      const trigger = { seq, kind: 'text', text: '@me hi', author: { ...author, id: author.id || 'x1' }, createdAt: Date.now(), new: true, mentions: ['a_me'] };
      if (opts.clarify) return { messages: [{ ...trigger, seq: 120, replyTo: 5,
        text: 'What are the risks?', meta: { type: 'clarification', decisionId: 'de_1' } }] };
      // opts.trailing: newer messages after the trigger that this run also read (another person's
      // line the agent is not addressed in, which must be marked handled too, like a real run).
      // opts.humanThenAgent: a person @'s it first (#1), then an agent (#2) — the newest aimed
      // message (the agent's) is the trigger, the person's must still be answered.
      const trailing = (opts.trailing || 0) > 0 ? [{ seq: seq + 1, kind: 'text', text: 'fyi', author: { id: 'u_other', kind: 'human' }, createdAt: Date.now(), new: true }] : [];
      if (trailing.length) seq += trailing.length;
      if (opts.humanThenAgent) {
        return { messages: [
          { seq: 1, kind: 'text', text: '@me please', author: { id: 'u_1', kind: 'human' }, createdAt: Date.now(), new: true, mentions: ['a_me'] },
          { seq: 2, kind: 'text', text: '@me from the agent', author: { id: 'a_other', kind: 'agent' }, createdAt: Date.now(), new: true, mentions: ['a_me'] },
        ] };
      }
      return { messages: [trigger, ...trailing] };
    }
    if (method === 'GET' && opts.clarify && p.endsWith('/messages?after=4&limit=1')) return { messages: [
      { seq: 5, decision: { id: 'de_1', seq: 5, status: 'open', groupId: gid, agent: { id: 'a_me' }, ...opts.clarify } },
    ] };
    if (method === 'GET' && /after=/.test(p)) return { messages: [] };
    if (method === 'GET' && p === `/groups/${gid}`) {
      const group = { id: 'g_1', kind: 'group', name: 'dev', members: [{ id: author.id, nick: 'who', kind: author.kind }, { id: 'a_me', nick: 'me', kind: 'agent' }] };
      // runJob keeps the group record it fetched (groups is a Map).
      l.groups.set(gid, { ...(l.groups.get(gid) || {}), group, running: false, doneSeq: (l.groups.get(gid)?.doneSeq) || 0 });
      return { group };
    }
    if (method === 'GET' && p === '/me') return { lang: 'zh', ownerId: 'u_o', runAgent: l.serverAgent || 'codex', memories: [] };
    if (method === 'POST' && p === `/groups/${gid}/messages`) { runs.replies.push(body.text); runs.sent.push(body); return { message: { seq: 100 + runs.replies.length } }; }
    if (method === 'POST' && p === '/runs') { runs.runs.push({ ok: body.ok, detail: body.detail }); runs.details.push(body.detail); return {}; }
    if (method === 'PUT' && p === '/me/runtime') return {};
    return {};
  };
  l.runs = runs;
  return l;
}

test('1. an agent-triggered restricted Codex run posts nothing and is reported as silent', async () => {
  // An agent @'d this agent. It carries command authority (canCommandYou), but it is not a person:
  // the fixed "I'm a Codex agent" line is for humans only.
  const l = makeListener({ id: 'a_other', kind: 'agent', canCommandYou: true }, { maxTier: 'restricted' });
  await l.runJob({ groupId: 'g_1' });
  assert.equal(l.runs.replies.length, 0, 'nothing was posted');
  const r = l.runs.runs.at(-1);
  assert.equal(r.ok, true);
  assert.match(r.detail, /agent 触发，未回复/);
  assert.equal(l.groups.get('g_1').doneSeq, 1, 'the trigger is marked handled');
  assert.ok(!fs.existsSync(log), 'Codex was never started');
});

test('1f. a person who @s first and an agent after it still get the fixed reply, on the person', async () => {
  // pickTrigger takes the newest aimed message, the agent's #2, so a
  // humanAsk of "the trigger is a person" would be false and settleCapped would swallow #1.
  const l = makeListener({ id: 'a_other', kind: 'agent', canCommandYou: true }, { maxTier: 'restricted', dir: path.join(tmp, 'agent-1f'), gid: 'g_1f', humanThenAgent: true });
  await l.runJob({ groupId: 'g_1f' });
  assert.equal(l.runs.replies.length, 1, 'the person is answered');
  assert.match(l.runs.replies[0], /我是 Codex agent，只执行 owner 或被授权的人的指令/);
  assert.equal(l.runs.sent[0].replyTo, 1, 'the reply answers the person\'s #1, not the agent\'s #2');
  assert.equal(l.groups.get('g_1f').doneSeq, 2, 'both messages are handled');
  const r = l.runs.runs.at(-1);
  assert.match(r.detail, /codex restricted 未运行/);
  assert.ok(!fs.existsSync(log), 'Codex was never started');
});

test('1e. a silent restricted run marks every message it read handled, not just the trigger', async () => {
  // The trigger is #1, another person's line #2 was read in the same batch; a real run advances
  // doneSeq past all of them. Marking only the trigger would read #2 again on the next wake.
  const l = makeListener({ id: 'a_other', kind: 'agent', canCommandYou: true }, { maxTier: 'restricted', dir: path.join(tmp, 'agent-1e'), gid: 'g_1e', trailing: 1 });
  await l.runJob({ groupId: 'g_1e' });
  assert.equal(l.runs.replies.length, 0);
  assert.equal(l.groups.get('g_1e').doneSeq, 2, 'both messages are handled');
});

test('1b. a person @-ing a restricted Codex agent still gets the fixed reply', async () => {
  const l = makeListener({ id: 'u_1', kind: 'human' }, { maxTier: 'restricted' });
  await l.runJob({ groupId: 'g_1' });
  assert.equal(l.runs.replies.length, 1);
  assert.match(l.runs.replies[0], /我是 Codex agent，只执行 owner 或被授权的人的指令/);
  assert.match(l.runs.runs.at(-1).detail, /codex restricted 未运行/);
  assert.equal(l.groups.get('g_1').doneSeq, 1);
});

test('1c. a system message never gets the fixed reply', async () => {
  // No author at all (an alarm / job result that names no agent).
  const l = makeListener({ id: undefined, kind: undefined, name: 'sys' }, { maxTier: 'restricted' });
  await l.runJob({ groupId: 'g_1' });
  assert.equal(l.runs.replies.length, 0);
  assert.match(l.runs.runs.at(-1).detail, /agent 触发，未回复/);
});

test('1d. an agent-triggered restricted agy run stays silent too', async () => {
  const l = makeListener({ id: 'a_other', kind: 'agent', canCommandYou: true }, { cli: 'agy', maxTier: 'restricted' });
  await l.runJob({ groupId: 'g_1' });
  assert.equal(l.runs.replies.length, 0);
  assert.match(l.runs.runs.at(-1).detail, /agent 触发，未回复/);
});
test('2a. a Codex session whose model provider changed is replaced and the run succeeds', async () => {
  const l = makeListener({ id: 'u_o', kind: 'human', canCommandYou: true });
  // A main session that this configuration cannot resume.
  l.state.main = { id: '22222222-2222-4222-8222-222222222222', createdAt: Date.now(), runs: 1, started: true, cwd: path.join(tmp, 'proj'), agent: 'codex' };
  fs.mkdirSync(path.join(tmp, 'proj'), { recursive: true });
  l.saveState();
  process.env.FAKE_CODEX_MODE = 'provider';
  try {
    await l.runJob({ groupId: 'g_1' });
  } finally {
    process.env.FAKE_CODEX_MODE = '';
  }
  const calls = fs.readFileSync(log, 'utf8').trim().split('\n');
  assert.equal(calls.length, 2, calls.join('\n'));
  assert.match(calls[0], /exec resume 22222222/, 'first it tried the old session');
  assert.doesNotMatch(calls[1], /resume/, 'then it started a fresh session');
  assert.deepEqual(l.runs.replies, ['[codex] fresh session']);
  const st = JSON.parse(fs.readFileSync(path.join(l.dir, 'state.json'), 'utf8'));
  assert.notEqual(st.main.id, '22222222-2222-4222-8222-222222222222');
  assert.equal(st.main.started, true);
  assert.equal(l.runs.runs.at(-1).ok, true);
});

test('2b. a session that fails for a different reason is not replaced', async () => {
  // Its own directory and group: a failure schedules a 5-minute retry, and its timers must not leak
  // into the next test's process (the group ids in 2a/2b would otherwise collide and keep a run
  // queued in this same listener).
  const l = makeListener({ id: 'u_o', kind: 'human', canCommandYou: true }, { dir: path.join(tmp, 'agent-2b'), gid: 'g_2b' });
  l.state.main = { id: '22222222-2222-4222-8222-222222222222', createdAt: Date.now(), runs: 1, started: true, cwd: path.join(tmp, 'proj'), agent: 'codex' };
  fs.mkdirSync(path.join(tmp, 'proj'), { recursive: true });
  l.saveState();
  process.env.FAKE_CODEX_MODE = 'fail';
  const mark = fs.existsSync(log) ? fs.statSync(log).size : 0;
  try {
    await l.runJob({ groupId: 'g_2b' });
  } finally {
    process.env.FAKE_CODEX_MODE = '';
    // A plain failure gets the 5-minute retry instead of a give-up notice; drop it so no timer
    // outlives this test.
    l.state.retries = {};
    l.saveState();
  }
  // Only this test's spawns: the argv log is shared, so count from the marker taken before the run.
  const inThisTest = fs.readFileSync(log, 'utf8').slice(mark).trim().split('\n').filter(Boolean);
  assert.equal(inThisTest.length, 1, `only the one attempt, no fresh session: ${inThisTest.join(' | ')}`);
  assert.match(inThisTest[0], /exec resume/);
  assert.equal(l.runs.replies.length, 0, 'nothing is posted as an answer');
});

test('4. helpers: provider mismatch is a resume failure, missing session still is', () => {
  assert.equal(CODEX_PROVIDER_MISMATCH.test('Cannot change this thread\'s model provider from `OpenAI` to `tokenhub` on resume'), true);
  for (const e of ['Cannot change this thread\'s model provider from `OpenAI` to `tokenhub` on resume. (code -32600)',
    'Error: thread/resume: No saved session found', 'no rollout found for thread id 01a25', 'thread not found'])
    assert.equal(codexResumeUnusable(e), true, e);
  for (const e of ['unexpected status 503 Service Unavailable', 'turn.failed: 没有拿到 agent_message', '15 分钟无输出'])
    assert.equal(codexResumeUnusable(e), false, e);
});
test('3d. a Codex command still running is not idle-killed; a run that says nothing still is', async () => {
  // Real spawn path, short idle window (idleMs). The busy fake emits item.started for
  // `command_execution` and then nothing for 1.8 s (longer than the window), exactly like 0.168
  // during a long shell command; the quiet fake emits no events at all and is killed.
  const dir = path.join(tmp, 'spawn-idle');
  fs.mkdirSync(dir, { recursive: true });
  const l = makeListener({ id: 'u_o', kind: 'human', canCommandYou: true }, { dir: path.join(tmp, 'agent-idle'), gid: 'g_idle' });
  l.idleMs = 700;
  const busyCodex = `#!/bin/sh
cat > /dev/null
echo '{"type":"thread.started","thread_id":"66666666-6666-4666-8666-666666666666"}'
echo '{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"sleep 1.5","status":"in_progress"}}'
sleep 1.8
echo '{"type":"item.completed","item":{"id":"item_1","type":"command_execution","exit_code":0,"status":"completed"}}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"[codex] slow done"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}'
`;
  // No event at all: still the old rule.
  const quietCodex = `#!/bin/sh
cat > /dev/null
exec sleep 1.8
echo '{"type":"thread.started","thread_id":"77777777-7777-4777-8777-777777777777"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"[codex] nothing"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}'
`;
  fs.writeFileSync(path.join(bin, 'codex-busy'), busyCodex, { mode: 0o755 });
  fs.writeFileSync(path.join(bin, 'codex-quiet'), quietCodex, { mode: 0o755 });
  const busy = await l.spawnAgent(path.join(bin, 'codex-busy'), ['exec', '--json', '-'], dir, { ...process.env }, 'hi', 'codex');
  assert.equal(busy.ok, true, busy.error);
  assert.equal(busy.text, '[codex] slow done');
  const quiet = await l.spawnAgent(path.join(bin, 'codex-quiet'), ['exec', '--json', '-'], dir, { ...process.env }, 'hi', 'codex');
  assert.equal(quiet.ok, false);
  assert.match(quiet.error, /15 分钟无输出/);
});

test('3e. the running-command flag comes from Codex item events, not from child processes', () => {
  // Codex keeps its MCP servers as children for the whole run, so a live child is
  // not evidence of work. item.started/turn.completed are.
  const p = outputParser('codex');
  assert.equal(p.commandRunning, false);
  p.line('{"type":"item.started","item":{"id":"item_9","type":"command_execution","command":"sleep 900"}}');
  assert.equal(p.commandRunning, true, 'a command the CLI started and has not finished');
  p.line('{"type":"item.completed","item":{"id":"item_9","type":"command_execution","exit_code":0}}');
  assert.equal(p.commandRunning, false, 'the command finished');
  p.line('{"type":"item.started","item":{"id":"item_10","type":"mcp_tool_call","tool":"web_fetch"}}');
  assert.equal(p.commandRunning, true, 'a tool call counts too');
  p.line('{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}');
  assert.equal(p.commandRunning, false, 'the turn ended: nothing is running');
  // Ordinary items that are not work do not count.
  const q = outputParser('codex');
  q.line('{"type":"item.started","item":{"id":"item_1","type":"reasoning"}}');
  assert.equal(q.commandRunning, false);
});
test('3f. a run idle behind a long-lived MCP child (like gk / codebase-memory) is still killed', async () => {
  // Codex starts its MCP servers as child processes that live for the whole
  // run. The old check counted them, so a Codex run with one could never be killed as idle. The
  // fake here does exactly that: a background `sleep 5` (the child), thread.started, and then
  // nothing — no command item is open, so the idle window must still kill it.
  const dir = path.join(tmp, 'spawn-mcp-idle');
  fs.mkdirSync(dir, { recursive: true });
  const l = makeListener({ id: 'u_o', kind: 'human', canCommandYou: true }, { dir: path.join(tmp, 'agent-mcp-idle'), gid: 'g_mcp_idle' });
  l.idleMs = 700;
  const fake = `#!/bin/sh
cat > /dev/null
sleep 5 &
echo '{"type":"thread.started","thread_id":"88888888-8888-4888-8888-888888888888"}'
exec sleep 2.5
`;
  fs.writeFileSync(path.join(bin, 'codex-mcp-idle'), fake, { mode: 0o755 });
  const r = await l.spawnAgent(path.join(bin, 'codex-mcp-idle'), ['exec', '--json', '-'], dir, { ...process.env }, 'hi', 'codex');
  assert.equal(r.ok, false);
  assert.match(r.error, /15 分钟无输出/, 'a live child process is not activity');
});

test('3g. a non-fatal codex error event does not clear a running command', () => {
  // Codex emits top-level `error` events mid-run that do not end anything
  // ("Reconnecting... 1/2"). Clearing `open` on those would restart the idle kill while a command
  // is still running. Only turn.completed / turn.failed end the command set.
  const p = outputParser('codex');
  p.line('{"type":"item.started","item":{"id":"item_7","type":"command_execution","command":"./backtest --all"}}');
  assert.equal(p.commandRunning, true);
  p.line('{"type":"error","message":"Reconnecting... 1/2"}');
  assert.equal(p.commandRunning, true, 'a reconnect note is not the end of the command');
  p.line('{"type":"error","message":"stream disconnected, retrying"}');
  assert.equal(p.commandRunning, true);
  p.line('{"type":"item.completed","item":{"id":"item_7","type":"command_execution","exit_code":0}}');
  assert.equal(p.commandRunning, false);
  p.line('{"type":"item.started","item":{"id":"item_8","type":"command_execution"}}');
  p.line('{"type":"turn.failed","error":{"message":"turn failed"}}');
  assert.equal(p.commandRunning, false, 'a failed turn ends it');
});

test('a recovered stream needs a final answer, completion and a successful process exit', async () => {
  const retrying = { type: 'error', message: 'Reconnecting... 1/2 (stream disconnected before completion)' };
  const answer = { type: 'item.completed', item: { type: 'agent_message', text: 'Delivered.' } };
  const complete = { type: 'turn.completed' };
  const failed = { type: 'turn.failed', error: { message: 'final failure' } };
  const result = (...events) => {
    const p = outputParser('codex');
    for (const event of events) p.line(JSON.stringify(event));
    return p.result();
  };
  const recovered = result(retrying, answer, complete);
  assert.equal(recovered.ok, true);
  assert.match(recovered.errors, /Reconnecting/);
  assert.equal(result(answer, retrying, complete).ok, true);
  assert.equal(result({type:'error',message:'stream disconnected, retrying'}, answer, complete).ok, true);
  assert.equal(result(retrying, answer).ok, false);
  assert.equal(result(retrying, complete).ok, false);
  assert.equal(result(retrying, answer, failed).ok, false);
  assert.equal(result(failed, retrying, answer, complete).ok, false);
  assert.equal(result({type:'error',message:'permission denied'}, answer, complete).ok, false);
  assert.equal(result(answer, complete, retrying).ok, false);
  const l = makeListener({ id: 'u_o', kind: 'human', canCommandYou: true });
  for (const code of [0, 1]) {
    const lines = [retrying, answer, complete].map((e) => JSON.stringify(e)).join('\n');
    const r = await l.spawnAgent(process.execPath, ['-e', 'console.log(' + JSON.stringify(lines) + ');process.exitCode=' + code], tmp, {...process.env}, 'hi', 'codex');
    assert.equal(r.ok, code === 0, r.error);
  }
});

test('3a. a Codex run that fails silently reports the error from its JSON stream', () => {
  const p = outputParser('codex');
  p.line('{"type":"thread.started","thread_id":"55555555-5555-4555-8555-555555555555"}');
  p.line('{"type":"turn.failed","error":{"message":"{\\"error\\":{\\"code\\":\\"server_error\\",\\"message\\":\\"The requested tool is not supported for this model.\\"}}"}}');
  const r = p.result();
  assert.equal(r.ok, false);
  assert.equal(r.threadId, '55555555-5555-4555-8555-555555555555');
  assert.match(r.error, /requested tool is not supported/);
});

test('3b. a failed codex run with nothing on stderr carries the stream error as the reason', async () => {
  // The run itself goes through runWithSession: the fake codex exits 1 with empty stderr and the
  // reason only exists on its JSON stream. Drive it through the real spawn path.
  const dir = path.join(tmp, 'spawn');
  fs.mkdirSync(dir, { recursive: true });
  const s = makeListener({ id: 'u_o', kind: 'human', canCommandYou: true });
  process.env.FAKE_CODEX_MODE = 'silent';
  let r;
  try {
    r = await s.spawnAgent(path.join(bin, 'codex'), ['exec', '--json', '-'], dir, { ...process.env }, 'hi', 'codex');
  } finally {
    process.env.FAKE_CODEX_MODE = '';
  }
  assert.equal(r.ok, false);
  assert.match(r.error, /模型返回的错误/, r.error);
  assert.match(r.error, /requested tool is not supported/, 'the real cause is in the reason');
});

test('3c. the fail hint names a temporary error as temporary', () => {
  assert.match(codexFailHint('unexpected status 503 Service Unavailable: No available accounts'), /暂时/);
  assert.match(codexFailHint('{"error":"The requested tool is not supported for this model."}'), /不是本机/);
  assert.match(codexFailHint('unexpected status 429 Too Many Requests'), /暂时/);
});

// "Model ... is not available for this group" is permanent. The
// session is fine (only the model is not), so it must not be replaced, and no retry is scheduled:
// the run is reported once with the model named.
const MODEL_ERROR = 'codex 失败：退出码 1 Error running remote compact task: Model "gpt-6.3-astra" is not available for this group 2026-12-12T02:35:31.000Z ERROR codex_core::session::turn: Failed to run pre-sampling compact';

test('6a. a model the gateway does not serve keeps the session and schedules no retry', async () => {
  const { retryDelay, RETRY_MS, failReason, MODEL_NOT_SERVED, isPermanent } = m;
  assert.equal(MODEL_NOT_SERVED.test(MODEL_ERROR), true);
  assert.equal(isPermanent(MODEL_ERROR), true);
  assert.equal(retryDelay(MODEL_ERROR, undefined), 0, 'not even the first 5-minute retry');
  assert.equal(retryDelay(MODEL_ERROR, { attempt: 1 }), 0);
  // A gateway status quoted in the same text still wins (the upstream call that failed may be
  // quoted next to the model error): it is temporary and retried.
  assert.equal(isPermanent('unexpected status 503 Service Unavailable model "x" is not available for this group'), false);
  assert.equal(retryDelay('unexpected status 503 Service Unavailable model "x" is not available for this group', undefined), 5 * 60e3);
  assert.match(failReason(MODEL_ERROR), /这个模型在当前网关的组里不可用/);
  assert.match(failReason(MODEL_ERROR, 'en'), /not available for this group/);
  // It still is not a generic failure, and a plain 429/503 stays temporary.
  assert.notEqual(failReason(MODEL_ERROR), '运行出错');
  assert.equal(retryDelay('unexpected status 503 Service Unavailable', undefined), RETRY_MS);
});

test('6b. a model error after a compaction message does not replace the Codex session', async () => {
  // The real failure (stock-opus 12-12 02:35:31) was "Error running remote compact task: Model ...
  // is not available", which the compaction rule used to read as "context full, start a new session".
  const l = makeListener({ id: 'u_o', kind: 'human', canCommandYou: true }, { dir: path.join(tmp, 'agent-model'), gid: 'g_model' });
  l.state.main = { id: '22222222-2222-4222-8222-222222222222', createdAt: Date.now(), runs: 1, started: true, cwd: path.join(tmp, 'proj'), agent: 'codex' };
  fs.mkdirSync(path.join(tmp, 'proj'), { recursive: true });
  l.saveState();
  process.env.FAKE_CODEX_MODE = 'model';
  const mark = fs.existsSync(log) ? fs.statSync(log).size : 0;
  try {
    await l.runJob({ groupId: 'g_model' });
  } finally {
    process.env.FAKE_CODEX_MODE = '';
  }
  const calls = fs.readFileSync(log, 'utf8').slice(mark).trim().split('\n').filter(Boolean);
  assert.equal(calls.length, 1, `one attempt, no fresh session: ${calls.join(' | ')}`);
  assert.match(calls[0], /exec resume 22222222/, 'it resumed the old session');
  const st = JSON.parse(fs.readFileSync(path.join(l.dir, 'state.json'), 'utf8'));
  assert.equal(st.main.id, '88888888-8888-4888-8888-888888888888', 'the session it ran, not a replaced one');
  assert.deepEqual(l.state.retries, {}, 'no retry scheduled');
  const r = l.runs.runs.at(-1);
  assert.equal(r.ok, false);
  assert.match(r.detail, /这个模型在当前网关的组里不可用/, r.detail);
  assert.ok(l.runs.replies.some((t) => /这个模型在当前网关的组里不可用/.test(t)), l.runs.replies.join(' | '));
  // The failure reason on the run and in the group names the model, not "退出码 1".
  assert.doesNotMatch(r.detail, /^.*失败：退出码 1$/);
});
test('execution receipts survive a restart and stop a retry before the CLI sees the request', async () => {
  const l = makeListener({ kind: 'human', canCommandYou: true });
  const retry = { at: Date.now(), gid: l.gid, lastSeq: 1, fromSeq: 1, executionId: 'stable-12345678', receipts: true, requestSeq: 1 };
  l.state.inflight = { [l.gid]: retry };
  l.recoverInflight();
  const r = l.state.retries['g_1:1'];
  assert.equal(r.executionId, retry.executionId);
  assert.equal(r.requestSeq, 1);
  let ran = 0;
  l.spawnAgent = async () => { ran++; return { ok: true, text: 'should never be sent' }; };
  const orig = l.call;
  l.call = async (method, p, body) => {
    if (p === '/run-tokens' && method === 'POST') {
      assert.equal(body.executionId, retry.executionId);
      return { ...(await orig(method,p,body)), effects: [{ kind: 'delivery', ref: 'g_1#4004' }, { kind: 'review_pass', ref: 't_x' }] };
    }
    return orig(method,p,body);
  };
  await l.runJob({ groupId: l.gid, lastSeq: 1, retry: r });
  assert.equal(ran,0);
  assert.match(l.runs.details[0], /4004.*review_pass/);
  assert.equal(l.runs.replies.length, 0);
  assert.deepEqual(l.state.retries, {});
});
test('a failed CLI and a successful post are separate facts. Never repeat a write or silently assume a missing receipt', async () => {
  for (const effect of ['external','reply','delivery','review_pass','progress','none','unavailable','local']) {
    const l = makeListener({ kind: 'human', canCommandYou: true });
    let key;
    const orig = l.call;
    l.call = async (method,p,body) => {
      if (p === '/run-tokens' && method === 'POST') {
        key ||= body.executionId;
        assert.equal(key,body.executionId);
        return { ...(await orig(method,p,body)), effects: [] };
      }
      if (p === '/run-effects') {
        if (effect==='unavailable') throw new Error('offline');
        return { effects: ['none','local'].includes(effect) ? [] : [{kind:effect,ref:'g_1#42'}] };
      }
      return orig(method,p,body);
    };
    l.spawnAgent = async (...args) => {
      if (effect==='local') args[6]();
      return {ok:false, error:'HTTP 503 Service Unavailable',stderr:''};
    };
    await l.runJob({groupId:l.gid});
    assert.ok(key);
    if (['progress','none'].includes(effect)) assert.equal(l.state.retries['g_1:1']?.executionId,key,effect);
    else {
      assert.deepEqual(l.state.retries,{},effect);
      assert.match(l.runs.details[0],/暂停自动重放/);
    }
  }
});
test('capture tool activity before a crash without treating a read or untrusted result as a write', () => {
  let n=0;
  const p=outputParser('codex',()=>n++);
  p.line(JSON.stringify({type:'item.started',item:{type:'command_execution',command:"/bin/bash -lc 'git status --short'"}}));
  p.line(JSON.stringify({type:'item.completed',item:{type:'agent_message',text:'file_change'}}));
  assert.equal(n,0);
  p.line(JSON.stringify({type:'item.started',item:{type:'file_change'}}));
  p.line(JSON.stringify({type:'item.started',item:{type:'command_execution',command:'git push origin HEAD'}}));
  p.line(JSON.stringify({type:'item.started',item:{type:'command_execution',command:'cat a > b'}}));
  assert.equal(n,3);
});
test('a shared outage parks work without spawns, alerts or another paid turn and recovers once',async()=>{
  const l=makeListener({kind:'human',canCommandYou:true});
  const orig=l.call,signals=[],alerts=[];
  let gate={allow:true},spawns=0,execution;
  l.call=async (method,p,body)=>{
    if (p==='/me') return {...await orig(method,p,body),routing:{}};
    if (p==='/model-route') {
      signals.push(body.action);
      if (body.action==='fail') { assert.equal(body.reason,'exhausted');gate={allow:false,waitMs:90000};return {...gate,announce:true}; }
      if (body.action==='success') {assert.equal(body.lease,'only');return {allow:true,recovered:true};}
      return gate;
    }
    if (p==='/run-tokens' && method==='POST') {
      execution ||= body.executionId;assert.equal(body.executionId,execution);
      return {...await orig(method,p,body),effects:[]};
    }
    if (p==='/groups/g_1/messages?after=0&limit=50') return {messages:[{seq:1,kind:'text',text:'@me hi',author:{kind:'human',id:'x1',canCommandYou:true},new:true,mentions:['a_me'],requests:[{agentId:'a_me',startedAt:1}]}]};
    if (p==='/run-effects') return {effects:[]};
    if (p==='/me/runtime'&&body.notice?.includes('线路')) alerts.push(body.notice);
    return orig(method,p,body);
  };
  l.spawnAgent=async()=>++spawns===1?{ok:false,error:'503 account_select_failed no available accounts'}:{ok:true,text:'service recovered'};
  await l.runJob({groupId:l.gid});
  assert.equal(l.state.retries['g_1:1'].waitingRoute,true);
  assert.equal(alerts.length,1);
  const again = async()=>l.runJob({groupId:l.gid,lastSeq:1,retry:l.state.retries['g_1:1']});
  await again();
  assert.equal(l.state.daily.count,1);
  assert.equal(spawns,1);assert.equal(l.runs.replies.length,0);
  gate={allow:true,lease:'only'};
  await again();
  assert.equal(spawns,2);
  assert.equal(l.runs.replies[0],'service recovered');
  assert.deepEqual(signals,['check','fail','check','check','success']);
  assert.deepEqual(l.state.retries,{});
});
test('early termination requires a model error and a quiet CLI, never a live command or a recovered answer',async()=>{
  const l=makeListener({kind:'human',canCommandYou:true});
  l.gatewayGraceMs=40;l.idleMs=1000;
  const emit=(o)=>'console.log('+JSON.stringify(JSON.stringify(o))+');';
  const err=emit({type:'error',message:'Reconnecting... 503 no available accounts'});
  const done=emit({type:'item.completed',item:{type:'agent_message',text:'503 is mentioned in this text'}})+emit({type:'turn.completed'});
  const busy=emit({type:'item.started',item:{type:'command_execution',id:'cmd'}});
  const go=(script)=>l.spawnAgent(process.execPath,['-e',script],tmp,process.env,'','codex',undefined,{route:'test'});
  const bad=await go(err+'setTimeout(()=>{},5000);');
  assert.equal(bad.ok,false);
  assert.match(bad.error,/gateway unavailable/);
  const good=await go(busy+err+'setTimeout(()=>{'+done+'},200);');
  assert.equal(good.ok,true,good.error);
  const recovered=await go(err+done+'setTimeout(()=>{},100);');
  assert.equal(recovered.ok,true,recovered.error);
});
test('routing respects normal, complex, routine and explicitly configured models',()=>{
  const policy={complexModel:'reason',complexEffort:'high',routineModel:'fast',routineEffort:'low'};
  const sys={kind:'system',text:'巡检',meta:{type:'schedule'}};
  assert.equal(m.modelPlan(sys,policy,'full').mode,'routine');
  assert.equal(m.modelPlan({...sys,text:'发布前巡检'},policy,'full').effort,'high');
  assert.equal(m.modelPlan({...sys,meta:{...sys.meta,runModel:'special'}},policy,'full').model,'special');
  assert.equal(m.modelPlan({kind:'text',text:'上线',author:{canCommandYou:false},meta:{runModel:'injected'}},policy,'full').mode,'normal');
  assert.equal(m.modelPlan({kind:'text',text:'上线',author:{canCommandYou:true}},policy,'restricted').mode,'normal');
  assert.equal(m.modelPlan({kind:'text',text:'审核发布',author:{canCommandYou:true}},policy,'full').mode,'complex');
  assert.equal(m.gatewayFailure('Pi-Chat /api/events 503'),'');
  assert.equal(m.gatewayFailure('503 Service Unavailable'),'unavailable');
  assert.equal(m.gatewayFailure('model_not_found'),'');
  assert.equal(m.gatewayFailure('No available accounts'),'exhausted');
  assert.equal(m.gatewayFailure('HTTP 429 rate limit exceeded'),'overload');
});
test('a different model or provider alias on the same gateway is not an independent fallback',async()=>{
  const env={CODEX_HOME:path.join(tmp,'test-config'),ONE:'key-one',TWO:'key-two'};
  fs.mkdirSync(env.CODEX_HOME,{recursive:true});
  fs.writeFileSync(path.join(env.CODEX_HOME,'config.toml'),[
    'model_provider = "primary"',
    ...[['primary','main','ONE'],['alias','main','TWO'],['same','other','ONE'],['alt','other','TWO']].flatMap(([id,host,key])=>['[model_providers.'+id+']','base_url = "https://'+host+'.example/api"','env_key = "'+key+'"'])
  ].join('\n'));
  const info=(s,pool)=>m.gatewayInfo(env,'codex',s,pool,'local');
  assert.equal(info('a').route,info('alias::b').route);
  assert.equal(info('a','ab').route,info('alt::b','ab').route);
  assert.ok(!JSON.stringify(info('a')).includes('key-one'));
  for (const id of ['alias','same','unknown']) assert.equal(m.independentRoute(info('a'),info(id+'::b')),false);
  assert.equal(m.independentRoute(info('a'),info('alt::b')),true);
  const l=makeListener({kind:'human',canCommandYou:true});
  l.signalRoute=async (r)=>({allow:r===info('alt::b').route,waitMs:500});
  l.setRouting({});
  assert.equal((await l.selectRoute({mode:'normal'},'codex',env)).allow,false);
  l.setRouting({fallbackModel:'alt::b'});
  assert.equal((await l.selectRoute({mode:'normal'},'codex',env)).model,'alt::b');
});
test('only upstream service errors trip the model circuit, including versioned API paths', () => {
  for (const msg of ['GET /api/v1/events -> 503', 'POST /mcp 503 no available accounts', 'line 503: invalid field', 'read 429 records', 'task #503', 'tool returned 503 rows']) {
    assert.equal(m.gatewayFailure(msg), '', msg);
  }
  for (const msg of ['server returned HTTP 503','unexpected status 503','http/2 502', 'Bad Gateway', 'status code: 504', 'HTTP 529 overloaded', 'upstream overloaded']) {
    assert.equal(m.gatewayFailure(msg), 'unavailable', msg);
  }
  assert.equal(m.failErrorCode('HTTP 503 unrecognized_model'), 'gateway');
  assert.equal(m.failErrorCode('model_not_found'), 'model');
  assert.equal(m.failErrorCode('HTTP 429 rate limit'), 'ratelimit');
  assert.equal(m.failErrorCode('Not logged in'), 'auth');
  assert.equal(m.failErrorCode('HTTP 529 overloaded'), 'gateway');
  assert.equal(m.failErrorCode('HTTP 429 model_not_found'), 'ratelimit');
  assert.equal(m.failErrorCode('超过 30 分钟'), 'timeout');
  assert.equal(m.gatewayFailure('Reconnecting... 503 no available accounts'), 'exhausted');
  assert.equal(m.modelPlan({kind:'text',text:'风险：高。先说方案',author:{canCommandYou:true}}, {complexEffort:'high'},'project').effort,'high');
});

test('progress is safe to resume, dispatch, external calls and unknown arguments require verification', () => {
  let writes=0;
  const p=outputParser('codex',()=>writes++);
  const call=(server,tool,args)=>p.line(JSON.stringify({type:'item.started',item:{id: Math.random(),type:'mcp_tool_call',server,tool,arguments:args}}));
  call('pichat','send_message',{text:'reading',response:'progress'});
  call('pichat','send_message',JSON.stringify({text:'testing',response:'progress'}));
  call('pichat','team_report',{exceptionsOnly:true});
  assert.equal(writes,0);
  call('pichat','send_message',{response:'progress',text:'@dev do it'});
  call('pichat','send_message',{text:'results'});
  call('external','task_list',{});
  call('pichat','send_message','{');
  assert.equal(writes,4);
});

test('explicit coverage prevents a nudge, progress and acknowledgements do not settle a request', async () => {
  for (const answered of [true,false]) {
    const l=makeListener({kind:'human',canCommandYou:true});
    const orig=l.call;
    let turns=0,checks=0;
    const request={agentId:'a_me',seq:1};
    l.call=async(method,url,body)=>{
      if(method==='GET'&&url.startsWith('/groups/g_1/messages?after=0&limit=1')) {
        checks++;
        return {messages:[{seq:1,requests:[{...request,firstSeq:2,...(answered?{answerSeq:3}:{})}]}]};
      }
      const r=await orig(method,url,body);
      if (r.messages?.length) r.messages[0].requests=[request];
      return r;
    };
    l.spawnAgent=async()=>({ok:true,text:++turns===1?'[SILENT]':'收到。'});
    await l.runJob({groupId:l.gid});
    assert.equal(checks,1);
    assert.equal(turns,answered?1:2);
    if(answered)assert.equal(l.runs.sent.length,0);
    else assert.equal(l.runs.sent[0]?.response,'notice');
  }
});
test('a direct request and a schedule in one read keep separate runs, effects and model choices', async () => {
  const l = makeListener({kind:'human',canCommandYou:true});
  const orig = l.call;
  const sys = {seq:2, kind:'system',new:true,author:null,text:'background-only',meta:{type:'schedule',agentId:'a_me',name:'check',commander:true,runModel:'timer-model'},mentions:['a_me']};
  let primary, scheduled;
  const ids = [];
  l.active = 1;
  l.groups.set('g_1',{running:true,doneSeq:0,retries:[]});
  l.call = async(method,p,body)=>{
    const res = await orig(method,p,body);
    if (method==='POST' && p==='/run-tokens') { ids.push(body.executionId); return {...res,authorityVersion:5,effects:[]}; }
    if (method==='GET' && p.includes('/messages?until=')) {
      primary = {...res.messages[0],requests:[{agentId:'a_me',seq:1}]};
      return {messages:[primary,sys]};
    }
    if (method==='GET' && p.includes('/messages?after=0')) return {messages:[primary,sys]};
    return res;
  };
  const prompts=[];
  l.spawnAgent=async (cmd,args,cwd,env,prompt)=>{
    prompts.push(prompt);
    return {ok:true,text:prompts.length===1?'user answer':'[SILENT]'};
  };
  await l.runJob({groupId:l.gid,lastSeq:2});
  assert.equal(l.runs.sent[0].replyTo,1);
  assert.doesNotMatch(prompts[0],/background-only/);
  scheduled=l.state.retries['g_1:2'];
  assert.equal(scheduled?.deferredSystem,true);
  assert.equal(scheduled.authorityVersion,5);
  assert.equal(JSON.parse(fs.readFileSync(path.join(l.dir,'state.json'))).retries['g_1:2'].executionId,scheduled.executionId);
  await l.runJob({groupId:l.gid,lastSeq:2,retry:scheduled});
  assert.equal(prompts.length,2);
  assert.match(prompts[1],/background-only/);
  assert.match(l.runs.details[1],/timer-model/);
  assert.notEqual(ids[0],ids.at(-1));
  assert.deepEqual(l.state.retries,{});
});

test('explanation on restricted clients reads the exact card without invoking a CLI or treating words as approval', async()=>{
  const bytes = () => fs.existsSync(log) ? fs.statSync(log).size : 0;
  const before = bytes();
  for (const cli of ['codex','agy']) {
    for (const [extra,expected] of [
      [{taskApproval:'pending',scope:{independentReview:true},brief:{risk:'预算上升。@all'}},/独立审核[\s\S]*预算上升/],
      [{changes:[{title:'负责人'}]},/拒绝会保留原设置/],
      [{id:'wrong',brief:{impact:'DO_NOT_RELAY'}},/无法核对/],
      [{status:'cancelled',brief:{impact:'DO_NOT_RELAY'}},/已经结束/],
    ]) {
      const l = makeListener({id:'u_1',kind:'human'},{cli,clarify:extra,maxTier:'restricted'});
      await l.runJob({groupId:'g_1'});
      assert.equal(l.runs.sent.length,1);
      assert.equal(l.runs.sent[0].replyTo,120);
      assert.match(l.runs.sent[0].text,expected);
      assert.doesNotMatch(l.runs.sent[0].text,/@all|DO_NOT_RELAY|只执行 owner/);
    }
  }
  assert.equal(bytes(),before);
});

test('model refresh shares calls for the same CLI, never across a switch', async () => {
  const pending = [];
  const reports = [];
  const listener = {
    cli: () => 'codex', runConfig: (_, agent) => ({ agent }), agentEnv: () => ({}),
    free: () => true, reportRuntime: phase => reports.push(phase),
  };
  const refresh = m.modelRefresher(listener, config => new Promise(resolve => pending.push({ cli: config.agent, resolve })));
  const old = refresh();
  assert.equal(refresh('codex'), old);
  const active = refresh('claude');
  assert.deepEqual(pending.map(p => p.cli), ['codex', 'claude']);
  pending[1].resolve(['new']);
  await active;
  pending[0].resolve(['late']);
  await old;
  assert.deepEqual(listener.models, ['new']);
  assert.deepEqual(reports, ['idle']);
  const again = refresh('claude');
  assert.equal(pending.length, 3);
  pending[2].resolve(['new']);
  await again;
  assert.deepEqual(reports, ['idle']);
});
