const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const context = vm.createContext({ AGENT_UPDATE_WAIT_MS: 10000 });
for (const name of ['newerRelease', 'agentBehind', 'agentCheckNote', 'agentUpdateView']) {
  const start = source.indexOf(`function ${name}(`);
  vm.runInContext(source.slice(start, source.indexOf('\n}', start) + 2), context);
}
const view = (a, request, now = 0, latest = '') => context.agentUpdateView(a && { state: 'online', outdated: true, ...a }, request, now, latest);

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

test('releases are compared as numbers', () => {
  assert.equal(context.newerRelease('v1.10.0', 'v1.9.9'), true);
  assert.equal(context.newerRelease('v1.2.0', 'v1.2.0'), false);
  assert.equal(context.newerRelease('v1.1.9', 'v1.2.0'), false);
  for (const build of [undefined, '', 'dev', 'abc1234']) assert.equal(context.newerRelease('v1.2.0', build), false);
  assert.equal(context.newerRelease('', 'v1.2.0'), false);
});

test('a check offers any newer release to the agents that lack it', () => {
  const agent = { outdated: false, update: 'ready', build: 'v1.1.0' };
  assert.equal(view(agent).button, '');
  assert.deepEqual({ ...view(agent, null, 0, 'v1.2.0') }, { note: 'v1.2.0 available', button: 'ready' });
  assert.equal(view({ ...agent, build: 'v1.2.0' }, null, 0, 'v1.2.0').button, '');
});

test('the result of a check counts only connected agents', () => {
  const on = (build) => ({ state: 'online', build }), off = { state: 'offline', build: 'v1.0.0' };
  const note = (...agents) => context.agentCheckNote(agents, 'v1.2.0');
  assert.match(note(on('v1.2.0')), /^Every connected agent has the latest release, v1\.2\.0$/);
  assert.match(note(on('v1.1.0'), on('v1.2.0'), off), /1 of 2 connected agents is older\. 1 offline, not checked$/);
  assert.match(note(off), /^The latest release is v1\.2\.0\. 1 offline/);
});
