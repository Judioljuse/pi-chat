// node --test listener/pichat-listen.run-switch.test.mjs
// v1.6.0 (review fix 1): a run pins its CLI at its start. This drives a real runJob against a
// stubbed server and fake CLIs and sends a config event in the middle of the run: the run must
// finish on the CLI it started with, and only the next run may switch.
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'pcswitch-'));
test.after(() => fs.rmSync(tmp, { recursive: true, force: true }));
const bin = path.join(tmp, 'bin');
fs.mkdirSync(bin, { recursive: true });
const log = path.join(tmp, 'argv.log');
const common = `LOG=${log}\nprintf '%s\\n' "$0 $*" >> "$LOG"\ncat > /dev/null\nsleep 1.2\n`;
fs.writeFileSync(path.join(bin, 'claude'),
`#!/bin/sh
${common}
SID=""; while [ $# -gt 0 ]; do case "$1" in --session-id|--resume) SID="$2"; shift 2;; *) shift;; esac; done
echo "{\\"type\\":\\"system\\",\\"subtype\\":\\"init\\",\\"session_id\\":\\"$SID\\"}"
echo "{\\"type\\":\\"assistant\\",\\"uuid\\":\\"11111111-1111-4111-8111-111111111111\\",\\"message\\":{\\"model\\":\\"fake-claude\\",\\"usage\\":{\\"input_tokens\\":10},\\"content\\":[{\\"type\\":\\"text\\",\\"text\\":\\"claude answer\\"}]}}"
echo "{\\"type\\":\\"result\\",\\"subtype\\":\\"success\\",\\"is_error\\":false,\\"result\\":\\"[claude] hi\\",\\"usage\\":{\\"input_tokens\\":10,\\"output_tokens\\":2}}"
`, { mode: 0o755 });
fs.writeFileSync(path.join(bin, 'codex'),
`#!/bin/sh
${common}
echo '{"type":"thread.started","thread_id":"33333333-3333-4333-8333-333333333333"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"[codex] hi"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}'
`, { mode: 0o755 });

process.env.PICHAT_CLAUDE_BIN = path.join(bin, 'claude');
process.env.PICHAT_CODEX_BIN = path.join(bin, 'codex');
process.env.PICHAT_AGY_BIN = path.join(bin, 'agy-not-installed');
process.env.PICHAT_PI_BIN = path.join(bin, 'pi-not-installed');
// The module reads these at load: set them before importing it.
const { Listener } = await import('./pichat-listen.mjs');

// A listener whose server calls are canned: enough of the API for one commander run of each kind.
function makeListener(runs) {
  const dir = path.join(tmp, 'agent');
  fs.mkdirSync(path.join(dir, 'runs'), { recursive: true });
  fs.writeFileSync(path.join(dir, 'config.json'), JSON.stringify({ server: 'http://127.0.0.1:9', agentId: 'a_me', agent: 'claude', maxTier: 'full', dir: path.join(tmp, 'proj') }));
  const l = new Listener({ name: 'switch', dir, token: 'tok', config: JSON.parse(fs.readFileSync(path.join(dir, 'config.json'), 'utf8')) });
  l.log = () => {};
  l.mcpAvailable = async () => false;
  // review fix 5: the model dropdown is refreshed for the CLI the run pinned.
  l.refreshModels = (cli) => runs.modelClis.push(cli);
  l.call = async (method, p, body) => {
    if (method === 'POST' && p === '/run-tokens') return { token: 'run-tok', expiresAt: Date.now() + 3600e3, commander: true, tier: 'full' };
    // The first fetch (no ?after=) is this run's messages; later ones are the "already replied?" checks.
    if (method === 'GET' && /^\/groups\/g_1\/messages/.test(p) && !p.includes('after=')) {
      const seq = ++runs.msgs;
      return { messages: [{ seq, kind: 'text', text: '@me hi', author: { id: 'u1', kind: 'human', name: 'julio', canCommandYou: true }, createdAt: Date.now(), new: true, mentions: ['a_me'] }] };
    }
    if (method === 'GET' && /after=/.test(p)) return { messages: [] };
    if (method === 'GET' && p === '/groups/g_1') {
      return { group: { id: 'g_1', kind: 'group', name: 'dev', members: [{ id: 'u1', nick: 'julio', kind: 'human' }, { id: 'a_me', nick: 'me', kind: 'agent' }] } };
    }
    if (method === 'GET' && p === '/me') return { lang: 'zh', ownerId: 'u1', runAgent: l.serverAgent, memories: [] };
    if (method === 'POST' && p === '/groups/g_1/messages') { runs.replies.push(body.text); return { message: { seq: 100 + runs.replies.length } }; }
    if (method === 'GET' && p === '/groups/g_1/messages?after=0') return { messages: [] };
    if (method === 'POST' && p === '/runs') { runs.details.push(body.detail); return {}; }
    if (method === 'PUT' && p === '/me/runtime') { runs.runtime.push(body); return {}; }
    return {};
  };
  return l;
}

test('a successful run acknowledges the handoff version that was in its prompt', async () => {
  const l = makeListener({ msgs: 0, details: [], replies: [], runtime: [], modelClis: [] });
  const call = l.call;
  let report, shown;
  l.call = async (method, p, body) => {
    if (p === '/me') return { lang: 'zh', ownerId: 'u1', handoffNote: '本次交接给 Next', handoffNoteSeq: 7 };
    if (p === '/runs') report = body;
    return call(method, p, body);
  };
  l.runWithSession = async ({ prompt }) => { shown = prompt; return { ok: true, text: '已交接' }; };
  await l.runJob({ groupId: 'g_1' });
  assert.match(shown.full, /本次交接给 Next/);
  assert.match(shown.lean, /本次交接给 Next/);
  assert.equal(report.handoffNoteSeq, 7);
});

test('a run keeps the CLI it pinned, even when the owner switches mid-run (review fix 1)', async () => {
  const runs = { msgs: 0, details: [], replies: [], runtime: [], modelClis: [] };
  const l = makeListener(runs);
  l.applyServerAgent('claude');
  // Start run 1 on claude; the config event below lands while the fake claude is still running.
  const p1 = l.runJob({ groupId: 'g_1' });
  await new Promise((r) => setTimeout(r, 400));
  assert.equal(l.cliChecked, 'claude');
  l.applyServerAgent('codex');
  // The pick is recorded for later runs only: the run that is going keeps claude.
  assert.equal(l.cliChecked, 'codex');
  await p1;
  assert.equal(runs.msgs, 1);
  const argv1 = fs.readFileSync(log, 'utf8').trim().split('\n');
  assert.ok(argv1.length === 1 && argv1[0].includes('claude'), argv1.join('\n'));
  // The Claude CLI cannot run at the full tier as root (e.g. in a build container).
  assert.match(runs.details[0], process.getuid?.() === 0 ? /^claude project / : /^claude full /);
  assert.deepEqual(runs.modelClis, ['claude'], 'the dropdown was listed for the run\'s CLI');
  const st = JSON.parse(fs.readFileSync(path.join(l.dir, 'state.json'), 'utf8'));
  assert.equal(st.main.agent, 'claude');
  const sid1 = st.main.id;

  // Run 2: now codex, with a new session, and the prompt says so.
  await l.runJob({ groupId: 'g_1' });
  const argv2 = fs.readFileSync(log, 'utf8').trim().split('\n');
  assert.equal(argv2.length, 2);
  assert.ok(argv2[1].includes('codex'), argv2[1]);
  assert.ok(!argv2[1].includes(`--resume ${sid1}`), 'it must not resume the claude session');
  assert.match(runs.details[1], /^codex full /);
  assert.deepEqual(runs.modelClis, ['claude', 'codex'], 'run 2 listed codex models');
  const st2 = JSON.parse(fs.readFileSync(path.join(l.dir, 'state.json'), 'utf8'));
  assert.equal(st2.main.agent, 'codex');
  assert.notEqual(st2.main.id, sid1);
});

test('review round 2 G: a compaction handoff note is not posted, the agent is asked once more', async () => {
  const runs = { msgs: 0, details: [], replies: [], runtime: [], modelClis: [] };
  const l = makeListener(runs);
  // The fake claude answers with the compaction summary as its result, then the real reply when
  // asked again (its prompt goes to claude-prompt.txt; the 2nd call sees the follow-up text).
  const call = l.call;
  let claudeCalls = 0;
  l.call = async (method, p, body) => {
    if (method === 'POST' && p === '/groups/g_1/messages') { runs.replies.push(body.text); return { message: { seq: 100 + runs.replies.length } }; }
    if (method === 'POST' && p === '/runs') { runs.details.push(body.detail); return {}; }
    if (method === 'PUT' && p === '/me/runtime') { runs.runtime.push(body); return {}; }
    return call(method, p, body);
  };
  // Replace the spawn source: the run's result is the handoff note on the first call only.
  l.runWithSession = async () => { claudeCalls++; return claudeCalls === 1 ? { ok: true, text: '<analysis> compacting the session: read A, wrote B </analysis>', stderr: '' } : { ok: true, text: '真实回复：已处理 #9', stderr: '' }; };
  await l.runJob({ groupId: 'g_1' });
  assert.equal(claudeCalls, 2, 'the handoff note gets one follow-up, no more');
  assert.deepEqual(runs.replies, ['真实回复：已处理 #9'], 'the handoff note was never posted');

  // A run that stays a handoff note: nothing is posted and the run detail says why.
  const runs2 = { msgs: 0, details: [], replies: [], runtime: [], modelClis: [] };
  const l2 = makeListener(runs2);
  l2.runWithSession = async () => ({ ok: true, text: '<summary>交接：还在做，下一步是跑测试</summary>', stderr: '' });
  await l2.runJob({ groupId: 'g_1' });
  assert.equal(runs2.replies.length, 0);
  assert.match(runs2.details.at(-1), /交接笔记未发送/);
});
