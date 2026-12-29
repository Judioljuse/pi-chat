import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { createServer } from 'node:http';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';

const script = fileURLToPath(new URL('./pichat-listen.mjs', import.meta.url));

test('queued commands run only after an affirmative server receipt', async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'pichat-queue-'));
  const starts = [], reports = [];
  const server = createServer(async (req, res) => {
    let raw = '';
    for await (const chunk of req) raw += chunk;
    const { secret, ...body } = JSON.parse(raw);
    assert.equal(secret, 'local-test');
    const [, , , , id, op] = req.url.split('/');
    if (op === 'started') {
      starts.push(id);
      if (id === 'j_denied') return res.end('{"start":false}');
      if (id === 'j_expired') { res.writeHead(404); return res.end('{}'); }
      if (id === 'j_invalid') return res.end('<html>Sign in</html>');
      if (id === 'j_recover' && starts.filter(x => x === id).length === 1) return res.destroy();
      return res.end('{"start":true}');
    }
    assert.equal(op, 'done');
    reports.push({ id, ...body });
    if (id === 'j_recover' && reports.filter(x => x.id === id).length === 1) return res.destroy();
    res.end(JSON.stringify({ status: body.error ? 'failed' : 'done' }));
  });
  t.after(() => { server.close(); fs.rmSync(dir, { recursive: true, force: true }); });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const run = async id => {
    const child = spawn(process.execPath, [script, 'job-run', id], { cwd: dir, env: {
      ...process.env, PICHAT_HOME: dir, PICHAT_JOB_SERVER: 'http://127.0.0.1:' + server.address().port,
      PICHAT_JOB_SECRET: 'local-test', PICHAT_JOB_AFTER: '1', PICHAT_JOB_ARGV: '1',
      PICHAT_JOB_CMD: JSON.stringify([process.execPath, '-e', 'require("fs").appendFileSync("ran","1")']),
    } });
    const [code] = await once(child, 'exit');
    assert.equal(code, 0);
    assert.equal(fs.existsSync(path.join(dir, 'job-queue', id + '.json')), false);
  };
  await run('j_denied');
  await run('j_expired');
  assert.deepEqual(reports, []);
  await run('j_invalid');
  assert.equal(fs.existsSync(path.join(dir, 'ran')), false);
  assert.equal(reports.length, 1);
  assert.ok(reports[0].error);
  assert.equal(reports[0].exitCode, undefined);
  await run('j_recover');
  assert.equal(fs.readFileSync(path.join(dir, 'ran'), 'utf8'), '1');
  assert.equal(starts.filter(id => id === 'j_recover').length, 2);
  assert.deepEqual(reports.slice(1).map(r => r.exitCode), [0, 0]);
});
