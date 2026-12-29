import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createServer } from 'node:http';
import crypto from 'node:crypto';
import { once } from 'node:events';
import { transferRoot, openProjectFile, projectTransfers, startFileBridge, Listener, agentCommand } from './pichat-listen.mjs';

function project(t) {
  const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'pichat-transfer-')));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  return root;
}
const hash = b => crypto.createHash('sha256').update(b).digest('hex');
const fileId = 'f_abcdefghijklmnop';
const base = { server: 'https://example.org', gid: 'g_one', token: 'run-secret', executionId: 'example-execution', send: true, read: true };

test('project roots reject unrelated paths, credentials, links and stale bindings', async t => {
  const root = project(t), other = project(t);
  fs.writeFileSync(path.join(other, 'test'), 'private');
  fs.writeFileSync(path.join(root, '配对.csv'), 'ok');
  fs.writeFileSync(path.join(root, '.env'), 'no');
  fs.symlinkSync(other, path.join(root, 'link'), 'dir');
  fs.symlinkSync(path.join(other, 'test'), path.join(root, 'copy'));
  fs.linkSync(path.join(other, 'test'), path.join(root, 'hard'));
  for (const p of ['.env', '.git/config', '../test', 'link/test', 'copy', 'hard', 'CON.txt', 'a:b', '\\\\server\\share', path.join(other, 'test')]) {
    await assert.rejects(openProjectFile(root, p), p);
  }
  assert.throws(() => transferRoot({ binds: { g_one: path.join(other, 'gone') } }, 'g_one', root));
  assert.throws(() => transferRoot({}, 'g_one', os.homedir()));
  assert.equal(transferRoot({ binds: { g_one: root } }, 'g_one', other), root);
  const f = await openProjectFile(root, '配对.csv');
  try { assert.equal(await f.readFile('utf8'), 'ok'); } finally { await f.close(); }
});

test('only an authenticated local MCP client can use advertised file tools', async t => {
  const root = project(t);
  const bridge = await startFileBridge({ ...base, root, send: false });
  t.after(() => bridge.close());
  const rpc = (method, params, headers = {}) => fetch(bridge.url, {
    method: 'POST', headers: { Authorization: 'Bearer ' + bridge.key, ...headers },
    body: JSON.stringify({ id: 1, jsonrpc: '2.0', method, params }),
  });
  assert.equal((await rpc('tools/list', {}, { Authorization: 'Bearer wrong' })).status, 403);
  assert.equal((await rpc('tools/list', {}, { Origin: 'https://example.org' })).status, 403);
  const list = (await (await rpc('tools/list')).json()).result.tools;
  assert.deepEqual(list.map(x => x.name), ['list_files', 'download_file', 'mark_file_used']);
  for (const [name, args] of [['send_file', {}], ['list_files', { groupId: 'other' }], ['download_file', { fileId, path: '../bad' }]]) {
    assert.equal((await (await rpc('tools/call', { name, arguments: args })).json()).error.code, -32602);
  }
  assert.ok(!bridge.note('en').includes('send_file'));
  const l = Object.assign(Object.create(Listener.prototype), { dir: root, config: { server: 'https://example.org' } });
  const cfg = l.writeMcpFile('test', 'project', 'codex', bridge);
  const { args } = agentCommand({ agent: 'codex' }, 'project', { started: false }, [], null, cfg);
  assert.ok(args.some(a => a.includes('mcp_servers.pichat_files.url')));
  assert.ok(args.includes('mcp_servers.pichat_files.tool_timeout_sec=2700'));
  assert.ok(!args.join(' ').includes(bridge.key));
  assert.ok(args.includes('sandbox_workspace_write.network_access=false'));
  assert.equal(l.writeMcpFile('test', 'restricted', 'codex', bridge).filesURL, undefined);
  for (const cli of ['pi', 'claude']) {
    const cfg = l.writeMcpFile('test', 'project', cli, bridge);
    const text = fs.readFileSync(cfg.file, 'utf8');
    assert.ok(text.includes('pichat_files'));
    assert.ok(text.includes(cli === 'pi' ? '"timeout":2700' : '"timeout":2700000'));
    const limited = l.writeMcpFile('test', 'restricted', cli, bridge);
    assert.ok(!fs.readFileSync(limited.file, 'utf8').includes('pichat_files'));
  }
});

test('a download resumes, checks the full file and never overwrites a modified original', async t => {
  const root = project(t), bytes = Buffer.from('完整内容\r\n'), sum = hash(bytes), events = [], ranges = [];
  let corrupt = false;
  const service = createServer(async (req, res) => {
    assert.equal(req.headers.authorization, 'Bearer ' + base.token);
    if (req.url.endsWith('/receipts')) {
      let data = '';
      for await (const part of req) data += part;
      events.push(JSON.parse(data).state);
      res.end('{}');
    } else if (req.url.endsWith('/content')) {
      ranges.push(req.headers.range);
      const start = Number(req.headers.range.slice(6).split('-')[0]);
      const chunk = bytes.subarray(start);
      res.writeHead(206, { 'content-range': 'bytes ' + start + '-' + (bytes.length - 1) + '/' + bytes.length });
      res.end(corrupt ? Buffer.alloc(chunk.length) : chunk);
    } else res.end(JSON.stringify({ file: { id: fileId, name: 'report.csv', size: bytes.length, sha256: sum } }));
  });
  service.listen(0, '127.0.0.1');
  await once(service, 'listening');
  t.after(() => service.close());
  const exec = projectTransfers({ ...base, root, server: 'http://127.0.0.1:' + service.address().port });
  const dir = path.join(root, 'pichat-received', fileId);
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, 'partial-' + sum), bytes.subarray(0, 5));
  const first = await exec('download_file', { fileId });
  assert.equal(ranges[0], 'bytes=5-' + (bytes.length - 1));
  assert.deepEqual(fs.readFileSync(first.path), bytes);
  assert.deepEqual(events, ['downloaded', 'verified']);
  await exec('mark_file_used', { fileId });
  assert.equal(events.at(-1), 'used');
  fs.writeFileSync(first.path, 'edited');
  await assert.rejects(exec('download_file', { fileId }));
  await assert.rejects(exec('mark_file_used', { fileId }));
  assert.equal(fs.readFileSync(first.path, 'utf8'), 'edited');
  fs.unlinkSync(first.path);
  corrupt = true;
  await assert.rejects(exec('download_file', { fileId }), /SHA-256/);
  assert.equal(events.at(-1), 'downloaded');
  assert.ok(!fs.existsSync(first.path));
});
test('send_file resumes a lost PUT response in the same call with a stable publish key', async t => {
  const root = project(t), bytes = Buffer.from('一,二\r\n3,4\r\n'), sum = hash(bytes);
  fs.writeFileSync(path.join(root, 'report.csv'), bytes);
  fs.mkdirSync(path.join(root, 'other'));
  const uploadId = 'up_abcdefghijklmnop', puts = [], posts = [];
  let offset = 0, bad = false;
  const service = createServer(async (req, res) => {
    assert.equal(req.headers.authorization, 'Bearer ' + base.token);
    const chunks = [];
    for await (const part of req) chunks.push(part);
    const body = Buffer.concat(chunks);
    const end = v => res.end(JSON.stringify(v));
    if (req.method === 'PUT') {
      assert.equal(req.url, '/api/v1/file-uploads/' + uploadId + '?offset=' + offset);
      assert.equal(req.headers['x-pichat-chunk'], hash(body));
      assert.deepEqual(body, bytes.subarray(offset, offset + 5));
      puts.push(offset);
      offset += body.length;
      if (puts.length === 1) return res.destroy();
      return end({ offset, fileId: offset === bytes.length ? fileId : '', sha256: sum });
    }
    const input = JSON.parse(body);
    if (req.url === '/api/v1/groups/g_one/file-uploads') {
      assert.deepEqual(input, { name: 'report.csv', size: bytes.length, sha256: sum });
      return end({ uploadId, chunkBytes: 5, offset, fileId: offset === bytes.length ? fileId : '', sha256: bad ? '0'.repeat(64) : sum });
    }
    assert.equal(req.url, '/api/v1/groups/g_one/messages');
    assert.deepEqual(input.files, [fileId]);
    assert.equal(input.fileTaskId, 't_data');
    assert.equal(input.replyTo, 4);
    assert.equal(input.fileSeries, 'quarterly');
    posts.push(input.opKey);
    if (posts.length === 1) return res.destroy(); // commit acknowledged only on retry
    end({ message: { groupId: base.gid, text: input.text, replyTo: input.replyTo, seq: 9, files: [{ id: fileId, name: 'report.csv', size: bytes.length }] } });
  });
  service.listen(0, '127.0.0.1');
  await once(service, 'listening');
  t.after(() => service.close());
  const exec = projectTransfers({ ...base, root, server: 'http://127.0.0.1:' + service.address().port });
  const args = { paths: ['report.csv'], text: '交付', taskId: 't_data', replyTo: 4, series: 'quarterly' };
  await assert.rejects(exec('send_file', { ...args, series: undefined, paths: [...args.paths, 'other/report.csv'] }), /same-name/);
  const result = await exec('send_file', args);
  assert.equal(result.seq, 9);
  assert.equal(result.files[0].sha256, sum);
  await exec('send_file', args);
  assert.deepEqual(puts, [0, 5, 10]);
  assert.equal(posts.length, 3);
  assert.equal(new Set(posts).size, 1);
  bad = true;
  await assert.rejects(exec('send_file', args), /checksum/);
  assert.equal(posts.length, 3);
});

test('send_file uses conservative chunks then grows after fast successful chunks', async t => {
  const root = project(t);
  const bytes = Buffer.alloc(3 * 1024 * 1024, 7), sum = hash(bytes);
  fs.writeFileSync(path.join(root, 'evidence.bin'), bytes);
  const uploadId = 'up_abcdefghijklmnop', lengths = [], caps = [];
  let offset = 0;
  const service = createServer(async (req, res) => {
    const parts = [];
    for await (const part of req) parts.push(part);
    const body = Buffer.concat(parts);
    const end = value => res.end(JSON.stringify(value));
    if (req.method === 'PUT') {
      assert.equal(req.url, '/api/v1/file-uploads/' + uploadId + '?offset=' + offset);
      assert.equal(req.headers['x-pichat-chunk'], hash(body));
      assert.deepEqual(body, bytes.subarray(offset, offset + body.length));
      lengths.push(body.length);
      offset += body.length;
      return end(offset === bytes.length ? { offset, fileId, sha256: sum } : { offset });
    }
    const input = JSON.parse(body);
    if (req.url === '/api/v1/groups/g_one/file-uploads') {
      caps.push(input);
      return end({ uploadId, chunkBytes: 4 * 1024 * 1024, offset, fileId: offset === bytes.length ? fileId : '', sha256: sum });
    }
    assert.equal(req.url, '/api/v1/groups/g_one/messages');
    assert.deepEqual(input.files, [fileId]);
    end({ message: { groupId: base.gid, text: input.text, replyTo: input.replyTo, seq: 11, files: [{ id: fileId, name: 'evidence.bin', size: bytes.length }] } });
  });
  service.listen(0, '127.0.0.1');
  await once(service, 'listening');
  t.after(() => service.close());
  const exec = projectTransfers({ ...base, root, server: 'http://127.0.0.1:' + service.address().port, uploadClock: () => 0 });
  const result = await exec('send_file', { paths: ['evidence.bin'], text: 'evidence' });
  assert.equal(result.seq, 11);
  assert.deepEqual(caps, [{ name: 'evidence.bin', size: bytes.length, sha256: sum }]);
  assert.equal(lengths.reduce((a, b) => a + b, 0), bytes.length);
  assert.equal(lengths[0], 512 * 1024);
  assert.ok(lengths.some(n => n > 512 * 1024), lengths);
  assert.ok(lengths.every((n, i) => n <= Math.min(4 * 1024 * 1024, lengths[Math.max(0, i - 1)] * 2)), lengths);
});

test('the call budget covers every file in one send_file request', async t => {
  const root = project(t);
  const firstBytes = Buffer.alloc(50, 1), secondBytes = Buffer.alloc(50, 2);
  fs.writeFileSync(path.join(root, 'first.bin'), firstBytes);
  fs.writeFileSync(path.join(root, 'second.bin'), secondBytes);
  const ids = new Map([['first.bin', 'up_aaaaaaaaaaaaaaaa'], ['second.bin', 'up_bbbbbbbbbbbbbbbb']]);
  const uploads = new Map([...ids].map(([name, id]) => [id, { name, id, bytes: name === 'first.bin' ? firstBytes : secondBytes,
    sum: hash(name === 'first.bin' ? firstBytes : secondBytes), offset: 0, fileId: name === 'first.bin' ? 'f_aaaaaaaaaaaaaaaa' : 'f_bbbbbbbbbbbbbbbb' }]));
  const byFile = new Map([...uploads.values()].map(item => [item.fileId, item]));
  const puts = [];
  let postCount = 0;
  let slowFirst = true, clock = 0;
  const service = createServer(async (req, res) => {
    const parts = [];
    for await (const part of req) parts.push(part);
    const body = Buffer.concat(parts);
    const end = value => res.end(JSON.stringify(value));
    if (req.method === 'PUT') {
      const parsed = new URL(req.url, 'http://localhost'), id = parsed.pathname.split('/').at(-1), at = Number(parsed.searchParams.get('offset'));
      const item = uploads.get(id);
      assert.deepEqual(body, item.bytes.subarray(at, at + body.length));
      if (item.name === 'first.bin' && slowFirst) {
        slowFirst = false;
        clock += 550;
      }
      puts.push(item.name);
      item.offset += body.length;
      return end(item.offset === item.bytes.length ? { offset: item.offset, fileId: item.fileId, sha256: item.sum } : { offset: item.offset });
    }
    if (req.url === '/api/v1/groups/g_one/file-uploads') {
      const input = JSON.parse(body), id = ids.get(input.name), item = uploads.get(id);
      return end({ uploadId: id, chunkBytes: 50, offset: item.offset, fileId: item.offset === item.bytes.length ? item.fileId : '', sha256: item.sum });
    }
    const input = JSON.parse(body);
    postCount++;
    end({ message: { groupId: base.gid, text: input.text, replyTo: input.replyTo, seq: 13, files: input.files.map(id => ({ id, name: byFile.get(id).name, size: 50 })) } });
  });
  service.listen(0, '127.0.0.1');
  await once(service, 'listening');
  t.after(() => service.close());
  const url = 'http://127.0.0.1:' + service.address().port;
  const args = { paths: ['first.bin', 'second.bin'], text: 'two files' };
  const short = projectTransfers({ ...base, root, server: url, uploadClock: () => clock, uploadBudgetMs: 500 });
  await assert.rejects(short('send_file', args), /0\/50 confirmed bytes.*same arguments/);
  assert.deepEqual(puts, ['first.bin']);
  assert.equal(postCount, 0);
  const later = projectTransfers({ ...base, root, server: url, uploadClock: () => clock, uploadBudgetMs: 1000 });
  assert.equal((await later('send_file', args)).seq, 13);
  assert.deepEqual(puts, ['first.bin', 'second.bin']);
  assert.equal(postCount, 1);
});

test('a 20.52 MB synthetic file at 10 kB/s completes once within the upload budget', async t => {
  const root = project(t), data = Buffer.alloc(20520192, 11), sum = hash(data);
  fs.writeFileSync(path.join(root, 'large.bin'), data);
  let virtualTime = 0, offset = 0, posts = 0, largest = 0;
  const service = createServer(async (req, res) => {
    const parts = [];
    for await (const part of req) parts.push(part);
    const body = Buffer.concat(parts);
    const end = value => res.end(JSON.stringify(value));
    if (req.url.endsWith('/file-uploads')) return end({uploadId:'up_abcdefghijklmnop', offset, chunkBytes:4*1024*1024});
    if (req.method === 'PUT') {
      assert.equal(Number(new URL(req.url, 'http://localhost').searchParams.get('offset')), offset);
      assert.equal(req.headers['x-pichat-chunk'], hash(body));
      largest = Math.max(largest,body.length);
      virtualTime += body.length/10;
      offset += body.length;
      return end(offset === data.length ? {offset, sha256:sum, fileId} : {offset});
    }
    posts++;
    end({message:{seq:9, groupId: base.gid, text: JSON.parse(body).text, files:[{name:'large.bin',id:fileId,size:data.length}]}});
  });
  service.listen(0,'127.0.0.1');
  await once(service,'listening');
  t.after(()=>service.close());
  const exec=projectTransfers({...base,root,server:'http://127.0.0.1:'+service.address().port, uploadClock:()=>virtualTime});
  const result=await exec('send_file',{paths:['large.bin'],text:'synthetic'});
  assert.ok(virtualTime > 1800_000 && virtualTime < 2400_000);
  assert.ok(largest<=512*1024, 'the proxy would time out on the enlarged chunk');
  assert.equal(posts,1);
  assert.equal(result.files[0].sha256,sum);
});

test('a disconnected local tool cannot publish an in-flight file', async t => {
  const root = project(t), data = Buffer.from('test only');
  fs.writeFileSync(path.join(root,'item.txt'),data);
  let started, finish;
  const put = new Promise(resolve=>{started=resolve;});
  const proceed = new Promise(resolve=>{finish=resolve;});
  let posts=0;
  const service = createServer(async (req,res)=>{
    for await(const part of req) void part;
    const end=value=>res.end(JSON.stringify(value));
    if(req.url.endsWith('/file-uploads'))return end({uploadId:'up_abcdefghijklmnop',offset:0,chunkBytes:1024});
    if(req.method==='PUT'){
      started();await proceed;
      return end({offset:data.length,sha256:hash(data),fileId});
    }
    posts++;
    end({message:{seq:1,groupId: base.gid, text: 'item',files:[{id:fileId,name:'item.txt',size:data.length}]}});
  });
  service.listen(0,'127.0.0.1'); await once(service,'listening');
  const bridge = await startFileBridge({...base,root,server:'http://127.0.0.1:'+service.address().port});
  t.after(()=>{finish();bridge.close();service.close();});
  const ctrl = new AbortController();
  const client = fetch(bridge.url,{method:'POST',headers:{Authorization:'Bearer '+bridge.key},signal:ctrl.signal,
    body:JSON.stringify({id:7,jsonrpc:'2.0',method:'tools/call',params:{name:'send_file',arguments:{paths:['item.txt'],text:'test'}}})});
  await put;
  const busy = bridge.transferring?.();
  ctrl.abort();
  await assert.rejects(client);
  await new Promise(resolve=>setTimeout(resolve,50));
  finish();
  await new Promise(resolve=>setTimeout(resolve,80));
  assert.equal(posts,0);
  assert.equal(busy,true);
  assert.equal(bridge.transferring(),false);
});

test('send_file does not retry a permission failure or publish unconfirmed data', async t => {
  const root = project(t);
  fs.writeFileSync(path.join(root, 'data.txt'), 'one row');
  const calls = [];
  const service = createServer((req, res) => {
    calls.push(req.method);
    req.resume();
    if (req.url.endsWith('/file-uploads')) {
      return res.end(JSON.stringify({ uploadId: 'up_abcdefghijklmnop', offset: 0, chunkBytes: 1024 }));
    }
    res.writeHead(403);
    res.end(JSON.stringify({ error: { code: 'forbidden' } }));
  });
  service.listen(0, '127.0.0.1');
  await once(service, 'listening');
  t.after(() => service.close());
  const exec = projectTransfers({ ...base, root, server: 'http://127.0.0.1:' + service.address().port });
  await assert.rejects(exec('send_file', { paths: ['data.txt'], text: 'example' }), /403/);
  assert.deepEqual(calls, ['POST', 'PUT']);
});

test('send_file checks the recipient, revision and checksum of a replayed attachment', async t => {
  const root = project(t), data = Buffer.from('same size');
  fs.writeFileSync(path.join(root, 'report.txt'), data);
  const sum = hash(data), previous = 'f_zzzzzzzzzzzzzzzz', keys = [];
  let invalid = '', metadata = 0;
  const server = createServer(async (req, res) => {
    const end = value => res.end(JSON.stringify(value));
    if (req.url.endsWith('/files/' + previous)) {
      metadata++;
      return end({ file: { id: previous, name: 'report.txt', size: data.length, sha256: invalid === 'checksum' ? hash(Buffer.from('same name')) : sum } });
    }
    const chunks = [];
    for await (const bytes of req) chunks.push(bytes);
    const body = JSON.parse(Buffer.concat(chunks));
    if (req.url.endsWith('/file-uploads')) {
      return end({ uploadId: 'up_abcdefghijklmnop', offset: data.length, chunkBytes: 1024, sha256: sum, fileId });
    }
    keys.push(body.opKey);
    end({ duplicate: true, message: {
      seq: invalid === 'seq' ? -1 : 45, groupId: invalid === 'group' ? 'g_other' : base.gid,
      replyTo: invalid === 'reply' ? 12 : body.replyTo,
      text: invalid === 'caption' ? 'old' : body.text,
      files: [{ id: previous, name: 'report.txt', size: data.length }],
    } });
  });
  server.listen(0,'127.0.0.1');
  await once(server, 'listening');
  t.after(() => server.close());
  const exec = projectTransfers({ ...base, root, server: 'http://127.0.0.1:' + server.address().port });
  const send = (text = 'report') => exec('send_file', { paths: ['report.txt'], text, replyTo: 9 });
  assert.equal((await send()).files[0].id, previous);
  await send('different caption');
  assert.notEqual(keys[0], keys[1]);
  for (invalid of ['group', 'seq', 'reply', 'caption', 'checksum']) {
    await assert.rejects(send(), /not confirmed|do not match/);
  }
  assert.equal(metadata, 3);
});
