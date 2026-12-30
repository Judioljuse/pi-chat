// node scripts/work-upgrade.mjs ./pichat-1.23.0 ./pichat
// Both binaries run on a disposable loopback server. No real user data.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { startLoopbackServer } from './lib/loopback-server.mjs'

const [before, after] = process.argv.slice(2)
assert(before && after, 'supply both the v1.23.0 and candidate binaries')
const old = await startLoopbackServer(before, { prefix: 'pichat-upgrade-' })
const { base, host, env, dir } = old
let cookie, current
async function api(path, data, token, method = data ? 'POST' : 'GET') {
  const r = await fetch(base + '/api/v1' + path, {
    method,
    headers: {
      ...(token ? { Authorization: 'Bearer ' + token } : { Origin: base, Cookie: cookie || '' }),
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(data),
    signal: AbortSignal.timeout(5000),
  })
  if (!token && r.headers.has('set-cookie')) cookie = r.headers.get('set-cookie').split(';')[0]
  assert.ok(r.ok, path + ' ' + r.status + (!r.ok ? ' ' + await r.text() : ''))
  return r.json()
}
async function stop(p) {
  if (p && p.exitCode === null && p.signalCode === null) {
    const end = once(p, 'exit')
    p.kill('SIGTERM')
    await end
  }
}
async function upgrade() {
  current = spawn(resolve(after), ['serve', '--data', dir, '--listen', host, '--public-url', base, '--update', 'off'],
    { env, stdio: ['ignore', 'ignore', 'pipe'] })
  let err = ''
  current.stderr.on('data', chunk => { err = (err + chunk).slice(-500) })
  await once(current, 'spawn')
  for (let i = 0; i < 100; i++) {
    assert.equal(current.exitCode, null, err)
    const r = await fetch(base + '/healthz', { signal: AbortSignal.timeout(1000) }).catch(() => null)
    await r?.body?.cancel()
    if (r?.ok) return
    await delay(100)
  }
  throw Error('upgraded server did not start')
}
try {
  await api('/auth/redeem', { code: old.code, name: 'tester', displayName: 'Owner', password: 'local-test-only123' })
  const gid = (await api('/groups', { name: 'Inventory' })).group.id
  const invite = await api('/pairing-codes', { groupId: gid })
  const { token } = await api('/pair', { code: invite.code, name: 'Avery', platform: 'codex' })
  const group = '/groups/' + gid
  const message = (await api(group + '/messages', { text: 'Verified 20 units', ignoreNew: true }, token)).message
  const memories = '/agents/' + message.author.id + '/memories'
  const note = 'Use warehouse units in weekly inventory reports'
  const memId = (await api(memories, { content: note })).memory.id
  const title = 'Reconcile inventory'
  const card = (await api(group + '/tasks', { title, recurrence: 'manual', assigneeId: message.author.id, dependsOn: [] })).task
  const tid = '/tasks/' + card.id
  const oldTask = (await api(tid, { cycleDone: true, deliverySeq: message.seq, nextAt: Date.now() + 86400000 }, token, 'PATCH')).task
  assert.equal(oldTask.deliverySeq, message.seq)
  const last = (await api(group + '/messages')).messages.at(-1).seq
  await stop(old.server)
  await upgrade()
  for (let i = 0; i < 2; i++) {
    const list = await api(memories)
    assert.equal(list.policy.extract, false)
    assert.equal(list.memories.length, 1)
    const item = list.memories[0]
    assert.equal(item.content, note)
    assert.equal(item.id, memId)
    assert.equal(item.state, 'candidate')
    assert.equal(item.category, 'legacy')
    assert.equal((await api(group + '/messages')).messages.at(-1).seq, last)
    const task = (await api(group + '/tasks?status=all')).tasks.find(x => x.id === card.id)
    assert.equal(task.title, title)
    assert.equal(task.cycleCount, 1)
    assert.equal(task.notBefore, oldTask.notBefore)
    assert.equal(task.deliverySeq, 0)
    assert.equal((await api(tid + '/cycles')).cycles[0].deliverySeq, message.seq)
    if (!i) {
      await stop(current)
      await upgrade()
    }
  }
  async function ask(executionId) {
    const seq = (await api(group + '/messages', { text: '@Avery Prepare the weekly inventory report.', ignoreNew: true })).message.seq
    const run = await api('/run-tokens', { groupId: gid, executionId, fromSeq: seq, untilSeq: seq, throughSeq: seq }, token)
    return api('/me/work-context', { triggerSeq: seq }, run.token)
  }
  const first = await ask('upgrade-owner-legacy')
  assert.deepEqual(first.memories, [])
  await api('/memories/' + memId, { content: note, groupId: gid, category: 'rule', revision: 1 }, undefined, 'PATCH')
  const second = await ask('upgrade-owner-confirmed')
  assert.equal(second.memories[0].content, note)
  assert.notEqual(first.contextKey, second.contextKey)
  console.log('PASS 1.23 upgrade + restart, old owner data quarantined until scoped, no new posts, cycle history retained, original pairing works')
} finally {
  await stop(current)
  await old.close()
}
