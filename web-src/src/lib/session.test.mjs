import { test } from 'node:test'
import assert from 'node:assert/strict'
import * as api from './api.ts'

async function start(t, hint, status = 200) {
  const requests = []
  globalThis.__PICHAT_DEMO__ = false
  globalThis.localStorage = { getItem: k => k === 'pichat:session' ? hint : null }
  globalThis.window = new EventTarget()
  t.after(() => { delete globalThis.localStorage; delete globalThis.__PICHAT_DEMO__; delete globalThis.window })
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    requests.push({ url, init })
    const body = status === 200 ? { kind: 'human', id: String(requests.length) } : { error: { code: 'expired' } }
    return Response.json(body, { status })
  })
  // A fresh document starts the probe before React mounts.
  const session = await import(`./session.ts?case=${t.name}`)
  return { requests, session }
}

test('startup overlaps the download and consumes the authenticated result only once', async t => {
  const { requests, session } = await start(t, '1')
  assert.equal(requests.length, 1)
  const { url, init } = requests[0]
  assert.equal(url, '/api/v1/me')
  assert.equal(init.credentials, 'same-origin')
  assert.equal(init.headers['X-Pichat-Lang'], 'zh')
  assert.equal((await session.probeSession()).id, '1')
  assert.equal((await session.probeSession()).id, '2')
})

test('no startup probe without a session hint', async t => {
  const { requests } = await start(t, null)
  assert.equal(requests.length, 0)
})

test('logout or another login in a second tab invalidates the in-flight probe', async t => {
  const { requests, session } = await start(t, '1')
  window.dispatchEvent(Object.assign(new Event('storage'), { key: 'pichat:session' }))
  assert.equal((await session.probeSession()).id, '2')
  assert.equal(requests.length, 2)
})

test('a changed login hint invalidates the early response even before the storage event', async t => {
  const { requests, session } = await start(t, '1')
  localStorage.getItem = k => k === session.SESSION_HINT ? 'second-login' : null
  assert.equal((await session.probeSession()).id, '2')
  assert.equal(requests.length, 2)
})

test('a login change while the early response body is pending discards that body', async t => {
  const release = Promise.withResolvers()
  const text = Response.prototype.text
  t.mock.method(Response.prototype, 'text', async function () {
    await release.promise
    return text.call(this)
  })
  const { session } = await start(t, '1')
  const probe = session.probeSession()
  await new Promise(resolve => setImmediate(resolve))
  localStorage.getItem = k => k === session.SESSION_HINT ? 'changed' : null
  release.resolve()
  assert.equal((await probe).id, '2')
})

test('a long suspended startup must recheck the cookie', async t => {
  const { session } = await start(t, '1')
  const now = Date.now()
  t.mock.method(Date, 'now', () => now + 60_000)
  assert.equal((await session.probeSession()).id, '2')
})

test('concurrent mounts share one probe, later mounts revalidate', async t => {
  const { requests, session } = await start(t, '1')
  const users = await Promise.all([session.probeSession(), session.probeSession()])
  assert.deepEqual(users.map(u => u.id), ['1', '1'])
  assert.equal(requests.length, 1)
  assert.equal((await session.probeSession()).id, '2')
})

test('an early 401 reaches the installed handler once, not before it exists', async t => {
  const { requests, session } = await start(t, '1', 401)
  await new Promise(resolve => setImmediate(resolve))
  let expired = 0
  api.setUnauthorizedHandler(() => expired++)
  await assert.rejects(session.probeSession(), { status: 401, code: 'expired' })
  assert.equal(expired, 1)
  assert.equal(requests.length, 1)
})

test('a valid HttpOnly cookie recovers a session without a hint', async t => {
  const { requests, session } = await start(t, null)
  assert.equal((await session.probeSession()).kind, 'human')
  assert.equal(requests.length, 1)
})

test('a guest with no hint stays logged out without an expiry alert', async t => {
  const { session } = await start(t, null, 401)
  let expired = 0
  api.setUnauthorizedHandler(() => expired++)
  assert.equal(await session.probeSession(), null)
  assert.equal(expired, 0)
})

test('an obsolete session recheck cannot sign out another account', async t => {
  const { session } = await start(t, '1')
  await session.probeSession()
  let expired = 0
  api.setUnauthorizedHandler(() => expired++)
  t.after(() => api.setUnauthorizedHandler(() => {}))
  const pending = Promise.withResolvers()
  const started = Promise.withResolvers()
  t.mock.method(globalThis, 'fetch', () => { started.resolve(); return pending.promise })
  const check = session.probeSession()
  await started.promise
  api.resetApiSession()
  pending.resolve(Response.json({ error: { code: 'expired' } }, { status: 401 }))
  await assert.rejects(check, { name: 'AbortError' })
  assert.equal(expired, 0)
})
