const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const context = vm.createContext({ AGENT_UPDATE_WAIT_MS: 10000 });
const start = source.indexOf('function agentUpdateView(');
vm.runInContext(source.slice(start, source.indexOf('\n}', start) + 2), context);
const view = (a, request, now = 0) => context.agentUpdateView(a && { state: 'online', outdated: true, ...a }, request, now);

test('the button is offered only for an outdated agent that can update itself', () => {
  assert.equal(view({ update: 'ready' }).button, 'ready');
  assert.equal(view({ update: 'ready', outdated: false }).button, '');
  assert.equal(view({ update: 'ready', state: 'offline' }).button, '');
  assert.equal(view(null).button, '');
  for (const update of [undefined, 'manual']) {
    assert.equal(view({ update }).button, '');
    assert.match(view({ update }).note, /by hand/);
  }
});

test('progress and errors are shown', () => {
  assert.equal(view({ update: 'busy' }).button, 'busy');
  assert.equal(view({ update: 'ready' }, { at: 0 }, 9999).button, 'busy', 'the agent has not reported yet');
  assert.equal(view({ update: 'ready' }, { at: 0 }, 10000).button, 'ready');
  const failed = { update: 'failed', update_error: 'checksum mismatch' };
  assert.match(view(failed).note, /update failed: checksum mismatch/);
  assert.equal(view(failed).button, 'ready');
  assert.equal(view(failed, { at: 0 }, 1).button, 'busy', 'a new attempt hides the old error');
  const refused = { at: 0, error: 'the agent does not answer' };
  assert.equal(view({ update: 'ready' }, refused, 1).note, 'the agent does not answer');
  assert.match(view(failed, refused, 10000).note, /checksum mismatch/, 'an old error gives way to the report of the agent');
});
