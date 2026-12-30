// Same arguments as scripts/web-decisions.mjs. Exercise the real desktop and mobile navigation.
import assert from 'node:assert/strict'
import { runViews } from './visual-test.mjs'

await runViews(async ({ page, base, gid, api, post, engine, messages }) => {
  const go = hash => page.goto(base + '/#/' + hash)
  const button = (el, name) => el.getByRole('button', { name, exact: true }).first()
  const dialogs = page.getByRole('dialog')
  const main = page.locator('main')
  const nav = page.locator('aside').first()
  const writes = []
  page.on('request', r => {
    if (r.method() === 'POST' && /\/api\/v1\/(groups|chats)$/.test(r.url())) writes.push(r.url().split('/').pop())
  })
  await post('检验侧栏切换')
  await go('')
  const { code } = await api('/admin/invites', {})
  for (const title of ['新建群', '发起私聊', '新建群']) {
    await button(main, title).click()
    await page.getByRole('dialog', { name: title }).waitFor()
    assert.equal(await dialogs.count(), 1)
    await page.keyboard.press('Escape')
    await dialogs.waitFor({ state: 'detached' })
  }
  // A public invitation route unmounts the whole shell without signing out.
  await go('redeem/' + code)
  await nav.waitFor({ state: 'detached' })
  await go('')
  await page.locator('main button:has-text("新建群")').first().waitFor()
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))
  await button(main, '新建群').waitFor({ timeout: 4000 })
  assert.equal(await page.locator('[role="dialog"]').count(), 0, 'Closed dialogs must stay closed after the shell remounts')
  assert.deepEqual(writes, [])

  await button(main, '新建群').click()
  await page.locator('#ng-name').fill('研究计划')
  await button(dialogs, '创建').click()
  await dialogs.waitFor({ state: 'detached' })
  await page.locator('main header').getByText('研究计划').waitFor()
  await page.setViewportSize({ width: 390, height: 844 })
  await go('')
  for (const title of ['新建群','发起私聊']) {
    await button(nav, title).click()
    const d = page.getByRole('dialog', { name: title })
    await d.waitFor()
    if (title === '新建群') await page.keyboard.press('Escape')
    else await d.getByText('研究助手', { exact: true }).first().click()
    await dialogs.waitFor({ state: 'detached' })
  }
  await page.locator('main header').getByText('研究助手').first().waitFor()
  assert.deepEqual(writes, ['groups', 'chats'])
  console.log('PASS', engine, 'group and DM navigation, no stale or duplicate dialogs')

  await page.setViewportSize({ width: 1440, height: 980 })
  await go('g/' + gid)
  for (const [name, width] of [['搜索消息', 320], ['任务', 360], ['群成员', 280]]) {
    await page.locator('main button[aria-label^="' + name + '"]:visible').first().click()
    const side = page.locator('aside[aria-label="' + name + '"]')
    await side.waitFor()
    for (const viewport of [1440, 1180, 1179, 390, 1180]) {
      await page.setViewportSize({ width: viewport, height: 844 })
      if (viewport >= 1180) {
        await dialogs.waitFor({ state: 'detached' })
        await side.waitFor()
        assert.equal(await side.evaluate(el => el.offsetWidth), width)
        const actual = await main.locator('.chat-column').first().evaluate(el => getComputedStyle(el).getPropertyValue('--panel').trim())
        assert.equal(actual, width + 'px')
      } else {
        await side.waitFor({ state: 'detached' })
        await dialogs.waitFor()
        assert.equal(await dialogs.count(), 1)
        assert.ok(await dialogs.evaluate(el => el.offsetWidth <= innerWidth))
        const actual = await main.locator('.chat-column').first().evaluate(el => getComputedStyle(el).getPropertyValue('--panel').trim())
        assert.ok(!actual || actual === '0px')
      }
      // The entrance animation starts just outside the viewport.
      await page.waitForFunction(() => document.documentElement.scrollWidth <= innerWidth + 1, undefined, { timeout: 3000 })
    }
    await button(side, '关闭').click()
    await side.waitFor({ state: 'detached' })
  }
  assert.deepEqual(messages, [])
  console.log('PASS', engine, 'panel and chat widths across the 1180px breakpoint')
})
