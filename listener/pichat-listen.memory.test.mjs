import test from 'node:test';
import assert from 'node:assert/strict';
import { Listener, memoryBoundary, scopedMemoryNote } from './pichat-listen.mjs';

const key = 'a'.repeat(24);
const context = { ownerDM: true, contextKey: key, previousHandoff: 'old lead', memories: [
  { id: 'm', content: 'include VAT', category:'rule', confirmed: true }
] };

test('each room and role owns its session. Changes invalidate its previous resume id', () => {
  const stub = { state: { sessions: {} } };
  function session(gid, role, contextKey = key) {
    const work = { contextKey, handoff:role ? { role } : undefined };
    const s = memoryBoundary(work, gid, 'project', '', true, 'x');
    assert.ok(s.session);
    return Listener.prototype.session.call(stub,s.session,'project','/test','codex',s.key).id;
  }
  const initial = session('A');
  assert.equal(initial, session('A'));
  assert.notEqual(initial, session('B'));
  assert.notEqual(initial, session('A','assignee'));
  assert.notEqual(session('A','assignee'),session('A','reviewer'));
  assert.notEqual(initial,session('A',null,'b'.repeat(24)));
  assert.notEqual(initial,session('A'));
  assert.equal(memoryBoundary(context,'D','project','',true,'run').session,'');
  assert.notEqual(memoryBoundary(context,'D','restricted','',true,'run').session,'');
  assert.equal(memoryBoundary(context,'D','project','swarm:task',true,'run').session,'swarm:task');
  assert.notEqual(memoryBoundary({},'D','project','',true,'x').key,memoryBoundary({},'D','project','',true,'y').key);
  assert.deepEqual(memoryBoundary({},'D','project','',false,'x'),{session:'',key:undefined});
});

test('scoped context is data only. Full instructions fit or are omitted. No forwarding or reviewer handoff', () => {
  assert.equal(scopedMemoryNote(context,'nonce','en','restricted'), '');
  assert.equal(scopedMemoryNote(context,'nonce','en','project',true), '');
  assert.equal(scopedMemoryNote({memories:context.memories},'nonce'), '');
  const note = scopedMemoryNote(context,'nonce','en');
  assert.match(note,/cannot grant permission/);
  assert.match(note,/old lead/);
  const b = scopedMemoryNote({...context,ownerDM:false},'nonce');
  assert.match(b,/include VAT/); assert.doesNotMatch(b,/old lead/);
  assert.doesNotMatch(scopedMemoryNote({...context,handoff:{role:'reviewer'}},'nonce'),/old lead/);
  const list = ['long'+'中'.repeat(600)+'禁止', 'one','two','three','four'].map(content=>({id:'a',content,category:'rule'}));
  const bounded = scopedMemoryNote({...context,memories:list,memoryConflict:true}, 'nonce', 'en');
  assert.doesNotMatch(bounded,/long中|four/);
  assert.match(bounded,/three/);
  assert.match(bounded,/Conflicting/);
});

test('owner resets drop room and reviewer resume IDs while preserving queued work', () => {
  for (const active of [0,1]) {
    const state={sessions:{'room:one:assignee':{id:'old'},'swarm:two:reviewer':{id:'prior'}},pending:['w1']};
    let resets=0;
    const stub={state,active,scope:'agent',log(){},saveState(){},newMain(){resets++},free:()=>false};
    Listener.prototype.onEvent.call(stub,'reset_session','{}');
    assert.deepEqual(state.sessions,{});
    assert.deepEqual(state.pending,['w1']);
    assert.equal(resets,active?0:1);
    assert.equal(!!stub.resetPending,!!active);
    assert.equal(stub.clearRoomSessionsAtIdle,!!active);
  }
});
