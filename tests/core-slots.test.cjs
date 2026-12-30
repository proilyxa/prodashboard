const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const fn = (name) => {
  const start = source.indexOf(`function ${name}(`);
  return source.slice(start, source.indexOf('\n}', start) + 2);
};

test('core slots have the same groups and tiles as the first real sample', () => {
  const wrap = { innerHTML: '' };
  const freq = { textContent: '—' };
  const context = vm.createContext({ $: (s) => (s === '#cores-groups' ? wrap : freq), tempClass: () => '' });
  vm.runInContext(['coreTile', 'renderCores', 'renderCoreSlots'].map(fn).join('\n'), context);
  const shape = () => [...wrap.innerHTML.matchAll(/PERFORMANCE · \d+|EFFICIENT · \d+|class="core-num">\d+/g)].map(String);

  context.renderCoreSlots(['P', 'P', 'E']);
  const slots = shape();
  assert.equal(slots.length, 5);
  assert.match(wrap.innerHTML, /dm-wait/);
  assert.equal(freq.textContent, '—');

  context.renderCores(['P', 'P', 'E'].map((type, index) => ({ index, type, load_percent: 5, freq_mhz: 4000, temp_celsius: 40 })));
  assert.deepEqual(shape(), slots);
  assert.doesNotMatch(wrap.innerHTML, /dm-wait|loading/);
  assert.equal(freq.textContent, '4.0');

  context.renderCoreSlots(null);
  assert.equal(wrap.innerHTML, '');
});
