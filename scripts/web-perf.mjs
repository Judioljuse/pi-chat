// Local production binary, Node 22.13+, Chrome and an existing playwright-core installation:
// node scripts/web-perf.mjs ./pichat /path/to/playwright-core/index.mjs /path/to/chrome [desktop|narrow|receipts|startup|decisions]
// Run versions serially. Each invocation uses a new account on a disposable loopback server.
import assert from 'node:assert/strict'
import { join, resolve } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { setTimeout as sleep } from 'node:timers/promises'
import { pathToFileURL } from 'node:url'
import { startLoopbackServer } from './lib/loopback-server.mjs'

const [binary, playwright, chrome, mode = 'desktop'] = process.argv.slice(2)
assert(binary && playwright && chrome && ['desktop', 'narrow', 'receipts', 'startup', 'decisions'].includes(mode))
const { chromium } = await import(pathToFileURL(resolve(playwright)))
let srv, base, dir, env, browser
const median = values => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)]

async function post(path, body, cookie = '') {
  const r = await fetch(base + '/api/v1' + path, {
    method: 'POST', headers: { Origin: base, Cookie: cookie, 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  })
  assert(r.ok, `${path}: ${r.status}`)
  return r
}

async function redeem(code, name, displayName) {
  const r = await post('/auth/redeem', { code, name, displayName, password: 'local-test-only123' })
  return { id: (await r.json()).user.id, cookie: r.headers.get('set-cookie').split(';')[0] }
}

function seed(me, reader) {
  const db = new DatabaseSync(join(dir, 'pichat.db'))
  const t = Date.now() - 3600000
  try {
    db.exec('PRAGMA busy_timeout=5000; BEGIN IMMEDIATE')
    const group = db.prepare("INSERT INTO groups(id,kind,name,owner_id,last_seq,created_at) VALUES(?,'group',?,?,100,?)")
    const member = db.prepare('INSERT INTO members(group_id,principal_id,nick,role,last_read_seq,joined_at) VALUES(?,?,?,?,?,?)')
    const message = db.prepare("INSERT INTO messages(group_id,seq,author_id,kind,body,created_at) VALUES(?,?,?,'text',?,?)")
    for (let i = 0; i < 60; i++) {
      const gid = 'g_perf' + i
      group.run(gid, '合成群' + i, me.id, t)
      member.run(gid, me.id, 'Web Tester', 'owner', 100, t)
      for (let seq = 1; seq <= 100; seq++) {
        let text = `${gid} 消息 ${seq} 正在核对项目进度，请在完成后提供测试结果。`
        if (seq % 4 === 0) text += ' **完成** [文档](https://example.org) ' + '样例数据，测试长消息。'.repeat(12)
        message.run(gid, seq, me.id, text, t - i * 100000 + seq * 1000)
      }
    }
    if (reader) {
      db.prepare(`INSERT INTO principals(id,kind,name,display_name,owner_id,platform,created_at,last_seen_at)
        VALUES('a_pilot','agent','Pilot','Pilot',?,'pi',?,?)`).run(me.id, t, Date.now())
      member.run('g_perf0', reader.id, 'Reader', 'member', 0, t)
      member.run('g_perf0', 'a_pilot', 'Pilot', 'member', 0, t)
      const update = db.prepare("UPDATE messages SET author_id='a_pilot',body=? WHERE group_id='g_perf0' AND seq=?")
      const section = '### 分组验证\n\n| 事项 | 状态 | 说明 |\n| --- | --- | --- |\n| 代码 | **完成** | 通过 |\n| 文档 | 待检查 | `state.json` |\n\n- [x] 单元测试\n- [ ] 浏览器测试 [参考](https://example.org)\n\n'
      const report = '## 项目进度检查\n\n@Pilot 请确认以下结果。\n\n' + section.repeat(60)
      for (let seq = 1; seq <= 100; seq++) update.run(report + '结果 ' + seq, seq)
    }
    db.exec('COMMIT')
  } finally {
    db.close()
  }
}

async function ready(page, n) {
  await page.waitForFunction(n => {
    const row = document.querySelector('main [data-seq="100"]')
    const input = document.querySelector('main textarea:not([disabled])')
    const box = row?.getBoundingClientRect()
    return row?.textContent.includes(`g_perf${n} 消息 100`) && input?.getBoundingClientRect().height && box.top < innerHeight && box.bottom > 0
  }, n)
  return page.evaluate(() => new Promise(done => requestAnimationFrame(() => done(Math.round(performance.now())))))
}

async function navigation(page) {
  await page.goto(base + '/#/g/g_perf0', { waitUntil: 'commit' })
  const cold = await ready(page, 0)
  const bytes = await page.evaluate(() => performance.getEntriesByType('resource').reduce((sum, r) => sum + r.transferSize, 0))
  await sleep(1800)
  await page.reload({ waitUntil: 'commit' })
  const warm = await ready(page, 0)
  await sleep(1800)
  const change = async n => {
    const start = await page.evaluate(n => {
      const start = performance.now()
      document.querySelector(`a[href="#/g/g_perf${n}"]`).click()
      return start
    }, n)
    return Math.round(await ready(page, n) - start)
  }
  const switched = await change(15)
  await sleep(500)
  const back = await change(0)
  await sleep(500)
  const input = page.locator('main textarea').first()
  await input.fill('test')
  assert.equal(await input.inputValue(), 'test')
  return { cold, warm, switched, back, bytes }
}

// Browser-side receipt latency only, not network or page load. Observe the real EventSource
// before the application listener, then check the updated badge after two animation frames.
async function receipts(page, reader) {
  await page.addInitScript(() => {
    window.EventSource = class extends EventSource {
      constructor(...args) {
        super(...args)
        this.addEventListener('read', e => {
          const { groupId, seq } = JSON.parse(e.data)
          if (groupId !== 'g_perf0') return
          const start = performance.now()
          const row = document.querySelector(`main [data-seq="${seq}"]`)
          if (!row) return
          const observer = new MutationObserver(() => {
            if (!row.textContent.includes('1 人已读')) return
            observer.disconnect()
            const dom = performance.now() - start
            requestAnimationFrame(() => requestAnimationFrame(() => {
              const badge = [...row.querySelectorAll('span')].find(el => el.textContent.trim() === '1 人已读')
              const box = badge.getBoundingClientRect()
              const visible = box.top >= 0 && box.bottom <= innerHeight && row.contains(document.elementFromPoint(box.x + 3, box.y + 3))
              window.receipt = { seq, visible, dom: Math.round(dom), frame: Math.round(performance.now() - start) }
            }))
          })
          observer.observe(row, { childList: true, subtree: true, characterData: true })
        })
      }
    }
  })
  await page.goto(base + '/#/g/g_perf0', { waitUntil: 'commit' })
  await page.locator('[data-seq="100"] .md table').first().waitFor()
  await sleep(1300)
  await page.locator('[data-seq="97"]').evaluate(el => el.scrollIntoView({ block: 'center' }))
  await sleep(250)
  assert.equal(await page.locator('main .md table').count(), 3000)
  const samples = []
  for (let seq = 95; seq <= 100; seq++) {
    await page.locator(`[data-seq="${seq}"]`).evaluate(el => {
      el.scrollIntoView({ block: 'end' })
      for (let x = el.parentElement; x; x = x.parentElement) {
        if (x.scrollHeight > x.clientHeight && getComputedStyle(x).overflowY === 'auto') {
          x.scrollTop += 80
          break
        }
      }
    })
    await sleep(250)
    await post('/groups/g_perf0/read', { seq }, reader.cookie)
    await page.waitForFunction(n => window.receipt?.seq === n, seq)
    const sample = await page.evaluate(() => window.receipt)
    assert(sample.visible)
    console.log(sample)
    if (seq !== 95) samples.push(sample) // First event mounts 45 receipts; later events add one each.
  }
  return { dom: median(samples.map(s => s.dom)), frame: median(samples.map(s => s.frame)) }
}

// Race a real login in another tab against the early /me, then hold a chat
// snapshot until the live message arrives. Neither test uses a mocked API.
async function startup(me) {
  const invite = await (await post('/admin/invites', {}, me.cookie)).json()
  const reader = await redeem(invite.code, 'reader', 'Reader')
  const db = new DatabaseSync(join(dir, 'pichat.db'))
  try {
    db.prepare('INSERT INTO members(group_id,principal_id,nick,role,last_read_seq,joined_at) VALUES(?,?,?,?,?,?)')
      .run('g_perf0', reader.id, 'Reader', 'member', 100, Date.now())
    const read = () => db.prepare('SELECT last_read_seq FROM members WHERE group_id=? AND principal_id=?').get('g_perf0', me.id).last_read_seq
    const [name, value] = me.cookie.split('=')
    const ctx = await browser.newContext()
    const login = await ctx.newPage()
    await login.goto(base + '/#/login')
    await login.locator('#login-name').fill('reader')
    await login.locator('#login-password').fill('local-test-only123')
    await ctx.addCookies([{ url: base, name, value, httpOnly: true }])
    await login.evaluate(() => localStorage.setItem('pichat:session', '1'))
    const a = await ctx.newPage()
    const ui = Promise.withResolvers()
    await a.route(/assets\/index-[^/]+\.js$/, async route => { await ui.promise; await route.continue() })
    const early = a.waitForResponse(base + '/api/v1/me')
    await a.goto(base + '/#/g/g_perf0', { waitUntil: 'commit' })
    // The UI may be the first consumer of the body, so wait for headers only.
    assert.equal((await early).status(), 200)
    await login.locator('#login-password').press('Enter')
    await login.getByText('Reader', { exact: true }).first().waitFor()
    ui.resolve()
    await ready(a, 0)
    const shown = await a.locator('aside button span.truncate.font-medium').innerText()
    // A sign-out in the other tab must also clear an already rendered conversation.
    await login.evaluate(async () => {
      const r = await fetch('/api/v1/auth/logout', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' })
      if (!r.ok) throw new Error(`logout failed (${r.status})`)
      window.dispatchEvent(new Event('pichat:logout'))
    })
    await a.locator('#login-name').waitFor()
    await ctx.close()

    // Simulate a browser with working cookies but no Web Storage, including
    // access to the Storage objects themselves. The composer must still work.
    const restricted = await browser.newContext()
    await restricted.addCookies([{ url: base, name, value, httpOnly: true }])
    const tab = await restricted.newPage()
    await tab.addInitScript(() => {
      for (const key of ['localStorage', 'sessionStorage']) {
        Object.defineProperty(window, key, { get() { throw new DOMException('Blocked', 'SecurityError') } })
      }
    })
    await tab.goto(base + '/#/g/g_perf0')
    await ready(tab, 0)
    await tab.locator('main textarea').first().fill('a draft')
    await tab.reload()
    await ready(tab, 0)
    assert.equal(await tab.locator('aside button span.truncate.font-medium').innerText(), 'Web Tester')
    await restricted.close()

    const chat = await browser.newContext()
    await chat.addCookies([{ url: base, name, value, httpOnly: true }])
    const page = await chat.newPage()
    await page.addInitScript(() => {
      localStorage.setItem('pichat:session', '1')
      window.EventSource = class extends EventSource {
        constructor(...args) {
          super(...args)
          this.addEventListener('hello', () => { window.connected = true })
          this.addEventListener('message', e => { window.seq = JSON.parse(e.data).seq })
        }
      }
    })
    const release = Promise.withResolvers()
    await page.route(/\/groups\/g_perf0\/messages\?before=/, async route => {
      const response = await route.fetch()
      assert.equal((await response.json()).lastSeq, 100)
      await page.evaluate(() => { window.snapshotReady = true })
      await release.promise
      await route.fulfill({ response })
    })
    await page.goto(base + '/#/g/g_perf0', { waitUntil: 'commit' })
    await page.waitForFunction(() => window.connected && window.snapshotReady)
    await post('/groups/g_perf0/messages', { text: 'race-message', ignoreNew: true }, reader.cookie)
    await page.waitForFunction(() => window.seq === 101)
    await sleep(650) // Longer than the read debounce.
    const before = read()
    const ack = page.waitForResponse(base + '/api/v1/groups/g_perf0/read')
    release.resolve()
    await ack
    const count = await page.locator('main [data-seq="101"]').count()
    assert.deepEqual({ shown, before, count, after: read() }, { shown: 'Reader', before: 100, count: 1, after: 101 })
    console.log('PASS: login switch, cross-tab logout, blocked storage, live message and read position during startup')
  } finally {
    db.close()
  }
}

// A real paired agent and owner on a disposable local instance. Reading
// explanations must never answer, and ordinary choices can be in any order.
async function decisions(me) {
  const gid = 'g_perf0'
  const { code } = await (await post('/pairing-codes', { groupId: gid }, me.cookie)).json()
  const { token, agent } = await (await post('/pair', { code, name: 'Reviewer', platform: 'pi' })).json()
  const ask = async body => {
    const r = await fetch(base + '/api/v1/groups/' + gid + '/decisions', {
      method: 'POST', headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })
    assert.equal(r.ok, true, String(r.status))
    return (await r.json()).decision
  }
  const ordinary = await ask({
    question: '今晚更新吗？\n风险：通知可能延迟。\n建议：等明天通知发完再更新。',
    options: ['明天更新：今晚照常发通知。', '今晚更新：现在重启。'],
  })
  const { task } = await (await post('/groups/' + gid + '/tasks', {
    title: '同步文档', assigneeId: agent.id, dependsOn: [], risk: 'high', status: 'doing',
  }, me.cookie)).json()
  const high = await ask({
    question: '可以完成吗？\n风险：少了一份记录。\n批准：我会另行补齐。\n不批准：我会先补齐再提交。',
    options: ['A', 'B'], taskId: task.id,
  })
  const settings = await ask({ question: '更改职位吗？', options: ['C', 'D'], changes: [{ agentId: agent.id, title: 'Editor' }] })
  const ctx = await browser.newContext({ locale: 'zh-CN', viewport: { width: 1280, height: 900 } })
  const [name, value] = me.cookie.split('=')
  await ctx.addCookies([{ url: base, name, value, httpOnly: true }])
  const page = await ctx.newPage()
  page.setDefaultTimeout(8000)
  const writes = []
  page.on('request', r => {
    if (r.method() !== 'GET' && r.url().includes('/decisions/')) writes.push(r.method())
  })
  const card = d => page.locator('main article').filter({ has: page.locator('a[href$="?seq=' + d.seq + '"]') })
  const answer = async (d, root, label, i, note = '') => {
    const sent = page.waitForResponse(base + '/api/v1/decisions/' + d.id + '/answer')
    await root.getByRole('button', { name: label, exact: true }).click()
    const result = (await (await sent).json()).decision
    assert.equal(result.answer, d.options[i] + (note ? '。' + note : ''))
    await root.waitFor({ state: 'hidden' })
    return result
  }
  try {
    await page.goto(base + '/#/decisions', { waitUntil: 'domcontentloaded' })
    const row = card(ordinary)
    await row.getByText('通知可能延迟。', { exact: true }).waitFor()
    const approval = card(high)
    assert.equal(await approval.locator('h3').innerText(), '可以完成吗？')
    assert.ok((await approval.innerText()).includes('同步文档'))
    assert.ok(!(await approval.innerText()).includes(task.id))
    const approve = approval.locator('ol > li').first()
    assert.ok((await approve.innerText()).includes('我会另行补齐。'))
    assert.ok((await approve.innerText()).includes('还需将任务标为完成'))
    assert.equal((await approve.innerText()).match(/批准此任务/g)?.length, 1)
    assert.ok((await card(settings).innerText()).includes('所有改动立即生效'))
    assert.ok((await card(settings).innerText()).includes('保留原设置'))
    await row.locator('summary').click()
    assert.ok((await row.locator('details').textContent()).includes(ordinary.question))
    await row.locator('summary').click()
    for (const width of [1280, 320, 390]) {
      await page.setViewportSize({ width, height: 844 })
      // The question belongs inside a card, below the page title in the type scale.
      const layout = await row.evaluate(el => ({
        title: parseFloat(getComputedStyle(el.querySelector('h3')).fontSize),
        page: parseFloat(getComputedStyle(document.querySelector('main h1')).fontSize),
        width: el.getBoundingClientRect().width,
      }))
      assert.ok(layout.title <= layout.page, 'decision heading overshadows the page title')
      assert.ok(layout.width <= 760, 'decision exceeds the shared page column')
      assert.ok(await page.locator('main article').evaluateAll(cards => cards.length === 3 &&
        cards.every(c => c.scrollWidth <= c.clientWidth + 1 && c.getBoundingClientRect().right <= innerWidth)))
    }
    assert.deepEqual(writes, [])
    const note = row.getByRole('textbox')
    assert.equal(await note.isVisible(), false)
    await row.getByRole('button', { name: '补充说明', exact: true }).click()
    await note.fill('先做备份')
    assert.equal(await row.getByRole('button', { name: '收起说明' }).isVisible(), false)
    assert.deepEqual(writes, [])
    const description = await row.getByRole('button', { name: '选「今晚更新」' }).evaluate(el =>
      document.getElementById(el.getAttribute('aria-describedby'))?.innerText)
    assert.equal(description, '现在重启。')
    await answer(ordinary, row, '选「今晚更新」', 1, '先做备份')
    await card(high).locator('a').click()
    const chat = page.locator('main [data-seq="' + high.seq + '"] article')
    await chat.getByText('少了一份记录。', { exact: true }).waitFor()
    assert.equal((await chat.innerText()).match(/可以完成吗？/g)?.length, 1)
    assert.ok(await chat.evaluate(c => c.scrollWidth <= c.clientWidth + 1 && c.getBoundingClientRect().right <= innerWidth))
    await chat.locator('summary').click()
    assert.ok((await chat.locator('details').innerText()).includes('同步文档'))
    await chat.getByRole('button', { name: '补充说明', exact: true }).click()
    await chat.getByRole('textbox').fill('等收到通知')
    await chat.getByRole('textbox').press('Enter')
    assert.deepEqual(writes, ['POST'])
    await chat.getByRole('textbox').clear()
    assert.equal((await answer(high, chat, '不批准', 1)).taskApproval, 'declined')
    assert.deepEqual(writes, ['POST', 'POST'])

    // The longer English labels can overlap even when the card fits the screen.
    const another = await ask({ question: 'When should we update?', options: ['Now', 'Later'] })
    const lang = await ctx.request.patch(base + '/api/v1/me', { headers: { Origin: base }, data: { lang: 'en' } })
    assert.ok(lang.ok())
    await page.setViewportSize({ width: 320, height: 760 })
    await page.goto(base + '/#/decisions')
    await page.reload({ waitUntil: 'domcontentloaded' })
    const narrow = card(another)
    const add = narrow.getByRole('button', { name: 'Add a note' })
    assert.ok(await add.evaluate(el => {
      const original = el.closest('article').querySelector('summary').getBoundingClientRect()
      const button = el.getBoundingClientRect()
      return original.right <= button.left || original.top >= button.bottom || button.top >= original.bottom
    }), 'original request overlaps the note button')
    await add.click()
    await narrow.getByRole('textbox').fill('After the backup')
    await narrow.getByRole('button', { name: 'Submit written answer' }).click()
    const confirm = page.getByRole('alertdialog').getByRole('button', { name: 'Submit written answer' })
    await confirm.waitFor()
    assert.deepEqual(writes, ['POST', 'POST'])
    const sent = page.waitForResponse(base + '/api/v1/decisions/' + another.id + '/answer')
    await confirm.click()
    assert.equal((await (await sent).json()).decision.answer, 'After the backup')
    assert.deepEqual(writes, ['POST', 'POST', 'POST'])
    console.log('Decisions passed: ordinary, high risk and settings, option order, chat, notes and narrow layouts')
  } finally {
    await ctx.close()
  }
}

try {
  srv = await startLoopbackServer(binary, { prefix: 'pichat-web-perf-', pollAttempts: 60 })
  ;({ base, dir, env } = srv)
  const me = await redeem(srv.code, 'webtester', 'Web Tester')
  let reader
  if (mode === 'receipts') {
    const invite = await (await post('/admin/invites', {}, me.cookie)).json()
    reader = await redeem(invite.code, 'reader', 'Reader')
  }
  seed(me, reader)
  browser = await chromium.launch({ executablePath: resolve(chrome), env, args: ['--disable-dev-shm-usage', '--disable-background-networking'] })
  if (mode === 'startup') await startup(me)
  else if (mode === 'decisions') await decisions(me)
  else await measure(me, reader)
} finally {
  await browser?.close()
  await srv?.close()
}

async function measure(me, reader) {
  const results = []
  for (let i = 0; i < (reader ? 1 : 3); i++) {
    const ctx = await browser.newContext({
      locale: reader ? 'zh-CN' : undefined,
      viewport: mode === 'narrow' ? { width: 390, height: 844 } : { width: 1366, height: 860 },
    })
    const [name, value] = me.cookie.split('=')
    await ctx.addCookies([{ url: base, name, value, httpOnly: true }])
    const page = await ctx.newPage()
    page.setDefaultTimeout(45000)
    const errors = []
    page.on('pageerror', err => errors.push(err.message))
    await page.addInitScript(() => localStorage.setItem('pichat:session', '1'))
    const cdp = await ctx.newCDPSession(page)
    await cdp.send('Network.enable')
    await cdp.send('Network.emulateNetworkConditions', { offline: false, latency: 80, downloadThroughput: 625000, uploadThroughput: 250000, connectionType: 'cellular4g' })
    const result = reader ? await receipts(page, reader) : await navigation(page)
    assert.deepEqual(errors, [])
    console.log(result)
    results.push(result)
    await ctx.close()
  }
  console.log(mode, 'median', Object.fromEntries(Object.keys(results[0]).map(k => [k, median(results.map(r => r[k]))])))
}
