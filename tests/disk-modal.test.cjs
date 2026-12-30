const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const from = source.indexOf('const DISK_OPEN_WAIT_MS');
const code = source.slice(from, source.indexOf('function initDiskModal('));

function modal(replies) {
  const log = [];
  const body = { set innerHTML(v) { log.push(v); } };
  const context = vm.createContext({
    setTimeout, encodeURIComponent, lastSnap: null, fsForDevice: () => null,
    $: () => body, showModal: () => log.push('open'), hideModal: () => log.push('close'),
    renderDiskDetail: (d, o = {}) => `${d.device}:${o.loading ? 'loading' : o.note || 'full'}`,
    fetch: (url) => new Promise((r) => {
      const device = decodeURIComponent(url.split('=')[1]);
      setTimeout(r, replies[device], { ok: true, json: async () => (device === '/dev/asleep' ? { device } : { device, smart_ok: true }) });
    }),
  });
  vm.runInContext(code + '\nswapModalBody = (b, html) => { b.innerHTML = html; };', context);
  return { log, context, run: (js) => vm.runInContext(js, context) };
}

test('a quick answer opens the window already filled, a slow one opens it with placeholders', async () => {
  const m = modal({ '/dev/fast': 5, '/dev/slow': 400 });
  await m.run('openDiskModal("/dev/fast")');
  assert.deepEqual(m.log, ['/dev/fast:full', 'open']);
  m.log.length = 0;
  await m.run('openDiskModal("/dev/slow")');
  assert.deepEqual(m.log, ['/dev/slow:loading', 'open', '/dev/slow:full']);
});

test('an answer for a closed window or another disk is not drawn', async () => {
  const m = modal({ '/dev/a': 50, '/dev/b': 5 });
  const a = m.run('openDiskModal("/dev/a")');
  await Promise.all([a, m.run('openDiskModal("/dev/b")')]);
  assert.deepEqual(m.log, ['/dev/b:full', 'open']);
  m.log.length = 0;
  const again = m.run('diskDetails.clear(); openDiskModal("/dev/a")');
  m.run('closeDiskModal()');
  await again;
  assert.deepEqual(m.log, ['close']);
});

test('a sleeping disk is explained, and its empty answer is not remembered', async () => {
  const m = modal({ '/dev/asleep': 5 });
  m.run('lastSnap = { block_devices: [{ device: "/dev/md0", members: [{ device: "/dev/asleep", standby: true }] }] }');
  await m.run('openDiskModal("/dev/asleep")');
  assert.match(m.log[0], /asleep: SMART is not read/);
  assert.equal(m.run('diskDetails.size'), 0);
});

test('a flash drive without SMART shows what the system knows about it', async () => {
  const seen = [];
  const m = modal({ '/dev/sdb': 5 });
  m.run('lastSnap = { block_devices: [{ device: "/dev/sdb", model: "Flash", kind: "ssd", size_bytes: 128 }] }');
  m.context.renderDiskDetail = (d, o) => { seen.push([d, o]); return ''; };
  m.context.fetch = async () => ({ ok: true, json: async () => ({ device: '/dev/sdb', model: '', kind: 'disk', bus: 'usb', capacity_bytes: 0, usb_speed_mbps: 5000, fs_errors: 0 }) });
  await m.run('openDiskModal("/dev/sdb")');
  const [d, o] = seen[0];
  assert.deepEqual([d.model, d.kind, d.bus, d.capacity_bytes, d.usb_speed_mbps, d.fs_errors], ['Flash', 'ssd', 'usb', 128, 5000, 0]);
  assert.equal(o.noSmart, true);
  assert.match(o.note, /does not report SMART/);
});
