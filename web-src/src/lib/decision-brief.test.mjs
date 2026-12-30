import { test } from 'node:test'
import assert from 'node:assert/strict'
import { authorityQuotes, decisionBrief, decisionCues, decisionHeadline } from './decision-brief.ts'

test('ordinary choices separate the request, a risk inside a paragraph and the proposed timing', () => {
  const d = {
    question: '能否在空闲时更新通知程序？\n之前说好了要发日报。检查通过了，但重启时可能收不到新消息。建议今天 11:05 确认没人使用再更新。\n批准：先备份，失败就恢复。\n不批准或未回复：两个服务保持原状。',
    options: ['不批准：继续用旧版。', '批准：检查后更新。'],
  }
  const b = decisionBrief(d)
  assert.equal(b.title, '能否在空闲时更新通知程序？')
  assert.equal(b.context, '之前说好了要发日报。')
  assert.equal(b.risk, '检查通过了，但重启时可能收不到新消息。')
  assert.equal(b.advice, '今天 11:05 确认没人使用再更新。')
  assert.deepEqual(b.choices, [
    { title: '不批准', detail: '继续用旧版。', explanation: '不批准或未回复：两个服务保持原状。' },
    { title: '批准', detail: '检查后更新。', explanation: '先备份，失败就恢复。' },
  ])
  assert.deepEqual(d.options, ['不批准：继续用旧版。', '批准：检查后更新。'])
})

test('fixed approval choices keep the actual task in view and distinguish the agent’s promises', () => {
  const b = decisionBrief({
    taskApproval: 'pending', taskId: 't_x',
    question: '高风险任务 t_x「更新程序」申请批准。这件事可以算完成了吗？\n风险：还没收到通知。\n建议：等下一条。\n批准后，登记结果。\n不批准，等收到通知再问。\n交付 #25，作者 Mia',
    options: ['批准此任务', '不批准'],
  })
  assert.equal(b.title, '这件事可以算完成了吗？')
  assert.equal(b.task, '更新程序')
  assert.equal(b.context, '交付 #25，作者 Mia')
  assert.equal(b.risk, '还没收到通知。')
  assert.equal(b.advice, '等下一条。')
  assert.deepEqual(b.choices.map(c => c.explanation), ['登记结果。', '等收到通知再问。'])
})

test('unlabelled choices never pick up an approval effect or risk from their position', () => {
  const b = decisionBrief({ question: '选哪个时段？\n批准：本周执行。', options: ['15:00', '16:30', 'https://example.org'] })
  assert.equal(b.risk, '')
  assert.equal(b.advice, '')
  assert.equal(b.context, '批准：本周执行。')
  assert.deepEqual(b.choices.map(c => c.title), ['15:00', '16:30', 'https://example.org'])
  assert.ok(b.choices.every(c => !c.explanation))
})

test('ambiguous mappings stay with the original context without dropping conditions', () => {
  const b = decisionBrief({
    question: '请选一个地点。\n要等确认。\n批准：马上出发。\n不批准的话，明天再看。',
    options: ['批准：去甲地', '批准：去乙地', '暂缓'],
  })
  assert.equal(b.context, '要等确认。\n批准：马上出发。\n不批准的话，明天再看。')
  assert.ok(b.choices.every(c => !c.explanation))
})

test('settings changes and explicit labels work in English, including a conditional risk', () => {
  const b = decisionBrief({
    changes: [{ agentId: 'a_1', title: 'Editor' }],
    question: 'Change this title?\nRisk: Other users may see it. Check spelling first.\nRecommendation: Wait.\nIf approved: I will verify the change.\nIf declined: I will ask later.',
    options: ['Approve all', 'Decline'],
  })
  assert.equal(b.risk, 'Other users may see it. Check spelling first.')
  assert.equal(b.advice, 'Wait.')
  assert.deepEqual(b.choices.map(c => c.explanation), ['I will verify the change.', 'I will ask later.'])
})

test('when no structure is available the complete question and arbitrary choices survive', () => {
  const b = decisionBrief({ question: 'Which file?', options: ['A', 'B', 'C', 'D', 'E', 'F'] })
  assert.equal(b.title, 'Which file?')
  assert.equal(b.context, '')
  assert.equal(b.choices.length, 6)
  assert.equal(b.choices[5].title, 'F')
})

test('a qualifier stays with the risk and a task reference stays visible', () => {
  const b = decisionBrief({
    question: '高风险任务 t_sample「风险报表」申请批准。可以执行吗？如果测试通过了，但新文件还没同步，可能丢失记录。\n业务目标 统计风险',
    taskId: 't_sample', taskApproval: 'pending', options: ['批准此任务', '不批准'],
  })
  assert.equal(b.risk, '如果测试通过了，但新文件还没同步，可能丢失记录。')
  assert.equal(b.task, '风险报表')
  assert.equal(b.context, '业务目标 统计风险')
})

test('only the pending task named by the server gets a separate task label', () => {
  const d = {
    question: 'Approval requested for high-risk task t_one “Update reports”. Can we go ahead?\nRisk: A late report.',
    taskId: 't_one', taskApproval: 'pending', options: ['Approve this task', 'Do not approve'],
  }
  const b = decisionBrief(d)
  assert.equal(b.task, 'Update reports')
  assert.equal(b.title, 'Can we go ahead?')
  for (const other of [{ ...d, taskId: 't_two' }, { ...d, taskApproval: undefined }]) {
    const ordinary = decisionBrief(other)
    assert.ok(!ordinary.task)
    assert.match(ordinary.title, /t_one/)
  }
})

test('repeated outcomes appear once and a second distinct condition stays visible', () => {
  const b = decisionBrief({
    question: '现在更新吗？\n批准：我先备份。\n不批准：等下周。\n不批准：若有故障，立即通知。',
    options: ['批准：我先备份。', '不批准'],
  })
  assert.equal(b.choices[0].detail, '我先备份。')
  assert.equal(b.choices[0].explanation, '')
  assert.equal(b.choices[1].explanation, '等下周。')
  assert.equal(b.context, '不批准：若有故障，立即通知。')
})

test('unrelated nouns, URLs, times and paths stay intact', () => {
  const b = decisionBrief({
    question: '保留哪些文件？\n建议书已提交。\n推荐系统的日志占用了 2 GB。',
    options: ['https://example.org/a', '10:30', 'C:\\work', '保留：只留一周。'],
  })
  assert.equal(b.advice, '')
  assert.equal(b.context, '建议书已提交。\n推荐系统的日志占用了 2 GB。')
  assert.deepEqual(b.choices.map(c => c.title), ['https://example.org/a', '10:30', 'C:\\work', '保留'])
  assert.equal(b.choices[3].detail, '只留一周。')
})

test('labels do not imply a fixed approval for generic choices', () => {
  const b = decisionBrief({
    question: '选哪个？\n批准：压缩图片。\n不批准：不动。', options: ['Yes', 'No'],
  })
  assert.equal(b.choices[0].explanation, '')
  assert.equal(b.context, '批准：压缩图片。\n不批准：不动。')
})

test('server snapshot stays separate from advice and a custom option never inherits approval', () => {
  const brief = { risk: '不能保证恢复。', impact: '更新约需一小时。', alternative: '本周保持不变。', recommendation: '暂缓，先确认备份。' }
  const options = ['暂缓', '更新']
  const ordinary = decisionBrief({ question: '要更新吗？', brief, options })
  assert.equal(ordinary.risk, brief.risk)
  assert.equal(ordinary.advice, brief.recommendation)
  assert.deepEqual(ordinary.choices.map(c => c.explanation), ['', ''])
  const guarded = decisionBrief({ question: 'Legacy body', scope: { question: '确认本次变更吗？', title: '更新服务' },
    brief, taskApproval: 'pending', options: ['批准此任务','不批准'] })
  assert.equal(guarded.task, '更新服务')
  assert.equal(guarded.title, '确认本次变更吗？')
  assert.deepEqual(guarded.choices.map(c => c.explanation), [brief.impact, brief.alternative])
  assert.deepEqual(options, ['暂缓', '更新'])
})

test('negative and conditional recommendations stay intact across mixed clients', () => {
  const b = decisionBrief({
    question: '清理历史文件吗？\n不建议现在清理。\n风险：可能无法恢复。\n不批准：仍需跟踪剩余空间。',
    brief: { risk: '可能无法恢复。', alternative: '暂缓一个月。' }, taskApproval: 'pending', options: ['批准此任务', '不批准'],
  })
  assert.equal(b.context, '不建议现在清理。')
  assert.equal(b.advice, '')
  assert.equal(b.risk, '可能无法恢复。')
  assert.equal(b.choices[0].explanation, '')
  assert.equal(b.choices[1].explanation, '仍需跟踪剩余空间。\n暂缓一个月。')
})

test('legacy long requests surface the explicit final question without inventing choices or separating conditions', () => {
  const history = '之前的安排里有两个方向，一个是立即通知，一个是等核对完再发。'.repeat(3).replaceAll('。', '，') + '两项不能同时执行。'
  const ask = '请你单独确认本周的发送方式（注：没有改动生产环境）。'
  const options = ['今天发：用现有资料。', '明天发：先核实数字。']
  const q = { question: history + '目前未发出消息，' + ask, options }
  const out = decisionBrief(q)
  assert.equal(out.title, ask)
  assert.equal(out.context, history + '目前未发出消息。')
  for (const prefix of ['如果明天还没通知，', '仅当收件人全部同意，', '例如，']) {
    assert.equal(decisionBrief({ question: history + prefix + ask, options }).title, history)
  }
  assert.equal(decisionBrief({ ...q, brief: { risk:'已核实。' } }).title, history)
  assert.equal(out.advice, '')
})

test('avoid duplicated headings in a structured brief without weakening a warning', () => {
  const card = (risk,recommendation)=>decisionBrief({question:'今晚交付吗？',options:['今晚','明天'],brief:{risk,recommendation}})
  assert.equal(card('风险：可能漏单。','建议等到明天。').advice,'等到明天。')
  assert.equal(card('风险：可能漏单。','建议等到明天。').risk,'可能漏单。')
  assert.equal(card('风险尚未排除。','不建议更新。').risk,'风险尚未排除。')
  assert.equal(card('风险尚未排除。','不建议更新。').advice,'不建议更新。')
  assert.equal(card('Risk: Undelivered.','I recommend waiting.').advice,'waiting.')
})

test('legacy questions surface a cited revision without implying a default choice or release permission', () => {
  const question = '更新网站，未确认即顺延：① 新的提交 12cd000 还在审核。② 网站页面回退。③ 提交 31cafe0 是否你本人授权？'
  const options = ['不授权', '确认并发布']
  assert.deepEqual(decisionCues({question, options, brief: { risk: '有双写风险' }}), {
    revision: '31cafe0', plan: undefined, silence: '未确认即顺延', release: true, rollback: true, missingSource: false, writers: true,
  })
  assert.equal(decisionHeadline({ question, options, clarity: 'authority' }), '这次改动是你授权的吗？（31cafe0）')
  assert.equal(decisionHeadline({ question: '要现在发货吗？', options, clarity: 'technical' }), '要现在发货吗？')
  assert.deepEqual(options, ['不授权', '确认并发布'])
  const uncertain = decisionCues({question: '提交 12cd000 是否你本人授权？提交 31cafe0 是否你本人授权？不回复可能顺延。', options})
  assert.equal(uncertain.revision, undefined)
  assert.equal(uncertain.silence, undefined)
})

test('only an explicit schedule heads a legacy request, never a code time or conditional deadline', () => {
  const cues = question => decisionCues({ question, options: ['Yes', 'No'] })
  const d = cues('@user 04-15 14:00 发布窗（等待复核），未确认即顺延。昨天 17:33 构建，源码缺失。')
  assert.equal(d.plan, '04-15 14:00 发布')
  assert.equal(d.silence, '未确认即顺延')
  assert.equal(d.missingSource, true)
  for (const q of ['已于 20:14 发布。', '不要 12:30 付款。', '如果今天 16:00 发货，谁能签收？', '12:30 发布失败。', '原定 28:90 发布。'])
    assert.equal(cues(q).plan, undefined)
})

test('repeat only verbatim authorization clauses for one unambiguous change and every option', () => {
  const options = ['更新，31cafe0 授权。', '保留（31cafe0 授权）', '31cafe0 非我授权：先核实']
  assert.deepEqual(authorityQuotes(options, '31cafe0'), [
    { quote: '31cafe0 授权', indices: [1, 2] },
    { quote: '31cafe0 非我授权', indices: [3] },
  ])
  assert.deepEqual(authorityQuotes(options), [])
  for (const extra of ['不是 31cafe0 授权', '若选此项，31cafe0 授权', '暂不确定', '31cafe1 授权', '31cafe0 授权，但指另一份 31cafe0']) {
    assert.deepEqual(authorityQuotes([...options, extra], '31cafe0'), [])
  }
})

test('disambiguate a scheduled release and its earlier change in Chinese lists', () => {
  const question = '@owner 04-15 14:00 发布窗（等核对），未确认即顺延：①提交 1812abc（基 344cbf0）。②昨天 19:12 提交 344cbf0（署名核对）是否你本人授权？'
  const options = ['更新；344cbf0 授权；归档', '等一天（保留、344cbf0 授权、归档）', '回退（保留、344cbf0 授权）', '344cbf0 非我授权：核实来源']
  const cues = decisionCues({question, options})
  assert.equal(cues.plan, '04-15 14:00 发布')
  assert.equal(cues.revision, '344cbf0')
  assert.deepEqual(authorityQuotes(options, cues.revision), [
    { quote: '344cbf0 授权', indices: [1, 2, 3] },
    { quote: '344cbf0 非我授权', indices: [4] },
  ])
})
