import test from 'node:test';
import assert from 'node:assert/strict';
import { Listener, pickTrigger } from './pichat-listen.mjs';
import { createServer } from 'node:http';
import { once } from 'node:events';

const me = 'lead', gid = 'dm', group = { kind: 'dm', id: gid };
const human = (seq) => ({ seq, new: true, kind: 'text', text: 'question', author: { kind: 'human', id: 'owner', canCommandYou: true },
  requests: [{ agentId: me, groupId: gid, seq }] });
const alarm = { seq: 584, new: true, author: null, kind: 'system', mentions: [me], meta: { agentId: me, type: 'alarm', commander: true } };
function fixture() {
  const log = [], queued = [];
  const l = Object.create(Listener.prototype);
  Object.assign(l, { groups: new Map(), state: {retries:{}}, saveState() {}, config: {agentId: me, agent: 'codex'}, queue: [], active: 1, scope: 'agent', log() {},
    call: async (method, p, body) => {
      log.push({ method, p, body });
      if (p === '/run-tokens') return { tier: 'full', commander: true };
      if (p === '/groups/dm') return {group};
      if (p.includes('/messages?until=')) return {messages: [human(583), alarm]};
      return {messages: queued};
    },
  });
  return {l,log,queued};
}
test('owner question outranks a timer, without elevating untrusted questions', () => {
  const m = human(583);
  assert.equal(pickTrigger([m,alarm],group,me,true).cmdTrigger.seq,583);
  m.author.canCommandYou = false;
  assert.equal(pickTrigger([m,alarm],group,me,true).cmdTrigger.seq,584);
  assert.equal(pickTrigger([m,alarm],group,me,false).cmdTrigger,null);
});
test('the original 581/583/584 failure: an answer to 581 or an unrelated post never settles 583', async () => {
  for (const replyTo of [581,null,583]) {
    const {l,log,queued}=fixture();
    l.groups.set(gid,{doneSeq:580,retries:[]});
    queued.push({seq:585,author:{id:me},replyTo,text:'new chart'});
    await l.settleExtras([{gid,group,trigger:alarm,msgs:[{...human(581),new:false},human(583),alarm],lastSeq:584}],true,me,'work');
    const g=l.groups.get(gid);
    assert.equal(log.at(-1).body.ok,replyTo===583);
    assert.equal(g.doneSeq,replyTo===583?584:580);
    assert.deepEqual(g.retries.map(x=>x.lastSeq),replyTo===583?[]:[583]);
  }
});
test('do not consume a newer wake arriving during merge or borrow its tier', async () => {
  const {l}=fixture();
  l.enqueue(gid,{lastSeq:584});
  const saved=l.call;
  l.call=async (method,p,...rest)=>{
    if (p.includes('/messages?until=')) l.enqueue(gid,{lastSeq:586,wake:{wakeId:'late',commander:true},direct:true});
    return saved(method,p,...rest);
  };
  assert.deepEqual(await l.takeQueued('work','full',me),[]);
  const g=l.groups.get(gid);
  assert.equal(g.wake.wakeId,'late');
  assert.equal(g.lastSeq,586);
  assert.deepEqual(l.queue,[gid]);
  assert.deepEqual(g.retries[0],{fromSeq:583,lastSeq:583,request:true});
  assert.equal(g.retries.length,2);
  assert.equal(g.retries[1].deferredSystem,true);
  assert.equal(g.retries[1].lastSeq,584);
  assert.equal(g.retries[1].fromSeq,584);
  assert.equal(g.retries[1].wake,undefined);
  assert.ok(g.retries[1].executionId);
});
test('read but unstarted request survives a newer completed run and deduplicates on polling', async () => {
  const {l}=fixture();
  l.scheduleBrief=()=>{};
  l.call=async()=>({groups:[],directRequests:[{groupId:gid,seq:583,read:true}]});
  await l.pollInbox('hello'); await l.pollInbox('resync');
  assert.equal(l.groups.get(gid).retries.length,1);
  l.groups.get(gid).doneSeq=588;
  l.queue.unshift('older'); l.groups.set('older',{pending:true,queued:true,retries:[]});
  let got;
  Object.assign(l,{active:0,writeRunning(){},clearRunning(){},attachLive:()=>false,externalUsers:()=>[],runJob:async (j)=>{got=j;l.stopping=true;}});
  l.pump();
  assert.equal(got.retry.lastSeq,583);
  assert.equal(got.retry.wake,undefined);
});
test('busy progress is derived from actual tasks, text-only and cannot settle an outstanding request', async () => {
  const {l,log}=fixture();
  const saved=l.call;
  l.call=(method,p,body)=>p.includes('/brief?')?{pending:true,lang:'zh',tasks:[{title:'@danger audit',status:'blocked'}]}:saved(method,p,body);
  await l.replyBrief({groupId:gid,seq:583});
  assert.equal(log[0].body.response,'brief');
  assert.equal(log[0].body.replyTo,583);
  assert.match(log[0].body.text,/优先排队.*\n.*受阻/);
  assert.doesNotMatch(log[0].body.text,/@/);
});
test('optional owner brief uses no tools or CLI, never sends credentials or tasks to another chat', async (t) => {
  const {l,log}=fixture();
  let count=0,body;
  const server=createServer(async (r,res)=>{
    count++;let data='';for await(const c of r)data+=c;
    body=JSON.parse(data);res.end(JSON.stringify({output_text:'Prioritise version 3.'}));
  });
  server.listen(0,'127.0.0.1');
  await once(server,'listening');
  t.after(()=>server.close());
  let privateChat=false;
  const old=l.call;
  l.briefModel='small';l.countRun=()=>true;
  l.agentEnv=()=>({PICHAT_TOKEN:'never-export',PICHAT_BRIEF_API_KEY:'test',PICHAT_BRIEF_URL:'http://127.0.0.1:'+server.address().port+'/responses'});
  l.call=(m,p,b)=>p.includes('/brief?')?{pending:true,lang:'en',ownerDM:privateChat,text:'What next?'}:old(m,p,b);
  await l.replyBrief({groupId:gid,seq:583});
  assert.equal(count,0);
  privateChat=true;
  await l.replyBrief({groupId:gid,seq:584});
  assert.equal(count,1);
  assert.equal(body.store,false);
  assert.deepEqual(body.tools,[]);
  assert.doesNotMatch(JSON.stringify(body),/never-export/);
  assert.match(log.at(-1).body.text,/Prioritise version 3/);
});
test('private briefs never fall through an invalid or incomplete override to another provider', async t => {
  const { mkdtempSync, writeFileSync, rmSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const home = mkdtempSync(join(tmpdir(), 'pichat-brief-route-'));
  t.after(() => rmSync(home, { recursive: true, force: true }));
  const { l, log } = fixture();
  const sent = [];
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    sent.push([url.href, options.headers.Authorization]);
    return Response.json({ output_text: 'Review the draft before release.' });
  });
  const call = l.call;
  l.call = (m, p, b) => p.includes('/brief?') ? { pending: true, ownerDM: true, lang: 'en', text: 'Private question' } : call(m, p, b);
  l.briefModel = 'small';
  l.cli = () => 'codex';
  l.countRun = () => true;
  const ask = async (extra = {}) => {
    l.agentEnv = () => ({ CODEX_HOME: home, OPENAI_API_KEY: 'main', PICHAT_TOKEN: 'private', ...extra });
    await l.replyBrief({ groupId: gid, seq: 583 + log.length });
  };
  await ask({ PICHAT_BRIEF_URL: 'http://external.example/responses', PICHAT_BRIEF_API_KEY: 'limited' });
  await ask({ PICHAT_BRIEF_URL: 'https://custom.example/responses' });
  await ask({ PICHAT_BRIEF_API_KEY: 'limited' });
  assert.deepEqual(sent, []);
  assert.equal(log.length, 3);
  assert.ok(log.every(entry => entry.body.response === 'brief' && !entry.body.text.includes('Review the draft')));

  const config = key => writeFileSync(join(home, 'config.toml'),
    'model_provider = "editor"\n[model_providers.editor]\nbase_url = "https://custom.example/v1"\nenv_key = "' + key + '"\n');
  config('PICHAT_TOKEN');
  await ask();
  config('EDITOR_KEY');
  await ask();
  assert.deepEqual(sent, []);
  await ask({ EDITOR_KEY: 'scoped' });
  assert.deepEqual(sent, [['https://custom.example/v1/responses', 'Bearer scoped']]);
  assert.match(log.at(-1).body.text, /Review the draft/);
});
test('a dedicated quick assessment credential stays out of the environment of ordinary work', async t => {
  const { mkdtempSync, writeFileSync, rmSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const { l } = fixture();
  l.dir = mkdtempSync(join(tmpdir(), 'pichat-brief-'));
  t.after(() => rmSync(l.dir, { recursive: true, force: true }));
  writeFileSync(join(l.dir, 'env'), 'PICHAT_BRIEF_URL=https://example.com/v1/responses\nPICHAT_BRIEF_API_KEY=private\nROUTINE=ok\n');
  const child = l.agentEnv();
  assert.equal(child.PICHAT_BRIEF_API_KEY, undefined);
  assert.equal(child.PICHAT_BRIEF_URL, undefined);
  assert.equal(child.ROUTINE, 'ok');
  assert.equal(l.agentEnv({ brief: true }).PICHAT_BRIEF_API_KEY, 'private');
  assert.equal(l.agentEnv().PICHAT_BRIEF_API_KEY, undefined);
});

test('only one direct request can pass a verified Swarm role in agent scope', async () => {
  const {l} = fixture();
  const roles = [];
  const pending = (direct) => ({ pending: true, queued: true, retries: [], direct });
  const role = { running: true, swarmRole: false, retries: [] };
  l.groups.set('work', role);
  l.groups.set('alarm', pending(false));
  l.groups.set('user', pending(true));
  l.groups.set('other', pending(true));
  l.queue = ['alarm', 'user', 'other'];
  let finish;
  Object.assign(l, {
    attachLive: () => false, runJob: job => {
      roles.push(job.groupId);
      return new Promise(resolve => { finish = resolve; });
    },
  });
  l.pump();
  assert.deepEqual(roles, []);
  role.swarmRole = true;
  l.pump();
  l.pump();
  assert.deepEqual(roles, ['user']);
  assert.deepEqual(l.queue, ['alarm', 'other']);
  assert.equal(l.active, 2);
  role.swarmRole = false;
  finish();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(l.active, 1);
  assert.deepEqual(roles, ['user']);
  role.swarmRole = true;
  l.groups.get('other').direct = false;
  l.pump();
  assert.deepEqual(roles, ['user']);
});
