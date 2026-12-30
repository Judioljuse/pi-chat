// Cold-start a real Swarm deep link and deliver a chat update while a confirmation is open.
// Same arguments and PICHAT_TEST_BROWSER override as scripts/web-visuals.mjs.
import assert from 'node:assert/strict'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { startLoopbackServer } from './lib/loopback-server.mjs'

const [binary, playwright, executable] = process.argv.slice(2)
assert(binary && playwright && executable, 'node scripts/web-swarm.mjs ./pichat /path/to/playwright-core/index.mjs /path/to/chrome')
const engines = await import(pathToFileURL(resolve(playwright)))
const engine = process.env.PICHAT_TEST_BROWSER || 'chromium'
let srv, base, env, browser, cookie = ''

async function api(path, body, method = 'POST', token) {
  const r = await fetch(base + '/api/v1' + path, {
    method,
    headers: {
      'Content-Type': 'application/json',
      ...(token ? { Authorization: 'Bearer ' + token } : { Origin: base, Cookie: cookie }),
    },
    body: JSON.stringify(body),
  })
  if (!token && r.headers.has('set-cookie')) cookie = r.headers.get('set-cookie').split(';')[0]
  if (!r.ok) throw Error(path + ' ' + r.status + ' ' + await r.text())
  return r.json()
}

try {
  srv = await startLoopbackServer(binary, { prefix: 'pichat-swarm-' })
  ;({ base, env } = srv)
  await api('/auth/redeem', { code: srv.code, name: 'tester', displayName: '研究员', password: 'local-test-only123', lang: 'zh' })
  const gid = (await api('/groups', { name: '策略研究' })).group.id
  async function pair(name, groupId) {
    const invite = await api('/pairing-codes', { groupId })
    return api('/pair', { code: invite.code, name, platform: 'codex' })
  }
  const lead = await pair('Coordinator', gid)
  const worker = await pair('Auditor')
  // Populate the sidebar before opening a deep link.
  for (const name of ['Factors', 'Costs', 'Horizon', 'Risk', 'PMO']) await pair(name)
  await api('/agents/' + lead.agent.id + '/helpers', { helperIds: [worker.agent.id] }, 'PUT')
  const { run } = await api('/swarms', {
    action: 'start', goal: '核验交易成本', lead: lead.agent.id,
    steps: [{ key: 'A', title: '复核费率', worker: worker.agent.id, needs: [] }],
  })
  browser = await engines[engine].launch({ executablePath: resolve(executable), env })
  const ctx = await browser.newContext({ locale: 'zh-CN', viewport: { width: 1380, height: 970 } })
  const [name, value] = cookie.split('=')
  await ctx.addCookies([{ url: base, name, value, httpOnly: true }])
  const page = await ctx.newPage()
  page.setDefaultTimeout(12000)
  await page.addInitScript(() => {
    localStorage.setItem('pichat:session', '1')
    localStorage.setItem('pichat:lang', 'zh')
  })
  await page.goto(base + '/#/tasks/swarm/' + run.id, { waitUntil: 'domcontentloaded' })
  const button = name => page.getByRole('button', { name, exact: true })
  const field = name => page.getByLabel(name, { exact: true })
  await page.getByRole('heading', { name: run.goal }).waitFor()
  await page.setViewportSize({ width: 390, height: 850 })
  await page.locator('[data-swarm]').getByRole('button', { name: /^协作板/ }).click()
  await button('管理频道').click()
  await field('频道名称').fill('research')
  await button('创建并选择').click()
  const channel = field('选择频道')
  await button('归档频道').waitFor()
  assert.equal(await channel.inputValue(), 'research')
  const draft = field('协作留言')
  await draft.fill('只留在本轮频道的草稿')
  await button('归档频道').click()
  const modal = page.getByRole('alertdialog')
  await modal.waitFor()
  await page.waitForFunction(() => document.title.includes('('))
  const title = await page.title()
  await api('/groups/' + gid + '/messages', { text: '收到一条进度更新', ignoreNew: true }, 'POST', lead.token)
  await page.waitForFunction(previous => document.title !== previous && document.title.includes('('), title)
  assert(await modal.isVisible(), 'the unread update closed the confirmation')
  await modal.getByRole('button', { name: '取消' }).click()
  await modal.waitFor({ state: 'hidden' })
  assert.equal(await channel.inputValue(), 'research')
  assert.equal(await draft.inputValue(), '只留在本轮频道的草稿')
  console.log(engine + ' PASS unread badge changed without losing the Swarm confirmation, channel or draft')

  // A real change in group membership must still invalidate the old task snapshot.
  await button('归档频道').click()
  await modal.waitFor()
  await api('/groups', { name: '额外工作组' })
  await page.evaluate(() => window.dispatchEvent(new Event('online')))
  await modal.waitFor({ state: 'hidden' })
  await page.getByRole('heading', { name: run.goal }).waitFor()
  await page.locator('[data-swarm]').getByRole('button', { name: /^协作板/ }).click()
  // An unrelated group joined. Re-check permissions and close the stale
  // confirmation, while retaining the draft in the still-authorized channel.
  assert.equal(await channel.inputValue(), 'research')
  assert.equal(await draft.inputValue(), '只留在本轮频道的草稿')
  await channel.selectOption('')
  assert.equal(await draft.inputValue(), '')
  await draft.fill('主频道留言')
  await field('知会成员').selectOption(worker.agent.id)
  await field('筛选步骤').selectOption('A')
  await channel.selectOption('research')
  assert.equal(await draft.inputValue(), '只留在本轮频道的草稿')
  assert.equal(await field('知会成员').inputValue(), '')
  await page.reload()
  await page.locator('[data-swarm]').getByRole('button', { name: /^协作板/ }).click()
  assert.equal(await channel.inputValue(), 'research')
  await channel.selectOption('')
  assert.equal(await draft.inputValue(), '主频道留言')
  assert.equal(await field('知会成员').inputValue(), worker.agent.id)
  assert.equal(await field('筛选步骤').inputValue(), 'A')
  console.log(engine + ' PASS unrelated group invalidates the modal, scoped drafts persist across channels, recipients and reloads')

  // A non-plan decision is still useful in the panel and links to the
  // instruction in the correct group. Import without creating/waking tasks.
  const workspace = run.groupId
  const original = (await api('/groups/' + gid + '/messages', { text: '@Coordinator 只讨论并行方案，不要派工。', ignoreNew: true })).message
  const { token } = await api('/run-tokens', { groupId: gid, fromSeq: original.seq, untilSeq: original.seq,
    throughSeq: original.seq, executionId: 'web-planning-intent' }, 'POST', lead.token)
  const receipt = await api('/me/swarm-intent', { sourceSeq: original.seq, mode: 'declined', transport: 'mcp' }, 'POST', token)
  assert.equal(receipt.outcome, 'declined')
  const cards = '/groups/' + workspace + '/tasks'
  const current = (await api(cards, { title: '第一批已在进行的任务', dependsOn: [], assigneeId: worker.agent.id,
    status: 'doing', sourceGroupId: gid, sourceSeq: original.seq })).task
  await api(cards, { title: '缺少审核人', dependsOn: [], status: 'doing', assigneeId: worker.agent.id, independentReview: true })
  const count = async () => (await api('/groups/' + workspace + '/messages', undefined, 'GET')).messages.length
  const before = await count()
  const view = page.locator('[data-swarm]')
  const fits = async () => assert(await view.evaluate(el => el.scrollWidth <= el.clientWidth + 2), 'panel overflow')
  await button('刷新').first().click()
  await view.locator('summary').filter({ hasText: '立项记录' }).click()
  await view.getByText('Coordinator · 用户限制派工或仅讨论方案', { exact: true }).last().waitFor()
  await view.getByRole('button', { name: '策略研究 #' + original.seq }).waitFor()
  await button('接管任务').click()
  await field('本次目标').fill('继续检查已有成果')
  await view.getByRole('checkbox', { name: /第一批已在进行的任务/ }).check()
  assert(await view.getByRole('checkbox', { name: /缺少审核人/ }).isDisabled())
  for (const width of [320, 390, 768, 1380]) {
    await page.setViewportSize({ width, height: 850 })
    await fits()
  }
  await button('接管所选任务').click()
  await page.getByRole('heading', { name: '继续检查已有成果' }).waitFor()
  const adopted = (await api('/swarms/' + page.url().split('/').at(-1), undefined, 'GET')).run
  assert.equal(adopted.steps[0].taskId, current.id)
  assert.equal(adopted.steps[0].state, 'doing')
  assert.equal(adopted.steps[0].imported, true)
  assert.equal(await count(), before)
  console.log(engine + ' PASS planning history, narrow layout and in-place task import')

  // The assignment lives in a private workspace. A shared SSE update
  // must leave a member of both groups able to follow the original link.
  await page.goto(base + '/#/g/' + workspace + '?tasks')
  const origin = button('原始指令 #' + original.seq).first()
  await origin.waitFor()
  await api('/tasks/' + current.id, { progress: '已核对原始样本' }, 'PATCH', worker.token)
  await page.getByText('已核对原始样本', { exact: false }).first().waitFor()
  await origin.click()
  await page.waitForURL(base + '/#/g/' + gid)
  await page.getByText(/只讨论并行方案，不要派工/).first().waitFor()
  console.log(engine + ' PASS original instruction survives a live task update and opens its source group')
} finally {
  await browser?.close()
  await srv?.close()
}
