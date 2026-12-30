const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const start = source.indexOf('function procLabel(');
const context = vm.createContext({});
vm.runInContext(source.slice(start, source.indexOf('\n}', start) + 2), context);
const label = (name, cmd) => vm.runInContext(`procLabel(${JSON.stringify(name)}, ${JSON.stringify(cmd)})`, context);

test('qemu guest name keeps spaces and escaped commas', () => {
  const q = 'qemu-system-x86_64';
  assert.equal(label(q, '/usr/bin/qemu-system-x86_64 -name guest=WIN 11 Easy,debug-threads=on -S'), 'WIN 11 Easy');
  assert.equal(label(q, '/usr/bin/qemu-system-x86_64 -name guest=Proxmox,debug-threads=on'), 'Proxmox');
  assert.equal(label(q, '/usr/bin/qemu-system-x86_64 -name guest=a,,b c,debug-threads=on'), 'a,b c');
  assert.equal(label(q, '/usr/bin/qemu-system-x86_64 -name my vm -m 512'), 'my vm');
  assert.equal(label(q, '/usr/bin/qemu-system-x86_64 -m 512'), '');
});
