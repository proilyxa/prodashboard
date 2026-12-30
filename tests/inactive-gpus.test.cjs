const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const start = source.indexOf('function inactiveGPUs(');
const context = vm.createContext({});
vm.runInContext(source.slice(start, source.indexOf('\n}', start) + 2), context);

test('a GPU is inactive without consumption today and yesterday and without a connection', () => {
  const t = (o) => ({ components: Object.entries(o).map(([key, wh]) => ({ key, wh })) });
  Object.assign(context, {
    keys: ['cpu', 'gpu:now', 'gpu:yesterday', 'gpu:idle-online', 'gpu:gone', 'gpu:zero', 'disks'],
    data: { today: t({ cpu: 5, 'gpu:now': 3, 'gpu:zero': 0 }), yesterday: t({ 'gpu:yesterday': 1 }) },
    online: new Set(['gpu:idle-online']),
  });
  assert.deepEqual([...vm.runInContext('inactiveGPUs(keys, data, online)', context)], ['gpu:gone', 'gpu:zero']);
});
