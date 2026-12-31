import { test } from 'node:test'
import assert from 'node:assert/strict'
import { buildFlowGraph } from './flow-graph.ts'

test('builds accurate multi-stage DAG for cross-workspace LightGBM workstream', () => {
  const topPlan = {
    id: 'sw_top',
    groupId: 'g_neon',
    goal: 'LightGBM',
    lead: 'head',
    state: 'running',
    parent: null,
    steps: [{ key: 'main', title: '统筹', worker: 'lead', state: 'doing', taskId: 't_top', needs: [], child: 'sw_p1' }],
    names: {},
    createdAt: 1,
    updatedAt: 1,
  }
  const p1Plan = {
    id: 'sw_p1',
    groupId: 'g_cmd',
    goal: '阶段一',
    lead: 'lead',
    state: 'completed',
    parent: { id: 'sw_top', groupId: 'g_neon', step: 'main', taskId: 't_top' },
    steps: [
      { key: '1a', title: '洁净因子池体检（1A）', worker: 'sr', state: 'done', taskId: 't_1a', needs: [] },
      { key: '1b', title: '组合判优框架（1B）', worker: 'sr', state: 'done', taskId: 't_1b', needs: [] },
      { key: '1c', title: 'QC 数据护栏预检（1C）', worker: 'qc', state: 'done', taskId: 't_1c', needs: [] },
      { key: '1d', title: '预审并冻结 PREREG（1D）', worker: 'qc', state: 'done', taskId: 't_1d', needs: ['1a', '1b', '1c'] },
    ],
    names: {},
    createdAt: 2,
    updatedAt: 2,
  }
  const part = (id, title, phase, createdAt, doneAt, extra = {}) => ({
    key: id,
    title,
    person: '',
    personId: '',
    phase,
    progress: '',
    depends: [],
    depth: 0,
    check: 0,
    task: {
      id,
      groupId: 'g_cmd',
      groupName: '',
      title,
      note: '',
      status: phase === 'done' ? 'done' : phase === 'doing' ? 'doing' : 'todo',
      assignee: null,
      sourceSeq: null,
      createdBy: null,
      updatedBy: null,
      createdAt,
      updatedAt: createdAt,
      doneAt,
      risk: '',
      reviewRounds: 0,
      progress: '',
      progressAt: 0,
      dependsOn: [],
      ...extra.task,
    },
    ...extra.part,
  })

  const parts = [
    part('t_top', '统筹并拆派主线', 'returned', 100, null, { part: { plan: topPlan, step: topPlan.steps[0] }, task: { groupId: 'g_neon' } }),
    part('t_1a', '洁净因子池体检（1A）', 'done', 200, 500, { part: { plan: p1Plan, step: p1Plan.steps[0] } }),
    part('t_1c', 'QC 数据护栏预检（1C）', 'done', 201, 490, { part: { plan: p1Plan, step: p1Plan.steps[2] } }),
    part('t_1b', '组合判优框架（1B）', 'done', 491, 600, { part: { plan: p1Plan, step: p1Plan.steps[1] } }),
    part('t_1d', '预审并冻结 PREREG（1D）', 'done', 601, 700, {
      part: { plan: p1Plan, step: p1Plan.steps[3] },
      task: { dependsOn: ['t_1a', 't_1b', 't_1c'] },
    }),
    part('t_2a', '阶段二受控实验（子线 2A）', 'doing', 800, null),
    part('t_2b', '阶段二独立复算准备（子线 2B）', 'doing', 801, null),
    part('t_2c', '阶段二独审（子线 2C）', 'waiting', 802, null, { task: { dependsOn: ['t_2a', 't_2b'] } }),
  ]

  const g = buildFlowGraph(parts)
  // Expect 5 logical columns: [t_top] -> [1A, 1B, 1C] -> [1D] -> [2A, 2B] -> [2C]
  assert.deepEqual(
    g.columns.map((c) => c.map((p) => p.key)),
    [['t_top'], ['t_1a', 't_1b', 't_1c'], ['t_1d'], ['t_2a', 't_2b'], ['t_2c']],
  )
  const edgeKeys = new Set(g.edges.map((e) => `${e.from}>${e.to}:${e.kind}`))
  assert.ok(edgeKeys.has('t_top>t_1a:hierarchy'))
  assert.ok(edgeKeys.has('t_top>t_1b:hierarchy'))
  assert.ok(edgeKeys.has('t_top>t_1c:hierarchy'))
  assert.ok(edgeKeys.has('t_1a>t_1d:dep'))
  assert.ok(edgeKeys.has('t_1b>t_1d:dep'))
  assert.ok(edgeKeys.has('t_1c>t_1d:dep'))
  assert.ok(edgeKeys.has('t_1d>t_2a:seq'))
  assert.ok(edgeKeys.has('t_1d>t_2b:seq'))
  assert.ok(edgeKeys.has('t_2a>t_2c:dep'))
  assert.ok(edgeKeys.has('t_2b>t_2c:dep'))
  assert.equal(g.edges.length, 10)
  // Every node must have finite numeric coordinates.
  for (const p of parts) {
    assert.ok(Number.isFinite(g.positions[p.key].x) && Number.isFinite(g.positions[p.key].y))
  }
})

test('falls back to chronological chain when no declared links exist', () => {
  const mk = (id, createdAt) => ({
    key: id,
    title: id,
    person: '',
    personId: '',
    phase: 'todo',
    progress: '',
    depends: [],
    depth: 0,
    check: 0,
    task: {
      id, groupId: 'g', groupName: '', title: id, note: '', status: 'todo',
      assignee: null, sourceSeq: null, createdBy: null, updatedBy: null,
      createdAt, updatedAt: createdAt, doneAt: null, risk: '', reviewRounds: 0, progress: '', progressAt: 0, dependsOn: [],
    },
  })
  const g = buildFlowGraph([mk('b', 20), mk('a', 10), mk('c', 30)])
  assert.deepEqual(g.columns.map((c) => c.map((p) => p.key)), [['a'], ['b'], ['c']])
  assert.deepEqual(g.edges.map((e) => `${e.from}>${e.to}:${e.kind}`), ['a>b:seq', 'b>c:seq'])
})
