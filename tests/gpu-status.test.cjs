const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const start = source.indexOf('function gpuStatus(');
const context = vm.createContext({});
vm.runInContext(source.slice(start, source.indexOf('\n}', start) + 2), context);
const status = (g) => vm.runInContext(`gpuStatus(${JSON.stringify(g)})`, context);

test('card without a problem has no warning', () => {
  assert.equal(status({ vendor: 'Intel', driver: 'i915' }), null);
});

test('warning names the driver to install', () => {
  assert.equal(status({ vendor: 'NVIDIA', status: 'no_driver' }).badge, 'No driver');
  assert.match(status({ vendor: 'NVIDIA', status: 'no_driver' }).text, /Install the NVIDIA driver/);
  assert.match(status({ vendor: 'AMD', status: 'no_driver' }).text, /Install the amdgpu driver/);
  assert.match(status({ vendor: 'Matrox', status: 'no_driver' }).text, /Install its driver/);
  assert.match(status({ vendor: 'NVIDIA', status: 'limited', driver: 'nouveau' }).text, /nouveau driver.*Install the NVIDIA driver/);
  assert.match(status({ vendor: 'NVIDIA', status: 'no_tool' }).text, /nvidia-smi/);
});
