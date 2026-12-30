// Run: node --test src/lib/workstream.test.mjs (Node 22.18+ strips the TypeScript types).
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { normalizeTask } from './tasks.ts'
import {
  normalizeWorkstream,
  buildWorkstreams,
  defaultGraphItem,
  currentStep,
  itemBlocker,
  itemProgress,
  itemStatus,
  stepAge,
  edgeState,
  alertOf,
  eventLabel,
  eventText,
  parseDeps,
  parseDepRefs,
  parseNoteSections,
  parsePrefix,
  parseEta,
  parseProgress,
  sharedDoing,
  visibleWorking,
  stepRun,
  peopleNow,
  dispatchOf,
  sourceClusters,
  taskLinks,
  visibleTasksForGroups,
  taskListTruncated,
  splitFlowGraphs,
  itemOwners,
  lineOwners,
  lineBlockers,
} from './workstream.ts'

const DAY = 86_400_000
const base = Date.UTC(2024, 4, 6)
const at = (day, hh = 0, mm = 0) => base + day * DAY + hh * 3_600_000 + mm * 60_000

let n = 0
const mk = (title, o = {}) => {
  const created = o.created ?? at(2, 8, 0)
  const updated = o.updated ?? o.done ?? created
  const who = o.who ?? 'a1'
  const groupId = o.groupId ?? 'g1'
  return normalizeTask({
    id: o.id ?? `t_${++n}`,
    groupId,
    groupName: o.groupName ?? (groupId === 'g1' ? '研发' : groupId),
    title,
    note: o.note ?? '',
    status: o.status ?? 'todo',
    assignee: o.assignee !== undefined ? o.assignee : { id: who, name: who.toUpperCase(), kind: o.whoKind ?? 'agent' },
    createdBy: o.createdBy ?? { id: 'u1', name: 'U1', kind: 'human' },
    sourceSeq: o.sourceSeq ?? null,
    deliverySeq: o.deliverySeq ?? 0,
    createdAt: created,
    updatedAt: updated,
    doneAt: o.done ?? null,
    reviewRounds: o.reviewRounds ?? 0,
    progress: o.progress ?? '',
    progressAt: o.progress ? updated : 0,
    blockedBy: o.blockedBy,
    ...(o.dependsOn !== undefined ? { dependsOn: o.dependsOn } : {}),
    ...(o.reviewOf ? { reviewOf: o.reviewOf } : {}),
    ...(o.reworkOf ? { reworkOf: o.reworkOf } : {}),
  })
}

const ev = (kind, taskId, time, extra = {}) => ({ at: time, day: 0, kind, groupId: 'g1', title: '', actorId: 'a1', laneId: 'a1', taskId, ...extra })

test('default flow skips empty lines and prefers a connected item over isolated steps', () => {
  const tasks = [mk('【空】'), mk('【空·只有事项】'), mk('【孤立】'), mk('【发布】')]
  const pick = () => defaultGraphItem(buildWorkstreams(tasks, [], at(3)).lines)
  assert.equal(pick(), undefined)
  tasks.push(mk('【孤立·检查·准备】', { updated: at(2, 12) }))
  assert.equal(pick().line, '孤立')
  tasks.push(mk('【发布·其他·准备】', { updated: at(2, 11) }), mk('【发布·文档·起草】'),
    mk('【发布·文档·审核】', { note: '依赖：【发布·文档·起草】' }))
  assert.equal(pick().line, '发布')
  assert.equal(pick().name, '文档')
})

// The fixture from the specification: one real line with an item of parallel/sequential steps and
// a dependency, one line that only has 2/3-segment tasks, one plain title, and an English team.
const lineTask = mk('【网站发布】网站升级（目标待写）', {
  status: 'doing',
  created: at(0, 8),
  note: '说明：发布新版本\n总结：结算先合入，作废功能随后。',
})
const itemTask = mk('【网站发布·订单页】给超时订单增加重试按钮，并把作废功能合进主干', { status: 'doing', created: at(2, 8, 5) })
const dev = mk('【网站发布·订单页·结算开发】…', { status: 'done', created: at(2, 8, 9), done: at(2, 12, 9), progress: '【卡住】开发：中途卡过一次' })
const audit = mk('【网站发布·订单页·结算审计】…', { status: 'done', created: at(2, 13, 9), done: at(2, 15, 9), progress: '【正常】审核：过' })
const fwtest = mk('【网站发布·订单页·结算框架测试】…', { status: 'done', created: at(2, 13, 9), done: at(2, 15, 39), progress: '【正常】测试：过' })
const merge = mk('【网站发布·订单页·结算合入】…', { id: 't_merge', status: 'doing', created: at(2, 14, 30), progress: '【正常】合入：等验收' })
const fix = mk('【网站发布·订单页·作废合入修复】…', { status: 'todo', created: at(2, 10, 24), note: '依赖：t_merge', progress: '【有风险】修复：作废功能合不进去' })
const bench1 = mk('【国际化·移动端·校验基准开发】…', { status: 'blocked', created: at(1, 9) })
const bench2 = mk('【国际化·移动端·校验基准开发】…', { status: 'doing', created: at(1, 10), reviewRounds: 1 })
const orphanStep = mk('【主干合入·终审·x】…', { status: 'doing', created: at(1, 11) })
const loose = mk('fix a typo', { status: 'doing', created: at(1, 12) })
const perfLine = mk('[Perf] …', { status: 'doing', created: at(1, 13) })
const perfStep = mk('[Perf / cache-fix / review] …', { status: 'doing', created: at(1, 13, 30), progress: '[At risk] review: half done' })

const tasks = [lineTask, itemTask, dev, audit, fwtest, merge, fix, bench1, bench2, orphanStep, loose, perfLine, perfStep]
const events = [
  ev('progress', 't_merge', at(2, 15, 30), { detail: '【正常】★提交：结算合入主干，等验收' }),
  ev('asked', 't_merge', at(2, 16), { title: '批准合入吗', seq: 42 }),
  ev('asked', fix.id, at(2, 16, 30), { title: '要拆吗', seq: 43 }),
  ev('answered', fix.id, at(2, 17), { title: '要拆吗', detail: '拆', actorId: 'u1', seq: 44 }),
]
const now = at(3, 12)
const ws = buildWorkstreams(tasks, events, now)
const line = (name) => ws.lines.find((l) => l.name === name)

test('groups tasks into lines, items and steps, and lays the steps out by column', () => {
  const release = line('网站发布')
  assert.ok(release, 'the release line')
  assert.equal(release.items.length, 1)
  const item = release.items[0]
  assert.equal(item.name, '订单页')
  // Parallel steps share a column; the dependent one comes after the step it depends on.
  assert.deepEqual(
    item.columns.map((c) => c.map((s) => s.name)),
    [['结算开发'], ['结算审计', '结算框架测试', '结算合入'], ['作废合入修复']],
  )
  const fixStep = item.steps.find((s) => s.name === '作废合入修复')
  assert.deepEqual(fixStep.deps, ['t_merge'])
  assert.equal(item.done, 3) // 开发 / 审计 / 框架测试
  assert.equal(item.total, 5)
  assert.equal(currentStep(item)?.name, '结算合入')
  // The line carries its own title and note.
  assert.equal(release.rest, '网站升级（目标待写）')
  assert.equal(release.summary, '结算先合入，作废功能随后。')
  assert.equal(release.goal, '网站升级（目标待写）')
})

test('item progress shows the latest report even while an earlier step stays blocked', () => {
  const top = mk('【移植】', { status: 'doing' })
  const parent = mk('【移植·校验】', { status: 'doing', updated: at(2, 10), progress: '【卡住】审计：等复审放行' })
  const factor = mk('【移植·校验·接口开发】', { status: 'blocked', created: at(2, 8), updated: at(2, 12), progress: '【卡住】等基准' })
  factor.progressAt = at(2, 9) // A late metadata edit should not promote the old progress.
  const review = mk('【移植·校验·复审】', { status: 'doing', created: at(2, 10), updated: at(2, 11), progress: '【正常】审计：核对运行入口' })
  const getItem = (list) => buildWorkstreams(list, [], at(2, 12)).lines[0].items[0]
  const item = getItem([top, parent, factor, review])
  assert.equal(item.health, 'blocked')
  assert.equal(currentStep(item)?.name, '接口开发')
  assert.deepEqual(itemProgress(item), { step: '复审', at: at(2, 11), text: '核对运行入口' })
  assert.deepEqual(itemProgress(getItem([top, parent, factor])), { at: at(2, 10), text: '等复审放行' })
})

test('item badges distinguish active work, unmet dependencies, risk and blocked work', () => {
  const top = mk('【移植】', { status: 'doing' })
  const parent = mk('【移植·校验】', { status: 'doing' })
  const audit = mk('【移植·复审】', { status: 'todo' })
  const step = mk('【移植·校验·核对】', { status: 'todo' })
  const getStatus = (task, child) => {
    const item = buildWorkstreams([top, task, audit, ...(child ? [child] : [])], [], at(2, 9)).lines[0].items.find((x) => x.name === '校验')
    return itemStatus(item)
  }
  const waiting = { ...parent, note: '依赖：【移植·复审】' }
  assert.equal(getStatus(waiting, step), 'waiting')
  assert.equal(getStatus(waiting, { ...step, status: 'doing' }), 'doing')
  assert.equal(getStatus({ ...parent, progress: '【卡住】重跑等放行' }, { ...step, status: 'doing' }), 'blocked')
  assert.equal(getStatus({ ...parent, progress: '【有风险】等外部确认' }, step), 'risk')
  assert.equal(getStatus(parent, { ...step, status: 'done' }), 'doing')
  assert.equal(getStatus({ ...parent, status: 'done' }, { ...step, status: 'done' }), 'done')
  assert.equal(getStatus({ ...parent, status: 'todo' }, step), 'todo')
  const line = buildWorkstreams([
    top,
    { ...parent, progress: '【卡住】重跑等放行' },
    { ...step, status: 'doing' },
    { ...audit, status: 'doing' },
    mk('【移植·最后一项】…', { status: 'todo' }),
  ], [], at(2, 9)).lines[0]
  assert.deepEqual(line.counts.items, { blocked: 1, risk: 0, waiting: 0, doing: 1, todo: 1, done: 0 })
  assert.equal(Object.values(line.counts.items).reduce((sum, n) => sum + n, 0), line.items.length)
  assert.equal(itemBlocker(line.items.find((item) => item.name === '校验')), '重跑等放行')
  assert.equal(line.health, 'blocked')
  const blockedByStatus = buildWorkstreams([
    top, parent, { ...step, status: 'blocked', progress: '【正常】交付材料已提交' },
  ], [], at(2, 9)).lines[0]
  assert.equal(blockedByStatus.health, 'blocked')
  assert.equal(blockedByStatus.counts.items.blocked, 1)
  assert.equal(itemStatus(blockedByStatus.items[0]), 'blocked')
})

test('rolls health up from progress, ignoring finished work', () => {
  const release = line('网站发布')
  const item = release.items[0]
  // 开发 was once blocked but is done; 作废合入修复 is at risk.
  assert.equal(item.health, 'risk')
  assert.equal(release.health, 'risk')
  // A blocked, unfinished step drags the item and the line down.
  const blocked = mk('【网站发布·订单页·作废合入修复】…', { status: 'blocked', created: at(2, 18) })
  const ws2 = buildWorkstreams(
    tasks.map((t) => (t.id === fix.id ? blocked : t)),
    events,
    now,
  )
  const item2 = ws2.lines.find((l) => l.name === '网站发布').items[0]
  assert.equal(item2.health, 'blocked')
  assert.equal(ws2.lines.find((l) => l.name === '网站发布').health, 'blocked')
  assert.equal(ws2.lines.find((l) => l.name === '网站发布').counts.items.blocked, 1)
})

test('picks milestones and open decisions out of the events', () => {
  const release = line('网站发布')
  assert.equal(release.lastMilestone?.text, '结算合入主干，等验收')
  assert.equal(release.lastMilestone?.at, at(2, 15, 30))
  assert.equal(release.counts.needsDecision, 1)
  assert.deepEqual(release.decisions.map((d) => [d.seq, d.title]), [[42, '批准合入吗']])
  // Without events the task's own progress still gives a milestone.
  const only = mk('【L】line', { status: 'doing', created: at(1, 8), progress: '★提交：第一步' })
  const ws3 = buildWorkstreams([only], [], now)
  assert.equal(ws3.lines[0].lastMilestone?.text, '第一步')
})

test('auto-groups lines that have no 1-segment task and keeps ordinary tasks separate', () => {
  // No 【国际化】 or 【主干合入】 parent line task: the line and item come from the step tasks.
  const bench = line('国际化')
  assert.ok(bench)
  assert.equal(bench.auto, true)
  assert.equal(bench.task, undefined)
  assert.equal(bench.tasks.length, 2)
  assert.equal(bench.items.length, 1)
  assert.equal(bench.items[0].name, '移动端')
  assert.equal(bench.items[0].auto, true)
  assert.equal(bench.items[0].task, undefined)
  assert.equal(bench.items[0].steps.length, 1)
  assert.equal(bench.items[0].steps[0].round, 2)
  const trunk = line('主干合入')
  assert.ok(trunk)
  assert.equal(trunk.auto, true)
  assert.equal(trunk.items[0].auto, true)
  assert.equal(trunk.items[0].steps[0].name, 'x')
  assert.deepEqual(ws.unclassified.map((t) => t.id), [loose.id])
  assert.equal(ws.groups.length, 1)
  assert.equal(ws.groups[0].groupId, 'g1')
  assert.deepEqual(ws.groups[0].tasks.map((t) => t.id), [loose.id])
  // A line with a 1-segment task stays a formal line.
  assert.equal(line('Perf').auto, false)
  assert.deepEqual(line('Perf').items.map((i) => i.name), ['cache-fix'])
})

test('flags a stale goal when new items appear under an old note', () => {
  assert.equal(line('网站发布').staleGoal, true)
  const fresh = mk('【网站发布】网站升级', { status: 'doing', created: at(0, 8), updated: at(3, 11) })
  const ws2 = buildWorkstreams(tasks.map((t) => (t.id === lineTask.id ? fresh : t)), events, now)
  assert.equal(ws2.lines.find((l) => l.name === '网站发布').staleGoal, false)
})

test('a step name used twice is another round', () => {
  const l = mk('【L】line', { status: 'doing', created: at(1, 8) })
  const i = mk('【L·I】item', { status: 'doing', created: at(1, 9) })
  const r1 = mk('【L·I·S】step', { status: 'done', created: at(1, 10), done: at(1, 11), reviewRounds: 0 })
  const r2 = mk('【L·I·S】step', { status: 'doing', created: at(1, 12), reviewRounds: 1 })
  const ws2 = buildWorkstreams([l, i, r1, r2], [], now)
  const step = ws2.lines[0].items[0].steps[0]
  assert.equal(step.round, 2)
  assert.equal(step.rounds.length, 2)
  assert.equal(step.rejects, 1)
  assert.equal(step.current.id, r2.id)
  assert.equal(eventLabel({ kind: 'dependencies', status: 'done' }), '更新前置依赖')
  assert.equal(eventLabel({ kind: 'rejected' }, 2), '打回第 2 轮')
  assert.deepEqual(stepAge({ ...step, current: { ...step.current, status: 'done' }, end: at(1, 17) }, at(1, 17)), { key: '用时 {d}', d: '7h' }) // from the first round's start
})

test('parses the title prefix', () => {
  assert.deepEqual(parsePrefix('【网站发布·订单页】给超时订单增加重试按钮'), { segs: ['网站发布', '订单页'], rest: '给超时订单增加重试按钮' })
  assert.deepEqual(parsePrefix('[Perf / cache-fix / review] ...'), { segs: ['Perf', 'cache-fix', 'review'], rest: '...' })
  assert.deepEqual(parsePrefix('【 A ・ B 】 x'), { segs: ['A', 'B'], rest: 'x' })
  assert.deepEqual(parsePrefix('[A]x'), { segs: ['A'], rest: 'x' })
  for (const bad of ['普通任务', '【A·B·C·D】x', `【${'长'.repeat(33)}】x`, '【A]x', '[A】x', '【】x', 'fix a typo', '【A']) {
    assert.equal(parsePrefix(bad), null, bad)
  }
})

test('parses a progress line', () => {
  assert.deepEqual(parseProgress('【正常】★提交：第一步'), { health: 'ok', milestone: true, goalChange: false, action: 'submit', label: '提交', text: '第一步' })
  const en = parseProgress('[At Risk] ◆Audit: checked the ledger')
  assert.equal(en.health, 'risk')
  assert.equal(en.goalChange, true)
  assert.equal(en.action, 'review')
  assert.equal(en.text, 'checked the ledger')
  assert.equal(parseProgress('【有风险】审计：过').action, 'review')
  // Words outside the vocabulary stay as written, with no colour.
  const odd = parseProgress('【卡住】没词表：照原样显示')
  assert.equal(odd.health, 'blocked')
  assert.equal(odd.action, null)
  assert.equal(odd.label, '没词表')
  assert.equal(odd.text, '照原样显示')
  // Plain text: no tags, no action.
  assert.deepEqual(parseProgress('随便写一句'), { health: null, milestone: false, goalChange: false, action: null, label: '', text: '随便写一句' })
})

test('parses the four note sections and the dependencies', () => {
  const s = parseNoteSections('其余记录\n说明：做什么\n第二行\n总结：结果\n重点：要点一\n重点：要点二\n产物：out.csv')
  assert.equal(s.context, '做什么\n第二行')
  assert.equal(s.summary, '结果')
  assert.equal(s.highlights, '要点一\n要点二')
  assert.equal(s.artifacts, 'out.csv')
  assert.equal(s.records, '其余记录')
  const en = parseNoteSections('Context: what\nSummary: how it went\nArtifacts: a.log')
  assert.equal(en.context, 'what')
  assert.equal(en.summary, 'how it went')
  assert.equal(en.artifacts, 'a.log')
  assert.deepEqual(parseDeps('依赖：t_a, t_b\n别的'), ['t_a', 't_b'])
  assert.deepEqual(parseDeps('Depends: t_c'), ['t_c'])
  assert.deepEqual(parseDeps('没有依赖'), [])
})

test('dependencies appended by task_update keep the timestamp and author outside the reference', () => {
  const note = 'Notes\n[2026-12-13 19:44 Dev Team] Depends: [Release / Docs / Draft]\n[2026-12-13 19:45 开发] 依赖：t_qa'
  assert.deepEqual(parseDepRefs(note), [{ segs: ['Release', 'Docs', 'Draft'] }, { id: 't_qa' }])
  assert.deepEqual(parseDeps('[WIP] Depends: t_tag\n[2026-12-13 19:44 Dev] Maybe depends: t_text'), [])
})

test('timeline labels for progress and decisions', () => {
  assert.equal(eventLabel({ kind: 'progress', detail: '★提交：第一步' }), '★里程碑')
  assert.equal(eventLabel({ kind: 'progress', detail: '◆目标变更' }), '◆目标变更')
  assert.equal(eventLabel({ kind: 'progress', detail: '【正常】审计：过' }), '审核')
  assert.equal(eventLabel({ kind: 'progress', detail: '随便一句' }), '进展')
  assert.equal(eventLabel({ kind: 'asked' }), '审批申请')
  assert.equal(eventLabel({ kind: 'status', status: 'blocked' }), '卡住')
  assert.equal(eventText({ kind: 'progress', detail: '【正常】★提交：第一步' }), '第一步')
  assert.equal(eventText({ kind: 'progress', detail: '[At risk] fix: retried' }), 'retried')
})

test('a long-running unfinished step does not pull later sequential work into its column', () => {
  // 接口开发 never finishes; 校验基准开发 → 校验基准审计 alternate for two rounds next to it.
  const f = mk('【L·I·接口开发】…', { status: 'doing', created: at(1, 8) })
  const b1 = mk('【L·I·校验基准开发】…', { status: 'done', created: at(1, 9), done: at(1, 10) })
  const a1 = mk('【L·I·校验基准审计】…', { status: 'done', created: at(1, 11), done: at(1, 12) })
  const b2 = mk('【L·I·校验基准开发】…', { status: 'blocked', created: at(1, 13) })
  const a2 = mk('【L·I·校验基准审计】…', { status: 'todo', created: at(1, 14) })
  const w = buildWorkstreams([mk('【L】…'), f, b1, a1, b2, a2], [], at(2, 0))
  const item = w.lines.find((l) => l.name === 'L').items[0]
  assert.deepEqual(
    item.columns.map((c) => c.map((s) => s.name)),
    [['接口开发', '校验基准开发'], ['校验基准审计']],
  )
  assert.equal(item.steps.find((s) => s.name === '校验基准开发').round, 2)
})

test('stalls a doing step that has not moved for a day', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  const s = mk('【L·I·S】step', { status: 'doing', created: at(0, 1), updated: at(0, 1) })
  const step = (now) => buildWorkstreams([l, i, s], [], now).lines[0].items[0].steps[0]
  // Exactly 24 hours: not stalled yet; a minute later it is.
  assert.equal(step(at(1, 1)).stalledHours, 0)
  assert.equal(step(at(1, 1, 1)).stalledHours, 24)
  assert.equal(step(at(2, 1)).stalledHours, 48)
  // A progress event counts as movement, even without a new progress line.
  const ev = [{ at: at(1, 20), day: 0, kind: 'progress', groupId: 'g1', title: '', actorId: 'a1', laneId: 'a1', taskId: s.id, detail: '【正常】测试：还在跑' }]
  assert.equal(buildWorkstreams([l, i, s], ev, at(3, 1)).lines[0].items[0].steps[0].stalledHours, 29)
  assert.equal(buildWorkstreams([l, i, s], [], at(3, 1)).lines[0].items[0].steps[0].stalledHours, 72)
  // Only doing steps stall, and a stalled step is at least at risk.
  const done = mk('【L·I·S】step', { status: 'done', created: at(0, 1), done: at(0, 2) })
  const ws = buildWorkstreams([l, i, done], [], at(2, 1))
  assert.equal(ws.lines[0].items[0].steps[0].stalledHours, 0)
  assert.equal(ws.lines[0].items[0].health, 'ok')
  const stalled = buildWorkstreams([l, i, s], [], at(2, 1))
  assert.equal(stalled.lines[0].items[0].health, 'risk')
  assert.equal(stalled.lines[0].health, 'risk')
  assert.equal(stalled.lines[0].counts.stalled, 1)
})

test('reads an ETA out of a progress line', () => {
  const now = new Date(2026, 6, 20, 9, 0, 0).getTime()
  const at2 = (y, mo, d, h = 0, mi = 0) => new Date(y, mo - 1, d, h, mi, 0, 0).getTime()
  assert.equal(parseEta('预计 12-12 18:00', now), at2(2026, 12, 12, 18, 0))
  assert.equal(parseEta('预计：12-12 18:00', now), at2(2026, 12, 12, 18, 0))
  assert.equal(parseEta('【正常】★提交：接口好了，预计 12-12', now), at2(2026, 12, 12, 23, 59))
  assert.equal(parseEta('ETA 12-12 18:00', now), at2(2026, 12, 12, 18, 0))
  assert.equal(parseEta('due 12-12', now), at2(2026, 12, 12, 23, 59))
  assert.equal(parseEta('没有承诺时间', now), null)
  assert.equal(parseEta('预计 13-40', now), null)
  // A date more than half a year in the past means next year.
  assert.equal(parseEta('预计 01-05', now), at2(2027, 1, 5, 23, 59))
  assert.equal(parseEta('预计 08-01', now), at2(2026, 8, 1, 23, 59))

  // Overdue: red, at least at risk, only while unfinished.
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  const past = mk('【L·I·S】step', { status: 'doing', created: at(0, 1), updated: at(0, 1), progress: '预计 01-01 10:00' })
  const ws = buildWorkstreams([l, i, past], [], at(0, 20))
  const step = ws.lines[0].items[0].steps[0]
  assert.equal(step.eta, at2(2024, 1, 1, 10, 0))
  assert.equal(step.overdueHours, Math.round((at(0, 20) - step.eta) / 3_600_000))
  assert.equal(ws.lines[0].items[0].health, 'risk')
  // A finished step is not overdue even when its ETA has passed.
  const done = mk('【L·I·S】step', { status: 'done', created: at(0, 1), done: at(0, 2), progress: '预计 01-01 10:00' })
  assert.equal(buildWorkstreams([l, i, done], [], at(0, 20)).lines[0].items[0].steps[0].overdueHours, 0)
  // Not due yet: no overdue.
  const future = mk('【L·I·S】step', { status: 'doing', created: at(0, 1), updated: at(0, 1), progress: '预计 12-12 18:00' })
  assert.equal(buildWorkstreams([l, i, future], [], at(0, 20)).lines[0].items[0].steps[0].overdueHours, 0)
})

test('blocking across items, by id and by prefix, only while the target is open', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const a = mk('【L·A】first', { status: 'doing', created: at(0, 1) })
  const aStep = mk('【L·A·a1】one', { status: 'doing', created: at(0, 2) })
  const b = mk('【L·B】second', { status: 'todo', created: at(0, 3), note: '依赖：【L·A·a1】' })
  const bStep = mk('【L·B·b1】two', { status: 'todo', created: at(0, 4) })
  const ws = buildWorkstreams([l, a, aStep, b, bStep], [], at(0, 6))
  const item = (n) => ws.lines[0].items.find((x) => x.name === n)
  assert.deepEqual(item('B').blockedBy, [{ line: 'L', item: 'A', step: 'a1' }])
  assert.deepEqual(item('A').blocks, [{ line: 'L', item: 'B' }])
  assert.equal(item('B').health, 'ok') // waiting is not a risk
  // By task id too.
  const byId = mk('【L·B】second', { status: 'todo', created: at(0, 3), note: `依赖：${aStep.id}` })
  const ws2 = buildWorkstreams([l, a, aStep, byId, bStep], [], at(0, 6))
  assert.deepEqual(ws2.lines[0].items.find((x) => x.name === 'B').blockedBy, [{ line: 'L', item: 'A', step: 'a1' }])
  // The target is finished: nothing blocks any more.
  const doneStep = mk('【L·A·a1】one', { status: 'done', created: at(0, 2), done: at(0, 5) })
  const ws3 = buildWorkstreams([l, a, doneStep, b, bStep], [], at(0, 6))
  assert.deepEqual(ws3.lines[0].items.find((x) => x.name === 'B').blockedBy, [])
  // A dependency on an item (2 segments), across lines.
  const m = mk('【M】other', { status: 'doing', created: at(0, 0) })
  const mItem = mk('【M·N】theirs', { status: 'doing', created: at(0, 1) })
  const cross = mk('【L·B】second', { status: 'todo', created: at(0, 3), note: '依赖：【M·N】 的活' })
  const ws4 = buildWorkstreams([l, a, aStep, cross, bStep, m, mItem], [], at(0, 6))
  assert.deepEqual(ws4.lines.find((x) => x.name === 'L').items.find((x) => x.name === 'B').blockedBy, [{ line: 'M', item: 'N' }])
  // The item and one of its steps both named: shown once, as the step.
  const both = mk('【L·B】second', { status: 'todo', created: at(0, 3), note: '依赖：【L·A】' })
  const bStep2 = mk('【L·B·b1】two', { status: 'todo', created: at(0, 4), note: '依赖：【L·A·a1】' })
  const ws5 = buildWorkstreams([l, a, aStep, both, bStep2], [], at(0, 6))
  assert.deepEqual(ws5.lines[0].items.find((x) => x.name === 'B').blockedBy, [{ line: 'L', item: 'A', step: 'a1' }])
})

test('external dependencies count only for current unfinished work and suppress premature ready alerts', () => {
  const line = mk('【L】', { status: 'doing', created: at(0) })
  const upstream = mk('【L·A】', { status: 'doing', created: at(0) })
  const item = mk('【L·B】', { status: 'todo', created: at(0) })
  const step = mk('【L·B·S】', { status: 'todo', created: at(0), note: '依赖：【L·A】' })
  const compose = (...steps) => buildWorkstreams([line, upstream, item, ...steps], [], at(1, 6)).lines[0].items.find((x) => x.name === 'B')
  assert.equal(itemStatus(compose(step)), 'waiting')
  assert.equal(compose(step).steps[0].alert, undefined)
  const missingStep = { ...step, note: '依赖：【L·A·不存在】' }
  assert.deepEqual(compose(missingStep).blockedBy, [])
  assert.equal(compose(missingStep).steps[0].alert, undefined)
  assert.deepEqual(compose({ ...step, status: 'done' }).blockedBy, [])
  const newRound = mk('【L·B·S】', { status: 'doing', created: at(1, 4) })
  assert.deepEqual(compose(step, newRound).blockedBy, [])
})

test('a superseded round stops accumulating blocked time at the next round', () => {
  const line = mk('【L】', { status: 'doing', created: at(0) })
  const older = mk('【L·I·S】', { status: 'blocked', created: at(0, 1), updated: at(0, 2) })
  const younger = mk('【L·I·S】', { status: 'doing', created: at(0, 4) })
  const events = [ev('status', older.id, at(0, 2), { status: 'blocked' })]
  const elapsedAt = (now) => buildWorkstreams([line, older, younger], events, now).lines[0].items[0].steps[0].blockedMs
  assert.equal(elapsedAt(at(0, 5)), 2 * 3_600_000)
  assert.equal(elapsedAt(at(2)), elapsedAt(at(0, 5)))
})

test('a step is not stalled while its assignee is at work in its group', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  const s = mk('【L·I·S】step', { status: 'doing', created: at(0, 1), updated: at(0, 1), who: 'a7' })
  const item = (busy) => buildWorkstreams([l, i, s], [], at(3, 1), busy).lines[0].items[0]
  assert.equal(item(undefined).steps[0].stalledHours, 72)
  assert.equal(item(new Set(['g1/a7'])).steps[0].stalledHours, 0)
  assert.equal(item(new Set(['g1/a7'])).health, 'ok')
  // Busy in another group, or another agent busy here: still stalled.
  assert.equal(item(new Set(['g2/a7', 'g1/a8'])).steps[0].stalledHours, 72)
})

test('a 依赖 by prefix orders steps of the same item by column', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  const a = mk('【L·I·A】first', { status: 'done', created: at(0, 10), done: at(0, 11) })
  // Created before A even started, so only the 依赖 can put it after A.
  const b = mk('【L·I·B】second', { status: 'todo', created: at(0, 9), note: '依赖：【L·I·A】' })
  const ws = buildWorkstreams([l, i, a, b], [], at(0, 12))
  assert.deepEqual(ws.lines[0].items[0].columns.map((c) => c.map((s) => s.name)), [['A'], ['B']])
})

test('a run shows on a step only when it surely is for that step; people show their jobs', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0), who: 'pm' })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0), who: 'pm' })
  const s1 = mk('【L·I·S1】one', { status: 'doing', created: at(0, 1), who: 'a1' })
  const s2 = mk('【L·I·S2】two', { status: 'todo', created: at(0, 1), who: 'a1' })
  const s3 = mk('【L·I·S3】three', { status: 'doing', created: at(0, 1), who: 'a2' })
  const tasks = [l, i, s1, s2, s3]
  const item = buildWorkstreams(tasks, [], at(0, 2)).lines[0].items[0]
  const step = (n) => item.steps.find((x) => x.name === n)
  const working = { g1: { a1: { agentId: 'a1', groupId: 'g1', startedAt: 1, activity: '读 文件 x.ts' } }, g2: { a2: { agentId: 'a2', groupId: 'g2', startedAt: 1 } } }
  // Containers (line, item) do not count: a1 has one step in progress in g1.
  assert.deepEqual([...sharedDoing(tasks)], [])
  assert.deepEqual(stepRun(step('S1'), working, new Set()), { activity: '读 文件 x.ts' })
  // Not in progress, or running in another group: not on the step.
  assert.equal(stepRun(step('S2'), working, new Set()), undefined)
  assert.equal(stepRun(step('S3'), working, new Set()), undefined)
  // Two steps in progress in the same group: the run could be for either.
  const s4 = mk('【M·J·S4】four', { status: 'doing', created: at(0, 1), who: 'a1' })
  assert.deepEqual([...sharedDoing([...tasks, s4])], ['g1/a1'])
  assert.equal(stepRun(step('S1'), working, sharedDoing([...tasks, s4])), undefined)
  // People: their run anywhere and every job, running first.
  const jobs = [
    { id: 'j1', agentId: 'a1', groupId: 'g9', label: '排队的', startedAt: 0, queued: true, wait: '' },
    { id: 'j2', agentId: 'a1', groupId: 'g1', label: '在跑的', startedAt: 60_000, queued: false, wait: '' },
  ]
  assert.deepEqual(peopleNow(item, working, jobs, 11 * 60_000), [
    { agentId: 'a1', name: 'A1', run: { groupId: 'g1', activity: '读 文件 x.ts' }, jobs: [
      { label: '在跑的', queued: false, minutes: 10, groupId: 'g1' },
      { label: '排队的', queued: true, minutes: 11, groupId: 'g9' },
    ] },
    { agentId: 'a2', name: 'A2', run: { groupId: 'g2', activity: '' }, jobs: [] },
  ])
  assert.deepEqual(peopleNow(item, {}, [], 0), [])
})

test('a step reopened after a done round still orders later work after it', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  const dev = mk('【L·I·基准开发】dev', { status: 'blocked', created: at(0, 1), updated: at(0, 9) })
  const audit = mk('【L·I·基准审计】audit', { status: 'todo', created: at(0, 12) })
  const other = mk('【L·I·接口开发】f', { status: 'doing', created: at(0, 0) })
  const passed = [{ at: at(0, 5), day: 0, kind: 'passed', status: 'done', groupId: 'g1', title: '', actorId: 'a2', laneId: 'a1', taskId: dev.id }]
  const cols = (ev) => buildWorkstreams([l, i, dev, audit, other], ev, at(1, 0)).lines[0].items[0].columns.map((c) => c.map((s) => s.name))
  // Without the event nothing has finished: everything runs side by side.
  assert.deepEqual(cols([]), [['接口开发', '基准开发', '基准审计']])
  // It passed once (then reopened): the audit created later comes after it.
  assert.deepEqual(cols(passed), [['接口开发', '基准开发'], ['基准审计']])
})

test('age by status, counted from when the current status began', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  const s = mk('【L·I·S】s', { status: 'doing', created: at(0, 0), updated: at(0, 6) })
  const ev = [
    { at: at(0, 0), kind: 'created', status: 'todo' },
    { at: at(0, 2), kind: 'status', status: 'doing' },
    { at: at(0, 3), kind: 'status', status: 'blocked' },
    { at: at(0, 6), kind: 'status', status: 'doing' },
  ].map((e) => ({ day: 0, groupId: 'g1', title: '', actorId: 'a1', laneId: 'a1', taskId: s.id, ...e }))
  const step = buildWorkstreams([l, i, s], ev, at(0, 16)).lines[0].items[0].steps[0]
  assert.equal(step.since, at(0, 6))
  assert.deepEqual(stepAge(step, at(0, 16)), { key: '已做 {d}', d: '10h' })
  const todo = mk('【L·I·S】s', { status: 'todo', created: at(0, 0) })
  assert.deepEqual(stepAge(buildWorkstreams([l, i, todo], [], at(0, 0, 40)).lines[0].items[0].steps[0], at(0, 0, 40)), { key: '已等 {d}', d: '40m' })
})

test('what a person does to a task is not the step moving', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  const owner = { id: 'u1', name: 'owner', kind: 'human' }
  const s = { ...mk('【L·I·S】s', { status: 'doing', created: at(0, 1), updated: at(2, 0), progress: '【正常】开工：x' }), updatedBy: owner }
  const tidy = [{ at: at(2, 0), day: 0, kind: 'progress', groupId: 'g1', title: '', actorId: 'u1', laneId: 'a1', taskId: s.id, detail: 'x' }]
  const step = buildWorkstreams([l, i, s], tidy, at(2, 2)).lines[0].items[0].steps[0]
  assert.equal(step.lastActivity, at(0, 1))
  assert.equal(step.stalledHours, 49)
})

test('lines: what comes after what, without the links implied by others', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  const a = mk('【L·I·A】a', { status: 'done', created: at(0, 1), done: at(0, 2) })
  const b = mk('【L·I·B】b', { status: 'done', created: at(0, 3), done: at(0, 4) })
  const c = mk('【L·I·C】c', { status: 'doing', created: at(0, 5) })
  // D names A as a 依赖 though B already comes in between: a written link is kept.
  const d = mk('【L·I·D】d', { status: 'todo', created: at(0, 6), note: '依赖：【L·I·A】' })
  const it = buildWorkstreams([l, i, a, b, c, d], [], at(0, 7)).lines[0].items[0]
  const e = it.edges.map((x) => `${x.from}>${x.to}${x.declared ? '!' : ''}`).sort()
  // A→C and A→D (inferred) are implied by A→B→…; A→D stays because it is written.
  assert.deepEqual(e, ['A>B', 'A>D!', 'B>C', 'B>D'])
})

test('a line says how the later step stands towards the earlier one', () => {
  const st = (status, extra = {}) => ({ current: { status, progress: '' }, stalledHours: 0, ...extra })
  assert.equal(edgeState(st('done'), st('done')), 'past')
  assert.equal(edgeState(st('doing'), st('done')), 'past')
  assert.equal(edgeState(st('done'), st('todo')), 'handed')
  assert.equal(edgeState(st('doing'), st('todo')), 'waiting')
  assert.equal(edgeState(st('blocked'), st('todo')), 'stuck')
  assert.equal(edgeState(st('blocked'), st('todo'), false), 'sequence')
  assert.equal(edgeState(st('doing', { stalledHours: 30 }), st('todo')), 'stuck')
})

test('held-up steps: blocked long in all, or able to start and not started', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  // Blocked 2h, moved on, then blocked again 3h ago: 5h in all.
  const s = mk('【L·I·S】s', { status: 'blocked', created: at(0, 0), updated: at(0, 13) })
  const ev = [
    { at: at(0, 1), status: 'doing' },
    { at: at(0, 2), status: 'blocked' },
    { at: at(0, 4), status: 'doing' },
    { at: at(0, 13), status: 'blocked' },
  ].map((e) => ({ day: 0, kind: 'status', groupId: 'g1', title: '', actorId: 'a1', laneId: 'a1', taskId: s.id, ...e }))
  const a = mk('【L·I·A】a', { status: 'done', created: at(0, 0), done: at(0, 1) })
  const r = mk('【L·I·R】r', { status: 'todo', created: at(0, 2) })
  const it = buildWorkstreams([l, i, s, a, r], ev, at(0, 16)).lines[0].items[0]
  const by = (n) => it.steps.find((x) => x.name === n)
  assert.equal(by('S').blockedMs, 5 * 3_600_000)
  assert.deepEqual(by('S').alert, { level: 'warn', kind: 'blocked', hours: 5 })
  // R comes after A (done at 1:00), created 2:00: ready for 14h.
  assert.deepEqual(by('R').alert, { level: 'warn', kind: 'ready', hours: 14 })
  assert.equal(it.health, 'blocked')
  assert.equal(alertOf(it).step.name, 'R')
  // 12h in all is red, and wins over a longer yellow.
  const it2 = buildWorkstreams([l, i, s, a, r], ev, at(0, 23)).lines[0].items[0]
  assert.deepEqual(it2.steps.find((x) => x.name === 'S').alert, { level: 'bad', kind: 'blocked', hours: 12 })
  assert.equal(alertOf(it2).step.name, 'S')
})

test('a fix round waiting for the review of the round before is a rework link, not a column', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  const dev1 = mk('【L·I·开发】dev', { status: 'done', created: at(0, 1), done: at(0, 2), reviewRounds: 1 })
  const rev = mk('【L·I·审计】rev', { status: 'done', created: at(0, 3), done: at(0, 4) })
  const dev2 = mk('【L·I·开发】dev', { status: 'doing', created: at(0, 5), note: `依赖：${rev.id}` })
  const it = buildWorkstreams([l, i, dev1, rev, dev2], [], at(0, 6)).lines[0].items[0]
  assert.deepEqual(it.columns.map((c) => c.map((s) => s.name)), [['开发'], ['审计']])
  assert.deepEqual(it.edges, [{ from: '开发', to: '审计', declared: false }, { from: '审计', to: '开发', declared: true, back: true }])
})

test('identically worded decisions are independent even on the same task', () => {
  const line = mk('[Release] Ship the site')
  const item = mk('[Release / Docs] Publish')
  const question = { title: 'Publish?', decisionId: 'd_first', seq: 9 }
  const history = [
    ev('asked', item.id, at(1, 9), question),
    ev('answered', item.id, at(1, 10), { ...question, seq: 10 }),
    ev('asked', item.id, at(2, 9), { ...question, decisionId: 'd_second', seq: 11 }),
  ]
  const ws = buildWorkstreams([line, item], normalizeWorkstream({ events: history }).events)
  assert.deepEqual(ws.lines[0].decisions.map(d => d.seq), [11])
})

test('simultaneous imports cannot imply a dependency cycle', () => {
  const line = mk('[Import] Move projects')
  const options = { status: 'done', created: at(1, 9), done: at(1, 9) }
  const steps = ['A', 'B'].map((name) => mk(`[Import / Files / ${name}]`, options))
  const item = buildWorkstreams([line, ...steps], []).lines[0].items[0]
  assert.equal(item.columns.length, 1)
  assert.deepEqual(item.edges, [])
})

test('a late heartbeat or snapshot from a former group never supplies activity for a retained item', () => {
  const run = { agentId: 'agent', groupId: 'old', startedAt: 1, activity: 'private' }
  const item = { steps: [{ current: { status: 'doing', groupId: 'keep', assignee: { id: 'agent', name: 'Dev' } } }] }
  const groups = new Set(['keep'])
  for (const live of [{}, { old: { agent: 1 }, keep: {} }]) {
    const working = visibleWorking(groups, live, { old: { agent: run } }, [run])
    assert.deepEqual(peopleNow(item, working, []), [])
  }
  const retained = { ...run, groupId: 'keep', activity: 'public' }
  const working = visibleWorking(groups, { keep: { agent: 1 } }, {}, [run, retained])
  assert.deepEqual(peopleNow(item, working, [])[0].run, { groupId: 'keep', activity: 'public' })
})

test('standalone issue tags are not workstreams but remain ordinary tasks', () => {
  const old = [mk('[WIP] Fix login'), mk('[P0] Fix navigation')]
  const ws = buildWorkstreams([...old, perfLine, perfStep], [])
  assert.deepEqual(ws.lines.map((l) => l.name), ['Perf'])
  assert.equal(ws.unclassified.length, 2)
  assert.equal(ws.groups.length, 1)
  assert.equal(ws.groups[0].tasks.length, 2)
})

test('missing parent tasks are auto-grouped with provenance, keeping formal lines and explicit edges', () => {
  const steps = []
  for (let i = 1; i <= 5; i++) {
    steps.push(mk(`【策略·事项${i}·开发】d${i}`, { status: 'done', created: at(0, 8 + i), done: at(0, 9 + i) }))
    steps.push(mk(`【策略·事项${i}·验收】v${i}`, { status: 'todo', created: at(0, 12 + i), note: `依赖：【策略·事项${i}·开发】` }))
  }
  const formalLine = mk('【正式】主线目标', { status: 'doing', created: at(0, 0) })
  const formalItem = mk('【正式·事项】目标', { status: 'doing', created: at(0, 1) })
  const formalStep = mk('【正式·事项·开发】d', { status: 'doing', created: at(0, 2) })
  const ws = buildWorkstreams([...steps, formalLine, formalItem, formalStep], [], at(0, 20))
  const auto = ws.lines.find((l) => l.name === '策略')
  assert.ok(auto, 'line without a 1-segment parent task is shown')
  assert.equal(auto.auto, true)
  assert.equal(auto.task, undefined)
  assert.equal(auto.tasks.length, 10)
  assert.equal(auto.items.length, 5)
  for (const it of auto.items) {
    assert.equal(it.auto, true)
    assert.equal(it.steps.length, 2)
    assert.equal(it.tasks.length, 2)
    // The written 依赖 stays a solid edge even when the parents are missing.
    assert.deepEqual(it.edges, [{ from: '开发', to: '验收', declared: true }])
    assert.deepEqual(itemOwners(it), ['A1'])
  }
  assert.deepEqual(lineOwners(auto), ['A1'])
  const formal = ws.lines.find((l) => l.name === '正式')
  assert.equal(formal.auto, false)
  assert.equal(formal.task.id, formalLine.id)
  assert.equal(formal.items[0].task.id, formalItem.id)
  assert.equal(formal.items[0].auto, false)
  assert.equal(formal.items[0].tasks.length, 2)
})

test('ordinary tasks are grouped side by side per group and links only use verifiable evidence', () => {
  const delivered = mk('交付任务', { id: 't_delivered', groupId: 'g1', groupName: '研发', status: 'done', created: at(0, 1), done: at(0, 2), deliverySeq: 10 })
  const follow = mk('后续任务', { id: 't_follow', groupId: 'g1', groupName: '研发', sourceSeq: 10, created: at(0, 3) })
  const crossGroup = mk('别群同序号', { id: 't_cross', groupId: 'g2', groupName: '市场', sourceSeq: 10, created: at(0, 3) })
  const sameSourceA = mk('同源任务 A', { id: 't_same_a', groupId: 'g1', groupName: '研发', sourceSeq: 7, created: at(0, 4) })
  const sameSourceB = mk('同源任务 B', { id: 't_same_b', groupId: 'g1', groupName: '研发', sourceSeq: 7, created: at(0, 4, 1) })
  const nearTime = mk('时间很近的任务', { id: 't_near', groupId: 'g1', groupName: '研发', created: at(0, 4, 2) })
  const depends = mk('依赖任务', { id: 't_depends', groupId: 'g1', groupName: '研发', created: at(0, 5), note: '依赖：t_follow' })
  const sameTitleOtherGroup = mk('同名的任务', { id: 't_title_g2', groupId: 'g2', groupName: '市场', risk: 'high', created: at(0, 6) })
  const sameTitle = mk('同名的任务', { id: 't_title_g1', groupId: 'g1', groupName: '研发', risk: 'high', created: at(0, 6) })
  const tasks = [delivered, follow, crossGroup, sameSourceA, sameSourceB, nearTime, depends, sameTitleOtherGroup, sameTitle]
  const ws = buildWorkstreams(tasks, [], at(1))
  assert.deepEqual(ws.lines, [])
  assert.equal(ws.groups.length, 2)
  const g1 = ws.groups.find((g) => g.groupId === 'g1')
  const g2 = ws.groups.find((g) => g.groupId === 'g2')
  assert.equal(g1.tasks.length, 7)
  assert.equal(g2.tasks.length, 2)
  assert.deepEqual(g1.edges, [
    { from: 't_follow', to: 't_depends', kind: 'dependency', declared: true },
    { from: 't_delivered', to: 't_follow', kind: 'delivery', declared: false },
  ])
  // Same source message is recorded as a cluster, not turned into a causal edge.
  assert.deepEqual(sourceClusters(tasks).find((c) => c.seq === 7), { groupId: 'g1', seq: 7, taskIds: ['t_same_a', 't_same_b'] })
  assert.deepEqual(g1.edges.filter((e) => e.kind === 'dependency'), [{ from: 't_follow', to: 't_depends', kind: 'dependency', declared: true }])
  // Close creation times and equal titles/risk never create a link.
  assert.ok(!ws.links.some((e) => [e.from, e.to].includes('t_near')))
  assert.ok(!ws.links.some((e) => [e.from, e.to].includes('t_title_g1')))
  assert.ok(!ws.links.some((e) => e.from === 't_delivered' && e.to === 't_cross'))
  assert.equal(taskLinks(tasks).length, 2)
  // A note alone cannot establish who assigned a task.
  const agent = mk('派工任务', { id: 't_dispatch', createdBy: { id: 'a_lead', name: 'Lead', kind: 'agent' }, assignee: { id: 'a_dev', name: 'Dev', kind: 'agent' }, sourceSeq: 3, note: '派活：#3' })
  assert.deepEqual(dispatchOf(agent), { byId: 'a_lead', byName: 'Lead', toId: 'a_dev', toName: 'Dev', sourceSeq: 3, evidence: 'agent' })
  const noteOnly = mk('派工任务 2', { id: 't_dispatch2', createdBy: { id: 'u1', name: 'U1', kind: 'human' }, assignee: { id: 'a_dev', name: 'Dev', kind: 'agent' }, note: '派活：#4' })
  assert.equal(dispatchOf(noteOnly), null)
  assert.equal(dispatchOf(mk('A', { createdBy: { id: 'a_lead', name: 'Lead' }, sourceSeq: 3, note: 'Delegated: #3' }))?.byId, 'a_lead')
  assert.equal(dispatchOf({ ...agent, sourceSeq: 5 }), null)
  assert.equal(dispatchOf(mk('普通任务', { id: 't_plain' })), null)
  assert.deepEqual(lineBlockers({ items: [] }), [])
})


test('ordinary task delivery inference skips late sources and loops', () => {
  // A earlier with sourceSeq=10; B later with deliverySeq=10 and depends on A: no B→A guess.
  const a = mk('A', { id: 't_a', groupId: 'g1', status: 'doing', created: at(0, 1), sourceSeq: 10 })
  const b = mk('B', { id: 't_b', groupId: 'g1', status: 'doing', created: at(0, 2), deliverySeq: 10, dependsOn: ['t_a'] })
  assert.deepEqual(taskLinks([a, b]), [{ from: 't_a', to: 't_b', kind: 'dependency', declared: true }])
  // A late delivery source by itself is not a historical link.
  const c = mk('C', { id: 't_c', groupId: 'g1', status: 'doing', created: at(0, 1), sourceSeq: 11 })
  const d = mk('D', { id: 't_d', groupId: 'g1', status: 'doing', created: at(0, 3), deliverySeq: 11 })
  assert.deepEqual(taskLinks([c, d]), [])
  // Even an earlier source whose delivery would close a loop through a dependency is skipped.
  const x = mk('X', { id: 't_x', groupId: 'g1', status: 'doing', created: at(0, 1), sourceSeq: 12 })
  const y = mk('Y', { id: 't_y', groupId: 'g1', status: 'doing', created: at(0, 0), deliverySeq: 12, dependsOn: ['t_x'] })
  assert.deepEqual(taskLinks([x, y]), [{ from: 't_x', to: 't_y', kind: 'dependency', declared: true }])
})

test('shared delivery receipts do not create an ambiguous fan-out', () => {
  const t = [mk('A', { deliverySeq: 7 }), mk('B', { deliverySeq: 7 }), mk('C', { sourceSeq: 7 })]
  assert.deepEqual(taskLinks(t), [])
})

test('structured blocker is visible when the last progress line is stale', () => {
  const t = mk('【A·B·C】', { status: 'blocked', progress: '开始整理', blockedBy: '等权限' })
  assert.deepEqual(lineBlockers(buildWorkstreams([t], [], at(3)).lines[0]), ['等权限'])
})

test('explicit task dependencies drive the mainline graph with solid id edges', () => {
  const l = mk('【L】主线', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】事项', { status: 'doing', created: at(0, 0) })
  const a = mk('【L·I·开发】A', { id: 't_dev', status: 'todo', created: at(0, 1), dependsOn: [] })
  const b = mk('【L·I·审核】B', { id: 't_rev', status: 'todo', created: at(0, 2), dependsOn: ['t_dev'] })
  const c = mk('【L·I·修复】C', { id: 't_fix', status: 'todo', created: at(0, 3), dependsOn: ['t_dev', 't_rev'] })
  const d = mk('【L·I·复审】D', { id: 't_recheck', status: 'todo', created: at(0, 4), dependsOn: ['t_fix'] })
  const item = buildWorkstreams([l, i, a, b, c, d], [], at(0, 6)).lines[0].items[0]
  assert.deepEqual(item.columns.map((col) => col.map((s) => s.name)), [['开发'], ['审核'], ['修复'], ['复审']])
  assert.deepEqual(
    item.edges.map((e) => `${e.from}>${e.to}${e.declared ? '!' : ''}`).sort(),
    ['修复>复审!', '审核>修复!', '开发>修复!', '开发>审核!'],
  )
  assert.deepEqual(item.steps.find((s) => s.name === '修复').deps.sort(), ['t_dev', 't_rev'])
  // The declared graph must not be joined by inferred timing edges.
  assert.ok(item.edges.every((e) => e.declared))
})

test('outside prerequisites remain visible after completion without creating blockers or extra steps', () => {
  const a = mk('【L·A·发布】released', { id: 't_a', groupId: 'g1', status: 'done', done: at(0, 1) })
  const b = mk('【Other·B·网页】done', { id: 't_b', groupId: 'g1', status: 'done', done: at(0, 2) })
  const c = mk('【L·C·开发】develop', { id: 't_c', groupId: 'g1', dependsOn: ['t_a', 't_b'] })
  const d = mk('【L·C·验收】accept', { id: 't_d', groupId: 'g1', dependsOn: ['t_c'] })
  const item = (...tasks) => buildWorkstreams([...tasks, c, d], [], at(0, 5)).lines.find(l => l.name === 'L').items.find(i => i.name === 'C')
  const current = item(a, b)
  assert.deepEqual(current.externalInputs.map(({ from, to }) => [from.id, to.id]), [['t_a', 't_c'], ['t_b', 't_c']])
  assert.deepEqual(current.blockedBy, [])
  assert.equal(current.total, 2)
  assert.equal(current.edges.length, 1)
  assert.deepEqual(item({ ...a, groupId: 'g2' }).externalInputs, [])
})

test('backfilling an older task places its later input first and clearing removes the line', () => {
  const old = mk('【L·I·报告】old', { id: 't_old', created: at(0, 1) })
  const input = mk('【L·I·数据】new', { id: 't_input', status: 'done', created: at(0, 2), done: at(0, 3) })
  const graph = (dependsOn) => buildWorkstreams([mk('【L】line'), mk('【L·I】item'), { ...old, dependsOn }, input], [], at(0, 4)).lines[0].items[0]
  const linked = graph(['t_input'])
  assert.deepEqual(linked.columns.map(c => c.map(s => s.name)), [['数据'], ['报告']])
  assert.deepEqual(linked.edges.map(e => [e.from, e.to, e.declared]), [['数据', '报告', true]])
  assert.deepEqual(graph([]).edges, [])
})

test('explicit dependency choices override timing inference and legacy delivery guesses', () => {
  const l = mk('【L】line')
  const i = mk('【L·I】item')
  const longDone = mk('【L·I·早先】early', { id: 't_early', status: 'done', created: at(0, 1), done: at(0, 2) })
  const parallel = mk('【L·I·并行】now', { id: 't_parallel', status: 'doing', created: at(0, 3), dependsOn: [] })
  const explicit = mk('【L·I·只等】waits', { id: 't_explicit', status: 'todo', created: at(0, 4), dependsOn: ['t_early'] })
  const item = buildWorkstreams([l, i, longDone, parallel, explicit], [], at(0, 5)).lines[0].items[0]
  assert.equal(item.edges.some((e) => e.to === '并行'), false, '[] must not get inferred predecessors')
  assert.equal(item.edges.some((e) => e.from === '并行'), false)
  assert.deepEqual(
    item.edges.filter((e) => e.to === '只等').map((e) => `${e.from}>${e.to}${e.declared ? '!' : ''}`),
    ['早先>只等!'],
  )
  // The same task without the new field keeps legacy timing inference (dashed).
  const legacy = mk('【L·I·旧】old', { id: 't_old', status: 'todo', created: at(0, 4) })
  const oldItem = buildWorkstreams([l, i, longDone, legacy], [], at(0, 5)).lines[0].items[0]
  assert.ok(oldItem.edges.some((e) => e.from === '早先' && e.to === '旧' && !e.declared))
  // Ordinary legacy delivery inference remains dashed, while explicit [] suppresses it.
  const delivered = mk('交付', { id: 't_delivered', groupId: 'g1', status: 'done', created: at(0, 1), done: at(0, 2), deliverySeq: 10 })
  const oldFollow = mk('后续', { id: 't_follow', groupId: 'g1', sourceSeq: 10, created: at(0, 3) })
  assert.deepEqual(taskLinks([delivered, oldFollow]), [{ from: 't_delivered', to: 't_follow', kind: 'delivery', declared: false }])
  const newFollow = mk('新后续', { id: 't_new_follow', groupId: 'g1', sourceSeq: 10, created: at(0, 4), dependsOn: [] })
  assert.deepEqual(taskLinks([delivered, newFollow]).filter((e) => e.to === 't_new_follow'), [])
  // reviewOf/reworkOf also declare a new relationship even if a server has not merged them yet.
  const review = mk('审核', { id: 't_review', groupId: 'g1', sourceSeq: 10, created: at(0, 5), reviewOf: 't_delivered' })
  assert.deepEqual(taskLinks([delivered, review]), [{ from: 't_delivered', to: 't_review', kind: 'dependency', declared: true }])
  const otherDelivery = mk('另一个交付', { id: 't_other_delivery', groupId: 'g1', status: 'done', created: at(0, 6), done: at(0, 7), deliverySeq: 11 })
  const reviewOnly = mk('审核', { id: 't_review_only', groupId: 'g1', sourceSeq: 11, created: at(0, 8), reviewOf: 't_delivered' })
  assert.deepEqual(
    taskLinks([delivered, otherDelivery, reviewOnly]).filter((e) => e.to === 't_review_only'),
    [{ from: 't_delivered', to: 't_review_only', kind: 'dependency', declared: true }],
  )
})

test('same-named steps stay distinct when they declare different dependencies', () => {
  const l = mk('【L】line')
  const i = mk('【L·I】item')
  const a = mk('【L·I·开发】A', { id: 't_a', status: 'done', created: at(0, 1), done: at(0, 2), dependsOn: [] })
  const b = mk('【L·I·审核】B', { id: 't_b', status: 'todo', created: at(0, 3), dependsOn: ['t_a'] })
  const c = mk('【L·I·开发】C', { id: 't_c', status: 'todo', created: at(0, 4), dependsOn: ['t_a', 't_b'] })
  const d = mk('【L·I·复审】D', { id: 't_d', status: 'todo', created: at(0, 5), dependsOn: ['t_c'] })
  const item = buildWorkstreams([l, i, a, b, c, d], [], at(0, 6)).lines[0].items[0]
  assert.equal(item.steps.length, 4)
  assert.deepEqual(new Set(item.steps.map((s) => s.current.id)), new Set(['t_a', 't_b', 't_c', 't_d']))
  assert.deepEqual(item.columns.map((col) => col.map((s) => s.current.id)), [['t_a'], ['t_b'], ['t_c'], ['t_d']])
  const pairs = item.edges.map((e) => `${e.from}>${e.to}:${e.declared}`).sort()
  assert.equal(pairs.length, 4)
  assert.ok(item.edges.every((e) => e.declared))
})

test('ordinary tasks keep a task-id graph with declared solid and legacy inferred dashed edges', () => {
  const a = mk('开发', { id: 't_a', groupId: 'g1', status: 'doing', created: at(0, 1), dependsOn: [] })
  const b = mk('审核', { id: 't_b', groupId: 'g1', status: 'doing', created: at(0, 2), dependsOn: [] })
  const c = mk('修复', { id: 't_c', groupId: 'g1', status: 'todo', created: at(0, 3), dependsOn: ['t_a', 't_b'] })
  const d = mk('审核', { id: 't_d', groupId: 'g1', status: 'todo', created: at(0, 4), dependsOn: ['t_c'] })
  const oldDelivered = mk('旧交付', { id: 't_old_delivered', groupId: 'g1', status: 'done', created: at(0, 1), done: at(0, 2), deliverySeq: 20 })
  const oldFollow = mk('旧后续', { id: 't_old_follow', groupId: 'g1', status: 'done', created: at(0, 3), sourceSeq: 20 })
  const ws = buildWorkstreams([a, b, c, d, oldDelivered, oldFollow], [], at(0, 5))
  const g = ws.groups[0]
  assert.equal(g.tasks.length, 6)
  const declared = g.edges.filter((e) => e.declared).map((e) => `${e.from}>${e.to}`).sort()
  assert.deepEqual(declared, ['t_a>t_c', 't_b>t_c', 't_c>t_d'])
  assert.deepEqual(g.edges.filter((e) => !e.declared), [{ from: 't_old_delivered', to: 't_old_follow', kind: 'delivery', declared: false }])
  assert.deepEqual(g.columns.map((col) => col.map((x) => x.id).sort()), [['t_a', 't_b', 't_old_delivered'], ['t_c', 't_old_follow'], ['t_d']])
  // Two unrelated doing tasks are parallel branches, never a fake chain.
  const p1 = mk('并行一', { id: 't_p1', groupId: 'g2', status: 'doing', created: at(0, 1) })
  const p2 = mk('并行二', { id: 't_p2', groupId: 'g2', status: 'doing', created: at(0, 2) })
  const parallel = buildWorkstreams([p1, p2], [], at(0, 3)).groups[0]
  assert.deepEqual(parallel.edges, [])
  assert.deepEqual(parallel.columns, [[p1, p2]])
})


test('review and rework links use delivery, not source done, so they do not wait', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  // A is delivered but not done yet: review B can exist and start.
  const a = mk('【L·I·开发】A', { id: 't_a', status: 'doing', created: at(0, 1), deliverySeq: 12, dependsOn: [] })
  const b = mk('【L·I·审核】B', { id: 't_b', status: 'todo', created: at(0, 2), dependsOn: ['t_a'], reviewOf: 't_a' })
  // B was delivered, then A was rejected and its delivery reset: rework C merged A and B.
  const c = mk('【L·I·修复】C', { id: 't_c', status: 'todo', created: at(0, 3), dependsOn: ['t_a', 't_b'], reworkOf: 't_b' })
  const item = buildWorkstreams([l, i, a, b, c], [], at(0, 4)).lines[0].items[0]
  const byName = (n) => item.steps.find((s) => s.name === n)
  for (const pair of [['开发', '审核'], ['开发', '修复'], ['审核', '修复']]) {
    const e = item.edges.find((x) => x.from === pair[0] && x.to === pair[1])
    assert.equal(e?.relaxed, true, `${pair[0]}→${pair[1]} is relaxed`)
    assert.equal(edgeState(byName(pair[0]), byName(pair[1]), true, true), 'linked')
  }
  // A normal dependency on the same not-done source still waits.
  const d = mk('【L·I·测试】D', { id: 't_d', status: 'todo', created: at(0, 4), dependsOn: ['t_a'] })
  const normal = buildWorkstreams([l, i, a, d], [], at(0, 5)).lines[0].items[0]
  assert.equal(normal.edges.find((x) => x.from === '开发' && x.to === '测试')?.relaxed, undefined)
  assert.equal(edgeState(normal.steps.find((s) => s.name === '开发'), normal.steps.find((s) => s.name === '测试'), true, false), 'waiting')
})

test('review and rework links neither block another item nor wait to be ready', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i1 = mk('【L·A】item A', { status: 'doing', created: at(0, 0) })
  const i2 = mk('【L·B】item B', { status: 'doing', created: at(0, 0) })
  const orig = mk('【L·A·开发】dev', { id: 't_orig', status: 'doing', created: at(0, 1), deliverySeq: 9, dependsOn: [] })
  const review = mk('【L·B·审核】rev', { id: 't_rev', status: 'todo', created: at(0, 2), dependsOn: ['t_orig'], reviewOf: 't_orig' })
  const ws = buildWorkstreams([l, i1, i2, orig, review], [], at(0, 16))
  assert.deepEqual(ws.lines[0].items.find((x) => x.name === 'B').blockedBy, [])
  const normal = mk('【L·B·实现】impl', { id: 't_impl', status: 'todo', created: at(0, 2), dependsOn: ['t_orig'] })
  const ws2 = buildWorkstreams([l, i1, i2, orig, normal], [], at(0, 16))
  assert.deepEqual(ws2.lines[0].items.find((x) => x.name === 'B').blockedBy, [{ line: 'L', item: 'A', step: '开发' }])
  // A todo review step with a relaxed predecessor is ready, not held back by source done.
  const l2 = mk('【L2】line', { status: 'doing', created: at(0, 0) })
  const i3 = mk('【L2·I】item', { status: 'doing', created: at(0, 0) })
  const a2 = mk('【L2·I·开发】A', { id: 't_a2', status: 'doing', created: at(0, 1), deliverySeq: 5, dependsOn: [] })
  const r2 = mk('【L2·I·审核】B', { id: 't_r2', status: 'todo', created: at(0, 2), dependsOn: ['t_a2'], reviewOf: 't_a2' })
  const item = buildWorkstreams([l2, i3, a2, r2], [], at(0, 16)).lines[0].items[0]
  assert.deepEqual(item.steps.find((s) => s.name === '审核').alert, { level: 'warn', kind: 'ready', hours: 14 })
})


test('step layout infers dashed edges from a unique delivery message in the same group', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  // Both steps are doing; only the unique delivered message links them.
  const dev = mk('【L·I·开发】dev', { id: 't_dev', status: 'doing', created: at(0, 1), deliverySeq: 20 })
  const rev = mk('【L·I·审核】rev', { id: 't_rev', status: 'doing', created: at(0, 2), sourceSeq: 20 })
  const item = buildWorkstreams([l, i, dev, rev], [], at(0, 3)).lines[0].items[0]
  assert.deepEqual(item.edges, [{ from: '开发', to: '审核', declared: false }])
  assert.deepEqual(item.columns.map((col) => col.map((s) => s.name)), [['开发'], ['审核']])
  // Cross-group source with the same sequence number is not a link.
  const cross = mk('【L·I·审核】cross', { id: 't_cross', groupId: 'g2', groupName: 'g2', status: 'doing', created: at(0, 2), sourceSeq: 20 })
  assert.deepEqual(buildWorkstreams([l, i, dev, cross], [], at(0, 3)).lines[0].items[0].edges, [])
  // A shared delivery receipt is ambiguous and creates no edge.
  const shared1 = mk('【L·I·开发】a', { id: 't_sh1', status: 'doing', created: at(0, 1), deliverySeq: 20 })
  const shared2 = mk('【L·I·测试】b', { id: 't_sh2', status: 'doing', created: at(0, 1, 30), deliverySeq: 20 })
  const afterShared = mk('【L·I·审核】c', { id: 't_sh3', status: 'doing', created: at(0, 2), sourceSeq: 20 })
  assert.ok(!buildWorkstreams([l, i, shared1, shared2, afterShared], [], at(0, 3)).lines[0].items[0].edges.some((e) => e.to === '审核'))
  // Explicit [] declares no prerequisites and is not overridden by delivery inference.
  const explicit = mk('【L·I·审核】explicit', { id: 't_explicit', status: 'doing', created: at(0, 2), sourceSeq: 20, dependsOn: [] })
  assert.deepEqual(buildWorkstreams([l, i, dev, explicit], [], at(0, 3)).lines[0].items[0].edges, [])
  // Same-source siblings only share the source; they are not linked to each other.
  const sib1 = mk('【L·I·审核】s1', { id: 't_sib1', status: 'doing', created: at(0, 2), sourceSeq: 21 })
  const sib2 = mk('【L·I·复审】s2', { id: 't_sib2', status: 'doing', created: at(0, 3), sourceSeq: 21 })
  assert.deepEqual(buildWorkstreams([l, i, sib1, sib2], [], at(0, 4)).lines[0].items[0].edges, [])
  // One unique delivery may fan out to several follow-ups, from the source to each (never between them).
  const delivered = mk('【L·I·开发】del', { id: 't_del', status: 'doing', created: at(0, 1), deliverySeq: 21 })
  const fan = buildWorkstreams([l, i, delivered, sib1, sib2], [], at(0, 4)).lines[0].items[0]
  assert.deepEqual(
    fan.edges.map((e) => `${e.from}>${e.to}:${e.declared}`).sort(),
    ['开发>复审:false', '开发>审核:false'],
  )
})


test('historical delivery inference skips late sources and never turns a reverse link into rework', () => {
  const l = mk('【L】line', { status: 'doing', created: at(0, 0) })
  const i = mk('【L·I】item', { status: 'doing', created: at(0, 0) })
  // The delivery source was created after its downstream task: not a historical edge.
  const down = mk('【L·I·审核】down', { id: 't_down', status: 'doing', created: at(0, 1), sourceSeq: 30 })
  const late = mk('【L·I·开发】late', { id: 't_late', status: 'doing', created: at(0, 3), deliverySeq: 30 })
  assert.deepEqual(buildWorkstreams([l, i, down, late], [], at(0, 4)).lines[0].items[0].edges, [])
  // Even with a timing edge from down to late, the late delivery edge is skipped, not drawn as rework.
  const doneDown = mk('【L·I·审核】done', { id: 't_done', status: 'done', created: at(0, 1), done: at(0, 2), sourceSeq: 31 })
  const late2 = mk('【L·I·开发】late2', { id: 't_late2', status: 'doing', created: at(0, 3), deliverySeq: 31 })
  const timed = buildWorkstreams([l, i, doneDown, late2], [], at(0, 4)).lines[0].items[0]
  assert.equal(timed.edges.some((e) => e.from === '开发' && e.to === '审核'), false)
  assert.ok(timed.edges.every((e) => !e.back))
  // A declared edge closing a loop with the delivery guess keeps the declared direction, no back edge.
  const a = mk('【L·I·开发】A', { id: 't_a', status: 'doing', created: at(0, 1), deliverySeq: 32, dependsOn: ['t_b'] })
  const b = mk('【L·I·审核】B', { id: 't_b', status: 'doing', created: at(0, 2), sourceSeq: 32 })
  const cyc = buildWorkstreams([l, i, a, b], [], at(0, 3)).lines[0].items[0]
  assert.deepEqual(cyc.edges.map((e) => `${e.from}>${e.to}:${e.declared}:${!!e.back}`), ['审核>开发:true:false'])
})

test('same-source tasks stay together without becoming a causal chain', () => {
  const a = mk('A', { id: 't_a', sourceSeq: 9, created: at(0, 1) })
  const mid = mk('mid', { id: 't_mid', created: at(0, 2) })
  const b = mk('B', { id: 't_b', sourceSeq: 9, created: at(0, 3) })
  const ws = buildWorkstreams([a, mid, b], [], at(1))
  assert.deepEqual(ws.groups[0].tasks.map((t) => t.id), ['t_a', 't_b', 't_mid'])
  assert.deepEqual(ws.groups[0].edges, [])
  assert.deepEqual(sourceClusters(ws.groups[0].tasks).find((c) => c.seq === 9), { groupId: 'g1', seq: 9, taskIds: ['t_a', 't_b'] })
})

test('stock-like data stays usable: 5 same-line tasks and 107 ordinary tasks are all accounted for', () => {
  const lineTasks = Array.from({ length: 5 }, (_, i) => mk(`【主线】任务${i}`, { groupId: 'g_stock', groupName: 'stock', status: i ? 'todo' : 'doing', created: at(0, i) }))
  const plain = Array.from({ length: 107 }, (_, i) => mk(`普通任务 ${i}`, { groupId: 'g_stock', groupName: 'stock', created: at(0, 0) + (i + 10) * 60_000 }))
  const ws = buildWorkstreams([...lineTasks, ...plain], [], at(1))
  assert.equal(ws.lines.length, 1)
  assert.equal(ws.lines[0].name, '主线')
  assert.equal(ws.lines[0].auto, false)
  assert.equal(ws.lines[0].items.length, 0)
  assert.equal(ws.lines[0].tasks.length, 5)
  assert.equal(ws.groups.length, 1)
  assert.equal(ws.groups[0].tasks.length, 107)
  assert.equal(ws.groups[0].edges.length, 0)
  assert.equal(ws.lines[0].tasks.length + ws.groups[0].tasks.length, 112)
})

test('line headers expose blockers and owners from their tasks and items', () => {
  const l = mk('【L】line', { status: 'doing' })
  const a = mk('【L·A】item', { status: 'doing' })
  const s = mk('【L·A·S】step', { status: 'blocked', progress: '【卡住】等外部放行' })
  const line = buildWorkstreams([l, a, s], [], at(0, 6)).lines[0]
  assert.deepEqual(lineBlockers(line), ['等外部放行'])
  assert.deepEqual(lineOwners(line), ['A1'])
})

test('membership filtering, truncation and render budgets keep large or stale responses in check', () => {
  const tasks = [mk('a', { groupId: 'g1' }), mk('b', { groupId: 'g2' })]
  assert.deepEqual(visibleTasksForGroups(tasks, new Set(['g1'])).map((t) => t.groupId), ['g1'])
  assert.equal(visibleTasksForGroups(tasks, null).length, 2)
  assert.equal(taskListTruncated(499, false), false)
  assert.equal(taskListTruncated(500, false), true)
  assert.equal(taskListTruncated(3, true), true)
  assert.equal(taskListTruncated(977, false, true), false)
  assert.equal(taskListTruncated(2000, true, true), true)
  const empty = buildWorkstreams([], [], 0)
  assert.deepEqual(empty.lines, [])
  assert.deepEqual(empty.groups, [])
  assert.deepEqual(empty.unclassified, [])

  const big = Array.from({ length: 1200 }, (_, i) => mk(`任务${i}`, { groupId: `g${i % 4}`, groupName: `G${i % 4}`, created: at(0, 0) + i * 60_000 }))
  const ws = buildWorkstreams(big, [], at(2))
  assert.equal(ws.groups.reduce((sum, g) => sum + g.tasks.length, 0), 1200)
  assert.equal(ws.links.length, 0)

  const many = Array.from({ length: 30 }, (_, i) => mk(`【L·I${i}·S】s`, { created: at(0, 1) + i * 60_000 }))
  const withLine = buildWorkstreams([mk('【L】主线'), ...many], [], at(1))
  const items = withLine.lines[0].items
  assert.equal(items.length, 30)
  const split = splitFlowGraphs(items, false, 24)
  assert.equal(split.shown.length, 24)
  assert.equal(split.rest.length, 6)
  assert.equal(splitFlowGraphs(items, true, 24).shown.length, 30)
  assert.equal(splitFlowGraphs(items, true, 24).rest.length, 0)
})

test('same-named workstreams and their named dependencies stay in the source group', () => {
  const cards = ['g1', 'g2'].flatMap(groupId => [
    mk('【L·A·取数】', { groupId, status: groupId === 'g1' ? 'done' : 'doing' }),
    mk('【L·B·出报】', { groupId, note: '依赖：【L·A·取数】' }),
  ])
  const { lines } = buildWorkstreams(cards, [])
  assert.equal(lines.length, 2)
  assert.equal(new Set(lines.map(l => l.key)).size, 2)
  for (const l of lines) {
    assert.ok(l.tasks.every(t => t.groupId === l.groupId))
    assert.equal(l.items.find(i => i.name === 'B').blockedBy.length, l.groupId === 'g1' ? 0 : 1)
  }
})

test('ordinary downstream retains completed structured inputs outside its own graph', () => {
  const a = mk('【L·I·发布】', { id: 't_a', status: 'done' })
  const b = mk('记录', { id: 't_b', dependsOn: ['t_a'] })
  const c = mk('复盘', { id: 't_c', dependsOn: ['t_b'] })
  const group = (input) => buildWorkstreams([input, b, c], []).groups[0]
  assert.deepEqual(group(a).externalInputs.get(b.id), [{ from: a, to: b }])
  assert.equal(group(a).externalInputs.has(c.id), false)
  assert.equal(group(a).edges.length, 1)
  assert.equal(group({ ...a, groupId: 'g2' }).externalInputs.size, 0)
})

test('overview identifies completed work and a real next action rather than assuming task order', async () => {
  const { lineFocus } = await import('./workstream.ts')
  const a = mk('【L·A·整理】', { id: 't_a', status: 'done', done: at(1, 1) })
  const b = mk('【L·B·提交】', { id: 't_b', status: 'blocked', blockedBy: '等待验收', deliverySeq: 4, dependsOn: ['t_a'] })
  const c = mk('【L·C·上线】', { id: 't_c', dependsOn: ['t_b'] })
  const pick = (...tasks) => lineFocus(buildWorkstreams(tasks, [], at(2)).lines[0], new Map(tasks.map(t => [t.id, t])))
  const review = { ...b, independentReview: true, reviewerId: 'qa' }
  const focus = pick(a, review, c)
  assert.equal(focus.completed.id, a.id)
  assert.equal(focus.current.id, b.id)
  assert.equal(focus.action, 'review')
  assert.equal(pick(a, { ...review, freezeReason: 'hold' }).action, 'frozen')
  assert.equal(pick(a, c).action, 'waiting')
  assert.equal(pick(a, { ...c, dependsOn: ['t_a'] }).action, 'ready')
  assert.equal(pick(a, { ...c, dependsOn: undefined }).action, 'check')
  assert.equal(pick(a).action, 'done')
})
