import { test } from 'node:test'
import assert from 'node:assert/strict'
import { blockAge } from './task-age.ts'
import { normalizeTask, normalizeTasks, sortTasks } from './tasks.ts'
import { buildGoals, goalRank, partBlocker, quiet } from './work-goals.ts'
import { buildWorkstreams, lineFocus, parsePrefix, taskBlocker } from './workstream.ts'

const day = 86400000
const now = Date.parse('2026-12-01T10:00:00+08:00')
const card = (id, options = {}) => ({
  id,
  groupId: 'home',
  status: 'blocked',
  title: id,
  createdAt: now - 20 * day,
  updatedAt: now,
  ...options,
})
const goals = (...tasks) => buildGoals({ tasks: normalizeTasks(tasks), plans: [], dispatch: {} }, [], now)

test('time measures this block only, even after a new progress report', () => {
  for (const start of [0, now + 1, undefined, NaN]) assert.match(blockAge(start, now), /未知/)
  assert.match(blockAge(now - 59999, now), /不足 1 分钟/)
  assert.equal(blockAge(now - 60000, now), '已受阻 1 分钟')
  assert.equal(blockAge(now - 6 * 3600000, now), '已受阻 6 小时')
  const [g] = goals(
    card('invoice', { blockedAt: now - 13 * day, blockedBy: '还缺两张收据', progressAt: now, progress: '已请财务补齐' }),
  )
  assert.equal(blockAge(g.interruption.since, now), '已受阻 13 天')
  assert.equal(g.updated, now)
  assert.equal(g.summary, '还缺两张收据')
  const [unknown] = goals(card('legacy', { progress: '已交主管' }))
  assert.match(unknown.summary, /未写明原因/)
  assert.equal(unknown.interruption.since, 0)
  assert.equal(normalizeTask(card('released', { blockedAt: now - 10 * day, status: 'doing' })).blockedAt, 0)
})

test('current work first, even if a completed or reassigned sibling was just edited', () => {
  const [fresh, stale, watch, done] = goals(
    card('risk', {
      title: '【核对·原件】旧凭证',
      historyHint: 'evidence',
      blockedBy: '缺旧收据',
      updatedAt: now - 8 * day,
      nextCheckAt: now - day,
    }),
    card('moved', { title: '【核对·退款】旧分派', historyHint: 'handoff' }),
    card('over', { title: '【核对·财务】另一个任务', status: 'done' }),
    card('today', { title: '验证销售表', status: 'todo', updatedAt: now - 10 }),
    card('routine', { historyHint: 'watch', blockedBy: '按计划检查' }),
    card('done', { status: 'done' }),
  )
  assert.equal(fresh.id, 'today')
  assert.equal(stale.updated, now - 8 * day)
  assert.equal(stale.inactive, true)
  assert.equal(stale.phase, 'evidence')
  assert.match(stale.summary, /缺旧收据/)
  assert.equal(watch.phase, 'watch')
  assert(quiet(watch.phase))
  assert.equal(watch.interruption, undefined)
  assert.equal(watch.tasks[0].status, 'blocked')
  assert.deepEqual([fresh, stale, watch, done].map(goalRank), [3, 4, 5, 6])
  const [scheduled] = goals(card('scheduled', { updatedAt: now - 9 * day, nextCheckAt: now + day }))
  assert.equal(scheduled.inactive, false)
})

test('a real decision, review or frozen scope takes precedence over an old reading', () => {
  const t = card('open', { updatedAt: now - 14 * day, reading: { title: '确认项目费用', category: 'verify' } })
  const [question] = buildGoals(
    { tasks: normalizeTasks([t]), plans: [], dispatch: {} },
    [{ status: 'open', taskId: t.id, groupId: t.groupId, question: '是否继续？' }],
    now,
  )
  assert.equal(question.phase, 'decision')
  assert.equal(question.inactive, false)
  assert.equal(goalRank(question), 0)
  assert.equal(goals({ ...t, freezeReason: '附件改变' })[0].phase, 'stale')
  const [review] = goals(
    card('review', {
      status: 'doing',
      historyHint: 'review',
      deliverySeq: 5,
      independentReview: true,
      reading: { title: '复核发票', next: '等财务核对金额。' },
    }),
  )
  assert.equal(review.phase, 'review')
  assert.equal(review.summary, '等财务核对金额。')
})

test('resolve a referenced predecessor by subject, never by a machine code or another room’s title', () => {
  const prior = card('t_123456789', { title: '原付款记录', reading: { title: '年度付款明细' }, status: 'doing' })
  const waiting = card('receipt', { historyHint: 'prior', blockedBy: prior.id })
  const summary = (t) => goals(t, waiting).find((g) => g.id === waiting.id)
  const open = summary(prior)
  assert.match(open.summary, /年度付款明细/)
  const closed = summary({ ...prior, status: 'done' })
  assert.equal(closed.phase, 'verify')
  assert.match(partBlocker(closed.parts[0]), /已结束/)
  assert.doesNotMatch(summary({ ...prior, groupId: 'outside' }).summary, /年度付款明细|t_123/)
  for (const raw of ['t_123456789', '#82', 'cross-group-access', 'https://example.invalid/path', '/home/name/report']) {
    assert.equal(taskBlocker(normalizeTask(card('old', { blockedBy: raw }))), '')
  }
})

test('readable labels do not replace original titles, change permissions, or merge unrelated lines', () => {
  for (const tag of [
    '低风险',
    '中低风险',
    '待办',
    '17:30 前',
    '明天 10:30',
    '紧急只读排查',
    '已获主管授权执行',
    'low risk',
    'blocked',
  ]) {
    assert.equal(parsePrefix('【' + tag + '·进度】事项'), null, tag)
  }
  const original = card('old', {
    title: '【交付·费用】COST_120',
    historyHint: 'access',
    reading: {
      title: '核对运输费用',
      topic: '物流',
      blocker: '财务没有账单权限。',
      category: 'watch',
      risk: 'low',
      status: 'done',
      delivery: '错误报告',
    },
  })
  const other = { ...original, id: 'else', groupId: 'other' }
  const [a, b] = goals(original, other)
  for (const g of [a, b]) {
    assert.equal(g.title, '核对运输费用')
    assert.equal(g.line, '交付')
    assert.equal(g.tasks[0].title, original.title)
    assert.equal(g.tasks[0].reading.topic, '物流')
    assert.equal(g.tasks[0].reading.delivery, '')
    assert.equal(g.tasks[0].reading.risk, undefined)
    assert.equal(g.tasks[0].status, 'blocked')
    assert.equal(g.phase, 'access')
    assert.match(g.summary, /财务没有账单权限/)
    assert.equal(g.tasks.length, 1)
  }
  const named = { ...original, reading: { ...original.reading, line: '核对季度业务' } }
  assert.equal(goals(named)[0].title, '核对季度业务')
  const [ended] = goals(
    card('duplicate', {
      status: 'done',
      historyHint: 'closedRecord',
      reading: { title: '旧的核查安排', progress: '原任务由主管接手。' },
    }),
  )
  assert.equal(ended.phase, 'closedRecord')
  assert.match(ended.summary, /由主管接手/)
  assert.doesNotMatch(ended.summary, /已完成/)
})

test('list order shows current work before stale, handed-off and closed tasks', () => {
  const raw = [
    card('done', { status: 'done' }),
    card('new handoff', { historyHint: 'handoff' }),
    card('old', { updatedAt: now - 9 * day }),
    card('follow up', { updatedAt: now - 9 * day, nextCheckAt: now + day }),
    card('today', { status: 'todo' }),
  ]
  assert.deepEqual(
    sortTasks(normalizeTasks(raw), now).map((x) => x.id),
    ['follow up', 'today', 'old', 'new handoff', 'done'],
  )
})

test('the same quiet cards stay quiet in the line, work graph and overview', () => {
  const [handoff, work] = normalizeTasks([
    card('old', {
      title: '【结账·财务·校验】原派工',
      updatedAt: now - 9 * day,
      blockedAt: now - 10 * day,
      historyHint: 'handoff',
      blockedBy: '已转交',
    }),
    card('new', { title: '【结账·财务·复核】核对', status: 'doing' }),
  ])
  const pick = (...cards) => {
    const line = buildWorkstreams(cards, [], now).lines[0]
    assert.equal(line.health, 'ok')
    assert.equal(line.items[0].steps[0].alert, undefined)
    return lineFocus(line, new Map(cards.map((x) => [x.id, x])), now)
  }
  assert.equal(taskBlocker(handoff), '')
  assert.equal(pick(handoff).action, 'record')
  assert.equal(pick(handoff, work).current.id, work.id)
  assert.equal(goals(handoff, work)[0].phase, 'doing')
  const unknown = { ...handoff, historyHint: undefined, blockedAt: 0 }
  assert.equal(buildWorkstreams([unknown], [], now).lines[0].items[0].steps[0].blockedMs, 0)
})

test('a square tag stays separate without a child in the same group', () => {
  const [a, b, c] = [
    card('a', { title: '[WIP] 修复发票' }),
    card('b', { title: '[WIP] 盘点' }),
    card('c', { groupId: 'unrelated', title: '[WIP|财务] 开票' }),
  ]
  const split = goals(a, b, c)
  assert.equal(split.length, 3)
  assert.equal(split.find((g) => g.id === a.id)?.kind, 'task')
  assert.equal(goals(a, b, { ...c, groupId: 'home' }).length, 1)
})

test('a completed card never presents its original assignment as a result', () => {
  const original = card('costs', { status: 'done', reading: { title: '核对费用', description: '核对二月开票情况。' } })
  const [unknown] = goals(original)
  assert.equal(unknown.summary, '已标记完成，缺少可核实的结果。')
  const [linked] = goals({ ...original, deliverySeq: 7 })
  assert.equal(linked.summary, '已完成，可查看交付原文')
  const [reported] = goals({ ...original, reading: { ...original.reading, progress: '核对后退回一笔。' } })
  assert.equal(reported.summary, '核对后退回一笔。')
})

test('personal workstream labels keep the original scope and the current assignment visible', () => {
  const a = card('a', {
    title: '【#48·收集】收据',
    status: 'done',
    deliverySeq: 8,
    reading: { line: '季度费用', title: '收集收据' },
  })
  const b = card('b', {
    title: '【#48·复核】缺票',
    blockedBy: '等补发票',
    reading: { line: '季度费用', title: '核对两张缺失的发票' },
  })
  const [mixed] = goals(a, b)
  assert.equal(mixed.title, '核对两张缺失的发票')
  assert.equal(mixed.lineCaption, '季度费用')
  assert.equal(mixed.line, '#48')
  const [ended] = goals(a, { ...b, status: 'done' })
  assert.equal(ended.title, '季度费用')
  assert.equal(ended.summary, '共 2 项已结束，其中 1 项有关联交付')
  assert.equal(goals({ ...a, deliverySeq: 0 }, { ...b, status: 'done' })[0].summary, '共 2 项已结束，未找到关联交付')
})

test('use a checked peer only as context and keep an upstream completion separate from receipt', () => {
  const data = card('item', {
    historyHint: 'verify',
    reading: {
      title: '核实到货清单',
      category: 'verify',
      blocker: '仓库还没有上传盘点表。',
      related: { kind: 'checkReceipt', title: '仓库盘点', quote: '已完成盘点', verifiedLink: true },
    },
  })
  const [only] = goals(data)
  assert.equal(only.phase, 'verify')
  assert.match(only.summary, /仓库还没有上传盘点表/)
  assert.doesNotMatch(only.summary, /批准|审批/)
  const reading = normalizeTask(data).reading
  assert.equal(reading.related.title, '仓库盘点')
  const [missing] = goals({
    ...data,
    reading: { ...reading, blocker: '', related: { kind: 'checkReceipt', title: '仓库盘点', verifiedLink: true } },
  })
  assert.match(missing.summary, /「仓库盘点」已标记完成，请确认/)
  const invalid = normalizeTask({ ...data, reading: { ...reading, related: { kind: 'run', title: 'not a link' } } })
  assert.equal(invalid.reading.related, undefined)
  const [conflict] = goals({
    ...data,
    reading: { ...reading, related: { kind: 'conflict', title: '盘点回执', summary: '一处说已发送，另一处未确认收到。' } },
  })
  assert.match(conflict.summary, /未确认收到/)
  assert.equal(conflict.tasks[0].status, 'blocked')
})

test('an old routing or watch note is not a fresh explanation for a block', () => {
  for (const blockedBy of ['例行值守（非阻塞） run_abc123defg', '作废（#759）已交给下一班 #800', 'job_1234567890 记录已过期']) {
    const reading = { title: '交接次日检查', progress: '夜班已检查，仍需复核今天的记录。' }
    const original = card('watch', { blockedBy, reading })
    const [g] = goals(original)
    assert.equal(g.phase, 'blocked')
    assert.match(g.summary, /原因待核实/)
    assert.ok(g.summary.includes(reading.progress))
    assert.doesNotMatch(g.summary, /#759|job_|run_/)
    assert.equal(g.tasks[0].blockedBy, blockedBy)
    assert.equal(taskBlocker({ ...g.tasks[0], reading: { ...reading, blocker: '缺少交接单' } }), '缺少交接单')
    assert.equal(taskBlocker({ ...g.tasks[0], blockedBy: '出库前还需要复核签收单' }), '出库前还需要复核签收单')
  }
})

test('dual-track summary is preserved and prioritized ahead of raw engineering progress', () => {
  const plain = card('dual', {
    status: 'doing',
    summary: '正在核对 12 月账单差异，确认后再汇总利润。',
    progress: 'commit abcdef1234 premerge 1017/1019',
  })
  const normalized = normalizeTask(plain)
  assert.equal(normalized.summary, plain.summary)
  const [g1] = goals(plain)
  assert.equal(g1.summary, plain.summary)
  const [g2] = goals({
    ...plain,
    reading: { title: '核对十二月账单', progress: '已完成 12 月账单差异核对，等待复核。' },
  })
  assert.equal(g2.summary, '已完成 12 月账单差异核对，等待复核。')
})

test('recurring standby tasks stay calm in active section instead of trouble/history', () => {
  const rec = card('daily-check', {
    status: 'todo',
    recurrence: 'daily 09:30',
    cycleCount: 5,
    notBefore: now + 10 * 3600000,
    lastCycleDoneAt: now - 60000,
  })
  const normalized = normalizeTask(rec)
  assert.equal(normalized.recurrence, 'daily 09:30')
  assert.equal(normalized.cycleCount, 5)
  assert.equal(normalized.lastCycleDoneAt, now - 60000)
  const [g] = goals(rec)
  assert.equal(g.phase, 'recurring')
  assert.equal(g.section, 'active')
  assert.match(g.summary, /已完成 5 轮/)
  // Once due (notBefore in the past), it becomes a normal todo card.
  const [due] = goals({ ...rec, notBefore: now - 1000 })
  assert.equal(due.phase, 'todo')
})

test('reviewed high-risk task renders as awaiting owner approval instead of blocked', () => {
  const reviewed = card('hr-pass', {
    status: 'blocked',
    risk: 'high',
    independentReview: true,
    deliverySeq: 5545,
    reviewedBy: 'a_lead',
    blockedBy: '等待 owner 结卡',
  })
  const [g] = goals(reviewed)
  assert.equal(g.phase, 'approval')
})
