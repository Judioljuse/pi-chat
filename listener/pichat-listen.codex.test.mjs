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
//   ok       - a normal answer
// Test 1 only proves Codex is never started, so a plain answer is enough here.
fs.writeFileSync(path.join(bin, 'codex'), `#!/bin/sh
printf '%s\\n' "$0 $*" >> ${log}
cat > /dev/null
case "$FAKE_CODEX_MODE" in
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
const { Listener } = m;

// One listener on a stubbed server. author.kind / author.canCommandYou drive what the run is:
// a non-commander person, an agent that @'d it (commander by canCommandYou), or a commander person.
function makeListener(author, opts = {}) {
  const dir = opts.dir || path.join(tmp, `agent-${Math.random().toString(16).slice(2)}`);
  fs.mkdirSync(path.join(dir, 'runs'), { recursive: true });
  const cfg = { server: 'http://127.0.0.1:9', agentId: 'a_me', agent: opts.cli || 'codex', maxTier: opts.maxTier || 'full', dir: opts.proj || path.join(tmp, 'proj') };
  fs.writeFileSync(path.join(dir, 'config.json'), JSON.stringify(cfg));
  const runs = { replies: [], runs: [], details: [] };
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
      return { messages: [{ seq, kind: 'text', text: '@me hi', author: { ...author, id: author.id || 'x1' }, createdAt: Date.now(), new: true, mentions: ['a_me'] }] };
    }
    if (method === 'GET' && /after=/.test(p)) return { messages: [] };
    if (method === 'GET' && p === `/groups/${gid}`) {
      const group = { id: 'g_1', kind: 'group', name: 'dev', members: [{ id: author.id, nick: 'who', kind: author.kind }, { id: 'a_me', nick: 'me', kind: 'agent' }] };
      // runJob keeps the group record it fetched (groups is a Map).
      l.groups.set(gid, { ...(l.groups.get(gid) || {}), group, running: false, doneSeq: (l.groups.get(gid)?.doneSeq) || 0 });
      return { group };
    }
    if (method === 'GET' && p === '/me') return { lang: 'zh', ownerId: 'u_o', runAgent: l.serverAgent || 'codex', memories: [] };
    if (method === 'POST' && p === `/groups/${gid}/messages`) { runs.replies.push(body.text); return { message: { seq: 100 + runs.replies.length } }; }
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
