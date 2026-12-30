// Run with node scripts/swarm-planning.mjs <pichat binary> [listener].
// Real server, run tokens, Listener, tools and inbox. Only model turns are
// replaced. No model keys, credentials, external services or local state.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { setTimeout as pause } from 'node:timers/promises';
import { startLoopbackServer } from './lib/loopback-server.mjs';

const bin = resolve(process.argv[2]);
const src = resolve(process.argv[3] || 'listener/pichat-listen.mjs');
const srv = await startLoopbackServer(bin, { prefix: 'pichat-plan-', pollMs: 75 });
const { dir: home, env, base } = srv;
let Listener, cookie = '';

async function call(method, path, body, token) {
  const res = await fetch(base + '/api/v1' + path, { method, headers: { Origin: base, 'Content-Type': 'application/json',
    ...(token ? { Authorization: 'Bearer ' + token } : { Cookie: cookie }) }, body: JSON.stringify(body) });
  if (!token && res.headers.has('set-cookie')) cookie = res.headers.get('set-cookie').split(';')[0];
  if (!res.ok) throw Error(`${path} returned ${res.status}: ${(await res.text()).slice(0, 200)}`);
  return res.json();
}

async function pair(name, agent) {
  const pair = await call('POST', '/pairing-codes', {});
  const res = await call('POST', '/pair', { code: pair.code, name, platform: agent === 'agy' ? 'antigravity' : 'claude_code' });
  const { id } = res.agent;
  const dir = join(home, name);
  mkdirSync(dir);
  const config = { server: base, agent, agentId: id, sessionScope: 'group', maxTier: 'project', dir };
  writeFileSync(join(dir, 'config.json'), JSON.stringify(config));
  const listener = new Listener({ dir, name, token: res.token, config });
  listener.refreshModels = listener.pump = listener.scheduleRetry = listener.log = () => {};
  await call('PUT', '/me/runtime', { state: 'idle', host: 'test-' + name }, res.token);
  return { id, listener, token: res.token };
}

async function turn(agent, gid, respond, expectedTurns = 1) {
  const { listener, token } = agent;
  const inbox = await call('GET', '/inbox', undefined, token);
  const job = inbox.groups.find(x => x.id === gid);
  assert(job?.mentionsMe > 0, 'missing live inbox wake');
  let count = 0, error;
  listener.runWithSession = async ({ prompt, env: child, tier, cli, mcp }) => {
    try {
      count++;
      const body = typeof prompt === 'string' ? prompt : prompt.full;
      assert.equal(tier, 'project');
      assert.equal(child.PICHAT_GROUP, gid);
      if (cli === 'agy') {
        assert(!mcp && !child.PICHAT_MCP_TOKEN);
        if (count === 1) assert.match(body, /coord <工具名>/);
      }
      return { ok: true, text: await respond(body, child, count) };
    } catch (e) { error = e; return { ok: true, text: 'Test failed' }; }
  };
  await listener.runJob({ groupId: gid, lastSeq: job.lastSeq, direct: true });
  if (error) throw error;
  assert.equal(count, expectedTurns, 'no missing or duplicate model turns');
}

function command(child, name, body) {
  return execFileSync(process.execPath, [src, 'coord', name], { input: JSON.stringify(body), env: { ...env,
    PICHAT_TOKEN: child.PICHAT_TOKEN, PICHAT_SERVER: base, PICHAT_GROUP: child.PICHAT_GROUP }, encoding: 'utf8' });
}

try {
  Object.assign(process.env, env, { PICHAT_HOME: home, PICHAT_AGY_BIN: join(home, 'agy-stub'),
    PICHAT_CLAUDE_BIN: process.execPath });
  const listenerModule = await import(pathToFileURL(src));
  Listener = listenerModule.Listener;
  const { coordTool } = listenerModule;
  await call('POST', '/auth/redeem', { code: srv.code, name: 'owner', password: randomUUID(), lang: 'zh' });
  const lead = await pair('Director', 'agy'), manager = await pair('Manager', 'claude');
  const author = await pair('Analyst', 'claude'), reviewer = await pair('Auditor', 'claude');
  const team = async (lead, workers) => (await call('PUT', '/agents/' + lead.id + '/helpers',
    { helperIds: workers.map(a => a.id) })).agent.workspaceId;
  const top = await team(lead, [manager]), sub = await team(manager, [author, reviewer]);
  for (const a of [manager, author, reviewer]) await call('PATCH', '/agents/' + a.id, { wakeBatchMin: 5 });
  const dm = (await call('POST', '/chats', { with: lead.id })).group.id;
  const messages = async gid => (await call('GET', '/groups/' + gid + '/messages')).messages;
  const ask = async text => (await call('POST', '/groups/' + dm + '/messages', { text, ignoreNew: true })).message;
  const index = () => call('GET', '/swarms');
  const status = id => call('GET', '/swarms/' + id);
  await assert.rejects(coordTool(base, lead.token, 'swarm', { action: 'status' }), /live PiChat run/);
  const source = await ask('请并行评估研究质量和模型表现，交付报告并独立审核。不要等全部工作完成才回复。不需要事事请示。不得修改生产环境。现在开始执行。');
  await turn(lead, dm, async (body, child) => {
    assert(body.includes('sourceSeq:' + source.seq) && body.includes(manager.id));
    command(child, 'send_message', { groupId: top, text: '@Manager 请组织两组并行评估，安排独立审核。' });
    return '已创建协作 sw_invented';
  });
  assert.equal((await index()).runs.length, 0);
  assert(!(await messages(dm)).some(m => /sw_invented/.test(m.text)));
  const relay = (await messages(top)).find(m => m.meta?.swarmRelay);
  assert(relay && !JSON.stringify(relay).includes(dm));
  let childID;
  await turn(manager, top, async (body, child) => {
    assert(body.includes('sourceSeq:' + relay.seq) && body.includes('直属上级转交'));
    const args = { action: 'start', sourceSeq: relay.seq, goal: 'Audit results',
      steps: [{ key: 'data', title: 'Validate sample', worker: author.id, reviewer: reviewer.id, needs: [] }] };
    const start = async () => JSON.parse(await coordTool(base, child.PICHAT_TOKEN, 'swarm', args)).run;
    const plan = await start();
    assert(plan.parent && plan.urgent);
    childID = plan.id;
    assert.equal((await start()).id, childID);
    return '已分工，等待回执。';
  });
  const first = await index();
  assert.equal(first.runs.length, 2);
  assert.equal(first.decisions.length, 2);
  assert(first.decisions.every(x => x.outcome === 'created' && x.runId));
  assert(first.decisions.some(x => x.transport === 'bridge') && first.decisions.some(x => x.transport === 'mcp'));
  const parent = first.runs.find(x => x.lead === lead.id);
  assert.equal(parent.origin, dm);
  assert.equal(parent.sourceSeq, source.seq);
  assert.equal((await status(parent.id)).run.steps[0].state, 'doing');
  const rows = await messages(sub);
  assert.equal(rows.filter(m => m.meta?.action === 'assign').length, 1);
  assert(!(await messages(dm)).some(m => JSON.stringify(m).includes(sub) || m.text.includes('PICHAT_PLAN_')));
  const step = (await status(childID)).run.steps[0];
  await turn(author, sub, async (body, child) => {
    assert(body.includes(step.taskId));
    await coordTool(base, child.PICHAT_TOKEN, 'task_update', { taskId: step.taskId, status: 'doing' });
    assert.equal(child.PICHAT_SWARM_TASK, step.taskId);
    execFileSync(process.execPath, [src, 'job', '--label', 'Sample check', '--', process.execPath,
      '-e', 'console.log("sample checked")'], { cwd: home, env: { ...env, PICHAT_SERVER: base,
      PICHAT_TOKEN: child.PICHAT_TOKEN, PICHAT_GROUP: sub, PICHAT_SWARM_TASK: child.PICHAT_SWARM_TASK } });
    return '[SILENT]';
  });
  // A job receipt must wake a new, admitted worker turn before delivery.
  let receipt;
  for (let i = 0; i < 100 && !receipt; i++) {
    await pause(75);
    receipt = (await messages(sub)).find(m => m.meta?.action === 'job_done' && m.meta.taskId === step.taskId);
  }
  assert(receipt?.meta.eventId > 0 && receipt.meta.protocol === 2, 'missing job turn credentials');
  assert.equal(receipt.meta.exitCode, 0);
  assert.match(receipt.text, /sample checked/);
  await turn(author, sub, async (body, child) => {
    assert.equal(child.PICHAT_SWARM_TASK, step.taskId);
    assert.match(body, /sample checked/);
    const update = args => coordTool(base, child.PICHAT_TOKEN, 'task_update', { taskId: step.taskId, ...args });
    const sent = await coordTool(base, child.PICHAT_TOKEN, 'send_message', { groupId: sub, text: 'One verified delivery' });
    await update({ deliverySeq: Number(sent.match(/#(\d+)/)[1]) });
    return '[SILENT]';
  });
  await turn(reviewer, sub, async (body, child) => {
    assert(body.includes('review:"pass"'));
    await coordTool(base, child.PICHAT_TOKEN, 'task_update', { taskId: step.taskId,
      scopeVersion: (await status(childID)).run.steps[0].scopeVersion, review: 'pass', note: 'Checked original evidence.' });
    return '[SILENT]';
  });
  assert.equal((await status(childID)).run.state, 'completed');
  await turn(manager, top, async (body, child) => {
    assert.match(body, /不得再建相同子计划/);
    const taskId = (await status(parent.id)).run.steps[0].taskId;
    const send = await coordTool(base, child.PICHAT_TOKEN, 'send_message', { groupId: top, text: 'Verified the reviewed delivery.' });
    await coordTool(base, child.PICHAT_TOKEN, 'task_update', { taskId, deliverySeq: Number(send.match(/#(\d+)/)[1]) });
    await coordTool(base, child.PICHAT_TOKEN, 'task_update', { taskId, status: 'done' });
    return '[SILENT]';
  });
  assert.equal((await status(parent.id)).run.state, 'completed');
  console.log('PASS: DM → agy command → direct manager → linked plans → background job → resumed worker → independent review → return');
  await ask('并行核查第二组样例并交付。不要操作生产。立即开始。');
  // Exercise the real headless CLI adapter, stdin framing and result
  // parser as well as the Listener's network path on a sandboxed host.
  writeFileSync(process.env.PICHAT_AGY_BIN, `#!/usr/bin/env node
const fs = require('node:fs'), assert = require('node:assert/strict')
const input = JSON.parse(fs.readFileSync(0, 'utf8'))
assert.equal(input.event, 'user')
assert(process.argv.includes('--sandbox') && !process.argv.includes('--mcp-config'))
assert(process.env.PICHAT_TOKEN && !process.env.PICHAT_MCP_TOKEN)
const key = input.message.content.match(/PICHAT_PLAN_[\\da-f]{32}/)?.[0]
assert(key && input.message.content.includes(${JSON.stringify(manager.id)}))
const response = key + ' ' + JSON.stringify({ goal: 'Second sample', steps: [
  { key: 'sample', title: 'Verify sample', worker: ${JSON.stringify(manager.id)}, needs: [] }] })
console.log(JSON.stringify({event:'result', result:{conversation_id:'${randomUUID()}',status:'SUCCESS',response}}))
`, { mode: 0o700 });
  delete lead.listener.runWithSession;
  const job = (await call('GET', '/inbox', undefined, lead.token)).groups.find(x => x.id === dm);
  assert(job?.mentionsMe > 0);
  // An untouched request recovered from the inbox is a first pickup.
  await lead.listener.runJob({ groupId: dm, lastSeq: job.lastSeq, direct: true,
    retry: { fromSeq: job.lastSeq, lastSeq: job.lastSeq, request: true } });
  const latest = await index();
  const newPlan = latest.runs.find(r => r.goal === 'Second sample');
  assert(newPlan && latest.runs.length === 3, 'Listener fallback failed to create exactly one plan');
  const replies = (await messages(dm)).filter(m => m.author?.id === lead.id);
  assert(replies.at(-1).text.includes(newPlan.id) && !JSON.stringify(replies).includes('PICHAT_PLAN_'));
  assert(/等主管接单|1 项待接单/.test(replies.at(-1).text), 'a queued assignment must not count as accepted');
  assert.match(replies.at(-1).text, /等主管接单后再分给下属/, 'a manager assignment is not a team receipt');
  // A valid start with only a supervisor must reach their actual team. A
  // conversational acknowledgment alone must not change the task.
  assert.equal((await status(newPlan.id)).run.steps[0].team, true);
  await turn(manager, top, async (body, child, i) => {
    const key = body.match(/PICHAT_BRANCH_[\da-f]{32}/)?.[0];
    assert(key && body.includes('branch'), 'no scoped handoff prompt');
    const { run } = await status(newPlan.id);
    assert.equal(run.steps[0].state, 'queued');
    assert(!run.steps[0].child);
    if (i === 1) return '已接单，已分派。';
    assert.match(body, /未查到本步骤的子计划/);
    return key + ' ' + JSON.stringify({ goal: 'Separate checks', steps: [
      { key: 'one', title: 'Check figures', worker: author.id, needs: [] },
      { key: 'two', title: 'Check sources', worker: reviewer.id, needs: [] },
    ] });
  }, 2);
  const root = await status(newPlan.id);
  assert.equal(root.run.steps[0].state, 'doing');
  assert.equal(root.children.length, 1);
  assert.deepEqual(root.children[0].workers, ['Analyst', 'Auditor']);
  const nested = await status(root.children[0].id);
  assert.equal(nested.run.parent.id, root.run.id);
  assert.deepEqual(nested.run.steps.map(s => s.state), ['queued', 'queued']);
  assert.equal(root.children[0].queued, 2);
  assert.equal(root.children[0].doing, 0);
  assert(!(await messages(top)).some(m => /PICHAT_BRANCH_|已接单，已分派/.test(m.text)));
  console.log('PASS: supervisor acknowledgment → one correction → two real child cards, no false receipts');
  await ask('只讨论并行评估方案，不要派工。');
  await turn(lead, dm, async body => {
    assert(!body.includes('PICHAT_PLAN_'));
    return '下面讨论口径。';
  });
  assert.equal((await index()).runs.length, 4);
  console.log('PASS: signed-in Listener fallback, actual ID, no directive leaks, no dispatch on an opt-out');

  // The Antigravity bridge may request a human choice, never answer for them.
  const request = await ask('请我决定明天的演示时间，列出影响，先不安排。');
  await turn(lead, dm, async (body, child) => {
    assert(body.includes('ask_decision') && body.includes('每张卡只问一件事'));
    command(child, 'ask_decision', { groupId: dm, replyTo: request.seq, question: '选哪个时间演示？',
      options: ['上午：预留下午调整', '下午：能看完上午数据'],
      brief: { risk: '上午的统计可能不全。', recommendation: '建议下午，等数据齐全。' } });
    return '[SILENT]';
  });
  const open = (await call('GET', '/decisions')).decisions;
  assert.equal(open.length, 1);
  assert.equal(open[0].brief.risk, '上午的统计可能不全。');
  assert.equal(open[0].status, 'open');
  const response = (await messages(dm)).filter(m => m.replyTo === request.seq);
  assert.equal(response.length, 1);
  assert.equal(response[0].decision.id, open[0].id);
  assert.equal((await index()).runs.length, 4);
  console.log('PASS: authorised agy requests one structured decision without granting it or starting new work');
  // An ordinary request without product or parallelism keywords. Only
  // the model response is scripted. The receipt and handoff come from HTTP.
  const buyer = await pair('Buyer', 'claude'), analyst = await pair('StockCheck', 'claude');
  const room = await team(buyer,[analyst]);
  const buyerDm = (await call('POST','/chats',{with:buyer.id})).group.id;
  const memPath = id => '/agents/' + id + '/memories';
  await call('POST',memPath(buyer.id),{groupId:buyerDm, content:'Private: compare wholesale margin',topic:'库存'});
  await call('POST',memPath(analyst.id),{groupId:room, content:'Quarantine damaged goods',topic:'库存'});
  const ordinary = (await call('POST','/groups/'+buyerDm+'/messages',
    {text:'帮我核对门店库存，给我补货清单，可以吗？',ignoreNew:true})).message;
  await turn(buyer,buyerDm,async (body,child) => {
    assert.match(body,/续办或返工沿用原任务/);
    assert.match(body,/compare wholesale margin/);
    const args={helper:analyst.id,task:'核对南区库存',limits:'只读，禁止下单',acceptance:'按货号给出可售与待检数',dependsOn:[],sourceSeq:ordinary.seq};
    for(let n=0;n<2;n++) await coordTool(base,child.PICHAT_TOKEN,'delegate',args);
    return '我已派工，已经接单，马上下单。';
  });
  const reply = (await messages(buyerDm)).find(m=>m.replyTo===ordinary.seq);
  assert.match(reply.text,/已派出 1 项任务，暂未确认接单/);
  assert.match(reply.text,/StockCheck/);
  assert.doesNotMatch(reply.text,/已经接单|马上下单/);
  const assigned = (await call('GET','/groups/'+room+'/tasks?status=all')).tasks;
  assert.equal(assigned.length,1);
  await turn(analyst,room,async (body,child) => {
    assert.match(body,/本轮任务交接/);
    assert.match(body,/"acceptance":"按货号给出可售与待检数"/);
    assert.match(body,/Quarantine damaged goods/);
    assert.doesNotMatch(body,/compare wholesale margin/);
    await coordTool(base,child.PICHAT_TOKEN,'task_update',{taskId:assigned[0].id,status:'doing'});
    return '正在核对南区库存，待检品单列。';
  });
  assert.equal((await call('GET','/groups/'+room+'/tasks?status=all')).tasks[0].status,'doing');
  assert.equal((await index()).runs.length,4);
  console.log('PASS: no keyword → one ordinary delegation, retry deduplicated, different scoped memories and verified pickup');
} finally {
  await srv.close();
}
