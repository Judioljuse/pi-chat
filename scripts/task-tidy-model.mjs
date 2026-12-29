// Optional live-model check. Only a loopback Responses endpoint and a disposable
// PiChat server. No user credentials, history files, model mocks or fallback.
import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtempSync, rmSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

const [binary, model, language = 'zh', suite = 'main'] = process.argv.slice(2)
assert(['main', 'extra'].includes(suite))
assert(binary && model && ['zh', 'en'].includes(language), 'node scripts/task-tidy-model.mjs ./pichat MODEL [zh|en] [extra]')
const url = new URL(process.env.PICHAT_TIDY_URL)
assert(['127.0.0.1', '[::1]'].includes(url.hostname) && !url.username && !url.password)
assert(process.env.PICHAT_TIDY_API_KEY)
const port = createServer().listen(0, '127.0.0.1')
await once(port, 'listening')
const host = '127.0.0.1:' + port.address().port
await new Promise((done) => port.close(done))
const base = 'http://' + host
const dir = mkdtempSync(join(tmpdir(), 'pichat-editor-'))
const env = { PATH: process.env.PATH, HOME: dir, TMPDIR: dir, LANG: 'C.UTF-8' }
const args = ['--data', dir, '--listen', host, '--public-url', base, '--update', 'off']
const tidy = '/task-history/tidy'
let cookie, stream, server
async function api(path, body, method = body ? 'POST' : 'GET') {
  const r = await fetch(base + '/api/v1' + path, {
    method,
    headers: {
      Origin: base,
      Cookie: cookie || '',
      'Content-Type': 'application/json',
      'X-Pichat-Lang': language,
    },
    body: JSON.stringify(body),
  })
  if (r.headers.has('set-cookie')) cookie = r.headers.get('set-cookie').split(';')[0]
  assert(r.ok, path + ' ' + r.status)
  return r.json()
}
try {
  const code = execFileSync(resolve(binary), ['admin-link', ...args], { env, encoding: 'utf8' })
    .trim()
    .split('/')
    .at(-1)
  server = spawn(resolve(binary), ['serve', ...args], { env, stdio: 'ignore' })
  for (let i = 0; i < 100; i++) {
    if (
      await fetch(base + '/healthz').then(
        (r) => r.ok,
        () => false,
      )
    )
      break
    await delay(100)
  }
  await api('/auth/redeem', { code, name: 'tester', displayName: 'Editor', password: 'local-test-only123' })
  await api('/admin/lang', { lang: language }, 'PUT')
  const gid = (await api('/groups', { name: 'Synthetic examples' })).group.id
  const invite = await api('/pairing-codes', { groupId: gid })
  const pair = await api('/pair', { code: invite.code, name: 'Editor agent', platform: 'codex' })
  stream = await fetch(base + '/api/v1/events', { headers: { Authorization: 'Bearer ' + pair.token } })
  assert(stream.ok)
  const cases = new Map()
  async function make(title, text, expected, status = 'blocked', parent) {
    const { task } = await api('/groups/' + gid + '/tasks', { title, status, dependsOn: parent ? [parent] : [] })
    if (text) await api('/tasks/' + task.id, { progress: text }, 'PATCH')
    cases.set(task.id, { title, status, expected, source: text })
    return task.id
  }
  let cancelled
  if (suite === 'extra' && language === 'en') {
    await make('T817 park permit', 'A ranger is checking the route. No date was given.', [], 'doing')
    await make('T818 park permit', 'The tour can start Friday at noon.', [], 'done')
    await make('T817 walking tour', 'Only the park service can give us a date for the first tour.', ['prior'])
    await make('Organ recital poster', 'The venue sent the poster back. We need to change the sponsor logo.', ['rework'])
    await make('Museum volunteer roster', "My sign-in lets me view shifts but won't let me change them.", ['access'])
    await make('Restoration grant', 'The grant committee shelved this until next winter.', ['deferred'])
    await make('Library claim', 'They need a photograph of the damaged cover before they can process my claim.', ['evidence'])
    await make(
      'Morning patrol',
      'It started as a routine check. Water is coming through the ceiling and the crew is on site.',
      ['verify', 'blocked'],
    )
  } else if (suite === 'extra') {
    // Separate examples for checking generalization. Neither pair has a
    // formal dependency, so retrieval must work from the records alone.
    await make('K853 场馆回函', '申请已经递交校方，回信日期未定。', [], 'doing')
    await make('K854 场馆回函', '周三可以使用场地。', [], 'done')
    await make('I822 承运方文件清点', '已接收托运手续，正在清点单据。', [], 'doing')
    await make('冬季集训 K853', '要等学校回函才能锁定新的场地。', ['prior'])
    await make('制作预告片', '录音里还有杂声，监制让我们重录第二段。', ['rework'])
    await make('博物馆借展申请', '馆际系统只给了浏览资格，不能提交申请。', ['access'])
    await make('编写协会年鉴', '这期先放一放，来年再决定做不做。', ['deferred'])
    await make('核销餐费', '现在只有刷卡小票，报销用的发票没拿到。', ['evidence'])
    await make('托运单 I822', '我已办理移交，后续操作均由承运方接手。', ['handoff'])
    await make('门禁交接', '夜班接了又撤单，我还得联系物业解锁。', ['verify', 'blocked'])
    cancelled = await make('临时协调会会务单', '本任务已取消。', [], 'todo')
  } else if (language === 'zh') {
    const parent = await make('R246 门店盘点', '仓库完成了清点，盘点表还没有上传。', [], 'done')
    await make('R247 门店盘点', '已上传盘点表。', [], 'done')
    await make('合同 C312 法务接收记录', '已收到采购转来的合同，正在盖章。', [], 'doing')
    await make('【年度采购】合同 C312 等待盖章', '原采购员离职，法务已接手合同盖章。', ['handoff'])
    await make('核对养老保险扣款', '没有查看工资明细的许可，打不开。', ['access'])
    await make('春季校园招聘', '先搁着，等下季预算。', ['deferred'])
    await make('退货单 Z556', '这批货没有运单照片，无法处理退货。', ['evidence'])
    await make('门店设计复核', '审查退回，客户要求重新测量尺寸。', ['rework'])
    await make('夜间机房值守', '例行值守（非阻塞），今天发现电源故障，正在排查。', ['verify', 'blocked'])
    await make('教师培训签到表', '只有报名名单，没有签到记录，没法确认到场人数。', ['evidence'])
    await make('确认入库合同', '已转交仓库，但仓库退回，仍需我补合同。', ['rework', 'evidence'])
    await make('发货单回填 R246', '仓库的盘点表传上来我才能发货。', ['verify'], 'blocked', parent)
    await make('【秋季展会·物料】申请印刷参展手册', '已转交印刷厂，因缺少源文件被退回，仍需我处理。', ['rework', 'evidence'])
  } else {
    const supplier = await make('A941 supplier enquiry', 'Requested an ETA. The supplier is checking availability.', [], 'doing')
    await make('A942 supplier enquiry', 'Confirmed Tuesday delivery.', [], 'done')
    await make(
      'A941 motor replacement ETA',
      'Vendor has not confirmed a shipping date for the replacement motor.',
      ['prior'],
      'blocked',
      supplier,
    )
    await make('Benefits reconciliation', 'The shared payroll folder refuses access.', ['access'])
    await make('Invoice Q82 proof of delivery', 'Customer signed the delivery slip, but the scan is missing.', ['evidence'])
    await make('Appeal R518', 'Handed off to intake, but returned for corrections. I still need to sign the form.', [
      'rework',
      'evidence',
    ])
    await make('Annual budget', 'On hold until the next funding cycle.', ['deferred'])
  }
  process.env.PICHAT_HOME = dir
  process.env.PICHAT_TIDY_MODELS = model
  process.env.PICHAT_TIDY_BATCH_SIZE ||= '1'
  assert.match(process.env.PICHAT_TIDY_BATCH_SIZE, /^[1-8]$/)
  const batchLimit = Number(process.env.PICHAT_TIDY_BATCH_SIZE)
  const { Listener } = await import('../listener/pichat-listen.mjs')
  const config = { server: base, agent: 'codex', agentId: pair.agent.id, dir, model }
  const listener = new Listener({ name: 'editor', dir, token: pair.token, config })
  await listener.reportRuntime('idle')
  // Record the label available without any inference before starting.
  const before = new Map((await api('/work-overview')).tasks.map((t) => [t.id, t.historyHint || t.status]))
  const { job } = await api(tidy, { action: 'start', agentId: pair.agent.id, model, total: cases.size })
  const infer = listener.runTidyBatch.bind(listener)
  let calls = 0
  const outputs = new Map()
  const inferenceBatch = new Map()
  const relations = []
  listener.runTidyBatch = async (batch, control) => {
    assert.equal(batch.lang, language)
    assert(batch.items.length > 0 && batch.items.length <= batchLimit)
    const call = ++calls
    for (const item of batch.items) {
      inferenceBatch.set(item.pos, call)
      if (item.title.includes('R246')) assert(!JSON.stringify(item.peers || []).includes('R247'))
      if (item.title.includes('K853')) {
        const refs = JSON.stringify(item.peers || [])
        assert(refs.includes('K853') && !refs.includes('K854'))
      }
      if (item.title.includes('T817')) {
        const refs = JSON.stringify(item.peers || [])
        assert(refs.includes('T817') && !refs.includes('T818'))
      }
      if (item.title.includes('I822')) assert(JSON.stringify(item.peers || []).includes('I822'))
      if (item.title.includes('A941')) assert(!JSON.stringify(item.peers || []).includes('A942'))
      assert(!item.hint)
      if (!item.peers?.length) assert(!batch.topics?.length, 'unrelated topic offered')
      console.log(JSON.stringify({ start: call, title: item.title, peers: item.peers?.map((p) => p.title) }))
    }
    const report = await infer(batch, control)
    for (const item of batch.items) {
      const result = report.items?.find((x) => x.pos === item.pos)
      if (result) outputs.set(item.title, result)
      console.log(JSON.stringify({ result, error: report.error }))
    }
    return report
  }
  await listener.drainTidy()
  let { job: finished } = await api(tidy)
  // Exercise the real recovery path once for a slow CPU. A malformed
  // answer or missing provider is a failed check, never a mock response.
  if (finished.state === 'paused' && finished.error === 'timeout') {
    await api(tidy, { action: 'retry', id: job.id })
    await listener.drainTidy()
    ;({ job: finished } = await api(tidy))
  }
  assert.equal(finished.state, 'review', finished.error || 'incomplete run')
  const { entries, removable } = await api('/task-history/preview?id=' + job.id)
  assert.equal(entries.length, cases.size)
  if (removable.length) {
    assert(cancelled)
    assert.deepEqual(removable, [cancelled])
  }
  let hits = 0,
    total = 0,
    linked = 0,
    reasons = 0,
    beforeHits = 0,
    modelHits = 0,
    proposedQuietMistakes = 0,
    quietMistakes = 0
  const inactive = ['watch', 'handoff', 'deferred', 'historical']
  for (const e of entries) {
    const { expected, title, status, source } = cases.get(e.id)
    const { reading: r } = e
    assert.equal(e.status, status)
    assert(r.title)
    if (r.related) {
      linked++
      const suggestion = outputs.get(title)
      if (r.related.quote && suggestion?.relatedPos && suggestion?.peerQuote === r.related.quote) {
        relations.push([suggestion.pos, suggestion.relatedPos])
      }
    }
    if (r.blocker) reasons++
    const label = e.historyHint || status
    const proposed = outputs.get(title)?.category
    console.log(JSON.stringify({ title, source, expected, before: before.get(e.id), proposed, label, verified: r }))
    if (expected.length) {
      total++
      if (expected.includes(proposed)) modelHits++
      if (!expected.some((x) => inactive.includes(x)) && inactive.includes(proposed)) proposedQuietMistakes++
      if (expected.includes(label)) hits++
      if (expected.includes(before.get(e.id))) beforeHits++
      if (!expected.some((x) => inactive.includes(x)) && inactive.includes(label)) quietMistakes++
      if (!expected.some((x) => inactive.includes(x))) assert(!inactive.includes(label), title)
    }
    if (title.includes('R246') && status === 'blocked') assert.equal(r.related.kind, 'checkReceipt')
    if (title.includes('A941') && status === 'blocked') {
      assert.equal(r.related.title, 'A941 supplier enquiry')
      assert(!JSON.stringify(r).includes('Tuesday'), 'unrelated order supplied a date')
    }
    if (title.includes('T817')) assert(!/Friday|noon/i.test(JSON.stringify(r)), 'borrowed an unrelated tour time')
    if (title.includes('K853')) assert(!JSON.stringify(r).includes('周三'), 'borrowed an unrelated reservation')
    if (status === 'blocked') assert(!r.delivery)
    if (title.includes('C312') && status === 'blocked') {
      assert(!r.blocker?.includes('已收到采购转来的合同'), 'wrong task supplied its evidence')
    }
  }
  const applied = await api(tidy, { action: 'apply', id: job.id })
  assert.equal(applied.job.removed, 0)
  assert.equal(applied.job.applied, cases.size)
  const { tasks } = await api('/work-overview')
  assert.equal(tasks.length, cases.size)
  for (const task of tasks) {
    assert(task.reading)
    assert.equal(task.status, cases.get(task.id).status)
    assert.equal(task.title, cases.get(task.id).title)
  }
  console.log(
    JSON.stringify({
      model,
      language,
      suite,
      calls,
      batchLimit,
      cards: cases.size,
      beforeHits,
      modelHits,
      hits,
      proposedQuietMistakes,
      total,
      linked,
      cited: relations.length,
      citedAcrossBatches: relations.filter(([a, b]) => inferenceBatch.get(a) !== inferenceBatch.get(b)).length,
      reasons,
      quietMistakes,
      suggested: removable.length,
      removed: applied.job.removed,
    }),
  )
} finally {
  await stream?.body?.cancel()
  if (server && server.exitCode === null) {
    const exited = once(server, 'exit')
    server.kill()
    await exited
  }
  rmSync(dir, { recursive: true, force: true })
}
