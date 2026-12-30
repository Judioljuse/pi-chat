// Same arguments as web-team.mjs. Run against a temporary loopback instance,
// with real sessions, group permissions, message receipts and original files.
import assert from 'node:assert/strict'
import { writeFile } from 'node:fs/promises'
import { DatabaseSync } from 'node:sqlite'
import { join } from 'node:path'
import { runViews } from './visual-test.mjs'

await runViews(async ({ page, engine, gid, api, post, base, messages, screenshot, route, input, row, network, dir }) => {
  const main = page.locator('main'),
    group = '/groups/' + gid,
    endpoint = base + '/api/v1' + route
  const button = (el, name) => el.getByRole('button', { name, exact: true })
  const get = (url, agent = false) => api(url, undefined, agent, 'GET')
  const enter = async (id = gid) => {
    await page.goto(base + '/#/g/' + id)
    await input.waitFor()
    await page.waitForURL(base + '/#/g/' + id)
  }
  const send = async (text) => {
    await input.fill(text)
    const [response] = await Promise.all([
      page.waitForResponse((r) => r.url() === endpoint && r.request().method() === 'POST'),
      input.press('Enter'),
    ])
    assert(response.ok(), await response.text())
    const res = await response.json()
    await row(res.message.seq).waitFor({ state: 'attached' })
    return res
  }
  const visual = async () => {
    await button(main, '添加').click()
    await page.getByText('Visualize', { exact: true }).last().click()
    await button(main, '移除交互视图请求').waitFor()
  }
  const another = (await api('/groups', { name: '另一个项目' })).group.id
  const first = await post('把里程明细和边界原件发给我，我来复核。')
  await page.setViewportSize({ width: 390, height: 844 })
  await enter()
  await row(first.seq).waitFor()
  for (const example of [
    '使用说明\n```text\n@研究助手 核对附件\n```',
    '> @all 现在开始核算。',
    '`@研究助手 复核版本`',
    '    @研究助手 请核对',
  ]) {
    const res = await send(example)
    assert(!res.message.mentionAll && !res.mentioned.length && !res.woken.length && !res.message.requests?.length)
  }
  assert.equal((await get('/inbox', true)).directRequests.length, 0)
  await visual()
  const target = main.getByLabel('交给谁处理')
  assert.equal(await target.inputValue(), first.author.id)
  const selected = await send('把围栏显示在地图上')
  assert.deepEqual(
    selected.mentioned.map((m) => m.id),
    [first.author.id],
  )
  assert.equal(selected.message.requests.length, 1)
  const invite = await api('/pairing-codes', { groupId: gid })
  const second = (await api('/pair', { code: invite.code, name: '独立复核', platform: 'codex' })).agent.id
  await page.reload()
  await input.waitFor()
  await visual()
  assert.equal(await target.inputValue(), '')
  const beforeChoice = (await get(route)).messages.at(-1).seq
  await input.fill('展示分组明细')
  await input.press('Enter')
  assert.equal((await get(route)).messages.at(-1).seq, beforeChoice)
  await target.selectOption(second)
  const chosen = await send('展示分组明细')
  assert.deepEqual(
    chosen.mentioned.map((m) => m.id),
    [second],
  )
  console.log(engine, 'PASS inert documentation, unique and explicit visual recipient')

  await row(first.seq).hover()
  await button(row(first.seq), '回复').click()
  const files = [
    { name: '12月核算.csv', mimeType: 'text/csv', buffer: Buffer.from('month,total\n12,100') },
    { name: '围栏边界.geojson', mimeType: 'application/geo+json', buffer: Buffer.alloc(11 * 1024 * 1024, 32) },
  ]
  Buffer.from('{"type":"FeatureCollection","features":[]}').copy(files[1].buffer)
  const note = '请按附件进行复核，结果直接回复我。'
  await input.fill(note)
  const upload = main.locator('input[type=file][multiple]').first()
  const uploadURL = base + '/api/v1/files'
  await page.route(uploadURL, (r) => r.abort(), { times: 1 })
  // Use paths in the disposable fixture directory. Sending the large buffer
  // through the browser automation pipe can time out before PiChat receives it.
  const paths = files.map((f) => join(dir, f.name))
  await Promise.all(files.map((f, i) => writeFile(paths[i], f.buffer)))
  await upload.setInputFiles(paths)
  await main.getByText(files[1].name, { exact: false }).first().waitFor()
  const retry = button(main, '重试 ' + files[0].name)
  await retry.waitFor()
  const settled = () => main.getByTestId('send-uploading').waitFor({ state: 'detached', timeout: 30000 })
  await settled()
  const beforeUpload = (await get(route)).messages.at(-1).seq
  await input.press('Enter')
  assert.equal(await input.inputValue(), note)
  assert.equal((await get(route)).messages.at(-1).seq, beforeUpload, 'one failed file must prevent partial delivery')
  await Promise.all([page.waitForResponse((r) => r.url() === uploadURL && r.ok()), retry.click()])
  await settled()
  await retry.waitFor({ state: 'detached' })
  // Invalid files must stay visible, but offer no retry that can never work.
  await upload.setInputFiles([{ name: '缺页.csv', mimeType: 'text/csv', buffer: Buffer.alloc(0) }])
  const removeEmpty = button(main, '移除 缺页.csv')
  await removeEmpty.waitFor()
  assert.equal(await button(main, '重试 缺页.csv').count(), 0)
  await input.press('Enter')
  assert.equal((await get(route)).messages.at(-1).seq, beforeUpload)
  await removeEmpty.click()
  // Do not wait for the exit animation. The next navigation must save the new list.
  await enter(another)
  assert.equal(await input.inputValue(), '')
  await enter()
  await page.reload()
  await input.waitFor()
  assert.equal(await input.inputValue(), note)
  assert.equal(await removeEmpty.count(), 0)
  console.log(engine, 'PASS failed attachment blocks a partial message, retry works, removed item stays removed on navigation')
  const sent = (await send(note)).message
  assert.equal(sent.replyTo, first.seq)
  assert.equal(sent.files.length, 2)
  assert.equal(sent.requests.length, 1)
  for (const f of sent.files) {
    const response = await page.request.get(base + '/api/v1' + group + '/files/' + f.id + '/content')
    assert.equal(response.status(), 200)
    const original = files.find((v) => v.name === f.name)
    assert(original && original.buffer.equals(await response.body()))
    await response.dispose()
  }
  console.log(engine, 'PASS reply draft and original CSV + 11 MiB file restored across groups and reload, byte-for-byte')

  await page.route(uploadURL, (r) => r.abort(), { times: 1 })
  await upload.setInputFiles([files[0]])
  await retry.waitFor()
  await page.reload()
  await input.waitFor()
  const removeIncomplete = button(main, '移除 ' + files[0].name)
  await removeIncomplete.waitFor()
  assert.equal(await retry.count(), 0)
  await removeIncomplete.click()
  await removeIncomplete.waitFor({ state: 'detached' })
  console.log(engine, 'PASS reload preserves unfinished filenames, requiring re-selection instead of a dead retry button')

  // Hold the real remove button while the upload finishes and its checkmark
  // disappears. A replacement button under the pointer won't receive a click.
  const noteOnly = '这条消息只发文字。'
  await input.fill(noteOnly)
  const resume = Promise.withResolvers()
  await page.route(uploadURL, async r => { await resume.promise; await r.continue() }, { times: 1 })
  await upload.setInputFiles([files[0]])
  await main.getByTestId('send-uploading').waitFor()
  const held = await removeIncomplete.elementHandle()
  await removeIncomplete.hover()
  await page.mouse.down()
  const uploaded = page.waitForResponse(r => r.url() === uploadURL && r.ok())
  resume.resolve()
  await uploaded
  await settled()
  await main.getByRole('status', { name: files[0].name + ' 上传完成' }).waitFor({ state: 'detached' })
  assert(await held.evaluate(el => el.isConnected), 'upload status changes must preserve the pressed button')
  await page.mouse.up()
  const [posted] = await Promise.all([
    page.waitForResponse((r) => r.url() === endpoint && r.request().method() === 'POST'),
    input.press('Enter'),
  ])
  const noteMessage = (await posted.json()).message
  assert.equal(noteMessage.text, noteOnly)
  assert.equal(noteMessage.files.length, 0, 'removing an uploaded file must take effect before the next keystroke')
  console.log(engine, 'PASS no unintended attachment after immediate submit')

  const late = '@研究助手 请核对昨天的成本并回复。'
  const receipts = base + '/api/v1' + group + '/message-receipts'
  const confirmed = page.waitForResponse((r) => r.url() === receipts && r.ok())
  let posts = 0
  await page.route(endpoint, async (r) => {
    if (r.request().method() !== 'POST') return r.continue()
    posts++
    const posted = await r.fetch()
    assert.equal(posted.status(), 200)
    await r.abort('failed')
  })
  await input.fill(late)
  await input.press('Enter')
  await confirmed
  await page.unroute(endpoint)
  await main.getByText('送达情况待核实', { exact: true }).waitFor({ state: 'detached' })
  const delivered = (await get(route)).messages.filter((x) => x.text === late)
  assert.equal(posts, 1)
  assert.equal(delivered.length, 1)
  assert.equal(delivered[0].requests.length, 1)
  await row(delivered[0].seq).waitFor()
  assert.equal(await main.getByText(/请核对昨天的成本并回复。/).count(), 1)
  const lost = '今晚暂缓安排，先确认范围。'
  await page.route(endpoint, (r) => (r.request().method() === 'POST' ? r.abort('internetdisconnected') : r.continue()))
  await input.fill(lost)
  await input.press('Enter')
  await main.getByText(/送达情况待核实/).waitFor()
  await page.unroute(endpoint)
  await enter(another)
  await enter()
  await page.reload()
  await main.getByText(lost, { exact: true }).waitFor()
  assert(!(await get(route)).messages.some((m) => m.text === lost))
  console.log(engine, 'PASS lost reply reconciles without a second bubble or dispatch, offline draft never auto-sends')

  const instruction = await send('@研究助手 核对上周费用，完成后给我结果。')
  const seq = instruction.message.seq
  const { task } = await api(group + '/tasks', {
    title: '【周报·成本】核对上周费用',
    goal: '按同一口径核对',
    note: '金额以财务确认的发票为准。',
    assigneeId: first.author.id,
    dependsOn: [],
    sourceSeq: seq,
    status: 'doing',
  })
  const progress = row(seq).locator('[data-work-progress]')
  await progress.waitFor()
  await api('/tasks/' + task.id, { progress: '#987 · 已核完差旅费，等两张发票再算总额。' }, true, 'PATCH')
  await progress.getByText(/已核完差旅费/).waitFor()
  await screenshot('instruction')
  await progress.getByRole('link').first().click()
  const goal = main.locator('[data-goal]')
  await goal.getByRole('heading', { name: '周报' }).waitFor()
  await goal
    .getByText(/已核完差旅费/)
    .first()
    .waitFor()
  const part = goal.locator('details[class~="group/part"]').filter({hasText:'核对上周费用'})
  await part.locator(':scope > summary').click()
  const visible = await part.innerText()
  assert.equal(visible.split('核对上周费用').length, 2)
  assert.equal(visible.split('已核完差旅费').length, 2)
  assert.doesNotMatch(visible, /#987|财务确认/)
  await button(part, '原始说明').click()
  await part.getByText(/金额以财务确认的发票为准/).waitFor()
  await part.getByText(/#987 · 已核完差旅费/).waitFor()
  await button(part, '原始说明').click()
  const summary = '差旅费已核对，还缺两张发票，暂时算不出总额。'
  const raw = 'reconcile.py invoice_batch=42 · 12/14'
  await api('/tasks/' + task.id, { summary, progress: raw }, true, 'PATCH')
  await part.getByText(/暂时算不出总额/).first().waitFor()
  assert.doesNotMatch(await part.innerText(), /invoice_batch|财务确认/)
  await button(part, '原始说明').click()
  await part.getByText(raw, { exact: true }).waitFor()
  await part.getByText(/金额以财务确认的发票为准/).waitFor()
  await button(part, '原始说明').click()
  const evidence = goal.getByRole('button', { name: '#' + seq, exact: true })
  await evidence.click()
  await row(seq).waitFor()
  await row(seq).hover()
  await button(row(seq), '撤回（2 分钟内）').click()
  const modal = page.getByRole('alertdialog')
  await modal.getByText(/只撤回消息，保留关联任务/).waitFor()
  await screenshot('recall-impact')
  await button(modal, '仅撤回消息').click()
  await main.getByText('你撤回了一条消息', { exact: true }).waitFor()
  assert.equal((await get(group + '/tasks?status=all')).tasks.find((t) => t.id === task.id).status, 'doing')
  assert.equal((await get('/work-overview?groupId=' + gid + '&seqs=' + seq)).tasks.length, 0)
  console.log(engine, 'PASS live progress, open original, recall leaves work intact')

  // Seed a long history locally. No rate limit changes or privileged API.
  const db = new DatabaseSync(join(dir, 'pichat.db'))
  const n = 1150,
    targetSeq = 100,
    original = '交付命名依据十二月核算纪要。'
  const last = (await get(route)).messages.at(-1).seq
  const start = Date.now() - 3600000
  try {
    db.exec('PRAGMA busy_timeout=5000; BEGIN IMMEDIATE')
    const add = db.prepare("INSERT INTO messages(group_id,seq,author_id,kind,body,created_at) VALUES(?,?,?,'text',?,?)")
    for (let i = last + 1; i <= n; i++)
      add.run(gid, i, first.author.id, i === targetSeq ? original : '资料记录 · 批次 ' + i, start + i * 3000)
    db.prepare('UPDATE groups SET last_seq=? WHERE id=?').run(n, gid)
    db.prepare('UPDATE members SET last_read_seq=? WHERE group_id=?').run(n, gid)
    db.exec('COMMIT')
  } finally {
    db.close()
  }
  await page.reload()
  await input.waitFor()
  await row(n).waitFor({ state: 'attached' })
  await input.fill('查完再发的草稿')
  await button(main, '搜索消息').click()
  await page.getByPlaceholder('搜索这个群的消息').fill('十二月核算纪要')
  const hit = page.getByRole('button').filter({ hasText: '十二月核算纪要' }).first()
  await hit.waitFor()
  const before = network.length
  await hit.click()
  await row(targetSeq).waitFor({ state: 'visible' })
  assert((await main.locator('[data-seq]').count()) <= 55)
  // Startup may still be preloading the latest page in other conversations.
  // This jump must use a single direct window in the selected conversation.
  const windows = network.slice(before).filter((url) => url.startsWith(endpoint + '?'))
  assert.deepEqual(windows.filter((url) => url.includes('after=')), [endpoint + '?after=' + (targetSeq - 21) + '&limit=50'])
  assert(windows.filter((url) => url.includes('before=')).length <= 1, JSON.stringify(windows))
  const update = await post('今天比上周多了两笔订单。')
  await page.waitForTimeout(1200)
  const info = await get(group)
  assert(info.group.members.find((m) => m.kind === 'human').lastReadSeq < update.seq)
  assert((await get('/groups')).groups.find((g) => g.id === gid).unread >= 1)
  await screenshot('evidence')
  await button(main, '返回搜索结果').click()
  await hit.waitFor()
  assert.equal(await input.inputValue(), '查完再发的草稿')
  console.log(engine, 'PASS direct jump in 1,150 messages, return to search, unseen arrivals stay unread')

  const inbox = base + '/#/decisions',
    path = base + '/api/v1/decisions'
  await page.goto(inbox)
  await main.getByText('没有等你决定的事', { exact: true }).waitFor()
  await enter()
  await page.route(base + '/api/v1/events', (r) => r.abort())
  await page.reload()
  await page.route(path, (r) => r.fulfill({ status: 503, contentType: 'application/json', body: '{}' }))
  const question = '需要将今晚的汇总顺延到明早吗？'
  await api(
    group + '/decisions',
    { question, options: ['今晚', '明早'], brief: { risk: '今晚汇总会少最后一批数据。', recommendation: '建议等到明早。' } },
    true,
  )
  await page.goto(inbox)
  await main
    .getByText(/暂时无法核对/)
    .first()
    .waitFor()
  assert(!(await main.getByText('没有等你决定的事', { exact: true }).count()))
  await page.unroute(path)
  await page.unroute(base + '/api/v1/events')
  await page.evaluate(() => window.dispatchEvent(new Event('online')))
  await main.locator('article').filter({ hasText: question }).first().waitFor({ timeout: 20000 })
  assert.deepEqual(messages, [])
  console.log(engine, 'PASS offline inbox is unknown and recovers on reconnect')
})
