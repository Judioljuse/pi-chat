import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  anchored,
  buildGoals,
  executionSummary,
  goalRank,
  goalStructure,
  goalType,
  readableProgress,
  RECENT_CLOSED_MS,
  workTitle,
} from './work-goals.ts'
import { normalizeTasks } from './tasks.ts'

const tasks = (...rows) =>
  normalizeTasks(
    rows.map(([id, title, extra]) => ({ id, groupId: 'home', title, status: 'todo', createdAt: 10, updatedAt: 11, ...extra })),
  )
const step = (key, title, worker, state, taskId, extra) => ({ key, title, worker, state, taskId, needs: [], ...extra })
const plan = (id, groupId, lead, goal, steps, extra) => ({
  id,
  groupId,
  lead,
  goal,
  state: 'running',
  steps,
  updatedAt: 30,
  names: { head: '总指挥', lead: '研究主管', sales: '销售组', audit: '审核组', fees: '费用组' },
  ...extra,
})
const snapshot = (tasks, plans = [], dispatch = {}) => ({ tasks, plans, dispatch })
const group = (d, questions = []) => buildGoals(d, questions, 1000)
function tree() {
  const top = plan('parent', 'home', 'head', '核对销售和费用', [
    step('A', '安排核对', 'lead', 'doing', 't1', { team: true, child: 'child' }),
    step('B', '核对差额', 'audit', 'waiting', undefined, { needs: ['A'] }),
  ])
  const child = plan(
    'child',
    'lab',
    'lead',
    '汇总两份原件',
    [step('S', '核对销售', 'sales', 'queued', 't2', { due: 3300 }), step('F', '核对费用', 'fees', 'queued', 't3', { due: 2200 })],
    { parent: { id: top.id, groupId: top.groupId, step: 'A', taskId: 't1' } },
  )
  return snapshot(
    tasks(
      ['t1', '安排核对', { swarmId: 'parent', status: 'doing' }],
      ['t2', '核对销售', { swarmId: 'child', groupId: 'lab' }],
      ['t3', '核对费用', { swarmId: 'child', groupId: 'lab' }],
    ),
    [child, top],
    { t2: 'sent', t3: 'sent' },
  )
}
test('one goal for a two-level delegation, with no invented tasks, starts or delivery times', () => {
  const d = tree()
  const [g, extra] = group(d)
  assert.equal(extra, undefined)
  assert.deepEqual(
    g.parts.map((p) => [p.phase, p.depth]),
    [
      ['delegated', 0],
      ['queued', 1],
      ['queued', 1],
      ['waiting', 0],
    ],
  )
  assert.deepEqual(g.parts[3].depends, ['安排核对'])
  assert.equal(g.tasks.length, 3)
  assert.equal(g.id, 'parent')
  assert.equal(g.lead, '总指挥')
  assert.equal(g.check, 2200)
  assert.equal(g.phase, 'queued')
  assert.match(g.summary, /销售组、费用组.*等待接单/)
  assert.doesNotMatch(g.summary, /正在|进行中|完成|交付|总指挥|研究主管/)
  assert.ok(['child', 't1', 't2', 't3'].every((id) => anchored(g, id)))
  assert.equal(anchored(g, 'S'), false)
  assert.equal(goalRank(g), 2)
})
test('only valid parent/child links and explicit same-group prefixes can join work', () => {
  const d = tree()
  d.plans[0].parent.step = 'obsolete'
  assert.equal(group(d).length, 2)
  d.plans[0].parent.step = 'A'
  d.plans[0].parent.groupId = 'foreign'
  assert.equal(group(d).length, 2)
  d.plans[0].parent.groupId = 'home'
  d.plans[0].lead = 'replacement'
  assert.equal(group(d).length, 2)
  d.plans[0].lead = 'lead'
  d.tasks[1].groupId = 'other'
  assert.equal(group(d).length, 2)
  const rows = tasks(
    ['root', '【周报】核对进展', { createdAt: 1 }],
    ['first', '【周报·正文】核对销售', { createdAt: 2, status: 'doing' }],
    ['other', '【周报·正文】核对销售', { groupId: 'other' }],
    ['same', '核对销售', { sourceSeq: 22 }],
    ['same2', '核对销售', { sourceSeq: 22 }],
  )
  const a = group(snapshot(rows.reverse()))
  assert.equal(a.length, 4)
  assert.equal(a.find((g) => anchored(g, 'first')).id, 'root')
  assert.equal(a.find((g) => anchored(g, 'first')).tasks.length, 2)
  assert.equal(workTitle('【周报·正文】核对销售'), '核对销售')
})
test('adoption connects an existing workstream, a plan and a pending decision once', () => {
  const d = tree()
  d.tasks[0].title = '【季度核对·计划】安排核对'
  d.tasks.push(...tasks(['existing', '【季度核对·初稿】修改清单']))
  const q = { id: 'q', status: 'open', groupId: 'lab', taskId: 't2', question: '有两张发票未到，先交初稿吗？' }
  const [g] = group(d, [q, { ...q, groupId: 'another' }, { ...q, status: 'answered' }])
  assert.equal(g.title, '季度核对')
  assert.equal(g.decisions.length, 1)
  assert.equal(g.phase, 'decision')
  assert.equal(g.summary, q.question)
  assert.equal(g.tasks.length, 4)
  assert.equal(new Set(g.parts.map((p) => p.key)).size, 5)
  assert.ok(anchored(g, 'parent'))
  assert.equal(group(d, [{ ...q, status: 'answered' }])[0].phase, 'queued')
  assert.equal(goalRank(g), 0)
})
test('notification, acceptance, new progress, review, return and evidence loss are separate states', () => {
  const d = tree()
  const s = d.plans[0].steps[0]
  d.dispatch.t2 = 'pending'
  d.dispatch.t3 = 'pending'
  assert.equal(group(d)[0].phase, 'pending')
  d.dispatch.t2 = 'held'
  assert.equal(group(d)[0].phase, 'held')
  d.dispatch.t2 = 'sent'
  s.state = 'doing'
  d.tasks[1].progress = '已核实 12 月的退款，等两笔发票'
  d.tasks[1].progressAt = 100
  s.progress = '旧进度'
  s.progressAt = 10
  assert.match(group(d)[0].summary, /销售组.*已核实/)
  s.state = 'blocked'
  d.tasks[1].blockedBy = '发票中没有订单号'
  assert.match(group(d)[0].summary, /销售组.*发票中没有订单号/)
  d.tasks[1].blockedBy = ''
  s.state = 'review'
  s.reviewer = 'audit'
  assert.match(group(d)[0].summary, /等 审核组 审核/)
  s.state = 'ready_rework'
  assert.equal(group(d)[0].phase, 'rework')
  s.state = 'ready_review'
  s.reason = 'approval_declined'
  assert.match(group(d)[0].summary, /已拒绝/)
  s.reason = 'approval_pending'
  assert.equal(group(d)[0].phase, 'approval')
  s.state = 'done'
  d.tasks[1].freezeReason = '上游的交付已撤回'
  assert.equal(group(d)[0].phase, 'stale')
  d.tasks[1].freezeReason = ''
  d.plans[0].steps[1].state = 'done'
  d.plans[0].state = 'completed'
  assert.equal(group(d)[0].phase, 'returned')
  assert.equal(group(d)[0].check, 0)
  d.plans[1].state = 'paused'
  assert.equal(group(d)[0].phase, 'paused')
  d.plans[1].state = 'cancelled'
  assert.equal(group(d)[0].phase, 'cancelled')
})
test('a manager with no branch cannot imply worker activity or completion', () => {
  const d = tree()
  d.plans = d.plans.slice(1)
  d.tasks = d.tasks.slice(0, 1)
  const [g] = group(d)
  assert.equal(g.phase, 'splitting')
  assert.match(g.summary, /研究主管.*等待安排下属/)
  assert.deepEqual(
    g.parts.map((x) => x.phase),
    ['splitting', 'waiting'],
  )
  d.plans[0].steps[0].state = 'waiting'
  d.plans[0].steps[0].reason = 'quota'
  assert.equal(group(d)[0].phase, 'blocked')
  assert.match(group(d)[0].summary, /额度/)
})
test('old identifiers are secondary to facts, while times, uncertainty and denials remain intact', () => {
  assert.equal(readableProgress('未通过：12:30 再核对成本'), '未通过：12:30 再核对成本')
  assert.equal(readableProgress('18:00 能交初稿，结论尚未核实'), '18:00 能交初稿，结论尚未核实')
  assert.equal(readableProgress('sw_1234567890 | #123 · 销售已核对，缺两笔发票'), '销售已核对，缺两笔发票')
  assert.equal(readableProgress('{"code":"done"}'), '')
  assert.equal(readableProgress('job=123 sha=123 state=ok'), '')
  const d = snapshot(tasks(['quiet', '核对金额', { status: 'doing', progress: 'task=12 sha=123', nextCheckAt: 800 }]))
  const [g] = group(d)
  assert.match(g.summary, /尚无进度说明/)
  assert.equal(g.check, 0)
  assert.equal(g.tasks[0].progress, 'task=12 sha=123')
})

test('two separate requests in one workstream keep their own progress under the original chat messages', () => {
  const d = snapshot(
    tasks(
      ['a', '【月报·费用】查发票', { sourceSeq: 10, status: 'done', deliverySeq: 12 }],
      ['b', '【月报·销售】等退款', { sourceSeq: 24, status: 'blocked', blockedBy: '缺少两笔退款记录' }],
    ),
  )
  assert.equal(group(d).length, 1)
  const chat = buildGoals(d, [], 1000, true)
  assert.equal(chat.length, 2)
  assert.equal(chat.find((g) => g.tasks[0].sourceSeq === 10).phase, 'done')
  assert.equal(chat.find((g) => g.tasks[0].sourceSeq === 24).phase, 'blocked')
  assert.equal(buildGoals(tree(), [], 1000, true).length, 1)
})

test('a pause or a missing lease never claims a process exited', () => {
  assert.equal(executionSummary([{ state: 'paused' }]), '')
  const states = executionSummary([
    { execution: { running: 1, stopping: 1 } },
    { execution: { running: 2, unknown: 1, ended: 2 } },
  ])
  assert.match(states, /3 项外部作业/)
  assert.match(states, /已请求停止 1 项/)
  assert.match(states, /1 项未收到退出回执/)
  assert.match(states, /已收到 2 项作业的结束回执/)
})

test('v1.22 decouples permanent buckets and cross-goal dependsOn while keeping parent/review links', () => {
  const rows = tasks(
    ['b1', '【运行保障】巡检交易网关', { status: 'blocked', blockedBy: '缺日志' }],
    ['b2', '【运行保障】升级依赖库', { status: 'doing' }],
    ['dep1', '准备行情数据', { status: 'doing' }],
    ['dep2', '因子回测', { status: 'todo', dependsOn: ['dep1'] }],
    ['p1', '季度总结', { status: 'doing' }],
    ['p2', '核对现金流', { status: 'todo', parentTaskId: 'p1' }],
    ['p3', '复核现金流', { status: 'todo', reviewOf: 'p2' }],
    ['c1', '已作废旧卡', { status: 'cancelled', cancelReason: '重复创建' }],
  )
  const gs = buildGoals(snapshot(rows), [], 1000)
  // b1 and b2 must NOT merge under permanent bucket 运行保障
  assert.notEqual(gs.find((g) => anchored(g, 'b1')).id, gs.find((g) => anchored(g, 'b2')).id)
  // dep1 and dep2 must NOT merge via dependsOn, and dep2 should expose externalDeps
  const gDep1 = gs.find((g) => anchored(g, 'dep1'))
  const gDep2 = gs.find((g) => anchored(g, 'dep2'))
  assert.notEqual(gDep1.id, gDep2.id)
  assert.equal(gDep2.externalDeps?.length, 1)
  assert.equal(gDep2.externalDeps[0].id, 'dep1')
  assert.equal(gDep2.externalDeps[0].goalId, gDep1.id)
  // p1, p2, p3 MUST merge via parentTaskId and reviewOf
  const gP = gs.find((g) => anchored(g, 'p1'))
  assert.equal(gP.tasks.length, 3)
  assert.ok(anchored(gP, 'p2') && anchored(gP, 'p3'))
  // cancelled goes into recentClosed when completed within 3 days, or history when older
  const gC = gs.find((g) => anchored(g, 'c1'))
  assert.equal(gC.phase, 'cancelled')
  assert.equal(gC.section, 'recentClosed')
})

test('v1.23 splits closed goals at 3 days and exposes structure and task type classifiers', () => {
  const now = 20 * 86400000
  const recent = now - (RECENT_CLOSED_MS - 3600_000)
  const old = now - (RECENT_CLOSED_MS + 3600_000)
  const rows = tasks(
    ['d_recent', '近期完成', { status: 'done', doneAt: recent, updatedAt: recent, lastActiveAt: recent }],
    ['d_old', '较早完成', { status: 'done', doneAt: old, updatedAt: old, lastActiveAt: old }],
    ['rec', '每日巡检', { status: 'todo', recurrence: 'daily 09:30', updatedAt: now }],
    ['sw', '协作排查', { status: 'doing', swarmId: 'sw_1', updatedAt: now }],
    ['line_a', '【优化·拆解】分析耗时', { status: 'doing', updatedAt: now }],
    ['line_b', '【优化·复核】核验结果', { status: 'todo', updatedAt: now }],
  )
  const gs = buildGoals(snapshot(rows), [], now)
  const byId = (id) => gs.find((g) => anchored(g, id))
  assert.equal(byId('d_recent').section, 'recentClosed')
  assert.equal(byId('d_old').section, 'history')
  assert.equal(goalType(byId('rec')), 'recurring')
  assert.equal(goalType(byId('sw')), 'swarm')
  assert.equal(goalType(byId('d_recent')), 'normal')
  assert.equal(goalStructure(byId('line_a')), 'line')
  assert.equal(goalStructure(byId('d_recent')), 'single')
})

test('v1.25 merges cross-group tasks and multi-round child Swarms under one workstreamId', () => {
  const top = plan('sw_top', 'neon_ws', 'head', 'LightGBM 研究', [
    step('main', '统筹多因子主线', 'lead', 'doing', 't_top', { child: 'sw_p2', children: ['sw_p1', 'sw_p2'] }),
  ], { workstreamId: 'ws_lgbm' })
  const p1 = plan('sw_p1', 'cmd_ws', 'lead', '阶段一', [
    step('s1', '因子体检', 'sales', 'done', 't_1a'),
  ], { parent: { id: 'sw_top', groupId: 'neon_ws', step: 'main', taskId: 't_top' }, workstreamId: 'ws_lgbm' })
  const p2 = plan('sw_p2', 'cmd_ws', 'lead', '阶段二', [
    step('s2', '受控实验', 'sales', 'doing', 't_2a'),
  ], { parent: { id: 'sw_top', groupId: 'neon_ws', step: 'main', taskId: 't_top' }, workstreamId: 'ws_lgbm' })
  const rows = tasks(
    ['t_top', '统筹多因子主线', { groupId: 'neon_ws', swarmId: 'sw_top', workstreamId: 'ws_lgbm', status: 'doing' }],
    ['t_1a', '因子体检', { groupId: 'cmd_ws', swarmId: 'sw_p1', status: 'done' }],
    ['t_2a', '受控实验', { groupId: 'cmd_ws', swarmId: 'sw_p2', status: 'doing' }],
    ['t_del', '直派独立复算', { groupId: 'cmd_ws', workstreamId: 'ws_lgbm', status: 'doing' }],
  )
  const gs = buildGoals(
    { tasks: rows, plans: [top, p1, p2], dispatch: {}, workstreams: [{ id: 'ws_lgbm', ownerId: 'u', title: '多因子与 LightGBM 主线', summary: '', status: 'active', createdBy: 'u', createdAt: 1, updatedAt: 2 }] },
    [],
    1000,
  )
  assert.equal(gs.length, 1)
  assert.equal(gs[0].id, 'ws_lgbm')
  assert.equal(gs[0].title, '多因子与 LightGBM 主线')
  assert.equal(gs[0].kind, 'line')
  assert.equal(gs[0].tasks.length, 4)
  assert.equal(gs[0].plans.length, 3)
  assert.equal(goalStructure(gs[0]), 'line')
})

test('v1.22 uses lastActiveAt aging and protects running jobs and future notBefore', () => {
  const now = 20 * 86400000
  const old = 1 * 86400000
  const rows = tasks(
    ['stale', '陈旧阻塞卡', { status: 'blocked', blockedBy: '缺凭证', createdAt: old, updatedAt: now, lastActiveAt: old }],
    ['job', '长跑回测', { status: 'doing', createdAt: old, updatedAt: old, lastActiveAt: old, hasRunningJob: true }],
    ['future', '晚间发布', { status: 'todo', createdAt: old, updatedAt: old, lastActiveAt: old, notBefore: now + 3600000 }],
    ['paused', '历史冻结卡', { status: 'todo', createdAt: now, updatedAt: now, lastActiveAt: now, dispatchState: 'legacy_paused' }],
    ['brk', '熔断卡', { status: 'doing', createdAt: now, updatedAt: now, lastActiveAt: now, dispatchState: 'escalated' }],
  )
  const gs = buildGoals(snapshot(rows), [], now)
  const byId = (id) => gs.find((g) => anchored(g, id))
  assert.equal(byId('stale').inactive, true)
  assert.equal(byId('stale').section, 'history')
  assert.equal(byId('job').inactive, false)
  assert.equal(byId('job').section, 'active')
  assert.equal(byId('future').inactive, false)
  assert.equal(byId('future').section, 'active')
  assert.equal(byId('paused').section, 'history')
  assert.equal(byId('brk').section, 'attention')
})
