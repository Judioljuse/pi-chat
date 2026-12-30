// Run with the same arguments as scripts/web-perf.mjs (optionally a screenshot directory last).
// Uses a real embedded web build and a disposable loopback instance. No model or external account.
import assert from 'node:assert/strict'
import { mkdirSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { startLoopbackServer } from './lib/loopback-server.mjs'

const [binary, playwright, chrome, output] = process.argv.slice(2)
assert(binary && playwright && chrome, 'node scripts/web-{visuals,components}.mjs ./pichat /path/to/playwright-core/index.mjs /path/to/chrome [output-dir]')
if (output) mkdirSync(output,{recursive:true})
const engines = await import(pathToFileURL(resolve(playwright)))
const engine = process.env.PICHAT_TEST_BROWSER || 'chromium'
let srv, base, dir, env, browser, page, cookie, token
async function api(path, body, agent = false, method = 'POST') {
  const multipart = body instanceof FormData
  const r = await fetch(base + '/api/v1' + path, {
    method,
    headers: {
      ...(agent ? { Authorization: 'Bearer ' + token } : { Origin: base, Cookie: cookie || '' }),
      ...(!multipart && body ? { 'Content-Type': 'application/json' } : {}),
    },
    body: multipart ? body : JSON.stringify(body),
  })
  if (r.headers.has('set-cookie') && !agent) cookie = r.headers.get('set-cookie').split(';')[0]
  assert(r.ok, path + ' ' + r.status + (!r.ok ? ' ' + await r.text() : ''))
  return r.json()
}
async function screenshot(name) {
  if (output) await page.screenshot({ path: join(output, name + '.png') })
}
const messages = []

// Exercise real run tokens, skill prompting, transfer, final-answer delivery
// and the server-side parser. Only the model itself is replaced by a fixture.
async function runFixture(gid, msg, agentId, respond) {
  const state = join(dir, 'listener'), root = join(dir, 'working')
  process.env.PICHAT_HOME = state
  process.env.PICHAT_CODEX_BIN = process.execPath
  process.env.CODEX_HOME = join(dir, 'codex')
  const { Listener } = await import('../listener/pichat-listen.mjs')
  const config = { server:base, agentId, agent:'codex', maxTier:'project', dir:root, binds:{[gid]:root} }
  mkdirSync(join(state,'runs'),{recursive:true})
  mkdirSync(root,{recursive:true})
  writeFileSync(join(state,'config.json'),JSON.stringify(config))
  const listener = new Listener({ name:'sample', dir:state, token, config })
  listener.refreshModels = () => {}
  let received
  listener.runWithSession = async ({ prompt }) => {
    received = prompt.full
    assert.match(received,/pichat-visualize/)
    return { ok:true, text:respond(received,root) }
  }
  await listener.runJob({ groupId:gid, lastSeq:msg.seq })
  assert(received,'listener did not start')
  const reply = (await api('/groups/' + gid + '/messages',undefined,false,'GET')).messages.at(-1)
  assert.equal(reply.replyTo,msg.seq)
  assert.equal(reply.meta?.type,'visual')
  assert(!JSON.stringify(reply).includes(root))
  return reply
}

export async function runViews(check) {
  try {
    srv = await startLoopbackServer(binary, { prefix: 'pichat-visuals-' })
    ;({ base, dir, env } = srv)
    const { code } = srv
    await api('/auth/redeem', { code, name: 'tester', displayName: '研究员', password: 'local-test-only123' })
    const gid = (await api('/groups', { name: '策略研究' })).group.id
    const invite = await api('/pairing-codes', { groupId: gid })
    token = (await api('/pair', { code: invite.code, name: '研究助手', platform: 'codex' })).token
    const route = '/groups/' + gid + '/messages'
    const post = async (text, extras = {}) => (await api(route, { text, ignoreNew: true, ...extras }, true)).message
    browser = await engines[engine].launch({ executablePath: resolve(chrome), env,
      args: engine === 'chromium' ? ['--disable-dev-shm-usage', '--disable-background-networking'] : [] })
    const desktop = { width: 1440, height: 1100 }
    const ctx = await browser.newContext({ locale: 'zh-CN', viewport: desktop })
    const [name, value] = cookie.split('=')
    await ctx.addCookies([{ url: base, name, value, httpOnly: true }, { url:base, name:'visible-test', value:'host-only' }])
    page = await ctx.newPage()
    page.setDefaultTimeout(12000)
    page.on('pageerror', e => messages.push(e.message))
    const network = []
    page.on('request', r => network.push(r.url()))
    await page.addInitScript(() => {
      if (self === top) {
        localStorage.setItem('pichat:session','1')
        localStorage.setItem('pichat:lang','zh')
      }
    })
    const row = seq => page.locator('main [data-seq="' + seq + '"]')
    const shell = seq => row(seq).frameLocator('iframe.visual-frame').frameLocator('iframe')
    const input = page.locator('main textarea').first()
    // Playwright checks stability relative to the target's own iframe.
    // The chat may still be following a newly inserted or resized message.
    const settled = seq => row(seq).locator('iframe.visual-frame').first().evaluate(async el => {
      let previous, stable = 0
      for (let i=0;i<120;i++) {
        await new Promise(resolve => requestAnimationFrame(resolve))
        const box = el.getBoundingClientRect()
        const current = [box.x,box.y,box.width,box.height].join(',')
        if (current !== previous) stable = 0
        else if (++stable >= 4) return
        previous = current
      }
      throw new Error('Chat did not finish positioning the view')
    })
    const waitView = async seq => {
      await row(seq).locator('.visual-slot').first().scrollIntoViewIfNeeded()
      await row(seq).locator('iframe.visual-frame:not([data-pending])').first().waitFor()
      await settled(seq)
    }
    const aligned = async seq => {
      const bounds = await row(seq).locator('.visual-slot').evaluate(el => ({
        text:el.parentElement.querySelector('.msg-text').getBoundingClientRect().toJSON(),
        frame:el.querySelector('.visual-frame').getBoundingClientRect().toJSON(),
        // WebKit can report the new window size a frame before relayout.
        height:document.documentElement.clientHeight,
        width:document.documentElement.clientWidth,
        content:document.documentElement.scrollWidth,
      }))
      const {text,frame,height,width,content} = bounds
      assert(Math.abs(frame.left - text.left) < 1 && Math.abs(frame.right - text.right) < 1 &&
        frame.left >= 0 && frame.right <= width && content <= width &&
        frame.height <= Math.max(180,Math.min(640,height*.62)) + 1,
        'Inline frame exceeds its message ' + JSON.stringify(bounds))
    }
    await check({
      engine, browser, name, value, output, page, base, gid, api, route, post, runFixture, dir,
      input, row, shell, waitView, settled, aligned, screenshot, messages, network, desktop,
    })
  } catch (e) {
    if (page && !page.isClosed()) {
      await screenshot('error')
      console.error(messages, await page.locator('iframe').evaluateAll(els=>els.map(e=>e.outerHTML.slice(0,250))))
      for (const f of page.frames().slice(1)) console.error(f.url().slice(0,80),await f.evaluate(()=>[document.readyState,document.visibilityState, document.body?.innerText.slice(0,220),typeof window.openai,typeof window.lucide,document.body?.clientHeight]).catch(()=>null))
      console.error((await page.locator('body').innerText()).slice(-730))
    }
    throw e
  } finally {
    await browser?.close()
    await srv?.close()
  }
}
