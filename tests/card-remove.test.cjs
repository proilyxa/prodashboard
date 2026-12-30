const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const context = vm.createContext({});
for (const name of ['mergeTargets', 'cardEdits']) {
  const start = source.indexOf(`function ${name}(`);
  vm.runInContext(source.slice(start, source.indexOf('\n}', start) + 2), context);
}
const plain = (v) => JSON.parse(JSON.stringify(v));

test('a card can be merged only into another card with the same name', () => {
  const cards = [{ key: 'a#0', name: 'RTX' }, { key: 'GPU-1', name: 'RTX' }, { key: 'b#0', name: 'GTX' }, { key: 'c#0', name: '' }, { key: 'd#0', name: '' }];
  assert.deepEqual(plain(context.mergeTargets('a#0', cards).map((c) => c.key)), ['GPU-1']);
  assert.deepEqual(plain(context.mergeTargets('b#0', cards)), []);
  assert.deepEqual(plain(context.mergeTargets('c#0', cards)), [], 'two unnamed cards are not known to be the same');
  assert.deepEqual(plain(context.mergeTargets('gone', cards)), []);
});

test('card edits from the server and from the form compare equal', () => {
  const server = { b: { hidden: true }, a: { alias: 'Games' } };
  const form = { a: { alias: 'Games', hidden: false }, b: { alias: '', hidden: true }, c: { alias: '', hidden: false } };
  assert.equal(JSON.stringify(context.cardEdits(server)), JSON.stringify(context.cardEdits(form)));
});
