// Run like scripts/web-team.mjs. Disposable embedded server, no provider key,
// no actual user data. The paired listener replays deterministic model replies.
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { once } from 'node:events'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { runViews } from './visual-test.mjs'

await runViews(async ({ page, base, gid, api, messages, desktop, screenshot }) => {
  const make = async (title, status, extra = {}) =>
    (await api('/groups/' + gid + '/tasks', { title, status, dependsOn: [], ...extra })).task
  const cause = '还差两笔退款的发票，等财务补齐后再核对。'
  const sales = await make('【季度核账·销售】核对每笔收入', 'done', { note: '收入已核实，退款发票尚未移交。' })
  const expenses = await make('【季度核账·费用】检查退款明细', 'blocked', {
    note: '核对本季度费用是否包含退款。拿到发票后，逐笔比对退款金额。',
    blockedBy: cause,
    dependsOn: [sales.id],
  })
  const old = await make('停用旧版月报模板', 'todo', { note: '本方案已作废，改用新版' })
  await make('检查数据源连接', 'blocked', { blockedBy: '常态值班（非阻塞）' })
  const meeting = await make('确认下一次会议时间', 'todo')
  const invite = await api('/pairing-codes', { groupId: gid })
  const pair = await api('/pair', { code: invite.code, name: '文档整理', platform: 'codex' })
  const headers = { Authorization: 'Bearer ' + pair.token, 'Content-Type': 'application/json' }
  const client = async (path, body, method = 'POST') => {
    const response = await fetch(base + '/api/v1/' + path, { method, headers, body: JSON.stringify(body) })
    assert(response.ok, method + ' ' + path + ' ' + response.status)
    return response.json()
  }
  const stream = await fetch(base + '/api/v1/events', { headers })
  assert(stream.ok)
  // Only the model is a fixture. Exercise the actual listener's advertised
  // routes, claim, isolated Responses request, validation and result upload.
  const dir = mkdtempSync(join(tmpdir(), 'pichat-history-'))
  process.env.PICHAT_HOME = dir
  const { Listener } = await import('../listener/pichat-listen.mjs')
  const calls = []
  const model = createServer(async (req, res) => {
    let raw = ''
    for await (const chunk of req) raw += chunk
    const payload = JSON.parse(raw)
    const batch = JSON.parse(payload.input)
    calls.push({ payload, batch, url: req.url, auth: req.headers.authorization })
    const items = batch.items.map((x) => {
      if (x.title === meeting.title)
        return { pos: x.pos, title: x.title, background: '海外团队已经定好机票。', next: '让客户确认行程。' }
      if (x.title === expenses.title)
        return {
          pos: x.pos,
          title: '补齐两笔退款发票',
          line: '季度核账',
          topic: '费用核对',
          background: '确认退款是否算进季度费用。',
          blocker: '财务还没补齐两笔发票。',
          blockerQuote: '两笔退款的发票',
          relatedPos: x.peers?.find((p) => p.title === sales.title)?.pos,
          relation: 'dependency',
          comparison: '前置任务已完成，退款发票尚未交接。',
          peerQuote: '退款发票尚未移交',
          next: '拿到发票后和退款金额逐笔核对。',
        }
      return { pos: x.pos, title: x.title.replace(/^【[^】]*】/, ''), obsoleteQuote: x.removalEvidence || '' }
    })
    res.setHeader('content-type', 'application/json')
    res.end(JSON.stringify({ output_text: JSON.stringify({ items }) }))
  })
  const text = (x) => page.getByText(x, { exact: true }).first()
  const button = (x) => page.getByRole('button', { name: x, exact: true }).first()
  const dialog = page.getByRole('dialog')
  const current = async () => (await api('/work-overview', undefined, false, 'GET')).tasks
  const shot = async (name) => {
    await page.waitForTimeout(300)
    const overflow = await page.evaluate(
      () =>
        [document.documentElement, ...document.querySelectorAll('[role=dialog]')].filter(
          (el) => el.scrollWidth > el.clientWidth + 1,
        ).length,
    )
    assert.equal(overflow, 0, name + ' overflows')
    await screenshot(name)
  }
  const restore = async () => {
    await button('更多任务视图').click()
    await text('任务回收站').click()
    await button('恢复').click()
    await text('没有可恢复的任务').waitFor()
    await page.keyboard.press('Escape')
    await dialog.waitFor({ state: 'hidden' })
    assert.equal((await current()).length, 5)
  }
  try {
    model.listen(0, '127.0.0.1')
    await once(model, 'listening')
    writeFileSync(
      join(dir, 'env'),
      [
        'PICHAT_TIDY_URL=http://127.0.0.1:' + model.address().port + '/v1/responses',
        'PICHAT_TIDY_API_KEY=local-test',
        'PICHAT_TIDY_MODELS=editor-1,editor-2',
      ].join('\n'),
    )
    const config = { server: base, agent: 'codex', agentId: pair.agent.id, dir, model: 'editor-1' }
    const listener = new Listener({ name: 'sample', token: pair.token, dir, config })
    assert.deepEqual([...listener.tidyRoutes().keys()], ['editor-1', 'editor-2'])
    await listener.reportRuntime('idle')
    await page.goto(base + '/#/tasks')
    await page
      .getByText(/受阻不足 1 分钟/)
      .first()
      .waitFor()
    // Routine monitoring belongs to folded history rather than the blocked queue.
    assert.equal(await text('例行值守').count(), 0)
    await page.getByRole('button', { name: /更早历史/ }).click()
    await text('例行值守').first().waitFor()
    await page
      .getByText(/等财务补齐/)
      .first()
      .waitFor()
    await shot('desktop')
    await page.setViewportSize({ width: 390, height: 844 })
    await shot('phone')
    await button('整理任务').click()
    const scope = dialog.getByRole('combobox', { name: /整理范围/ })
    assert.equal(await scope.inputValue(), 'pending-open')
    await scope.selectOption('all')
    await dialog.getByRole('combobox').last().selectOption('editor-2')
    await shot('choose')
    await button('开始整理').click()
    await button('后台继续').waitFor()
    await shot('progress')
    await button('后台继续').click()
    await listener.drainTidy()
    assert.equal(calls.length, 2)
    const { payload, url, auth } = calls[0]
    const items = calls.flatMap(c => c.batch.items).sort((a, b) => a.pos - b.pos)
    assert.equal(url, '/v1/responses')
    assert.equal(auth, 'Bearer local-test')
    assert.equal(payload.model, 'editor-2')
    assert.equal(payload.store, false)
    assert.deepEqual(payload.tools, [])
    assert.equal(payload.input.includes(pair.token), false)
    assert.equal(items.length, 5)
    assert.equal(items.at(-1).status, 'done')
    await button('核对整理结果').click()
    const checkbox = dialog.getByRole('checkbox')
    assert(!(await checkbox.isChecked()))
    await checkbox.check()
    await shot('evidence')
    await button('全部改写').click()
    await text('确认退款是否算进季度费用。').waitFor()
    await text('拿到发票后和退款金额逐笔核对。').waitFor()
    assert.equal(await text('海外团队已经定好机票。').count(), 0)
    assert.equal(await text('让客户确认行程。').count(), 0)
    await text('核对交接').waitFor()
    await text('查看关联任务原文').click()
    await text('退款发票尚未移交').waitFor()
    await shot('rewritten')
    await button('应用改写并清除 1 项').click()
    // The preview already has the new wording. Wait for the completed
    // action before checking the refreshed overview and the recycle bin.
    await button('恢复上次改写的原文').waitFor()
    await page
      .getByText(/财务还没补齐/)
      .first()
      .waitFor()
    let cards = await current()
    assert(!cards.some((c) => c.id === old.id))
    const sparse = cards.find((c) => c.id === meeting.id).reading
    assert.equal(sparse.title, meeting.title)
    assert(!sparse.background && !sparse.next)
    assert.equal(cards.find((c) => c.id === expenses.id).title, expenses.title)
    assert.equal(cards.find((c) => c.id === expenses.id).reading.related.kind, 'checkReceipt')
    assert.equal(cards.find((c) => c.id === expenses.id).reading?.title, '补齐两笔退款发票')
    await page.keyboard.press('Escape')
    await restore()
    await button('筛选').click()
    const topic = page.getByRole('combobox', { name: '主题' })
    await topic.selectOption('费用核对')
    await page.keyboard.press('Escape')
    await text('1 个目标').waitFor()
    await text('已筛选').click()
    await topic.selectOption('')
    await page.keyboard.press('Escape')
    await page.setViewportSize(desktop)
    await page.locator('a[href*="/tasks/goal/"]').filter({ hasText: '季度核账' }).first().click()
    await button('清除主线').first().click()
    await button('清除 2 个任务').waitFor()
    await shot('line')
    await button('清除 2 个任务').click()
    await dialog.waitFor({ state: 'hidden' })
    cards = await current()
    assert.equal(cards.length, 3)
    assert(!cards.some((c) => c.id === sales.id || c.id === expenses.id))
    await restore()
    await page.goto(base + '/#/tasks')
    await text('清单').click()
    const row = page.getByRole('listitem').filter({ hasText: '确认下一次会议时间' }).first()
    await row.hover()
    await row.getByRole('button', { name: '任务操作' }).click()
    await text('清除任务').click()
    await button('确认清除').click()
    await dialog.waitFor({ state: 'hidden' })
    assert.equal((await current()).length, 4)
    await restore()
    // Local file: bind to the current account and the exact source revision.
    await button('整理任务').click()
    assert.equal(await button('预览本地整理稿').isVisible(), false)
    await text('高级工具').click()
    await button('预览本地整理稿').waitFor()
    const imports = []
    page.on('request', (r) => {
      if (r.method() === 'POST' && r.url().endsWith('/task-history/tidy') && r.postDataJSON().action === 'import')
        imports.push(r.url())
    })
    const file = dialog.locator('input[type=file]')
    const upload = (o) =>
      file.setInputFiles({ name: 'PiChat-import.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(o)) })
    await upload({ format: 'other' })
    await page.getByText(/请选用 PiChat 整理稿/).waitFor()
    const original = (await current()).find((c) => c.title === '确认下一次会议时间')
    const hash = createHash('sha256')
    for (const value of [
      original.id,
      gid,
      'todo',
      original.title,
      '',
      '',
      '',
      '',
      original.createdAt,
      original.updatedAt,
      original.scopeVersion,
      0,
      0,
      0,
      '',
      '',
      '',
      '',
    ]) {
      const word = String(value)
      hash.update(String(Buffer.byteLength(word)) + ':' + word)
    }
    const entry = {
      id: original.id,
      version: hash.digest('hex'),
      reading: { title: '请参会人确认会议日期', topic: '日程安排' },
      obsolete: true,
    }
    await upload({ format: 'pichat-readings/1', ownerId: 'another-account', entries: [entry] })
    await text('这份整理稿与当前账号不匹配，文件未上传。').waitFor()
    assert.equal(imports.length, 0)
    await upload({ format: 'pichat-readings/1', ownerId: original.createdBy.id, entries: [entry] })
    await text('本地整理稿 · 未调用模型').waitFor()
    assert.equal(imports.length, 1)
    await dialog.getByText(entry.reading.title).waitFor()
    assert.equal(await dialog.getByRole('checkbox').count(), 0)
    assert.equal((await client('me/task-tidy/claim', {})).id, undefined)
    await shot('draft')
    await button('应用改写').click()
    await button('恢复上次改写的原文').waitFor()
    assert.equal((await current()).find((c) => c.id === original.id).reading.title, entry.reading.title)
    await button('恢复上次改写的原文').click()
    await button('恢复上次改写的原文').waitFor({ state: 'hidden' })
    assert.equal((await current()).find((c) => c.id === original.id).reading, undefined)
    await button('恢复此前改写的原文').click()
    await button('恢复原文').click()
    await button('恢复此前改写的原文').waitFor({ state: 'hidden' })
    assert.ok((await current()).every((x) => !x.reading))
    assert.equal(calls.length, 2)
    assert.deepEqual(messages, [])
    console.log('Verified task timing, explanations, progress, review, removal and restore.')
  } finally {
    model.closeAllConnections()
    model.close()
    rmSync(dir, { recursive: true, force: true })
    await stream.body.cancel()
  }
})
