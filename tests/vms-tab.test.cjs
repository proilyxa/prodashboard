const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const between = (a, b) => source.slice(source.indexOf(a), source.indexOf(b, source.indexOf(a)));
const settle = () => new Promise((r) => setImmediate(r));

const fn = (name) => between(`function ${name}(`, '\n}') + '\n}\n';

function page(hash = '#vms') {
  let now = 0, id = 0, timers = [];
  const requests = [], visibility = new Set(), els = {}, errors = [];
  const element = () => {
    const classes = new Set(), rows = {}, el = {
      hidden: false, textContent: '', on: {}, draws: 0,
      classList: {toggle: (c, on) => on ? classes.add(c) : classes.delete(c), contains: (c) => classes.has(c)},
      addEventListener: (type, f) => { el.on[type] = f; },
      querySelector: (sel) => (rows[sel] ||= element()),
      get innerHTML() { return this.html || ''; },
      set innerHTML(v) { this.html = v; this.draws++; this.rows = null; },
    };
    return el;
  };
  const $ = (sel) => (els[sel] ||= element());
  const context = vm.createContext({
    AbortController, $, console: {error: (e) => errors.push(e)}, location: {hash},
    document: {
      hidden: false, documentElement: {dataset: {}},
      querySelectorAll: (sel) => {
        if (!sel.startsWith('#vms-body')) return [];
        const body = $('#vms-body');
        return (body.rows ||= [...body.innerHTML.matchAll(/<tr data-pid="(\d+)"/g)].map(([, pid]) => Object.assign(element(), {dataset: {pid}})));
      },
      addEventListener: (_, f) => visibility.add(f), removeEventListener: (_, f) => visibility.delete(f),
    },
    setTimeout: (f, ms) => { timers.push({id: ++id, at: now + ms, f}); return id; },
    clearTimeout: (x) => { timers = timers.filter((t) => t.id !== x); },
    fetch: (url, {signal}) => new Promise((resolve, reject) => {
      requests.push({
        url, signal,
        reply: async (status, body) => { resolve({status, ok: status === 200, json: async () => body}); await settle(); },
        drop: async () => { reject(new Error('network')); await settle(); },
      });
      signal.addEventListener('abort', () => reject(new Error('aborted')));
    }),
    escapeHTML: (s) => String(s), coreLabel: (n) => `core ${n}`,
  });
  const run = (code) => vm.runInContext(code, context);
  run(['openCoresStream', 'closeCoresStream', 'openProcStream', 'closeProcStream', 'placePeriod', 'refreshHistoryIfStale', 'openSettingsPanel', 'drawRamSpark']
    .map((n) => `function ${n}() {}`).join('\n'));
  run(between('const TABS =', 'function tempClass(') + between('const POLL_TIMEOUT_MS', 'function procModalRow(') +
    between('const THREADS_TOP', 'function openProcModal(') + fn('applyTab') + fn('syncDetailStreams') + 'initVMs();');
  return {
    requests, $, run, errors, visibility,
    tab: () => context.document.documentElement.dataset.tab,
    timers: () => timers.length,
    go: (h) => { context.location.hash = h; run('applyTab(currentTab())'); },
    hide: (on) => { context.document.hidden = on; visibility.forEach((f) => f()); },
    tick: async (ms) => {
      now += ms;
      await settle();
      const due = timers.filter((t) => t.at <= now);
      timers = timers.filter((t) => t.at > now);
      due.forEach((t) => t.f());
      await settle();
    },
  };
}
const PAUSE = 2000;
const report = (cpu, more) => ({cores: [{id: 0, type: ''}, {id: 1, type: ''}], vms: [
  {pid: 5, name: 'Game', vcpus: 1, cpu_percent: cpu, wait_percent: 4, wait_vcpu: 0, cells: [{core: 0, role: 'vcpu', vcpus: [0]}], ...more}]});
const opened = async () => {
  const p = page();
  p.run('setVMTab(true); applyTab(currentTab())');
  await p.requests[0].reply(200, report(50));
  return p;
};
const number = (p, cls) => p.run('document').querySelectorAll('#vms-body tr')[0].querySelector(cls).textContent;

test('VMs off or another tab: no requests at all', async () => {
  const p = page();
  p.run('setVMTab(false); applyTab(currentTab())');
  assert.equal(p.tab(), 'overview');
  p.run('setVMTab(true)'); p.go('#cpu'); p.go('#settings');
  await p.tick(60000);
  assert.equal(p.requests.length, 0);
});

test('leaving the VMs tab aborts the reading in flight and ends polling', async () => {
  const p = await opened();
  await p.tick(PAUSE);
  assert.equal(p.requests.length, 2);
  p.go('#cpu');
  assert.ok(p.requests[1].signal.aborted);
  await p.tick(PAUSE); await p.tick(60000);
  assert.equal(p.requests.length, 2);
  assert.equal(p.visibility.size, 0);
  assert.equal(p.timers(), 0);
});

test('leaving during the pause ends polling; coming back starts one poll', async () => {
  const p = await opened();
  p.go('#cpu'); p.go('#vms');
  assert.equal(p.requests.length, 2);
  await p.tick(PAUSE);
  assert.equal(p.requests.length, 2);
  await p.requests[1].reply(200, report(60));
  await p.tick(PAUSE);
  assert.equal(p.requests.length, 3);
});

test('switching the setting off closes the open tab and aborts', async () => {
  const p = await opened();
  await p.tick(PAUSE);
  p.run('setVMTab(false)');
  assert.equal(p.tab(), 'overview');
  assert.ok(p.requests[1].signal.aborted);
  assert.equal(p.$('.tabs .tab[data-tab="vms"]').hidden, true);
  await p.tick(PAUSE); await p.tick(PAUSE);
  assert.equal(p.requests.length, 2);
});

test('404: the setting was switched off in another window', async () => {
  const p = await opened();
  await p.tick(PAUSE);
  await p.requests[1].reply(404);
  assert.equal(p.tab(), 'overview');
  await p.tick(PAUSE); await p.tick(PAUSE);
  assert.equal(p.requests.length, 2);
});

test('a hidden page aborts the reading, is not a failure and resumes', async () => {
  const p = await opened();
  await p.tick(PAUSE);
  p.hide(true);
  assert.ok(p.requests[1].signal.aborted);
  await p.tick(PAUSE); await p.tick(PAUSE);
  assert.equal(p.requests.length, 2);
  assert.equal(p.$('#vms-status').hidden, true);
  p.hide(false);
  await p.tick(PAUSE);
  assert.equal(p.requests.length, 3);
});

test('numbers update without redrawing the map; the tooltip is built on hover', async () => {
  const p = await opened();
  const draws = p.$('#vms-body').draws;
  assert.equal(number(p, '.vm-cpu'), '50%');
  await p.tick(PAUSE);
  await p.requests[1].reply(200, report(70));
  assert.equal(number(p, '.vm-cpu'), '70%');
  assert.equal(p.$('#vms-body').draws, draws);
  const cell = {dataset: {core: '0'}};
  p.$('#vms-body').on.mouseover({target: {closest: () => cell}});
  assert.equal(cell.title, 'Core 0\nGame: vCPU 0');
  await p.tick(PAUSE);
  await p.requests[2].reply(200, report(70, {name: 'Renamed'}));
  assert.equal(p.$('#vms-body').draws, draws + 1);
});

for (const [name, fail] of Object.entries({
  'server error': (p, r) => r.reply(500),
  'network error': (p, r) => r.drop(),
  'malformed answer': (p, r) => r.reply(200, {}),
  'request that hangs': (p) => p.tick(15000),
})) {
  test(`stale numbers are marked after a ${name}`, async () => {
    const p = await opened();
    await p.tick(PAUSE);
    await fail(p, p.requests[1]);
    assert.match(p.$('#vms-status').innerHTML, /Not updating/);
    assert.equal(p.$('#vms-status').hidden, false);
    assert.ok(p.$('#vms-body').classList.contains('stale'));
    assert.equal(number(p, '.vm-cpu'), '50%');
    await p.tick(PAUSE);
    assert.equal(p.requests.length, 3);
    await p.requests[2].reply(200, report(80));
    assert.equal(p.$('#vms-status').hidden, true);
    assert.ok(!p.$('#vms-body').classList.contains('stale'));
    assert.equal(number(p, '.vm-cpu'), '80%');
  });
}

test('process window: identifies the process, counts shown rows, stops on close and exit', async () => {
  const thread = (i) => ({name: `t${i}`, last_cpu: i, core_type: '', cpu_percent: i});
  const p = page('#processes');
  p.run('openThreads({pid: 42, start: 77})');
  assert.equal(p.requests[0].url, '/api/process/threads?pid=42&start=77');
  await p.requests[0].reply(200, {total: 9, threads: [1, 2, 3, 4, 5, 6, 7].map(thread)});
  assert.match(p.$('#proc-threads').innerHTML, /Busiest threads \(7 of 9\)/);
  await p.tick(1000);
  p.run('stopThreads()');
  assert.ok(p.requests[1].signal.aborted);
  await p.tick(1000); await p.tick(1000);
  assert.equal(p.requests.length, 2);

  p.run('openThreads({pid: 42, start: 77})');
  await p.requests[2].reply(200, {total: 1, threads: [thread(1)]});
  await p.tick(1000);
  await p.requests[3].reply(404);
  assert.match(p.$('#proc-threads').innerHTML, /The process has exited/);
  await p.tick(1000); await p.tick(1000);
  assert.equal(p.requests.length, 4);
});

const map = vm.createContext({escapeHTML: (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;')});
vm.runInContext(between('function fmtCores(', 'function renderVMs(') + between('const CORE_TYPES', 'function initVMs('), map);
const call = (name, ...args) => { map.args = args; return vm.runInContext(`${name}(...args)`, map); };
const cell = (core, vcpus) => ({core, role: vcpus.length ? 'vcpu' : 'emulator', vcpus});

test('VM map: real core numbers, exact vCPUs, escaped names', () => {
  const r = {
    cores: [{id: 0, type: 'P'}, {id: 12, type: 'E'}, {id: 13, type: 'E'}],
    vms: [
      {pid: 1, name: 'Game', vcpus: 1, cells: [cell(0, [0]), cell(12, [0]), cell(13, [])]},
      {pid: 2, name: '<b>', vcpus: 3, cells: [cell(12, [0, 1, 2])]},
      {pid: 3, name: 'Free', vcpus: 1, cells: []},
    ],
  };
  const html = call('vmMapHTML', r);
  assert.match(html, /vm-core vm-split">12</);
  assert.match(html, /Not pinned/);
  assert.doesNotMatch(html, /<b>/);
  assert.equal(call('vmCoreTip', r, 12), 'Core 12 · Efficient\nGame: vCPU 0\n<b>: vCPU 0-2');
  assert.equal(call('vmCoreTip', r, 13), 'Core 13 · Efficient\nGame: emulator threads');
});

test('VM map: every VM on a shared core looks the same', () => {
  const cores = [0, 1, 2].map((id) => ({id, type: ''}));
  const strict = {pid: 1, name: 'A', vcpus: 2, cells: [cell(0, [0]), cell(1, [1])]};
  const loose = {pid: 2, name: 'B', vcpus: 2, cells: [cell(1, [0, 1]), cell(2, [0, 1])]};
  const looks = (vms) => {
    const html = call('vmMapHTML', {cores, vms});
    return Object.fromEntries([...html.matchAll(/<tr data-pid="(\d+)".*?<\/tr>/g)].map(([tr, pid]) =>
      [pid, [...tr.matchAll(/vm-cell (\w+)" data-core="(\d+)"/g)].map(([, cls, core]) => core + cls).join(' ')]));
  };
  const want = {1: '0only 1shared', 2: '1shared 2only'};
  assert.deepEqual(looks([strict, loose]), want);
  assert.deepEqual(looks([loose, strict]), want);
  assert.deepEqual(looks([strict]), {1: '0only 1only'});
});

test('VM map stays small with a hundred VMs', () => {
  const cores = Array.from({length: 64}, (_, id) => ({id, type: ''}));
  const vms = Array.from({length: 100}, (_, i) => ({pid: i, name: `machine-${i}`, vcpus: 4, cells: cores.map((c) => cell(c.id, [0, 1, 2, 3]))}));
  assert.ok(call('vmMapHTML', {cores, vms}).length < 1.5e6);
});
