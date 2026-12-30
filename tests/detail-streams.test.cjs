const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('static/app.js', 'utf8');
function functionSource(name) {
  const start = source.indexOf(`function ${name}(`);
  assert.ok(start >= 0);
  return source.slice(start, source.indexOf('\n}', start) + 2);
}
test('detail subscriptions stay live in the background and follow the selected app tab', () => {
  let tab = 'processes';
  const opened = [], timers = [];
  let vms = 0;
  const context = vm.createContext({
    document: {hidden: false}, currentTab: () => tab,
    EventSource: class {
      constructor(url) {this.url=url; this.closed=false; opened.push(this);}
      close() {this.closed=true;}
    }, setTimeout: fn => timers.push(fn),
    renderProcesses() {}, renderCores() {},
    openVMs() { vms = 1; }, stopVMs() { vms = 0; },
  });
  vm.runInContext('let coresStream=null, procStream=null, detailAliveAt=0, procLoading=false, lastProcs=[];'+
    ['openCoresStream','closeCoresStream','openProcStream','closeProcStream','syncDetailStreams'].map(functionSource).join('\n'), context);
  const sync=()=>vm.runInContext('syncDetailStreams()',context);
  sync(); sync(); assert.equal(opened.length,1);
  context.document.hidden=true; sync();
  assert.equal(opened.length,1); assert.equal(opened[0].closed,false);
  vm.runInContext('procLoading=false; lastProcs=[{pid:42}]',context);
  context.document.hidden=false; sync();
  assert.equal(opened.length,1);
  assert.equal(vm.runInContext('lastProcs[0].pid',context),42);
  assert.equal(vm.runInContext('procLoading',context),false);
  opened[0].onerror();
  context.document.hidden=true; timers.splice(0).forEach(fn=>fn());
  assert.ok(opened[0].closed); assert.equal(opened.length,2);
  tab='cpu'; sync(); assert.ok(opened[1].closed);
  assert.equal(opened[2].url,'/api/stream/cpu'); assert.equal(opened[2].closed,false);
  opened[2].onerror(); timers.splice(0).forEach(fn=>fn());
  assert.equal(opened.length,4);
  opened[3].onerror(); tab='overview'; sync();
  timers.splice(0).forEach(fn=>fn());
  assert.ok(opened[3].closed); assert.equal(opened.length,4);
  assert.equal(vms,0); tab='vms'; sync(); assert.equal(vms,1); assert.equal(opened.length,4);
  tab='overview'; sync(); assert.equal(vms,0);
});
