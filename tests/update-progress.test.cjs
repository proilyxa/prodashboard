const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const context = vm.createContext({});
const load = (file, name, end) => {
  const source = fs.readFileSync(file, 'utf8');
  const start = source.indexOf(`function ${name}(`);
  vm.runInContext(source.slice(start, source.indexOf(end, start) + end.length), context);
};
load('static/app.js', 'fmtBytes', '\n}');
load('static/system.js', 'updateProgressView', '\n  }');
const view = (progress, last) => context.updateProgressView(progress && { progress }, 'v1.3.0', last);

test('the download shows how much is done', () => {
  const v = view({ step: 'download', done: 5 << 20, total: 20 << 20 });
  assert.equal(v.percent, 25);
  assert.equal(v.text, 'Step 1 of 3 · Downloading v1.3.0 · 5 MB of 20 MB');
});

test('a download of an unknown size has no percent', () => {
  assert.equal(view({ step: 'download', done: 5 << 20 }).percent, null);
  assert.equal(context.updateProgressView({}, 'v1.3.0').text, 'Step 1 of 3 · Downloading v1.3.0');
});

test('installing and restarting are named', () => {
  assert.match(view({ step: 'install' }).text, /^Step 2 of 3 .* v1\.3\.0$/);
  assert.match(view({ step: 'restart' }).text, /^Step 3 of 3 · Restarting/);
});

test('a silent server is restarting only after the download', () => {
  assert.match(view(null, 'install').text, /Restarting/);
  assert.match(view(null, 'download').text, /No connection/);
});
