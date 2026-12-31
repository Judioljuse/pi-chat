import { test } from 'node:test'
import assert from 'node:assert/strict'
import { classifyJob, fmtDurationShort, lastOutputLine, matchTaskExecution, STALL_THRESHOLD_MS } from './live-execution.ts'

test('v126 matches explicit jobs, infers sole doing legacy job, and avoids ambiguous inference', () => {
  const t2a = { id: 't_2a', groupId: 'g1', status: 'doing', assignee: { id: 'a_sr', name: '策略研究' } }
  const t2b = { id: 't_2b', groupId: 'g1', status: 'doing', assignee: { id: 'a_qc', name: 'QC' } }
  const unbound = { id: 'j_legacy', groupId: 'g1', agentId: 'a_sr', label: 'S1b', status: 'running', startedAt: 1000 }
  const explicit = { id: 'j_exp', groupId: 'g1', agentId: 'a_qc', taskId: 't_2b', label: 'audit', status: 'done', startedAt: 500, endedAt: 900 }
  const working = [{ groupId: 'g1', agentId: 'a_sr', startedAt: 2000, activity: '运行：python score_s1b.py' }]

  const m1 = matchTaskExecution(t2a, [t2a, t2b], [unbound, explicit], working)
  assert.equal(m1.liveTurn?.activity, '运行：python score_s1b.py')
  assert.deepEqual(m1.jobs.map((j) => j.id), ['j_legacy'])

  // If the same agent has 2 doing tasks in the same group, do NOT infer unbound legacy job.
  const t2aDup = { id: 't_2a_dup', groupId: 'g1', status: 'doing', assignee: { id: 'a_sr', name: '策略研究' } }
  const m2 = matchTaskExecution(t2a, [t2a, t2aDup, t2b], [unbound, explicit], working)
  assert.deepEqual(m2.jobs, [])

  // Explicit taskId still matches even with multiple doing tasks.
  const m3 = matchTaskExecution(t2b, [t2a, t2b], [unbound, explicit], working)
  assert.deepEqual(m3.jobs.map((j) => j.id), ['j_exp'])
})

test('v126 classifies running, stalled (30m), queued, done, and failed jobs accurately', () => {
  const now = 100 * 60_000
  assert.equal(classifyJob({ id: '1', agentId: 'a', groupId: 'g', label: 'x', status: 'running', startedAt: now - 5 * 60_000, lastOutputAt: now - 2 * 60_000 }, now), 'running')
  assert.equal(classifyJob({ id: '2', agentId: 'a', groupId: 'g', label: 'x', status: 'running', startedAt: now - 60 * 60_000, lastOutputAt: now - STALL_THRESHOLD_MS }, now), 'stalled')
  assert.equal(classifyJob({ id: '3', agentId: 'a', groupId: 'g', label: 'x', status: 'running', queued: true, startedAt: now - 60 * 60_000 }, now), 'queued')
  assert.equal(classifyJob({ id: '4', agentId: 'a', groupId: 'g', label: 'x', status: 'done', startedAt: now - 10_000, endedAt: now }, now), 'done')
  assert.equal(classifyJob({ id: '5', agentId: 'a', groupId: 'g', label: 'x', status: 'failed', exitCode: 137, startedAt: now - 10_000, endedAt: now }, now), 'failed')
  assert.equal(fmtDurationShort((4 * 60 + 55) * 60_000), '4h 55m')
  assert.equal(lastOutputLine('a\nb\n  c  \n'), 'c')
})
