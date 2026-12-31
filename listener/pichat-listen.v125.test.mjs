import { test } from 'node:test';
import assert from 'node:assert/strict';
import http from 'node:http';
import { coordTool, agentCommand } from './pichat-listen.mjs';

test('v125 coordTool allows all server built-in tools and rejects invalid names', async () => {
  const seen = [];
  const srv = http.createServer((req, res) => {
    if (req.url === '/api/v1/run-effects') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ effects: [] }));
      return;
    }
    if (req.url === '/mcp' && req.method === 'POST') {
      let body = '';
      req.on('data', (c) => (body += c));
      req.on('end', () => {
        const rpc = JSON.parse(body);
        seen.push(rpc.params.name);
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ jsonrpc: '2.0', id: rpc.id, result: { content: [{ type: 'text', text: 'ok:' + rpc.params.name }], isError: false } }));
      });
      return;
    }
    res.writeHead(404).end();
  });
  await new Promise((r) => srv.listen(0, '127.0.0.1', r));
  const { port } = srv.address();
  const base = `http://127.0.0.1:${port}`;
  try {
    for (const tool of ['memory_list', 'memory_write', 'memory_forget', 'task_add', 'wake_me', 'view_attachment', 'search_messages', 'web_search', 'web_fetch', 'workstream']) {
      const out = await coordTool(base, 'tok_test', tool, {});
      assert.equal(out, 'ok:' + tool);
    }
    await assert.rejects(() => coordTool(base, 'tok_test', 'BAD-TOOL', {}), /Invalid coordination request/);
    await assert.rejects(() => coordTool(base, 'tok_test', '../evil', {}), /Invalid coordination request/);
    assert.equal(seen.length, 10);
  } finally {
    srv.close();
  }
});

test('v125 codexCommand uses read-only sandbox for restricted peer runs', () => {
  const fresh = agentCommand({ agent: 'codex', model: '' }, 'restricted', { id: 's1', started: false });
  assert.ok(fresh.args.includes('-s') && fresh.args.includes('read-only'));
  const resumed = agentCommand({ agent: 'codex', model: '' }, 'restricted', { id: 's1', started: true });
  assert.ok(resumed.args.includes('sandbox_mode="read-only"'));
});
