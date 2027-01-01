const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const app = fs.readFileSync('static/app.js', 'utf8');
const fmtBytes = app.slice(app.indexOf('function fmtBytes('), app.indexOf('\n}', app.indexOf('function fmtBytes(')) + 2);
const system = fs.readFileSync('static/system.js', 'utf8');

const OLD = { mode: 'native', current: 'v1.2.1', latest: { version: 'v1.2.2', url: 'u' }, available: true, busy: false };
const NEW = { mode: 'native', current: 'v1.2.2', latest: null, available: false, busy: false };
const at = (step, more) => ({ ...OLD, busy: true, progress: { step, version: 'v1.2.2', ...more } });
const LOST = new Error('network');

async function page(...answers) {
  const els = {}, requests = [];
  let now = 0, timers = [], reloads = 0;
  const el = (id) => els[id] ||= {
    textContent: '', innerHTML: '', hidden: false, disabled: false, style: {}, attrs: {}, on: {},
    classList: { toggle() {} }, firstElementChild: { style: {} },
    addEventListener(type, fn) { this.on[type] = fn; },
    setAttribute(k, v) { this.attrs[k] = v; }, removeAttribute(k) { delete this.attrs[k]; },
  };
  const context = vm.createContext({
    $: el, settingsDirty: false, agentCheckError: 'old', setAgentLatest() {}, setSettingsStatus() {},
    escapeHTML: String, fmtDateTime: String, currentTab: () => 'overview',
    Date: { now: () => now }, AbortSignal: { timeout: () => null },
    setTimeout: (fn, ms) => timers.push({ fn, ms }),
    window: { addEventListener() {} }, location: { reload() { reloads++; } },
    document: { documentElement: { toggleAttribute() {}, dataset: {} }, querySelectorAll: () => [], querySelector: () => null },
    fetch: (url, options = {}) => new Promise((resolve, reject) => {
      requests.push((options.method || 'GET') + ' ' + url);
      const answer = answers.length > 1 ? answers.shift() : answers[0];
      const send = (a) => a instanceof Error ? reject(a)
        : resolve({ ok: !a.status, status: a.status || 200, json: async () => { if (a.cut) throw new Error('cut'); return a; } });
      if (answer.later) answer.later(send); else send(answer);
    }),
  });
  vm.runInContext(fmtBytes + system, context);
  const settle = () => new Promise((done) => setImmediate(done));
  await settle();
  return {
    context, requests, settle,
    text: (id) => el('#update-' + id).innerHTML && !el('#update-' + id).textContent ? el('#update-' + id).innerHTML : el('#update-' + id).textContent,
    el: (id) => el('#update-' + id),
    reloads: () => reloads,
    click: async (id) => { el('#update-' + id).on.click(); await settle(); },
    poll: async (ms = 400) => { const due = timers; timers = []; now += ms; due.forEach((t) => t.fn()); await settle(); },
  };
}

test('the download shows how much is done', async () => {
  const p = await page(OLD, at('download'), at('download', { done: 5 << 20, total: 20 << 20 }), at('install'), at('restart'), LOST, NEW);
  await p.click('install');
  assert.equal(p.el('title').textContent, 'Updating v1.2.1 to v1.2.2');
  await p.poll();
  assert.equal(p.text('phase') + p.text('size'), 'Step 1 of 3 · Downloading v1.2.2 · 5 MB of 20 MB');
  assert.equal(p.el('bar').attrs['aria-valuenow'], 25);
  await p.poll();
  assert.equal(p.text('phase') + p.text('size'), 'Step 2 of 3 · Checking and installing v1.2.2');
  assert.equal('aria-valuenow' in p.el('bar').attrs, false);
  await p.poll();
  assert.match(p.text('phase'), /^Step 3 of 3 · Restarting/);
  await p.poll();
  assert.match(p.text('phase'), /^Step 3 of 3 · Restarting/);
  await p.poll();
  assert.equal(p.reloads(), 1);
});

test('a silent server is not restarting while the file is loading', async () => {
  const p = await page(OLD, at('download'), LOST);
  await p.click('install');
  await p.poll();
  assert.match(p.text('phase'), /^No connection/);
});

test('a late answer to a check does not touch a running update', async () => {
  let answer;
  const p = await page(OLD, { later: (send) => { answer = send; } }, at('download'));
  await p.click('check');
  await p.click('install');
  answer(OLD);
  await p.settle();
  assert.equal(p.el('title').textContent, 'Updating v1.2.1 to v1.2.2');
  assert.equal(p.el('check').disabled, true);
});

test('a check that finds a running update follows it', async () => {
  const p = await page(OLD, at('download'));
  await p.click('check');
  assert.equal(p.el('progress').hidden, false);
  assert.equal(p.context.agentCheckError, '');
});

test('a lost answer to the start is not a failure', async () => {
  const p = await page(OLD, LOST, at('download'), NEW);
  await p.click('install');
  await p.poll();
  assert.equal(p.text('error'), '');
  assert.match(p.text('phase'), /Downloading/);
  await p.poll();
  assert.equal(p.reloads(), 1);
});

test('a refusal is shown at once', async () => {
  const p = await page(OLD, { status: 409, error: 'already up to date' });
  await p.click('install');
  assert.equal(p.text('error'), 'already up to date');
  assert.equal(p.el('install').disabled, false);
  assert.equal(p.el('progress').hidden, true);
});

test('a cut answer is not a new version', async () => {
  const p = await page(OLD, at('install'), { cut: true });
  await p.click('install');
  await p.poll();
  assert.equal(p.reloads(), 0);
  assert.match(p.text('phase'), /Restarting/);
});

test('the page names the release that the server installs', async () => {
  const p = await page(OLD, { ...at('download'), progress: { step: 'download', version: 'v1.2.3' } });
  await p.click('install');
  assert.equal(p.el('title').textContent, 'Updating v1.2.1 to v1.2.3');
});

test('a server that stays silent ends the wait', async () => {
  const p = await page(OLD, at('restart'), LOST);
  await p.click('install');
  await p.poll();
  await p.poll(6 * 60e3);
  assert.match(p.text('error'), /does not answer/);
  assert.equal(p.el('progress').hidden, true);
  assert.equal(p.el('install').disabled, false);
  const sent = p.requests.length;
  await p.poll();
  assert.equal(p.requests.length, sent);
});

test('a failed update explains itself', async () => {
  const p = await page(OLD, at('download'), { ...OLD, error: 'checksum mismatch' });
  await p.click('install');
  await p.poll();
  assert.equal(p.text('error'), 'checksum mismatch');
  assert.equal(p.reloads(), 0);
});

test('success is announced only after the new version is confirmed', async () => {
  const p = await page({ ...NEW, confirming: true }, { ...NEW, confirming: true }, NEW);
  assert.match(p.text('phase'), /v1\.2\.2 is running, making sure/);
  await p.poll();
  assert.equal(p.el('progress').hidden, false);
  await p.poll();
  assert.equal(p.el('title').textContent, 'Updated to v1.2.2');
  assert.equal(p.el('progress').hidden, true);
});

test('a new version that crashes brings the page back to the old one', async () => {
  const p = await page({ ...NEW, confirming: true }, LOST, { ...OLD, error: 'v1.2.2 did not start, v1.2.1 is back' });
  await p.poll();
  await p.poll();
  assert.equal(p.reloads(), 1);
});

test('unsaved settings are not thrown away', async () => {
  const p = await page(at('restart'), NEW);
  p.context.settingsDirty = true;
  await p.poll();
  assert.equal(p.reloads(), 0);
  assert.equal(p.el('title').textContent, 'The server now runs v1.2.2');
  assert.match(p.text('hint'), /reload the page/);
});
