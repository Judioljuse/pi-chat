// node --test listener/pichat-listen.codex.test.mjs
// v1.6.1 (dev group #532/#534): a restricted Codex/agy trigger from an agent stays silent instead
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
// A failed run always schedules one retry 5 minutes later; those timers would hold the test
// process open. Record live timers and clear them when the file has finished.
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
      // opts.trailing: newer messages after the trigger that this run also read (another person's
      // line the agent is not addressed in, which must be marked handled too, like a real run).
      // opts.humanThenAgent: a person @'s it first (#1), then an agent (#2) — the newest aimed
      // message (the agent's) is the trigger, the person's must still be answered (review #30 item 1).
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
  // Review round 3 item 1: pickTrigger takes the newest aimed message, the agent's #2, so a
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
  // v1.6.1 item b: Codex keeps its MCP servers as children for the whole run, so a live child is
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
  // Round-1 review item b: Codex starts its MCP servers as child processes that live for the whole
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
  // Review round 3 item 2: Codex emits top-level `error` events mid-run that do not end anything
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

// v1.6.1 (dev group #534 item d): "Model ... is not available for this group" is permanent. The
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
