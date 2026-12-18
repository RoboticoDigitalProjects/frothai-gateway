import test from 'node:test';
import assert from 'node:assert/strict';
import {promptPayload} from '../app/prompt-payload.mjs';

test('large imported history never enters a structured save payload', () => {
  const form = {name:'Imported', owner_service_id:'provider-1', variables:'{"team":"Support"}',
    template:'stale template', messages:[{role:'system',content:'stale content'}],
    messages_json:JSON.stringify([{role:'system',content:'new {{team}}'},{role:'user',content:'question'}]),
    version:28, versions:Array(100).fill({template:'x'.repeat(20000)}),
    source_versions:[{raw:'x'.repeat(500000)}], migration_source:{source_id:'pp-existing'}, id:'existing'};
  const before = JSON.stringify(form);
  const result = promptPayload(form);
  assert.deepEqual(result, {name:'Imported', owner_service_id:'provider-1',variables:{team:'Support'},
    messages:[{role:'system',content:'new {{team}}'},{role:'user',content:'question'}]});
  assert.ok(Buffer.byteLength(JSON.stringify(result)) < 1000);
  assert.equal(JSON.stringify(form), before);
});

test('plain template explicitly clears stale structured messages', () => {
  assert.deepEqual(promptPayload({name:'Plain',template:'new',variables:'{}',messages:[{role:'system',content:'old'}]}),
    {name:'Plain',template:'new',variables:{},messages:null});
});

test('invalid JSON, variables and message shape block submission', () => {
  for (const variables of ['[]','null','3','broken']) assert.throws(()=>promptPayload({variables}));
  for (const messages_json of ['[]','null','{}','broken','[{"role":"tool","content":"x"}]']) {
    assert.throws(()=>promptPayload({variables:'{}',messages_json}));
  }
});

test('new prompt and empty shared scope are retained', () => {
  assert.deepEqual(promptPayload({name:'New',template:'Hello {{team}}',owner_service_id:'',variables:{team:'QA'}}),
    {name:'New',template:'Hello {{team}}',owner_service_id:'',variables:{team:'QA'},messages:null});
});
