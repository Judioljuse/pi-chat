// Same arguments as scripts/web-decisions.mjs. Only the usage responses are mocked.
import assert from 'node:assert/strict'
import { runViews } from './visual-test.mjs'

await runViews(async ({ browser, base, name, value, api, post, engine, messages }) => {
  // The person who owns the agent can withdraw the request but cannot answer it.
  const user = await api('/me', undefined, false, 'GET')
  const agent = (await post('群成员撤销测试')).author
  const { code } = await api('/admin/invites', {})
  let cookie = ''
  async function other(path, data) {
    const r = await fetch(base + '/api/v1' + path, {
      method: 'POST', body: JSON.stringify(data),
      headers: { Origin: base, Cookie: cookie, 'Content-Type': 'application/json' },
    })
    if (r.headers.has('set-cookie')) cookie = r.headers.get('set-cookie').split(';')[0]
    assert.ok(r.ok, path + ' ' + r.status)
    return r.json()
  }
  const second = (await other('/auth/redeem', { code, name: 'reader', displayName: '复核人', password: 'local-test-only123' })).user
  const group = (await other('/groups', { name: '跨领域研究与分析团队' })).group
  const g = '/groups/' + group.id
  await other(g + '/members', { userId: user.id })
  await api(g + '/members', { agentId: agent.id })
  await api(g + '/tasks', { title: '更新通知服务', dependsOn: [] })
  const dec = (await api(g + '/decisions', {
    to: second.id, question: '下周的周报什么时候发？',
    options: ['周一上午：开会前看完上周的结果。', '周五下午：提前安排下周的工作。'],
  }, true)).decision

  const ctx = await browser.newContext({ locale: 'zh-CN', hasTouch: true, isMobile: true, viewport: { width: 375, height: 844 }, colorScheme: 'dark' })
  await ctx.addCookies([{ url: base, name, value, httpOnly: true }])
  const page = await ctx.newPage()
  page.setDefaultTimeout(12000)
  page.on('pageerror', e => messages.push(e.message))
  await page.addInitScript(() => {
    localStorage.setItem('pichat:lang', 'zh')
    localStorage.setItem('pichat:session', '1')
  })
  const writes = []
  page.on('request', r => {
    if (r.method() === 'DELETE' || r.url().includes('/answer')) writes.push(r.method())
  })
  await page.goto(base + '/#/g/' + group.id)
  const drop = page.locator('main').getByRole('button', { name: '撤销申请', exact: true }).first()
  await drop.waitFor()
  for (const width of [320, 375, 390]) {
    await page.setViewportSize({ width, height: 844 })
    const sizes = await page.locator('main header [aria-label]:visible').evaluateAll(items => items.map(e => e.getBoundingClientRect().toJSON()))
    assert.ok(sizes.length >= 5 && sizes.every(r => r.width >= 44 && r.height >= 44 && r.left >= 0 && r.right <= width + 0.5))
    assert.ok(await page.locator('main textarea').first().evaluate(t => parseFloat(getComputedStyle(t).fontSize) >= 16))
  }
  const dialog = page.getByRole('alertdialog')
  await drop.click()
  await dialog.getByRole('button', { name: '取消' }).click()
  await dialog.waitFor({ state: 'hidden' })
  assert.deepEqual(writes, [])
  await drop.click()
  const done = page.waitForResponse(r => r.request().method() === 'DELETE' && r.url().endsWith('/decisions/' + dec.id))
  await dialog.getByRole('button', { name: '撤销申请' }).click()
  assert.equal((await done).status(), 200)
  assert.deepEqual(writes, ['DELETE'])

  // Switching to 30 days must never leave the previous 7-day total under the new heading.
  let fail = false
  await page.route('**/api/v1/usage?*', route => {
    const params = new URL(route.request().url()).searchParams
    const days = Number(params.get('days'))
    if (fail) return route.fulfill({ status: 503, json: { error: 'unavailable' } })
    const total = { runs: days * 101, failed: 0, durationMs: 61000, inputTokens: 120, outputTokens: 20, cacheTokens: 0, costUsd: 0 }
    return route.fulfill({ json: { scope: params.get('scope'), days, total, agents: [], groups: [], byDay: [] } })
  })
  await page.goto(base + '/#/usage')
  const old = page.getByText('707', { exact: true })
  await old.waitFor()
  fail = true
  await page.getByRole('combobox').click()
  await page.getByRole('option', { name: '最近 30 天' }).click()
  await page.getByText('用量加载失败。').waitFor()
  assert.equal(await old.count(), 0)
  fail = false
  await page.getByRole('button', { name: '重试', exact: true }).click()
  await page.getByText('3030', { exact: true }).waitFor()
  for (const width of [320, 375, 390, 760]) {
    await page.setViewportSize({ width, height: 850 })
    const bars = page.getByRole('img', { name: '每天的 token 用量' })
    const aligned = await bars.evaluate(el => {
      const cols = [...el.children]
      const bottoms = cols.map(c => c.firstElementChild.getBoundingClientRect().bottom)
      const labels = cols.map(c => c.lastElementChild).filter(s => s.textContent).map(s => s.getBoundingClientRect())
      return cols.length === 30 && Math.max(...bottoms) - Math.min(...bottoms) <= 1 && labels.length >= 4 &&
        labels.every((r, i) => r.left >= (i ? labels[i - 1].right : 0) && r.right <= innerWidth)
    })
    assert.ok(aligned, 'Usage chart at ' + width)
  }
  assert.deepEqual(messages, [])
  console.log('PASS', engine, 'touch targets, decision withdrawal, usage failure, retry and chart alignment')
})
