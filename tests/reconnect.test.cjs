const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
const code = source.slice(source.indexOf('const OFFLINE_AFTER_MS'), source.indexOf('function initStreams('));

function page() {
  let now = 0, id = 0, timers = [];
  const opened = [], classes = new Set(), dot = {}, calls = { history: 0, detail: 0, snaps: 0 };
  const context = vm.createContext({
    Date: { now: () => now },
    setTimeout: (fn, ms) => { timers.push({ id: ++id, at: now + ms, fn }); return id; },
    clearTimeout: (x) => { timers = timers.filter((t) => t.id !== x); },
    EventSource: class { constructor() { this.closed = false; opened.push(this); } close() { this.closed = true; } },
    document: { hidden: false, body: { classList: { add: (c) => classes.add(c), remove: (c) => classes.delete(c), contains: (c) => classes.has(c) } } },
    $: () => dot,
    applySnapshot: () => calls.snaps++, refreshHistoryIfStale: () => calls.history++, resumeDetailStream: () => calls.detail++, checkSession: () => {},
  });
  vm.runInContext(code, context);
  const run = () => {
    for (;;) {
      const due = timers.filter((t) => t.at <= now).sort((a, b) => a.at - b.at)[0];
      if (!due) return;
      timers = timers.filter((t) => t !== due);
      due.fn();
    }
  };
  return {
    opened, calls, dot, last: () => opened[opened.length - 1], banner: () => classes.has('offline'),
    message() { this.last().onmessage({ data: '{}' }); },
    tick(ms) { for (let i = 0; i < ms; i += 100) { now += 100; run(); } },
    freeze(ms) { now += ms; }, run,
    hide(v) { context.document.hidden = v; },
    call: (f) => vm.runInContext(f + '()', context),
  };
}

test('returning to the tab reconnects at once and without the banner', () => {
  const p = page();
  p.call('connectStream'); p.message();
  p.hide(true); p.freeze(600000); p.hide(false);
  p.last().onerror();
  assert.equal(p.banner(), false);
  assert.equal(p.dot.className, 'live-dot wait');
  p.call('resumeStreams');
  assert.equal(p.opened.length, 2);
  p.run(); p.tick(1500); p.message();
  assert.equal(p.banner(), false);
  assert.equal(p.dot.className, 'live-dot');
  assert.deepEqual([p.calls.history, p.calls.detail > 0], [1, true]);
});

test('a stream that died silently is replaced, a live one is left alone', () => {
  const p = page();
  p.call('connectStream'); p.message(); p.tick(1000);
  p.call('resumeStreams');
  assert.equal(p.opened.length, 1);
  p.freeze(60000); p.call('resumeStreams');
  assert.equal(p.opened.length, 2);
  assert.ok(p.opened[0].closed);
  p.opened[0].onerror();
  assert.equal(p.last().closed, false);
});

test('the banner appears when attempts keep failing or hanging, and goes away with the connection', () => {
  const p = page();
  p.call('connectStream'); p.message(); p.last().onerror();
  p.tick(500); assert.equal(p.opened.length, 2);
  p.tick(7000); assert.equal(p.banner(), false);
  assert.ok(p.opened[1].closed);
  p.tick(2000); assert.equal(p.banner(), true);
  assert.equal(p.dot.className, 'live-dot off');
  p.tick(1500); p.message();
  assert.equal(p.banner(), false);
});

test('time spent in the background does not count towards the banner', () => {
  const p = page();
  p.call('connectStream'); p.message(); p.last().onerror(); p.tick(500);
  p.freeze(60000); p.run();
  assert.equal(p.banner(), false);
  p.hide(true); p.tick(30000);
  assert.equal(p.banner(), false);
});
