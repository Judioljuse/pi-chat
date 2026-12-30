import test from 'node:test';
import assert from 'node:assert/strict';
import { buildPrompt, coordTool, handoffReply, handoffState, needsHandoffFollowup, planReply, planningMode, readBranch, readPlan, swarmGoal, teamHandoff } from './pichat-listen.mjs';

const me = 'a_lead';
const group = { id: 'g_project', kind: 'dm', name: 'research', members: [], builtinTools: ['swarm', 'delegate', 'task_update', 'send_message'] };
const human = text => ({ kind: 'text', seq: 81, author: { kind: 'human', id: 'u_1', canCommandYou: true }, text, new: true });
const prompt = (trigger, options = {}) => buildPrompt({ trigger, group, me, nonce: 'abcd', tier: 'project', msgs: [trigger],
  myNick: 'Lead', tools: false, agent: 'agy', cwd: '/repo', bot: { helpers: [{ id: 'a_q', name: 'Research' }] }, ...options });
const key = 'PICHAT_PLAN_0123456789abcdef0123456789abcdef';

test('planning recognises a long multi-track audit despite unrelated negative constraints', () => {
  const text = `请全面评估研究质量，检查样本外结果、交易成本和证据边界。
${'请给出评估依据、结果和可复现说明，交付时附证据索引。\n'.repeat(28)}
按现有分工开展，能同时推进的工作尽量同时推进。负责人自主协调，不需要事事请示我。
关键结果要独立审核。不符合条件的退回修订，不能简单汇总。不得修改生产环境，不要执行真实交易。
先回复安排和预计交付时间，不要等全部工作完成才回复。现在开始执行。`;
  assert.equal(swarmGoal(human(text)), 'parallel');
  for (const veto of ['不要派工', '先只讨论方案', '先不要启动新的协作', '等我确认再做', '别让其他人参与',
    '你自己处理', 'Do not delegate', 'Do not start a swarm', 'Plan only']) {
    assert.equal(planningMode(human(text + '\n' + veto)), 'declined', veto);
  }
  assert.equal(planningMode(human('[Swarm] 进展如何？')), 'continuation');
  assert.equal(planningMode(human('怎么使用并行研究工具？')), 'continuation');
  assert.equal(planningMode(human('> [Swarm] 开始研究\n今天什么天气？')), '');
  assert.equal(swarmGoal(human('Build and independently review it. Do not touch production.')), 'parallel');
  assert.equal(swarmGoal(human('请独立审核这份报告。不要操作生产环境。')), 'parallel');
  assert.equal(swarmGoal(human('请并行核查样本。不需要等我批准。')), 'parallel');
  assert.equal(swarmGoal(human("Run checks in parallel. Don't wait for my confirmation. Do not execute live trades.")), 'parallel');
  assert.equal(planningMode(human('请并行核查。不用等我批准，但不要派工。')), 'declined');
});

test('Antigravity only sees the live bridge on an eligible turn and a server-linked handoff still uses its local sequence', () => {
  const trigger = human('请并行评估数据和交易成本。');
  const opts = { bridge: true, planning: { outcome: 'planning', key } };
  const text = prompt(trigger, opts);
  for (const hint of ['coord <工具名>', 'a_q', 'sourceSeq:81', 'run.id', key]) assert(text.includes(hint), hint);
  assert.doesNotMatch(text, /本次不能中途发消息/);
  assert.doesNotMatch(prompt(trigger, { ...opts, tier: 'restricted' }), /coord <工具名>|PICHAT_PLAN_|sourceSeq:81/);
  assert.doesNotMatch(prompt(trigger), /coord <工具名>|PICHAT_PLAN_|sourceSeq:81/);
  const blocked = prompt(trigger, { planning: { outcome: 'disabled' } });
  assert.match(blocked, /已停用/);
  assert.doesNotMatch(blocked, /PICHAT_PLAN_|sourceSeq:81/);
  const msg = { ...trigger, author: { ...trigger.author, kind: 'agent' }, text: '@lead 负责独立评估并交付' };
  assert.equal(swarmGoal(msg, me), '');
  msg.meta = { swarmRelay: { source: 81, agentId: me } };
  assert.equal(swarmGoal(msg, me), 'parallel');
  assert.match(prompt(msg, opts), /直属上级转交/);
  assert.equal(swarmGoal(msg, 'someone-else'), '');
  assert.equal(swarmGoal({ ...msg, seq: 82 }, me), '');
  assert.equal(swarmGoal({ ...msg, author: { ...msg.author, canCommandYou: false } }, me), '');
  assert.equal(swarmGoal({ ...msg, recalled: true }, me), '');
});

test('a proposal cannot choose an action or a different source and raw directives never become receipts', () => {
  const p = { goal: 'audit', steps: [{ key: 'a', title: 'first', worker: 'a_q', needs: [] }] };
  const line = key + ' ' + JSON.stringify(p);
  assert.deepEqual(readPlan(line, key, 81), { ...p, action: 'start', sourceSeq: 81 });
  for (const extra of [{ sourceSeq: 9 }, { action: 'cancel' }, { lead: 'a_other' }, { steps: [] }])
    assert.equal(readPlan(key + ' ' + JSON.stringify({ ...p, ...extra }), key, 81), null);
  for (const bad of [line + ' more', '> ' + line, key + ' {', 'other ' + line])
    assert.equal(readPlan(bad, key, 81), null);
  assert.equal(readPlan(line, 'PICHAT_PLAN_different', 81), null);
  for (const outcome of ['no_receipt', 'relayed', 'no_team', 'disabled', 'missing', 'other_action', 'unavailable']) {
    for (const text of [line, '已创建 sw_fake', 'I dispatched the plan']) {
      const reply = planReply({ outcome }, text, 'zh');
      assert(!reply.includes('sw_fake') && !reply.includes(key) && reply.length > 8);
    }
  }
  const confirmed = planReply({ outcome: 'created', runId: 'sw_actual' }, line, 'en');
  assert.match(confirmed, /sw_actual/);
  assert.doesNotMatch(confirmed, /PICHAT_PLAN_|a_q/);
});

test('coord refuses arbitrary tools and rejects absent run credentials before fetching', async () => {
  for (const tool of ['web_fetch', 'memory_write', 'api', 'shell', 'task_add', 'admin'])
    await assert.rejects(coordTool('ignored', 'ignored', tool, {}), /Invalid coordination request/);
  await assert.rejects(coordTool('ignored', '', 'swarm', {}), /Invalid coordination request/);
});

test('a supervisor proposal is scoped to an active, addressed system turn and cannot change the parent', () => {
  const handoff = { id: 'sw_bound', taskId: 't_delegate', step: 'team', revision: 2 };
  const turn = { allow: true, handoff };
  const meta = { type: 'swarm', commander: true, team: true, action: 'assign', swarmId: handoff.id,
    agentId: me, taskId: handoff.taskId, step: handoff.step };
  const trigger = { kind: 'system', meta };
  for (const change of [{ coordinator: true }, { review: true }, { inactive: true }, { action: 'peer' }, { team: false },
    { commander: false }, { agentId: 'a_other' }, { taskId: 't_other' }, { step: 'other' }, { swarmId: 'sw_other' }])
    assert.equal(teamHandoff(turn, { ...trigger, meta: { ...meta, ...change } }, me), null);
  assert.equal(teamHandoff(turn, { ...trigger, kind: 'text' }, me), null);
  assert.equal(teamHandoff({ ...turn, allow: false }, trigger, me), null);
  assert.equal(teamHandoff({ allow: true }, trigger, me), null);
  const h = teamHandoff(turn, trigger, me);
  assert.match(h.key, /^PICHAT_BRANCH_[a-f0-9]{32}$/);
  const cmd = { goal: 'verify', steps: [{ key: 'sample', worker: 'a_q', title: 'one area', needs: [] }] };
  const line = h.key + ' ' + JSON.stringify(cmd);
  assert.deepEqual(readBranch(line, h), { ...cmd, ...handoff, action: 'branch', accept: true });
  assert.equal(readBranch(line, teamHandoff(turn, trigger, me)), null);
  for (const extra of [{ action: 'start' }, { id: 'sw_tampered' }, { accept: false }, { revision: 3 }, { taskId: 't_bad' }, { sourceSeq: 42 }])
    assert.equal(readBranch(h.key + ' ' + JSON.stringify({ ...cmd, ...extra }), h), null);
  assert.equal(readBranch('prefix ' + line, h), null);
  const v = { key: 'team', taskId: h.taskId, worker: me, team: true, state: 'queued' };
  const run = { id: h.id, state: 'running', revision: 2, steps: [v] };
  assert.equal(handoffState({ run }, h, me), 'queued');
  v.state = 'doing';
  assert.equal(handoffState({ run }, h, me), 'doing');
  assert.equal(handoffState({ run, directionPending: true }, h, me), '');
  for (const edit of [{ revision: 3 }, { id: 'sw_bad' }, { state: 'paused' }, { steps: [{ ...v, deliverySeq: 99 }] }])
    assert.equal(handoffState({ run: { ...run, ...edit } }, h, me), '');
  v.child = 'sw_actual';
  assert.equal(handoffState({ run: { ...run, revision: 3 } }, h, me), 'linked');
  assert.equal(handoffState({ run }, h, 'a_other'), '');
});

test('a claim cannot replace a supervisor receipt, and a blocker must survive without another attempt', () => {
  const created = { runId: 'sw_actual', outcome: 'created', counts: { total: 1, queued: 1 }, teamStage: 'queued' };
  const text = planReply(created, 'sw_actual 主管已接单，下属已分派。', 'zh');
  assert.match(text, /等主管接单/);
  assert.match(text, /## 核查依据\n协作编号 sw_actual$/);
  assert.doesNotMatch(text.split('##')[0], /sw_actual/);
  assert.doesNotMatch(text, /已接单|已分派/);
  assert.match(planReply({ ...created, teamStage: 'doing' }, 'sw_fake assigned', 'en'), /still pending/);
  assert.match(planReply({ ...created, teamStage: 'linked' }, '已安排', 'zh'), /主管已分配工作.*原消息下/);
  assert.match(planReply(created, '必须先保留原件。', 'zh'), /保留原件/);
  const evidence = planReply(created, '协作编号：`sw_actual`。\n-3.8% 尚未复核。','zh');
  assert.match(evidence, /-3.8% 尚未复核/);
  assert.equal(evidence.match(/协作编号/g).length, 1);
  const conflict = planReply(created, 'sw_fake assigned\n缺少两张发票。', 'zh');
  assert.match(conflict,/缺少两张发票/);
  assert.doesNotMatch(conflict,/sw_fake/);
  for (const ack of ['【接单｜今天】', '已接单，已分派。', 'Assigned', '[SILENT]', '']) assert(needsHandoffFollowup(ack));
  for (const blocker of ['【接单｜通知】无法操作，接口返回 405。', '已接单，权限不足。', 'Accepted but blocked by a frozen input.']) {
    assert.equal(needsHandoffFollowup(blocker), false);
    const reply = handoffReply('queued', blocker, 'zh');
    assert.match(reply, /等主管接单/);
    assert.match(reply, /405|权限不足|blocked/);
  }
  assert.equal(handoffReply('linked', '已分派。', 'zh'), '[SILENT]');
  assert.match(handoffReply('doing', '已分派。', 'zh'), /尚未收到/);
  assert.match(handoffReply('', 'PICHAT_BRANCH_0123456789 {}', 'en'), /Unable to verify/);
  assert.equal(handoffReply('linked', '已接单。原件缺少签字。', 'zh'), '原件缺少签字。');
});

test('human-facing guidance stays on warm turns, respecting tools, permissions and older servers', () => {
  const request = human('先解释有哪些风险，暂时不要做。');
  const seen = {};
  const enabled = { ...group, builtinTools: [...group.builtinTools, 'ask_decision'] };
  const opts = { group: enabled, bridge: true, decisionBrief: true, seen };
  for (const text of [prompt(request, opts), prompt(request, opts), prompt(request, { ...opts, bridge: false, tools: true, agent: 'claude' })]) {
    assert.match(text, /每张卡只问一件事/);
    assert.match(text, /先单独核实过去的授权.*不附带 taskId 或 changes/);
    assert.match(text, /直接修正后重试/);
    assert.match(text, /给人看的消息、日报和报告附件/);
    assert.match(text, /核查依据/);
  }
  const english = prompt(request, { ...opts, lang: 'en' });
  assert.match(english, /One plain question per decision/);
  assert.match(english, /Verify past authorization separately/);
  assert.match(english, /Technical evidence/);
  const old = prompt(request, { ...opts, decisionBrief: false });
  assert.match(old, /question 分行写风险/);
  assert.doesNotMatch(old, /brief 里 impact/);
  for (const muted of [{ tier: 'restricted' }, { group }, { bridge: false, tools: false }])
    assert.doesNotMatch(prompt(request, { ...opts, ...muted }), /brief 里 impact/);
});
