const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const source = fs.readFileSync(require('node:path').join(__dirname, '../static/app.js'), 'utf8');
const code = source.slice(source.indexOf('function changedSettings()'), source.indexOf('function clearSettingsErrors()'));

function changed(base, form) {
  const context = vm.createContext({ settingsBase: base, readSettingsForm: () => form, savedForm: () => form });
  return JSON.parse(vm.runInContext(code + ';JSON.stringify(changedSettings())', context));
}

test('only edited settings are sent, so another tab is not overwritten', () => {
  const base = { timezone: 'UTC', session_days: 30, energy: { price_day: 1, currency: 'EUR' } };
  assert.deepEqual(changed(base, { ...base, timezone: 'Europe/Berlin' }), { timezone: 'Europe/Berlin' });
  assert.deepEqual(changed(base, { ...base, energy: { price_day: 2, currency: 'EUR' } }), { energy: { price_day: 2 } });
  assert.deepEqual(changed(base, base), {});
});
