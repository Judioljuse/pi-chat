import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import http from 'node:http';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { readJobTail } from './pichat-listen.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SCRIPT = path.join(HERE, 'pichat-listen.mjs');

test('v126 readJobTail strips ANSI escapes and caps lines/chars', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'pichat-tail-'));
  try {
    const f = path.join(dir, 'j.log');
    const lines = Array.from({ length: 15 }, (_, i) => `\x1b[32mline-${i + 1}\x1b[0m`).join('\r\n') + '\r\n\r\n';
    fs.writeFileSync(f, lines);
    const snap = readJobTail(f, 4096, 10, 1800);
    assert.ok(snap.size > 0);
    assert.deepEqual(snap.tail.split('\n'), Array.from({ length: 10 }, (_, i) => `line-${i + 6}`));
    assert.deepEqual(readJobTail(path.join(dir, 'missing.log')), { size: 0, tail: '' });
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('v126 job-run sends periodic /beat with outputChanged before /done', async () => {
  const beats = [];
  let doneBody = null;
  const srv = http.createServer((req, res) => {
    let raw = '';
    req.on('data', (c) => { raw += c; });
    req.on('end', () => {
      const body = raw ? JSON.parse(raw) : {};
      res.setHeader('Content-Type', 'application/json');
      if (req.url === '/api/v1/jobs/j_test/beat') {
        beats.push(body);
        res.end(JSON.stringify({ ok: true }));
        return;
      }
      if (req.url === '/api/v1/jobs/j_test/done') {
        doneBody = body;
        res.end(JSON.stringify({ status: 'done' }));
        return;
      }
      res.statusCode = 404;
      res.end('{}');
    });
  });
  await new Promise((resolve) => srv.listen(0, '127.0.0.1', resolve));
  const { port } = srv.address();
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'pichat-jobrun-'));
  const log = path.join(dir, 'j_test.log');
  const out = fs.openSync(log, 'a');
  try {
    const code = await new Promise((resolve) => {
      const child = spawn(process.execPath, [SCRIPT, 'job-run', 'j_test'], {
        stdio: ['ignore', out, out],
        env: {
          ...process.env,
          PICHAT_JOB_SECRET: 'sec_1',
          PICHAT_JOB_SERVER: `http://127.0.0.1:${port}`,
          PICHAT_JOB_CMD: JSON.stringify([process.execPath, '-e', 'console.log("step-1"); setTimeout(() => { console.log("step-2"); }, 550);']),
          PICHAT_JOB_ARGV: '1',
          PICHAT_JOB_LOG: log,
          PICHAT_JOB_BEAT_MS: '220',
        },
      });
      child.on('exit', (c) => resolve(c));
    });
    assert.equal(code, 0);
    assert.ok(beats.length >= 2, `expected >= 2 heartbeats, got ${beats.length}`);
    assert.equal(beats[0].secret, 'sec_1');
    assert.equal(beats[0].outputChanged, true);
    assert.match(beats[0].tail, /step-1/);
    assert.equal(doneBody?.exitCode, 0);
    assert.match(doneBody?.tail || '', /step-2/);
  } finally {
    fs.closeSync(out);
    srv.close();
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
