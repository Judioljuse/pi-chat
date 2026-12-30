import { afterEach, beforeEach, test } from 'node:test'
import assert from 'node:assert/strict'
import { getEventListeners } from 'node:events'
import { setImmediate } from 'node:timers/promises'
import { prefetchAfterLogin, resetPrefetch } from './prefetch.ts'
import { api, getAndKeep, lastGet, setUnauthorizedHandler } from './api.ts'
import {
  applyDecisionEvent, applyTaskEvent, catchUp, chatOf, getState, loadAgents, loadDecisions, loadGroups, loadInfo, loadOlder, loadQuote, loadTasks, markRead, patchChat, prefetchChat,
  receiveMessage, receiveRecall, refreshGroupsSoon, refreshTaskViews, resetState, setState, softSync, updateTask,
} from './store.ts'

const gid = 'g_one'
const message = seq => ({ groupId: gid, seq, text: 'original', files: [{ id: 'f' }], recalled: false })
const page = (first, count) => Array.from({ length: count }, (_, i) => message(first + i))

beforeEach(() => {
  globalThis.__PICHAT_DEMO__ = false
  globalThis.document = { visibilityState: 'visible' }
  setState({ me: { id: 'alice' } })
})

afterEach(() => {
  resetState()
  setUnauthorizedHandler(() => {})
  delete globalThis.__PICHAT_DEMO__
  delete globalThis.document
})

test('a pending group refresh stops on navigation, expires after use and never crosses accounts', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const page = new EventTarget()
  globalThis.window = page
  t.after(() => { delete globalThis.window })
  const hooks = () => getEventListeners(page, 'beforeunload').length
  const request = t.mock.method(globalThis, 'fetch', async () => Response.json({ groups: [{ id: gid }] }))

  refreshGroupsSoon()
  refreshGroupsSoon()
  t.mock.timers.tick(299)
  const scheduled = hooks()
  assert.equal(page.dispatchEvent(new Event('beforeunload', { cancelable: true })), true)
  t.mock.timers.tick(301)
  assert.equal(request.mock.callCount(), 0)
  assert.equal(scheduled, 1)
  assert.equal(hooks(), 0)

  refreshGroupsSoon()
  refreshGroupsSoon()
  t.mock.timers.tick(300)
  await setImmediate()
  assert.equal(request.mock.callCount(), 1)
  assert.equal(getState().groups[0].id, gid)
  assert.equal(hooks(), 0)

  refreshGroupsSoon()
  resetState()
  t.mock.timers.tick(600)
  assert.equal(request.mock.callCount(), 1)
  assert.equal(hooks(), 0)
})

test('an old response cannot refill caches, replace account data or log out the next user', async t => {
  const gate = Promise.withResolvers()
  let unauthorized = 0
  setUnauthorizedHandler(() => unauthorized++)
  t.mock.method(globalThis, 'fetch', async url => {
    await gate.promise
    return url.endsWith('/me') ? Response.json({}, { status: 401 }) : Response.json({ agents: ['alice'] })
  })
  const pending = [getAndKeep('/orgs'), loadAgents(), api('GET', '/me')]
  resetState()
  setState({ me: { id: 'bob' } })
  gate.resolve()
  await Promise.allSettled(pending)
  assert.equal(lastGet('/orgs'), undefined)
  assert.equal(getState().agents, null)
  assert.equal(unauthorized, 0)
})

test('malformed successful responses cannot masquerade as saved changes', async t => {
  t.mock.method(globalThis, 'fetch', async () => new Response('<html>offline</html>'))
  await assert.rejects(api('PATCH', '/me', {}), { code: 'invalid_response' })
})

test('a recall wins over a late quote, a stale history page and a duplicate live message', async t => {
  patchChat(gid, () => ({ loaded: true, msgs: [message(51)] }))
  const gate = Promise.withResolvers()
  t.mock.method(globalThis, 'fetch', async () => {
    await gate.promise
    return Response.json({ messages: [message(50)] })
  })
  loadQuote(gid, 50)
  const older = loadOlder(gid)
  receiveRecall(gid, 50)
  gate.resolve()
  await older
  await setImmediate()
  receiveMessage(message(50))
  for (const m of [chatOf(gid).msgs[0], chatOf(gid).quotes[50]]) {
    assert.equal(m.recalled, true)
    assert.equal(m.text, '')
    assert.deepEqual(m.files, [])
  }
})

test('a recall during initial load removes forwarded content as well as text', async t => {
  const m = { ...message(8), meta: { type: 'forward', items: [{ text: 'forwarded' }] } }
  t.mock.method(globalThis, 'fetch', async url => Response.json(
    url.includes('/messages') ? { messages: [m] } : { group: { members: [] } },
  ))
  const opening = prefetchChat(gid)
  receiveRecall(gid, 8)
  await opening
  assert.equal(chatOf(gid).msgs[0].recalled, true)
  assert.ok(!chatOf(gid).msgs[0].meta)
})

test('a live message ahead of a catch-up page cannot skip the next page', async t => {
  patchChat(gid, () => ({ loaded: true, msgs: [message(1)] }))
  const after = []
  t.mock.method(globalThis, 'fetch', async url => {
    const seq = Number(new URL(url, 'https://example.org').searchParams.get('after'))
    after.push(seq)
    return Response.json({ messages: page(seq + 1, Math.min(50, 54 - seq)), lastSeq: 54 })
  })
  const syncing = catchUp(gid)
  receiveMessage(message(54))
  await syncing
  assert.deepEqual(after, [1, 51])
  assert.deepEqual(chatOf(gid).msgs.map(m => m.seq), page(1, 54).map(m => m.seq))
})

test('an empty chat that sees #2 first still fetches #1', async t => {
  patchChat(gid, () => ({ loaded: true, hasMore: false }))
  receiveMessage(message(2))
  t.mock.method(globalThis, 'fetch', async url => {
    assert.match(url, /after=0&/)
    return Response.json({ messages: page(1, 2) })
  })
  await catchUp(gid)
  assert.deepEqual(chatOf(gid).msgs.map(m => m.seq), [1, 2])
})

test('read receipts use the visible cursor and logout cancels pending receipts', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const reads = []
  t.mock.method(globalThis, 'fetch', async (_url, init) => {
    reads.push(JSON.parse(init.body).seq)
    return Response.json({})
  })
  setState({ route: { name: 'chat', gid } })
  patchChat(gid, () => ({ loaded: true, msgs: [message(20), message(22)] }))
  markRead(gid, 20)
  t.mock.timers.tick(450)
  await setImmediate()
  assert.deepEqual(reads, [20])
  receiveMessage(message(21))
  markRead(gid, 22)
  resetState()
  t.mock.timers.tick(450)
  assert.deepEqual(reads, [20])
})

test('removing a group discards cached data and late group responses', async t => {
  const other = 'g_other'
  setState({
    groupsLoaded: true, groups: [{ id: gid }, { id: other }],
    info: { [gid]: {}, [other]: {} }, tasks: { [gid]: [{}], [other]: [] },
    decisions: [{ groupId: gid }, { groupId: other }],
    focus: { gid, seq: 10 }, taskPanel: gid,
  })
  patchChat(gid, () => ({ loaded: true, msgs: [message(1)] }))
  const gate = Promise.withResolvers()
  t.mock.method(globalThis, 'fetch', async url => {
    if (url.endsWith('/groups')) return Response.json({ groups: [{ id: other }] })
    await gate.promise
    return Response.json({ group: { id: gid }, tasks: [] })
  })
  const pending = [loadInfo(gid), loadTasks(gid), getAndKeep('/tasks')]
  await loadGroups()
  gate.resolve()
  await Promise.allSettled(pending)
  applyDecisionEvent({ groupId: gid, decision: { id: 'd1', groupId: gid, status: 'open', askTo: { id: 'alice' } } })
  applyTaskEvent({ groupId: gid, taskId: 't1', deleted: true })
  const s = getState()
  assert.equal(s.lastTaskEvent, null)
  for (const map of [s.info, s.tasks, s.chats, s.working, s.workingInfo]) assert.ok(!(gid in map))
  assert.ok(s.info[other])
  assert.deepEqual(s.decisions, [{ groupId: other }])
  assert.equal(s.focus, null)
  assert.equal(s.taskPanel, null)
  assert.equal(lastGet('/tasks'), undefined)
})

test('one shared catch-up reaches the snapshot after more than 1,000 missed messages', async t => {
  patchChat(gid, () => ({ loaded: true, msgs: [message(1)] }))
  let calls = 0
  t.mock.method(globalThis, 'fetch', async url => {
    const after = Number(new URL(url, 'https://example.org').searchParams.get('after'))
    calls++
    return Response.json({ messages: page(after + 1, Math.min(50, 1052 - after)), lastSeq: 1052 })
  })
  await Promise.all([catchUp(gid), catchUp(gid)])
  assert.equal(calls, 22)
  assert.equal(chatOf(gid).msgs.length, 1052)
  assert.equal(chatOf(gid).msgs.at(-1).seq, 1052)
})

test('a stale page cannot leave a catch-up spinning', async t => {
  patchChat(gid, () => ({ loaded: true, msgs: page(1, 50) }))
  let calls = 0
  t.mock.method(globalThis, 'fetch', async () => {
    assert.equal(++calls, 1)
    return Response.json({ messages: page(1, 50), lastSeq: 550 })
  })
  await catchUp(gid)
  assert.equal(calls, 1)
})

test('a lost read receipt retries the visible cursor, with no leap to the latest message', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const reads = []
  t.mock.method(globalThis, 'fetch', async (_url, init) => {
    reads.push(JSON.parse(init.body).seq)
    if (reads.length === 1) throw Error('offline')
    return Response.json({})
  })
  setState({ route: { name: 'chat', gid }, info: { [gid]: { members: [{ id: 'alice', lastReadSeq: 14 }] } } })
  patchChat(gid, () => ({ loaded: true, msgs: page(15, 50) }))
  markRead(gid, 19)
  markRead(gid, 16)
  t.mock.timers.tick(405)
  await setImmediate()
  assert.deepEqual(reads, [19])
  t.mock.timers.tick(1550)
  await setImmediate()
  assert.deepEqual(reads, [19, 19])
  assert.equal(getState().info[gid].members[0].lastReadSeq, 19)
  globalThis.document.visibilityState = 'hidden'
  markRead(gid, 55)
  t.mock.timers.tick(6000)
  assert.deepEqual(reads, [19, 19])
})

test('malformed decision snapshots are unknown, and late reads never reopen a closed request', async t => {
  const d = { id: 'd', seq: 2, groupId: gid, askTo: { id: 'alice' }, status: 'open' }
  setState({ decisions: [d] })
  const gate = Promise.withResolvers()
  let n = 0
  t.mock.method(globalThis, 'fetch', async () => {
    n++
    if (n === 1) return Response.json({})
    if (n === 2) {
      await gate.promise
      return Response.json({ decisions: [d] })
    }
    return Response.json({ decisions: [] })
  })
  await loadDecisions()
  assert.equal(getState().decisionsState, 'unknown')
  assert.equal(getState().decisions.length, 1)
  const old = loadDecisions()
  applyDecisionEvent({ groupId: gid, decision: { ...d, status: 'answered' } })
  gate.resolve()
  await old
  await setImmediate()
  assert.equal(getState().decisions.length, 0)
  assert.equal(getState().decisionsState, 'fresh')
})

for (const event of ['beforeunload', 'pagehide']) {
  test(`queued task updates and read receipts wait for a live page after ${event}`, async t => {
    t.mock.timers.enable({ apis: ['setTimeout'] })
    const host = new EventTarget()
    globalThis.window = host
    t.after(() => { delete globalThis.window })
    const calls = []
    t.mock.method(globalThis, 'fetch', async (url, init) => {
      calls.push([url, init.body && JSON.parse(init.body)])
      return Response.json({ group: { id: gid, members: [] }, groups: [{ id: gid }], tasks: [], messages: [], decisions: [] })
    })
    setState({ route: { name: 'chat', gid }, tasks: { [gid]: [] } })
    patchChat(gid, () => ({ loaded: true, msgs: [message(20), message(22)] }))
    markRead(gid, 20)
    refreshTaskViews(gid)
    assert.equal(host.dispatchEvent(new Event(event, { cancelable: true })), true)
    t.mock.timers.tick(600)
    await setImmediate()
    assert.deepEqual(calls, [])
    assert.equal(getEventListeners(host, 'beforeunload').length, 0)
    assert.equal(getEventListeners(host, 'pagehide').length, 0)

    // Resuming from the back/forward cache must not mark 22 as read.
    softSync()
    t.mock.timers.tick(600)
    await setImmediate()
    assert.deepEqual(calls.filter(([url]) => url.endsWith('/read')), [['/api/v1/groups/g_one/read', { seq: 20 }]])
    assert.equal(calls.filter(([url]) => url.endsWith('/tasks')).length, 1)
    assert.equal(getEventListeners(host, 'beforeunload').length, 0)
  })
}

test('a queued origin refresh cannot run in the next account', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const request = t.mock.method(globalThis, 'fetch', async () => Response.json({ tasks: [] }))
  const visible = { route: { name: 'chat', gid }, tasks: { [gid]: [] } }
  setState({ ...visible, tasks: { [gid]: [{ id: 'prior', reading: { related: {} } }] } })
  applyTaskEvent({ groupId: gid, taskId: 'peer', deleted: true })
  resetState()
  setState({ ...visible, me: { id: 'bob' } })
  t.mock.timers.tick(500)
  assert.equal(request.mock.callCount(), 0)
})

test('leaving between login and the recent chats prefetch never starts requests from the previous page', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const host = new EventTarget()
  globalThis.window = host
  t.after(() => { resetPrefetch(); delete globalThis.window })
  const gate = Promise.withResolvers()
  const calls = []
  t.mock.method(globalThis, 'fetch', async url => {
    calls.push(url)
    await gate.promise
    return Response.json({ agents: [] })
  })
  setState({ groups: [{ id: gid }] })
  prefetchAfterLogin()
  host.dispatchEvent(new Event('beforeunload'))
  t.mock.timers.tick(1100)
  assert.deepEqual(calls, [])

  resetPrefetch()
  prefetchAfterLogin()
  t.mock.timers.tick(1100)
  assert(calls.length > 0)
  host.dispatchEvent(new Event('pagehide'))
  gate.resolve()
  await setImmediate()
  assert.equal(calls.some(url => url.includes('/groups/')), false)
  assert.equal(getEventListeners(host, 'pagehide').length, 0)

  resetPrefetch()
  prefetchAfterLogin()
  t.mock.timers.tick(1100)
  await setImmediate()
  assert.equal(calls.filter(url => url.includes('/groups/')).length, 2)
  assert.equal(getEventListeners(host, 'beforeunload').length, 0)
})

test('task events refresh the visible chat count without fetching an unopened task panel', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  globalThis.window = new EventTarget()
  t.after(() => { delete globalThis.window })
  const calls = []
  t.mock.method(globalThis, 'fetch', async url => {
    calls.push(url)
    return Response.json({ group: { id: gid, members: [], openTasks: 2 } })
  })
  setState({ route: { name: 'chat', gid }, info: { [gid]: { id: gid, openTasks: 1 } } })
  const event = { groupId: gid, task: { id: 't1', groupId: gid, title: 'demo', status: 'doing' } }
  applyTaskEvent(event)
  applyTaskEvent(event)
  t.mock.timers.tick(300)
  await setImmediate()
  assert.deepEqual(calls, ['/api/v1/groups/' + gid])
  assert.equal(getState().info[gid].openTasks, 2)
  applyTaskEvent({ groupId: gid, taskId: 't1', deleted: true })
  setState({ route: { name: 'chat', gid: 'g_other' } })
  t.mock.timers.tick(300)
  await setImmediate()
  assert.equal(calls.length, 1)
})

test('an optimistic task rollback only touches the row that request placed in the list', async t => {
  const task = { id: 't1', groupId: gid, title: 'original', status: 'todo', updatedAt: 1 }
  const current = () => getState().tasks[gid]?.[0]
  const gates = []
  t.mock.method(globalThis, 'fetch', async () => {
    const gate = Promise.withResolvers()
    gates.push(gate)
    await gate.promise
    return Response.json({ error: { message: 'changed' } }, { status: 409 })
  })
  setState({ tasks: { [gid]: [task] } })
  const pending = updateTask(task, { status: 'doing' })
  assert.equal(current().status, 'doing')
  applyTaskEvent({ groupId: gid, task: { ...task, updatedAt: 3, title: 'edited elsewhere', status: 'blocked' } })
  gates.shift().resolve()
  await assert.rejects(pending)
  assert.equal(current().status, 'blocked')
  assert.equal(current().title, 'edited elsewhere')
  applyTaskEvent({ groupId: gid, task: { ...task, updatedAt: 2 } })
  assert.equal(current().status, 'blocked')

  const same = updateTask(task, { status: 'blocked', title: 'rename' })
  applyTaskEvent({ groupId: gid, task: { ...task, status: 'done', updatedAt: 4 } })
  gates.shift().resolve()
  await assert.rejects(same)
  assert.equal(current().status, 'done')

  const old = updateTask(task, { status: 'doing' })
  resetState()
  setState({ me: { id: 'bob' }, tasks: { [gid]: [{ ...task, title: 'Bob' }] } })
  gates.shift().resolve()
  await assert.rejects(old)
  assert.equal(current().title, 'Bob')
})

test('overlapping failed task changes unwind to the last saved state in either response order', async t => {
  const task = { id: 't1', groupId: gid, title: 'original', status: 'todo', updatedAt: 1 }
  const current = () => getState().tasks[gid][0]
  const gates = []
  t.mock.method(globalThis, 'fetch', async () => {
    const gate = Promise.withResolvers()
    gates.push(gate)
    await gate.promise
    return Response.json({}, { status: 503 })
  })
  for (const first of [0, 1]) {
    gates.length = 0
    setState({ tasks: { [gid]: [task] } })
    const pending = [updateTask(task, { status: 'doing' }), updateTask(task, { status: 'done' })]
    assert.equal(current().status, 'done')
    gates[first].resolve()
    await assert.rejects(pending[first])
    assert.equal(current().status, first === 0 ? 'done' : 'doing')
    gates[1 - first].resolve()
    await assert.rejects(pending[1 - first])
    assert.equal(current(), task)
  }
})

test('decision snapshot retry limit applies per refresh and preserves live events', async t => {
  const d = { id: 'd1', seq: 2, groupId: gid, askTo: { id: 'alice' }, status: 'open' }
  let requests = 0
  t.mock.method(globalThis, 'fetch', async () => {
    requests++
    if (requests <= 5) {
      applyDecisionEvent({ groupId: gid, decision: { ...d, status: 'answered' } })
      return Response.json({ decisions: [d] })
    }
    return Response.json({ decisions: [] })
  })
  setState({ decisions: [d], decisionsState: 'fresh' })
  await loadDecisions()
  await setImmediate()
  assert.equal(requests, 4)
  assert.equal(getState().decisions.length, 0)
  assert.equal(getState().decisionsState, 'unknown')
  await loadDecisions()
  await setImmediate()
  assert.equal(requests, 6)
  assert.equal(getState().decisionsState, 'fresh')
})

test('an older page fetch cannot overwrite a newer cached result', async t => {
  const slow = Promise.withResolvers()
  let n = 0
  t.mock.method(globalThis, 'fetch', async () => {
    const id = ++n
    if (id === 1) await slow.promise
    return Response.json({ id })
  })
  const first = getAndKeep('/orgs')
  await getAndKeep('/orgs')
  slow.resolve()
  assert.deepEqual(await first, { id: 1 })
  assert.deepEqual(lastGet('/orgs'), { id: 2 })
})
