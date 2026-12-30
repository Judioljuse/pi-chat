// Regression for an old multi-decision card and an interrupted 1,150-record
// cleanup. Use the real server, UI, CLI listener and leases on loopback.
// Only the model subprocess is stubbed. Run like scripts/web-history.mjs.
import assert from 'node:assert/strict'
import { DatabaseSync } from 'node:sqlite'
import { join } from 'node:path'
import { mkdirSync } from 'node:fs'
import { runViews } from './visual-test.mjs'

await runViews(async ({ page, base, api, dir, gid, messages, screenshot, row }) => {
  const db = new DatabaseSync(join(dir, 'pichat.db'))
  db.exec('PRAGMA busy_timeout=5000')
  const get = path => api(path, undefined, false, 'GET')
  const button = (el, name) => el.getByRole('button', { name, exact: true })
  const fits = el => el.evaluate(e => e.scrollWidth <= e.clientWidth + 1 && e.getBoundingClientRect().right <= innerWidth + 1)
  const snapshot = async name => {
    await page.evaluate(async () => {
      await document.fonts.ready
      const effects = document.getAnimations().filter(a => Number.isFinite(a.effect?.getComputedTiming().endTime))
      await Promise.allSettled(effects.map(a => a.finished))
    })
    await screenshot(name)
  }
  const group = '/groups/' + gid
  await page.emulateMedia({ colorScheme: 'dark' })
  const { decision } = await api(
    group + '/decisions',
    {
      question: '要把这次更新推迟到明天吗？',
      options: ['推迟到明天', '保持原定时间'],
      brief: { risk: '更新时如果两个程序双写，记录可能不一致。网页源码缺失。', alternative: '明天再核实。' },
    },
    true,
  )
  // Simulate an existing installation without bypassing the new writer in production.
  const legacy =
    '@owner 今天 16:00 发布窗（等复核），未确认即顺延：① 热修复提交 11dfc82，jobs.py 取 USE_CACHE == 1。② 网页可能回退到旧版。③ 昨晚 21:50 提交 41acafe（署名核对）是否你本人授权？同时发布吗？'
  const options = [
    '全按建议：只让一个程序写入，保留网页，41acafe 授权，恢复索引',
    '两个程序继续写入，其余按建议（保留网页、41acafe 授权、恢复索引）',
    '恢复旧版网页，其余按建议（只让一个程序写入、41acafe 授权）',
    '41acafe 非我授权：暂停发布，查清改动来源',
  ]
  db.prepare('UPDATE decisions SET question=?,options=? WHERE id=?').run(legacy, JSON.stringify(options), decision.id)
  const writes = []
  page.on('request', r => {
    if (r.method() === 'POST' && r.url().includes('/decisions/')) writes.push(r.url())
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(base + '/#/decisions')
  const card = page.locator('main article').filter({ hasText: '这次改动是你授权的吗？' })
  await card.getByText('原计划 今天 16:00 发布。申请里写明「未确认即顺延」。').waitFor()
  assert.ok((await card.innerText()).includes('41acafe'))
  assert.ok(!(await card.innerText()).includes('jobs.py'))
  await card.getByText('缺少源代码，可能无法重新做出相同的版本。').waitFor()
  await card.getByText('第 1、2、3 项含「41acafe 授权」。').waitFor()
  await card.getByText('第 4 项含「41acafe 非我授权」。').waitFor()
  await snapshot('decision-first')
  for (const width of [320, 390, 820]) {
    await page.setViewportSize({ width, height: 844 })
    assert(await fits(card))
  }
  await page.setViewportSize({ width: 390, height: 844 })
  await card.getByText('查看完整申请、风险和 4 个选项').click()
  await card.getByText(legacy, { exact: true }).waitFor()
  assert.ok(await fits(card))
  await button(card, '选第 1 项').click()
  const confirm = page.getByRole('alertdialog')
  await confirm.getByText(options[0], { exact: true }).waitFor()
  await snapshot('option-confirm')
  await button(confirm, '取消').click()
  assert.deepEqual(writes, [])
  await page.goto(base + '/#/g/' + gid + '?seq=' + decision.seq)
  const chat = row(decision.seq).locator('article')
  await button(chat, '请对方分开说明').click()
  await chat.getByText(/尚未做决定/).waitFor()
  assert.equal(writes.length, 1)
  assert.ok(writes[0].endsWith('/clarify'))
  assert.equal((await get('/decisions')).decisions.find(d => d.id === decision.id).status, 'open')
  assert.equal(db.prepare('SELECT answer_option FROM decisions WHERE id=?').get(decision.id).answer_option, null)
  const { code } = await api('/pairing-codes', { groupId: gid })
  const pair = await api('/pair', { code, name: '整理助手', platform: 'claude' })
  const stream = await fetch(base + '/api/v1/events', { headers: { Authorization: 'Bearer ' + pair.token } })
  assert.ok(stream.ok)
  try {
    const home = join(dir, 'editor')
    mkdirSync(home)
    process.env.PICHAT_HOME = home
    process.env.PICHAT_TIDY_CLAUDE_CLI = '1'
    process.env.PICHAT_TIDY_CONCURRENCY = '4'
    const { Listener } = await import('../listener/pichat-listen.mjs')
    const config = { server: base, agent: 'claude', agentId: pair.agent.id, dir: home, model: 'fixture-model' }
    const editor = new Listener({ name: 'sample', token: pair.token, dir: home, config })
    editor.models = [config.model]
    await editor.reportRuntime('idle')
    const owner = decision.askTo.id
    db.prepare(
      `WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<1150)
      INSERT INTO tasks(id,group_id,title,status,created_by,updated_by,created_at,updated_at)
      SELECT 'demo'||i,?,'仓库退货明细 '||i,CASE WHEN i>1144 THEN 'doing' ELSE 'done' END,?,?,?+i,?+i FROM seq`,
    ).run(gid, owner, owner, Date.now() - 7200000, Date.now() - 3600000)
    const tidy = '/task-history/tidy'
    const status = async () => (await get(tidy + '?brief=1')).job
    const { job } = await api(tidy, { action: 'start', agentId: pair.agent.id, model: config.model, total: 1150 })
    const saved = db.prepare('SELECT pos FROM task_tidy_items WHERE job_id=? ORDER BY pos LIMIT 6').all(job.id)
    const example = {
      title: '退货少到账一笔，查钱退到哪里了',
      topic: '退货对账',
      background: '顾客说还少一笔退款。',
      description: '把已退的货和银行记录逐笔核对。',
      progress: '仓库已收到退货，银行还没给出转账记录。',
      next: '请财务核对最后一笔退款的去向。',
    }
    const readings = [
      example,
      { title: '查清为什么少退了运费', progress: '商家已退还货款，还没确认谁承担运费。', next: '请客服核对当时的退货约定。' },
      { title: '核实退货地址', progress: '仓库下周搬家，旧地址只能收件到本周五。', next: '通知客服更新退货地址。' },
      { title: '核对本周退货数量' },
      { title: '查两笔重复的退款' },
      { title: '补发缺少的发票' },
    ]
    for (const [i, { pos }] of saved.entries())
      db.prepare("UPDATE task_tidy_items SET state='ready',content=?,attempts=1 WHERE pos=? AND job_id=?").run(
        JSON.stringify(readings[i]),
        pos,
        job.id,
      )
    db.prepare(
      "UPDATE task_tidy_items SET state='failed',attempts=1 WHERE pos IN (SELECT pos FROM task_tidy_items WHERE job_id=? ORDER BY pos LIMIT 4 OFFSET 6) AND job_id=?",
    ).run(job.id, job.id)
    db.prepare("UPDATE task_tidy SET state='paused',error='timeout' WHERE id=?").run(job.id)
    await page.goto(base + '/#/tasks')
    await button(page, '整理已暂停').first().click()
    const dialog = page.getByRole('dialog')
    await dialog.getByText('已整理 6/1150').waitFor()
    await dialog.getByText(example.progress).first().waitFor()
    assert.equal(await dialog.getByText(example.topic).first().isVisible(), false)
    assert.equal(await dialog.locator('progress').evaluate(el => el.value), 6)
    for (const width of [320, 390]) {
      await page.setViewportSize({ width, height: 844 })
      assert.ok(await fits(dialog))
      await button(dialog, '继续整理 1144 项').waitFor()
    }
    await snapshot('paused')
    await button(dialog, '只应用 6 项').click()
    await confirm.getByText('现在结束这次整理吗？').waitFor()
    await button(confirm, '取消').click()
    assert.equal((await status()).state, 'paused')
    await button(dialog, '继续整理 1144 项').click()
    await button(dialog, '后台继续').waitFor()
    const seen = new Set(saved.map(x => x.pos))
    const sizes = []
    editor.spawnAgent = async (_cmd, args, _cwd, _env, prompt, cli) => {
      assert.equal(cli, 'claude')
      assert.ok(args.includes('--strict-mcp-config') && args.includes(config.model))
      const { items } = JSON.parse(prompt.split('\n').at(-1))
      sizes.push(items.length)
      if (sizes.length === 1) {
        return { ok: false, stderr: 'Gateway timeout 504' }
      }
      if (sizes.length === 2 && items.length > 1) items.pop() // a partial but otherwise valid answer
      for (const item of items) {
        assert.ok(!seen.has(item.pos))
        seen.add(item.pos)
      }
      return { ok: true, text: JSON.stringify({ items: items.map(({ pos, title }) => ({ pos, title, topic: '退款核对' })) }) }
    }
    editor.state.daily = { date: new Date().toLocaleDateString('sv'), count: 200 }
    await editor.drainTidy()
    assert.equal(editor.state.daily.count, 200)
    assert.equal(editor.state.tidyDaily.count, sizes.length)
    const reviewed = await status()
    assert.equal(reviewed.state, 'review')
    assert.equal(reviewed.ready, 1150)
    assert.equal(seen.size, 1150)
    assert.ok(sizes[0] <= 2 && sizes.includes(1) && sizes.includes(4))
    await dialog.getByText('已整理 1150 个任务').waitFor()
    await snapshot('ready')
    await button(dialog, '应用改写').click()
    await button(dialog, '恢复上次改写的原文').waitFor()
    assert.equal((await status()).applied, 1150)
    // A fully organized account must not silently switch to reprocessing every task.
    assert.equal(await dialog.getByRole('combobox', { name: /整理范围/ }).inputValue(), 'pending-open')
    assert.equal(await button(dialog, '开始整理').isDisabled(), true)
    assert.equal((await get(tidy)).pendingCount, 0)
    assert.equal(db.prepare("SELECT count(*) n FROM tasks WHERE status='done'").get().n, 1144)
    assert.deepEqual(messages, [])
    console.log('PASS 1150 legacy tasks, recovered after timeout and partial response without spending chat allowance, calls', sizes.length)
  } finally {
    await stream.body.cancel()
    db.close()
  }
})
