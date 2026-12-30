const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const start = source.indexOf('function gpuLabel(');
const context = vm.createContext({ cardPref: (key) => (key === 'GPU-named' ? { alias: 'Games' } : {}) });
vm.runInContext(source.slice(start, source.indexOf('\n}', start) + 2), context);

test('a card known by its UUID is labelled without the agent it was last seen on', () => {
  const label = (key) => context.gpuLabel({ key, name: 'RTX', source: 'vm:9101' });
  assert.equal(label('vm:9101#0'), 'RTX · vm:9101');
  assert.equal(label('GPU-1'), 'RTX');
  assert.equal(label('GPU-named'), 'Games');
});
