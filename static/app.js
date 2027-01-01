"use strict";

const $ = (s) => document.querySelector(s);

function fmtBytes(b) {
  if (!b || b <= 0) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB", "PB"];
  let i = 0, v = b;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  const dec = i > 0 && v < 100 ? 1 : 0;
  return v.toFixed(dec).replace(/\.0$/, "") + " " + u[i];
}
const fmtBytesBin = fmtBytes;
function fmtRate(bps) { return fmtBytes(bps) + "/s"; }
function fmtBytes0(b) {
  if (!b || b <= 0) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB", "PB"];
  let i = 0, v = b;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return Math.round(v) + " " + u[i];
}
function fmtRate0(bps) { return fmtBytes0(bps) + "/s"; }

function prefGet(key, def, allowed) {
  let v = null;
  try { v = localStorage.getItem(key); } catch (_) {}
  return v != null && (!allowed || allowed.includes(v)) ? v : def;
}
function prefSet(key, value) {
  try { localStorage.setItem(key, value); } catch (_) {}
}

const plainFetch = window.fetch.bind(window);
window.fetch = async (...args) => {
  const res = await plainFetch(...args);
  if (res.status === 401) location.reload();
  return res;
};

// EventSource does not tell a refused login from a lost connection.
function checkSession() {
  fetch("/api/auth").catch(() => {});
}

const THEMES = ["dark", "light", "system"];
const systemLight = window.matchMedia("(prefers-color-scheme: light)");

function applyTheme(choice) {
  const theme = choice === "system" ? (systemLight.matches ? "light" : "dark") : choice;
  const changed = document.documentElement.dataset.theme !== theme;
  document.documentElement.dataset.theme = theme;
  document.querySelectorAll("#theme-choice button").forEach((b) => {
    const on = b.dataset.themeChoice === choice;
    b.classList.toggle("active", on);
    b.setAttribute("aria-pressed", String(on));
  });
  if (changed && charts.cpu) rebuildCharts();
}
function initTheme() {
  const choose = (t) => { prefSet("theme", t); applyTheme(t); };
  applyTheme(prefGet("theme", "dark", THEMES));
  $("#theme-toggle").addEventListener("click", () =>
    choose(document.documentElement.dataset.theme === "dark" ? "light" : "dark"));
  document.querySelectorAll("#theme-choice button").forEach((b) =>
    b.addEventListener("click", () => choose(b.dataset.themeChoice)));
  systemLight.addEventListener("change", () => {
    if (prefGet("theme", "dark", THEMES) === "system") applyTheme("system");
  });
}

function cssVar(name) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

function applySnapshot(snap) {
  const ramTotalArrived = !(lastSnap && lastSnap.mem) && snap.mem && snap.mem.total_bytes;
  lastSnap = snap;
  if (ramTotalArrived && lastPoints && charts.ram) renderHistory();
  document.body.classList.remove("loading");
  renderHost(snap.host);
  renderCPUCard("", snap);
  renderPowerCard(snap.power_breakdown, "");
  renderMemCard("", snap);
  applyNetwork(snap.net || []);
  keepFocus($("#storage-table"), "data-device", () => renderStorage(snap.block_devices || [], snap.disks || []));
  renderGPUs(snap.gpus || []);
  renderCounter(snap.energy_counter);
  syncInactive();
  syncGPUSettings();
  renderHealth(snap.health);
  updateCPUTab(snap);
  updateProcTab(snap);
}

function renderPowerCard(pb, p) {
  const comps = (pb && pb.components) || [];
  if (!comps.length) {
    $(`#${p}power-total`).textContent = "n/a";
    $(`#${p}power-parts`).textContent = "";
    return;
  }
  $(`#${p}power-total`).textContent = pb.total_watts.toFixed(1);
  $(`#${p}power-parts`).innerHTML = powerPartsHTML(comps);
}

function setBar(el, pct) {
  if (el) el.style.width = Math.max(0, Math.min(100, pct || 0)).toFixed(0) + "%";
}

function setRow(rowSel, valSel, html) {
  const row = $(rowSel);
  if (!row) return;
  row.hidden = html == null;
  if (html != null) $(valSel).innerHTML = html;
}

function tempHTML(c) {
  return c == null ? null : `<span class="${tempClass(c)}">${c.toFixed(0)} °C</span>`;
}

function renderCPUCard(p, snap) {
  if (snap.cpu) {
    $(`#${p}cpu-pct`).textContent = snap.cpu.usage_percent.toFixed(0);
    setBar($(`#${p}cpu-bar`), snap.cpu.usage_percent);
  }
  setRow(`#${p}cpu-temp-row`, `#${p}cpu-temp`, tempHTML(snap.temps ? snap.temps.cpu_celsius : null));
}

function fmtUsedTotal(used, total) {
  const u = fmtBytesBin(used), t = fmtBytesBin(total);
  const [un, uu] = u.split(" "), [tn, tu] = t.split(" ");
  return uu === tu ? `${un} / ${tn} ${tu}` : `${u} / ${t}`;
}

function renderMemCard(p, snap) {
  const m = snap.mem;
  if (!m) return;
  $(`#${p}mem-pct`).textContent = m.used_percent.toFixed(0);
  $(`#${p}mem-used`).textContent = fmtUsedTotal(m.used_bytes, m.total_bytes);
  setBar($(`#${p}mem-bar`), m.used_percent);
  setRow(`#${p}mem-speed-row`, `#${p}mem-speed`, m.speed_mtps ? `${m.speed_mtps.toFixed(0)} MT/s` : null);
  setRow(`#${p}mem-temp-row`, `#${p}mem-temp`, tempHTML(m.temp_celsius));
}

function powerPartsHTML(comps) {
  const row = (cls, label, w) => `<div class="net-line power-row">` +
    `<span class="power-name pc-${cls}">${escapeHTML(label)}</span>` +
    `<span class="net-val">${escapeHTML(w.toFixed(1))} W</span></div>`;
  const gpus = comps.filter((c) => c.key.startsWith("gpu:"));
  const out = [];
  const cpu = comps.find((c) => c.key === "cpu");
  if (cpu) out.push(row("cpu", "CPU", cpu.watts));
  if (gpus.length) {
    const w = gpus.reduce((a, c) => a + c.watts, 0);
    out.push(row("gpu", gpus.length > 1 ? "GPU ×" + gpus.length : "GPU", w));
  }
  const disks = comps.find((c) => c.key === "disks");
  if (disks) out.push(row("disks", "Disks", disks.watts));
  const other = comps.find((c) => c.key === "other");
  if (other && other.watts > 0) out.push(row("other", "Other", other.watts));
  return out.join("");
}

function updateProcTab(snap) {
  renderCPUCard("proc-", snap);
  renderPowerCard(snap.power_breakdown, "proc-");
  renderMemCard("proc-", snap);
  const net = netSum(snap.net || []);
  setNetCard("#proc-net-rx", "#proc-net-tx", "#proc-net-rx-bar", "#proc-net-tx-bar", net.rx, net.tx);
  renderGPUsInto(snap.gpus || [], "#proc-gpu-section", "#proc-gpu-cards");
}

function memExtraHTML(mem) {
  if (!mem) return "";
  let s = "";
  if (mem.speed_mtps) s += ` · ${mem.speed_mtps.toFixed(0)} MT/s`;
  if (mem.temp_celsius != null) {
    s += ` · <span class="${tempClass(mem.temp_celsius)}">${mem.temp_celsius.toFixed(0)} °C</span>`;
  }
  return s;
}

function setTempEl(el, c) {
  if (!el) return;
  if (c == null) { el.textContent = "—"; el.className = ""; return; }
  el.textContent = c.toFixed(0);
  el.className = tempClass(c);
}

let coresStream = null;
const ramBuf = [];
const RAM_BUF_MAX = 600;
let lastSnap = null;

const TABS = ["cpu", "processes", "vms", "energy", "health", "settings"];
let vmTabOn = false;

function currentTab() {
  const h = location.hash.slice(1).split("/")[0];
  return TABS.includes(h) && (h !== "vms" || vmTabOn) ? h : "overview";
}

function setVMTab(on) {
  vmTabOn = !!on;
  $('.tabs .tab[data-tab="vms"]').hidden = !vmTabOn;
  if (!vmTabOn && vmsStop) applyTab(currentTab());
}

function tempClass(c) {
  if (c == null) return "";
  if (c > 80) return "temp-hot";
  if (c >= 60) return "temp-warn";
  return "temp-ok";
}

function diskTempClass(c, d) {
  if (c == null) return "";
  let warn = 55, hot = 65;
  if (/^\/dev\/nvme/.test((d && d.device) || "")) { warn = 60; hot = 75; }
  else if (d && d.kind === "hdd") { warn = 45; hot = 52; }
  if (c > hot) return "temp-hot";
  if (c >= warn) return "temp-warn";
  return "temp-ok";
}

function usageClass(pct) {
  if (pct > 90) return "u-hot";
  if (pct >= 60) return "u-warn";
  return "u-ok";
}

function coreTile(c, showTemp) {
  if (c.loading) {
    return `<div class="core-tile loading"><span class="core-num">${c.index}</span>` +
      `<div class="core-load"><span class="dm-wait"></span></div></div>`;
  }
  const t = (c.type === "P" || c.type === "E") ? c.type : "";
  const fillCls = t === "E" ? "e" : "p";
  const load = c.load_percent || 0;
  const freq = c.freq_mhz ? (c.freq_mhz / 1000).toFixed(1) + " GHz" : "—";
  let temp = "—", tcls = "core-temp";
  if (c.temp_celsius != null) {
    const approx = c.temp_approx ? "~" : "";
    temp = `${approx}${c.temp_celsius.toFixed(0)}°`;
    tcls = `core-temp ${tempClass(c.temp_celsius)}${c.temp_approx ? " approx" : ""}`;
  }
  return `<div class="core-tile">` +
    `<div class="core-fill ${fillCls}" style="height:${load}%"></div>` +
    `<span class="core-num">${c.index}</span>` +
    `<div class="core-load">${load.toFixed(0)}%</div>` +
    `<div class="core-meta"><span class="freq">${freq}</span>${showTemp ? `<span class="${tcls}">${temp}</span>` : ""}</div>` +
    `</div>`;
}

function renderCoreSlots(types) {
  renderCores((types || []).map((type, index) => ({ index, type, loading: true })));
}

function renderCores(cores) {
  const wrap = $("#cores-groups");
  if (!wrap) return;
  if (!cores || !cores.length) { wrap.innerHTML = ""; return; }
  const hybrid = cores.some((c) => c.type === "P" || c.type === "E");
  const anyTemp = cores.some((c) => c.temp_celsius != null);
  const tile = (c) => coreTile(c, anyTemp);
  let html = "";
  if (hybrid) {
    const p = cores.filter((c) => c.type === "P");
    const e = cores.filter((c) => c.type === "E");
    if (p.length) html += `<div class="grp-label p">PERFORMANCE · ${p.length} cores</div>` +
      `<div class="core-grid">${p.map(tile).join("")}</div>`;
    if (e.length) html += `<div class="grp-label e">EFFICIENT · ${e.length} cores</div>` +
      `<div class="core-grid">${e.map(tile).join("")}</div>`;
  } else {
    html = `<div class="core-grid">${cores.map(tile).join("")}</div>`;
  }
  wrap.innerHTML = html;

  let maxF = 0;
  cores.forEach((c) => { if (c.freq_mhz > maxF) maxF = c.freq_mhz; });
  $("#cpu2-freq").textContent = maxF ? (maxF / 1000).toFixed(1) : "—";
}

function updateCPUTab(snap) {
  if (snap.cpu) $("#cpu2-load").textContent = snap.cpu.usage_percent.toFixed(0);
  setTempEl($("#cpu2-temp"), snap.temps ? snap.temps.cpu_celsius : null);
  $("#cpu2-watts").textContent = snap.power ? snap.power.cpu_watts.toFixed(1) : "n/a";

  renderGPUsInto(snap.gpus || [], "#cpu-gpu-section", "#cpu-gpu-cards");

  if (snap.mem) {
    $("#ram2-pct").textContent = snap.mem.used_percent.toFixed(0);
    $("#ram2-used").textContent = fmtBytesBin(snap.mem.used_bytes);
    $("#ram2-total").textContent = fmtBytesBin(snap.mem.total_bytes);
    $("#ram2-speed").innerHTML = memExtraHTML(snap.mem);
    ramBuf.push(snap.mem.used_percent);
    if (ramBuf.length > RAM_BUF_MAX) ramBuf.shift();
    if (currentTab() === "cpu") drawRamSpark();
  }
}

function drawRamSpark() {
  const c = $("#spark-ram2");
  if (!c) return;
  const ctx = c.getContext("2d");
  const w = c.width, h = c.height;
  ctx.clearRect(0, 0, w, h);
  if (ramBuf.length < 2) return;
  ctx.beginPath();
  ramBuf.forEach((v, i) => {
    const x = (i / (RAM_BUF_MAX - 1)) * w;
    const y = h - (v / 100) * (h - 6) - 3;
    i === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y);
  });
  ctx.strokeStyle = cssVar("--green") || "#5cd6a0";
  ctx.lineWidth = 1.5;
  ctx.stroke();
}

let detailAliveAt = 0;

function openCoresStream() {
  if (coresStream || currentTab() !== "cpu") return;
  coresStream = new EventSource("/api/stream/cpu");
  detailAliveAt = Date.now();
  coresStream.onmessage = (e) => {
    detailAliveAt = Date.now();
    try { renderCores(JSON.parse(e.data)); } catch (_) {}
  };
  coresStream.onerror = () => {
    if (coresStream) { coresStream.close(); coresStream = null; }
    // Checked when the timer fires: the tab may have changed, and opening the stream wakes the collector.
    setTimeout(() => { if (currentTab() === "cpu") openCoresStream(); }, 3000);
  };
}

function closeCoresStream() {
  if (coresStream) { coresStream.close(); coresStream = null; }
}

let procStream = null;
let procLoading = false;

function openProcStream(keep) {
  if (procStream || currentTab() !== "processes") return;
  if (!keep) {
    procLoading = true;
    lastProcs = [];
    renderProcesses(null);
  }
  procStream = new EventSource("/api/stream/processes");
  detailAliveAt = Date.now();
  procStream.onmessage = (e) => {
    detailAliveAt = Date.now();
    let list;
    try { list = JSON.parse(e.data); } catch (_) { return; }
    procLoading = false;
    keepFocus($("#proc-table"), "data-pid", () => renderProcesses(list || []));
  };
  procStream.onerror = () => {
    if (procStream) { procStream.close(); procStream = null; }
    setTimeout(() => { if (currentTab() === "processes") openProcStream(!procLoading); }, 3000);
  };
}

function closeProcStream() {
  if (procStream) { procStream.close(); procStream = null; }
}

function procLabel(name, cmdline) {
  if (!cmdline) return "";
  const args = cmdline.split(/\s+/).filter(Boolean);
  const base = (p) => (p || "").split("/").pop();

  if (/qemu-system/.test(name)) {
    const m = /(?:^|\s)--?name\s+(?:guest=)?((?:[^,]|,,)*?)(?=,(?!,)|\s+-|$)/.exec(cmdline);
    return m ? m[1].replace(/,,/g, ",") : "";
  }
  if (/^(python[0-9.]*|node|ruby|perl|bash|sh)$/.test(name)) {
    const script = args.slice(1).find((a) => !a.startsWith("-"));
    return script ? base(script) : "";
  }
  if (/^(docker|containerd-shim.*)$/.test(name)) {
    const arg = args.slice(1).find((a) => !a.startsWith("-"));
    return arg ? base(arg) : "";
  }
  const arg = args.slice(1).find((a) => !a.startsWith("-"));
  if (arg && base(arg) !== name) return base(arg);
  return "";
}

let lastProcs = [];
let procSort = { key: "cpu", dir: "desc" };
let procQuery = "";

function sortProcs(list) {
  const { key, dir } = procSort;
  const mul = dir === "asc" ? 1 : -1;
  const val = (p) => key === "name" ? (p.name || "").toLowerCase()
    : key === "ram" ? (p.mem_bytes || 0)
    : key === "read" ? (p.read_bps || 0)
    : key === "write" ? (p.write_bps || 0)
    : (p.cpu_percent || 0);
  return [...list].sort((a, b) => {
    const x = val(a), y = val(b);
    if (x < y) return -1 * mul;
    if (x > y) return 1 * mul;
    return a.pid - b.pid;
  });
}

function coreLabel(cpu, type) {
  if (cpu == null || cpu < 0) return "";
  return `core ${cpu}` + (type === "P" ? " · Performance" : type === "E" ? " · Efficient" : "");
}

function procCoreLabel(p) {
  const s = coreLabel(p.last_cpu, p.core_type);
  return s && p.threads > 1 ? `main thread on ${s}` : s;
}

function procChildrenLabel(p) {
  const ch = p.children_cpu_percent || 0;
  if (ch < 0.5) return "";
  const own = Math.max(0, (p.cpu_percent || 0) - ch);
  return `own ${own.toFixed(0)}% + exited children ${ch.toFixed(0)}%`;
}

function procAffinity(aff) {
  if (!aff) return "—";
  if (aff === "all") return `<span class="proc-aff-all">all</span>`;
  return escapeHTML(aff);
}

function procCores(p) {
  const vm = p.vm_cores;
  if (!vm) return procAffinity(p.cpu_affinity);
  return procAffinity(vm.vcpu) + (vm.other ? ` <span class="proc-aff-all">+${escapeHTML(vm.other)}</span>` : "");
}

function procCoresTip(p) {
  const vm = p.vm_cores;
  if (!vm) return "";
  return [`vCPU: ${vm.vcpu}${vm.one_to_one ? " (one core each)" : ""}`,
    vm.emulator && `Emulator: ${vm.emulator}`, vm.iothread && `I/O threads: ${vm.iothread}`].filter(Boolean).join("\n");
}

function procIO(bps) {
  if (bps == null) return `<span class="proc-io-zero">—</span>`;
  if (bps < 1) return `<span class="proc-io-zero">0</span>`;
  return fmtRate(bps);
}

function procMatches(p, q) {
  if (!q) return true;
  q = q.toLowerCase();
  return (p.name || "").toLowerCase().includes(q) ||
    (p.cmdline || "").toLowerCase().includes(q) ||
    String(p.pid).includes(q);
}

function renderProcesses(list) {
  if (list) lastProcs = list;
  const tb = document.querySelector("#proc-table tbody");
  if (!tb) return;
  const total = (lastSnap && lastSnap.mem && lastSnap.mem.total_bytes) || 0;
  tb.innerHTML = "";
  updateSortIndicators();
  if (procLoading) {
    tb.innerHTML = `<tr class="proc-state"><td colspan="7"><span class="spinner"></span>Collecting process data…</td></tr>`;
    return;
  }
  const set = procSort.key === "name" ? "cpu" : procSort.key;
  const visible = sortProcs(lastProcs)
    .filter((p) => !p.top || p.top.includes(set))
    .filter((p) => procMatches(p, procQuery));
  if (!visible.length) {
    const msg = procQuery ? "Nothing found" : "No process data";
    tb.innerHTML = `<tr class="proc-state"><td colspan="7">${msg}</td></tr>`;
    return;
  }
  const maxCpu = visible.reduce((m, p) => Math.max(m, p.cpu_percent || 0), 1);
  visible.forEach((p) => {
    const desc = procLabel(p.name, p.cmdline);
    const nameCell = `<span class="proc-name">${escapeHTML(p.name || "?")}</span>` +
      (desc ? `<span class="proc-desc">· ${escapeHTML(desc)}</span>` : "");
    const ram = total
      ? `${fmtBytes(p.mem_bytes)} (${(p.mem_bytes / total * 100).toFixed(0)}%)`
      : fmtBytes(p.mem_bytes);
    const cpuTip = [procCoreLabel(p), procChildrenLabel(p)].filter(Boolean).join("\n");
    const coresTip = procCoresTip(p);
    const cpuW = Math.min(100, (p.cpu_percent / maxCpu) * 100).toFixed(0);
    const cpuCell = `<div class="cpu-cell"><span>${p.cpu_percent.toFixed(0)}%</span>` +
      `<span class="cpu-bar"><i style="width:${cpuW}%"></i></span></div>`;
    const tr = document.createElement("tr");
    tr.className = "clickable";
    tr.dataset.pid = p.pid;
    tr.tabIndex = 0;
    tr.title = "Click for details";
    tr.innerHTML =
      `<td>${nameCell}</td>` +
      `<td${cpuTip ? ` title="${escapeHTML(cpuTip)}"` : ""}>${cpuCell}</td>` +
      `<td>${ram}</td>` +
      `<td class="proc-io">${procIO(p.read_bps)}</td>` +
      `<td class="proc-io">${procIO(p.write_bps)}</td>` +
      `<td class="proc-cores"${coresTip ? ` title="${escapeHTML(coresTip)}"` : ""}>${procCores(p)}</td>` +
      `<td>${p.pid}</td>`;
    tb.appendChild(tr);
  });
}

const POLL_TIMEOUT_MS = 15000;

function livePoll(url, pauseMs, on) {
  let stopped = false;
  let request = null;
  let hidden = false;
  const abortHidden = () => { if (document.hidden && request) { hidden = true; request.abort(); } };
  function stop() {
    stopped = true;
    document.removeEventListener("visibilitychange", abortHidden);
    if (request) request.abort();
  }
  document.addEventListener("visibilitychange", abortHidden);
  (async () => {
    for (; !stopped; await new Promise((r) => setTimeout(r, pauseMs))) {
      if (document.hidden) continue;
      const current = request = new AbortController();
      const timeout = setTimeout(() => current.abort(), POLL_TIMEOUT_MS);
      hidden = false;
      let status = 0, data = null;
      try {
        const res = await fetch(url, { signal: current.signal });
        status = res.status;
        if (res.ok) data = await res.json();
      } catch (_) { data = null; }
      clearTimeout(timeout);
      request = null;
      if (stopped) return;
      if (hidden) continue;
      if (status === 404) { stop(); on.gone(); return; }
      try {
        if (data) on.data(data);
        else on.fail();
      } catch (e) {
        console.error(e);
        on.fail();
      }
    }
  })();
  return stop;
}

const NOT_UPDATING = "Not updating: the last reading failed, trying again…";

const VMS_PAUSE_MS = 2000;
let vmsStop = null;
let vmsReport = null;
let vmsMapKey = "";

function stopVMs() {
  if (vmsStop) vmsStop();
  vmsStop = null;
}

function openVMs() {
  if (vmsStop) return;
  vmsReport = null;
  vmsMapKey = "";
  $("#vms-body").innerHTML = "";
  setVMsStatus(`<span class="spinner"></span>Reading virtual machines…`);
  vmsStop = livePoll("/api/vms", VMS_PAUSE_MS, {
    data: renderVMs,
    fail: () => setVMsStatus(vmsReport ? NOT_UPDATING : "No VM data, trying again…"),
    gone: () => setVMTab(false),
  });
}

function setVMsStatus(html) {
  $("#vms-status").innerHTML = html;
  $("#vms-status").hidden = !html;
  $("#vms-body").classList.toggle("stale", !!html);
}

function fmtCores(cores) {
  const out = [];
  cores.forEach((c) => {
    const last = out[out.length - 1];
    if (last && last[1] === c - 1) last[1] = c;
    else out.push([c, c]);
  });
  return out.map(([a, b]) => (a === b ? String(a) : `${a}-${b}`)).join(", ");
}

function renderVMs(r) {
  const key = JSON.stringify([r.cores, r.vms.map((vm) => [vm.pid, vm.name, vm.vcpus, vm.cells])]);
  if (key !== vmsMapKey) {
    $("#vms-body").innerHTML = r.vms.length ? vmMapHTML(r) : `<p class="hint">No running QEMU/KVM virtual machines</p>`;
    vmsMapKey = key;
  }
  const rows = new Map([...document.querySelectorAll("#vms-body tr[data-pid]")].map((tr) => [Number(tr.dataset.pid), tr]));
  r.vms.forEach((vm) => {
    const row = rows.get(vm.pid);
    row.querySelector(".vm-cpu").textContent = vm.cpu_percent == null ? "—" : `${vm.cpu_percent.toFixed(0)}%`;
    const w = vm.wait_percent;
    const wait = row.querySelector(".vm-wait");
    wait.textContent = w == null ? "—" : `${w.toFixed(1)}%`;
    wait.className = "vm-num vm-wait" + (w >= 10 ? " temp-hot" : w >= 3 ? " temp-warn" : "");
    wait.title = w == null ? "No waiting time for this VM" : `Longest wait: vCPU ${vm.wait_vcpu}`;
  });
  vmsReport = r;
  setVMsStatus("");
}

const CORE_TYPES = { P: "Performance", E: "Efficient" };

function vmCellUse(c) {
  return c.vcpus.length ? `vCPU ${fmtCores(c.vcpus)}` : c.role === "iothread" ? "disk I/O threads" : "emulator threads";
}

function vmCoreTip(r, id) {
  const core = r.cores.find((c) => c.id === id);
  const lines = [`Core ${id}${core && CORE_TYPES[core.type] ? " · " + CORE_TYPES[core.type] : ""}`];
  r.vms.forEach((vm) => {
    const c = vm.cells.find((x) => x.core === id);
    if (c) lines.push(`${vm.name}: ${vmCellUse(c)}`);
  });
  return lines.join("\n");
}

function vmMapHTML(r) {
  const groups = [];
  r.cores.forEach(({ type }) => {
    const g = groups[groups.length - 1];
    if (g && g.type === type) g.n++;
    else groups.push({ type, n: 1 });
  });
  const split = r.cores.map((c, i) => (i === 0 || c.type !== r.cores[i - 1].type ? " vm-split" : ""));
  const users = new Map();
  r.vms.forEach((vm) => vm.cells.forEach((c) => users.set(c.core, (users.get(c.core) || 0) + 1)));

  const cell = (c, i) => {
    if (!c) return `<td class="${split[i].trim()}"></td>`;
    const others = users.get(c.core) - 1;
    const label = `Core ${c.core}: ${vmCellUse(c)}${others ? `, other VMs here: ${others}` : ""}`;
    return `<td class="${split[i].trim()}"><div class="vm-cell ${others ? "shared" : "only"}" data-core="${c.core}" role="img" aria-label="${label}">${c.vcpus.length ? "" : c.role === "iothread" ? "io" : "e"}</div></td>`;
  };
  const row = (vm) => {
    const at = new Map(vm.cells.map((c) => [c.core, c]));
    return `<tr data-pid="${vm.pid}"><td class="vm-name" title="${escapeHTML(vm.name)}">${escapeHTML(vm.name)}` +
      `<div class="hint">${vm.vcpus ? `${vm.vcpus} vCPU` : `PID ${vm.pid}`}</div></td>` +
      (vm.cells.length ? r.cores.map(({ id }, i) => cell(at.get(id), i)).join("")
        : `<td class="vm-any vm-split" colspan="${r.cores.length}">Not pinned: may run on any core</td>`) +
      `<td class="vm-num vm-cpu"></td><td class="vm-num vm-wait"></td></tr>`;
  };

  const head = (groups.some((g) => CORE_TYPES[g.type])
    ? `<tr><th class="vm-name"></th>${groups.map((g) => `<th colspan="${g.n}" class="vm-split"><div class="grp-label ${g.type.toLowerCase()}">${CORE_TYPES[g.type] || "Other"}</div></th>`).join("")}<th></th><th></th></tr>` : "") +
    `<tr><th class="vm-name">VM</th>${r.cores.map(({ id }, i) => `<th class="vm-core${split[i]}">${id}</th>`).join("")}` +
    `<th class="vm-num" title="Load of all threads of the VM; 100% is one core">CPU</th>` +
    `<th class="vm-num" title="Share of time a vCPU had work to do but its core was busy; the worst vCPU is shown">Wait</th></tr>`;

  const cells = r.vms.flatMap((vm) => vm.cells);
  const legend = [
    ["only", "", "One VM is pinned to this core", (c) => users.get(c.core) === 1],
    ["shared", "", "Several VMs are pinned to this core", (c) => users.get(c.core) > 1],
    ["key", "e", "Emulator threads only, no vCPU", (c) => c.role === "emulator"],
    ["key", "io", "Disk I/O threads, no vCPU", (c) => c.role === "iothread"],
  ].filter(([, , , has]) => cells.some(has))
    .map(([cls, text, label]) => `<span><i class="vm-cell ${cls}">${text}</i>${label}</span>`).join("");
  return `<div class="table-scroll table-card"><table class="vm-map"><thead>${head}</thead><tbody>${r.vms.map(row).join("")}</tbody></table></div>` +
    `<div class="vm-legend">${legend}</div>` +
    `<p class="vm-notes"><strong>Wait</strong> is the share of time a VM had work to do but its core was busy with something else. Near 0% means nothing slows the VM down, even on shared cores.</p>`;
}

function initVMs() {
  $("#vms-body").addEventListener("mouseover", (e) => {
    const cell = e.target.closest(".vm-cell[data-core]");
    if (cell && vmsReport) cell.title = vmCoreTip(vmsReport, Number(cell.dataset.core));
  });
}

function procModalRow(label, value) {
  if (value == null || value === "") return "";
  return `<div class="dm-row"><span class="dm-k">${label}</span><span class="dm-v">${value}</span></div>`;
}

function renderProcDetail(p) {
  const total = (lastSnap && lastSnap.mem && lastSnap.mem.total_bytes) || 0;
  const ram = total
    ? `${fmtBytes(p.mem_bytes)} (${(p.mem_bytes / total * 100).toFixed(0)}%)`
    : fmtBytes(p.mem_bytes);
  const desc = procLabel(p.name, p.cmdline);
  let html = `<div class="dm-head">` +
    `<div class="dm-title">${escapeHTML(p.name || "?")}</div>` +
    (desc ? `<div class="dm-sub">${escapeHTML(desc)}</div>` : "") +
    `</div><div class="dm-grid">`;
  html += procModalRow("PID", p.pid);
  html += procModalRow("User", escapeHTML(p.user || ""));
  const children = procChildrenLabel(p);
  html += procModalRow("CPU", `${p.cpu_percent.toFixed(1)}%` + (children ? ` (${escapeHTML(children)})` : ""));
  html += procModalRow("RAM", ram);
  if (p.read_bps != null) html += procModalRow("Disk read", fmtRate(p.read_bps));
  if (p.write_bps != null) html += procModalRow("Disk write", fmtRate(p.write_bps));
  const vm = p.vm_cores;
  if (vm) {
    html += procModalRow("vCPU cores", procAffinity(vm.vcpu) + (vm.one_to_one ? " (one core each)" : ""));
    html += procModalRow("Emulator cores", vm.emulator && procAffinity(vm.emulator));
    html += procModalRow("I/O thread cores", vm.iothread && procAffinity(vm.iothread));
  } else {
    html += procModalRow("Allowed cores", p.cpu_affinity ? procAffinity(p.cpu_affinity) : "");
  }
  html += `</div><div id="proc-threads">${renderThreads(null, p.threads)}</div>`;
  if (p.cmdline) {
    html += `<div class="dm-cmd-label">Command</div>` +
      `<div class="dm-cmd">${escapeHTML(p.cmdline)}</div>`;
  }
  return html;
}

const THREADS_TOP = 8;
const THREADS_PAUSE_MS = 1000;
let threadsStop = null;

function renderThreads(d, count) {
  const row = (name, core, cpu) => `<div class="thr-row"><span class="thr-name">${name}</span>` +
    `<span class="thr-core">${core}</span><span class="thr-cpu">${cpu}</span></div>`;
  const total = d ? d.total : count || 1;
  const shown = d ? d.threads.length : Math.min(THREADS_TOP, total);
  const rows = d
    ? d.threads.map((t) => row(escapeHTML(t.name), coreLabel(t.last_cpu, t.core_type), `${t.cpu_percent.toFixed(0)}%`))
    : Array.from({ length: shown }, () => row(`<span class="dm-wait"></span>`, "", ""));
  return `<div class="dm-cmd-label">${total > shown ? `Busiest threads (${shown} of ${total})` : "Threads"}</div>` + rows.join("");
}

function stopThreads() {
  if (threadsStop) threadsStop();
  threadsStop = null;
}

function openThreads(p) {
  stopThreads();
  let last = "";
  const show = (html, note) => {
    $("#proc-threads").innerHTML = html + (note ? `<div class="dm-note" role="status">${note}</div>` : "");
  };
  threadsStop = livePoll(`/api/process/threads?pid=${p.pid}&start=${p.start || 0}`, THREADS_PAUSE_MS, {
    data: (d) => { last = renderThreads(d); show(last); },
    fail: () => show(last, last ? NOT_UPDATING : "No thread data"),
    gone: () => { threadsStop = null; show("", last ? "The process has exited" : "No thread data"); },
  });
}

function openProcModal(pid) {
  const p = lastProcs.find((x) => String(x.pid) === String(pid));
  if (!p) return;
  $("#proc-modal-body").innerHTML = renderProcDetail(p);
  showModal("#proc-modal");
  openThreads(p);
}

function closeProcModal() {
  stopThreads();
  hideModal("#proc-modal");
}

function initProcModal() {
  $("#proc-table").addEventListener("click", (e) => {
    const tr = e.target.closest("tr.clickable");
    if (tr && tr.dataset.pid) openProcModal(tr.dataset.pid);
  });
  $("#proc-modal-close").addEventListener("click", closeProcModal);
  $("#proc-modal").addEventListener("click", (e) => {
    if (e.target.id === "proc-modal") closeProcModal();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") closeProcModal();
  });
}

function initProcSearch() {
  const inp = $("#proc-search");
  if (!inp) return;
  inp.addEventListener("input", () => {
    procQuery = inp.value.trim();
    renderProcesses(null);
  });
}

function updateSortIndicators() {
  document.querySelectorAll("#proc-table th.sortable").forEach((th) => {
    const active = th.dataset.sort === procSort.key;
    th.classList.toggle("sort-active", active);
    th.setAttribute("aria-sort", !active ? "none" : procSort.dir === "asc" ? "ascending" : "descending");
    th.dataset.arrow = active ? (procSort.dir === "asc" ? "▲" : "▼") : "";
  });
}

function initProcSort() {
  document.querySelectorAll("#proc-table th.sortable").forEach((th) => {
    th.addEventListener("click", () => {
      const key = th.dataset.sort;
      if (procSort.key === key) {
        procSort.dir = procSort.dir === "asc" ? "desc" : "asc";
      } else {
        procSort = { key, dir: key === "name" ? "asc" : "desc" };
      }
      renderProcesses(null);
    });
  });
}

function escapeHTML(s) {
  return String(s).replace(/[&<>"']/g, (c) =>
    ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

function applyTab(tab) {
  document.documentElement.dataset.tab = tab;
  document.querySelectorAll(".tabs .tab").forEach((b) => {
    const on = b.dataset.tab === tab;
    b.classList.toggle("active", on);
    b.setAttribute("aria-selected", on ? "true" : "false");
    b.tabIndex = on ? 0 : -1;
    if (on) b.scrollIntoView({ block: "nearest", inline: "nearest" });
  });

  syncDetailStreams();
  if (tab === "cpu" && !document.hidden) drawRamSpark();

  placePeriod(tab);
  if (tab === "overview" || tab === "energy") refreshHistoryIfStale();
  if (tab === "settings") openSettingsPanel();
}

function placePeriod(tab) {
  const slot = $(tab === "energy" ? "#energy-period" : "#history-period");
  const wrap = $(".ranges-wrap");
  if (wrap.parentElement === slot) return;
  slot.appendChild(wrap);
  showPeriodForm(false);
  syncRangeButtons();
}

function syncDetailStreams() {
  if (currentTab() === "cpu") openCoresStream();
  else closeCoresStream();
  if (currentTab() === "processes") openProcStream();
  else closeProcStream();
  if (currentTab() === "vms") openVMs();
  else stopVMs();
}

function resumeDetailStream() {
  if ((coresStream || procStream) && Date.now() - detailAliveAt < STREAM_STALE_MS) return;
  closeCoresStream();
  closeProcStream();
  openCoresStream();
  openProcStream(!procLoading);
}

function initTabs() {
  document.querySelectorAll(".tabs .tab").forEach((b) => {
    b.addEventListener("click", () => {
      location.hash = b.dataset.tab === "overview" ? "" : b.dataset.tab;
    });
  });
  window.addEventListener("hashchange", () => applyTab(currentTab()));
  applyTab(currentTab());
}

function fmtUptime(secs) {
  if (!secs || secs < 0) return "—";
  const d = Math.floor(secs / 86400);
  const h = Math.floor((secs % 86400) / 3600);
  const m = Math.floor((secs % 3600) / 60);
  const parts = [];
  if (d) parts.push(d + "d");
  if (h || d) parts.push(h + "h");
  parts.push(m + "m");
  return parts.join(" ");
}

function renderHost(host) {
  const section = $("#server-section");
  if (!host) { section.style.display = "none"; return; }
  section.style.display = "";
  $("#host-os").textContent = host.os || "—";
  $("#host-kernel").textContent = host.kernel || "—";
  let cpu = host.cpu_model || "—";
  if (host.cpu_logical) cpu += ` · ${host.cpu_logical} threads`;
  $("#host-cpu").textContent = cpu;
  $("#host-uptime").textContent = fmtUptime(host.uptime_secs);
}

function renderGPUs(gpus) {
  renderGPUsInto(gpus, "#gpu-section", "#gpu-cards");
}

function gpuStatus(g) {
  const nv = g.vendor === "NVIDIA";
  const driver = { NVIDIA: "NVIDIA", AMD: "amdgpu", Intel: "i915 or xe" }[g.vendor];
  switch (g.status) {
    case "no_driver":
      return { badge: "No driver", text: "The card is detected, but no kernel driver is attached to it. " +
        (driver ? `Install the ${driver} driver` : "Install its driver") + " to see its metrics." };
    case "limited":
      return { badge: "Limited driver", text: `The ${g.driver} driver does not report load and memory.` +
        (nv ? " Install the NVIDIA driver to see all metrics." : "") };
    case "no_tool":
      return { badge: "No nvidia-smi", text: "The NVIDIA driver is attached, but nvidia-smi is missing or does not respond. " +
        "Install it or check the driver." };
  }
  return null;
}

function renderGPUsInto(gpus, sectionSel, cardsSel) {
  const section = $(sectionSel);
  const wrap = $(cardsSel);
  if (!section || !wrap) return;
  gpus = gpus.filter((g) => !g.hidden);
  if (!gpus.length) { section.style.display = "none"; return; }
  section.style.display = "";
  while (wrap.children.length > gpus.length) wrap.lastElementChild.remove();
  gpus.forEach((g, i) => {
    const stat = (k, v, barPct, color, wide) =>
      `<div class="gpu-stat${wide ? " wide" : ""}"><div class="k">${k}</div><div class="v">${v}</div>` +
      (color ? `<div class="gpu-bar"><i style="width:${(barPct || 0).toFixed(0)}%;background:${color}"></i></div>` : "") +
      `</div>`;
    const utilN = g.util_percent;
    const util = utilN != null ? utilN.toFixed(0) + "%" : "—";
    let temp = "—";
    if (g.temp_celsius != null) {
      temp = `<span class="${tempClass(g.temp_celsius)}">${g.temp_celsius.toFixed(0)} °C</span>`;
      const extra = [["hot spot", g.hotspot_celsius], ["mem", g.mem_temp_celsius]].filter(([, v]) => v != null)
        .map(([k, v]) => `${k} <span class="${tempClass(v - 15)}">${v.toFixed(0)}°</span>`);
      if (extra.length) temp += `<div class="gpu-temps">${extra.join(" · ")}</div>`;
    }
    const tempLabel = g.temp_from_cpu ? "Package temp" : "Temperature";
    let mem = "—", memPct = null;
    if (g.mem_used_bytes != null && g.mem_total_bytes) {
      mem = fmtBytesBin(g.mem_used_bytes) + " / " + fmtBytesBin(g.mem_total_bytes);
      memPct = g.mem_used_bytes / g.mem_total_bytes * 100;
    } else if (g.mem_used_bytes != null) {
      mem = fmtBytesBin(g.mem_used_bytes);
    }
    let headline, stats;
    if (g.integrated) {
      headline = utilN != null ? `${utilN.toFixed(0)}<span class="unit">%</span>` : "—";
      let clock = "—";
      if (g.clock_mhz != null) clock = g.clock_mhz >= 1 ? g.clock_mhz.toFixed(0) + " MHz" : "idle";
      stats = stat(tempLabel, temp) + stat("Clock", clock) + stat("Memory", mem, memPct, "var(--green)", true);
    } else {
      headline = g.watts != null ? `${g.watts.toFixed(0)}<span class="unit">W</span>` : "—";
      let fan = "—";
      if (g.fan_percent != null) fan = g.fan_percent.toFixed(0) + "%";
      else if (g.fan_rpm != null) fan = g.fan_rpm.toFixed(0) + " RPM";
      stats = stat(tempLabel, temp) + stat("Fan", fan) +
        stat("Load", util + (g.clock_mhz >= 1 ? ` · ${g.clock_mhz.toFixed(0)} MHz` : ""), utilN, "var(--accent)") + stat("Memory", mem, memPct, "var(--green)");
    }
    const st = gpuStatus(g);
    if (st) {
      const partial = g.watts != null || g.temp_celsius != null || g.fan_rpm != null;
      stats = (partial ? stats : "") + `<div class="gpu-note">${escapeHTML(st.text)}</div>`;
    }
    const badge = st ? `<span class="gpu-badge">${escapeHTML(st.badge)}</span>` : "";
    const src = g.source ? `<span class="gpu-src">${escapeHTML(g.source)}</span>` : "";
    const card = wrap.children[i] || wrap.appendChild(document.createElement("div"));
    card.className = st ? "gpu-card gpu-problem" : "gpu-card";
    const html =
      `<div class="gpu-top"><span class="gpu-vendor">${escapeHTML(g.vendor || "GPU")}</span>${badge}${src}</div>` +
      `<div class="gpu-watts">${headline}</div>` +
      `<div class="gpu-name">${escapeHTML(g.alias || g.name || "")}</div>` +
      `<div class="gpu-stats">${stats}</div>`;
    if (card.gpuHTML !== html) card.innerHTML = card.gpuHTML = html;
  });
}

// Bridges and veth carry the same packets as the physical interface, so only physical ones are summed.
function netSum(ifaces) {
  const anyPhysical = ifaces.some((n) => n.physical);
  let rx = 0, tx = 0;
  ifaces.forEach((n) => {
    if (!anyPhysical || n.physical) {
      rx += n.rx_bytes_per_sec;
      tx += n.tx_bytes_per_sec;
    }
  });
  return { rx, tx };
}

let netPeak = 1;
function applyNetwork(ifaces) {
  const { rx, tx } = netSum(ifaces);
  // Decays once per snapshot: setNetCard runs twice.
  netPeak = Math.max(netPeak * 0.92, rx, tx, 1);
  setNetCard("#net-rx", "#net-tx", "#net-rx-bar", "#net-tx-bar", rx, tx);
}
function setNetCard(rxSel, txSel, rxBarSel, txBarSel, rx, tx) {
  const rxEl = $(rxSel), txEl = $(txSel);
  if (rxEl) rxEl.textContent = fmtRate(rx);
  if (txEl) txEl.textContent = fmtRate(tx);
  const rxBar = $(rxBarSel), txBar = $(txBarSel);
  if (rxBar) rxBar.style.width = Math.min(100, rx / netPeak * 100).toFixed(0) + "%";
  if (txBar) txBar.style.width = Math.min(100, tx / netPeak * 100).toFixed(0) + "%";
}

function renderStorage(devs, filesystems) {
  const tb = $("#storage-table tbody");
  tb.innerHTML = "";
  const usedFs = new Set();

  devs.forEach((d) => {
    const vols = volumesOnDevice(filesystems, d.device);
    if (vols.length > 1 && d.size_bytes) {
      const used = vols.reduce((sum, f) => sum + f.used_bytes, 0);
      vols.forEach((f) => usedFs.add(f.device));
      addStorageRow(tb, d, {
        used_bytes: used, total_bytes: d.size_bytes, used_percent: used / d.size_bytes * 100,
        mount: vols.map((f) => `${volumeLabel(f)}: ${fmtBytes(f.used_bytes)} / ${fmtBytes(f.total_bytes)}`).join("\n"),
      }, false);
    } else {
      addStorageRow(tb, d, fsForDevice(filesystems, d.device, usedFs), false);
    }
    (d.members || []).forEach((m) => addStorageRow(tb, m, null, true));
  });

  filesystems.forEach((f) => {
    if (usedFs.has(f.device)) return;
    addStorageRow(tb, { model: f.mount, device: f.device }, f, false);
  });
}

function volumesOnDevice(filesystems, device) {
  return filesystems.filter((f) =>
    fsBelongsTo(f.device, device) || (f.backing && fsBelongsTo("/dev/" + f.backing, device)));
}

function volumeLabel(f) {
  if (f.kind === "lvm-thin") return (f.volume || f.mount) + " (LVM thin, VM disks)";
  return f.volume && f.volume !== f.mount ? f.volume + " · " + f.mount : f.mount;
}

function fsForDevice(filesystems, device, usedFs) {
  let best = null;
  volumesOnDevice(filesystems, device).forEach((f) => {
    if (!best || f.total_bytes > best.total_bytes) best = f;
  });
  if (best) usedFs.add(best.device);
  return best;
}

function fsBelongsTo(fsDevice, device) {
  if (fsDevice === device) return true;
  if (!fsDevice.startsWith(device)) return false;
  const rest = fsDevice.slice(device.length);
  return /\d$/.test(device) ? /^p\d+$/.test(rest) : /^\d+$/.test(rest);
}

function healthDot(d) {
  if (!d.kind || !isSmartDevice(d)) return "";
  const [cls, text] = d.smart_ok === true ? ["ok", "SMART: OK"]
    : d.smart_ok === false ? ["fail", "SMART: FAILED"] : ["none", "No SMART data"];
  if (!d.external) return `<span class="health-dot ${cls}" title="${text}"></span>`;
  return `<span class="health-usb ${cls}" title="External drive · ${text}"><svg class="icon" aria-hidden="true"><use href="#i-usb"/></svg></span>`;
}

function fmtPowerOn(h) {
  if (h == null) return "—";
  const years = Math.floor(h / 8760);
  const months = Math.floor((h % 8760) / 730);
  const days = Math.floor((h % 730) / 24);
  let human;
  if (years) human = `${years}y ${months}mo`;
  else if (months) human = `${months}mo ${days}d`;
  else human = `${days}d`;
  return `${human} · ${h.toLocaleString("en-US")} h`;
}

function diskRow(label, value) {
  if (value == null || value === "") return "";
  return `<div class="dm-row"><span class="dm-k">${label}</span><span class="dm-v">${value}</span></div>`;
}

const DISK_ROWS = {
  nvme: ["Power-on", "Power cycles", "Data written", "Data read", "Life remaining", "Media errors", "Serial", "Firmware"],
  ssd: ["Power-on", "Power cycles", "Data written", "Life remaining", "Reallocated sectors", "CRC errors", "Serial", "Firmware"],
  none: ["Space used", "Mounted at", "Connection", "Read since connected", "Written since connected", "Written in total", "File system errors"],
  hdd: ["Power-on", "Power cycles", "Reallocated sectors", "Pending sectors", "Uncorrectable", "CRC errors", "Serial", "Firmware"],
};

function usbLink(mbps) {
  const gen = mbps >= 5000 ? "USB 3" : mbps >= 480 ? "USB 2.0" : "USB 1.1";
  return `${gen} · ${mbps >= 1000 ? mbps / 1000 + " Gb/s" : mbps + " Mb/s"}`;
}

function renderDiskDetail(d, opts = {}) {
  const kind = d.removable ? "FLASH" : (d.kind || "disk").toUpperCase();
  let health = "—";
  if (d.smart_ok === true) health = `<span class="temp-ok">PASSED</span>`;
  else if (d.smart_ok === false) health = `<span class="temp-hot">FAILED</span>`;
  const temp = d.temp_celsius != null
    ? `<span class="${diskTempClass(d.temp_celsius, d)}">${d.temp_celsius.toFixed(0)} °C</span>` : null;
  const life = d.life_percent != null
    ? `<span class="${d.life_percent > 50 ? "temp-ok" : d.life_percent > 20 ? "temp-warn" : "temp-hot"}">${d.life_percent}%</span>` : null;
  const cnt = (v) => v == null ? null : (v > 0 ? `<span class="temp-hot">${v}</span>` : `<span class="temp-ok">0</span>`);
  const wait = `<span class="dm-wait"></span>`;

  const bus = (d.bus && d.bus !== "nvme") ? " · " + d.bus.toUpperCase() : "";
  let html = `<div class="dm-head">` +
    `<div class="dm-title">${escapeHTML(d.model || d.device)}</div>` +
    `<div class="dm-sub">${escapeHTML(kind + bus)} · ${escapeHTML(d.device)}${d.capacity_bytes ? " · " + fmtBytes(d.capacity_bytes) : ""}</div>` +
    `</div>`;
  html += `<div class="dm-grid"${opts.loading ? ' aria-busy="true"' : ""}>`;
  const silent = opts.loading && d.smart_ok == null && !temp;
  if (!silent && !(opts.noSmart && d.smart_ok == null)) html += diskRow("Health", opts.loading && d.smart_ok == null ? wait : health);
  html += diskRow("Temperature", opts.loading && !temp && !silent ? wait : temp);
  if (opts.loading) {
    html += (silent ? DISK_ROWS.none : DISK_ROWS[d.kind] || DISK_ROWS.hdd).map((label) => diskRow(label, wait)).join("");
  } else {
    if (opts.noSmart && d.fs) {
      html += diskRow("Space used", `${fmtBytes(d.fs.used_bytes)} / ${fmtBytes(d.fs.total_bytes)} · ` +
        `<span class="${{ "u-hot": "temp-hot", "u-warn": "temp-warn" }[usageClass(d.fs.used_percent)] || "temp-ok"}">${d.fs.used_percent.toFixed(0)}%</span>`);
      html += diskRow("Mounted at", escapeHTML(d.fs.mount));
    }
    if (d.usb_speed_mbps) html += diskRow("Connection", usbLink(d.usb_speed_mbps));
    if (d.read_only) html += diskRow("Write protection", `<span class="temp-hot">Read-only</span>`);
    if (opts.noSmart) {
      if (d.session_read_bytes != null) html += diskRow("Read since connected", fmtBytes(d.session_read_bytes));
      if (d.session_written_bytes != null) html += diskRow("Written since connected", fmtBytes(d.session_written_bytes));
      if (d.fs_written_bytes != null) html += diskRow("Written in total", fmtBytes(d.fs_written_bytes));
      html += diskRow("File system errors", cnt(d.fs_errors));
    }
    if (d.power_on_hours != null) html += diskRow("Power-on", fmtPowerOn(d.power_on_hours));
    html += diskRow("Power cycles", d.power_cycles != null ? d.power_cycles.toLocaleString("en-US") : null);
    if (d.bytes_written != null) html += diskRow("Data written", fmtBytes(d.bytes_written));
    if (d.bytes_read != null) html += diskRow("Data read", fmtBytes(d.bytes_read));
    html += diskRow("Life remaining", life);
    html += diskRow("Reallocated sectors", cnt(d.reallocated_sectors));
    html += diskRow("Pending sectors", cnt(d.pending_sectors));
    html += diskRow("Uncorrectable", cnt(d.uncorrectable_err));
    html += diskRow("CRC errors", cnt(d.crc_errors));
    html += diskRow("Media errors", cnt(d.media_errors));
    if (d.serial) html += diskRow("Serial", escapeHTML(d.serial));
    if (d.firmware) html += diskRow("Firmware", escapeHTML(d.firmware));
  }
  html += `</div>`;
  if (opts.note) html += `<div class="dm-note" role="status">${escapeHTML(opts.note)}</div>`;
  return html;
}

const DISK_OPEN_WAIT_MS = 250;
const diskDetails = new Map();
let diskSeq = 0;

async function fetchDiskDetail(device) {
  try {
    const res = await fetch("/api/disk?device=" + encodeURIComponent(device));
    if (!res.ok) return { error: "No SMART data from this disk" };
    const detail = await res.json();
    if (detail.smart_ok == null && detail.power_on_hours == null) {
      return { info: detail, error: "This drive does not report SMART or temperature" };
    }
    diskDetails.set(device, detail);
    return { detail };
  } catch (_) { return { error: "SMART request failed" }; }
}

function present(o) {
  return Object.fromEntries(Object.entries(o || {}).filter(([k, v]) => v != null && v !== "" && !(k === "capacity_bytes" && !v)));
}

function knownDisk(device) {
  const d = ((lastSnap && lastSnap.block_devices) || []).flatMap((b) => [b, ...(b.members || [])])
    .find((x) => x.device === device) || {};
  const kind = /^\/dev\/nvme/.test(device) ? "nvme" : d.kind;
  return { device, model: d.model, kind, bus: d.bus, capacity_bytes: d.size_bytes,
    smart_ok: d.smart_ok, temp_celsius: d.temp_celsius, standby: d.standby,
    fs: fsForDevice((lastSnap && lastSnap.disks) || [], device, new Set()) };
}

function swapModalBody(body, html) {
  const modal = body.closest(".modal");
  const from = modal.offsetHeight;
  body.innerHTML = html;
  const to = modal.offsetHeight;
  if (from === to || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  modal.animate([{ height: from + "px", overflow: "hidden" }, { height: to + "px", overflow: "hidden" }],
    { duration: 160, easing: "ease-out" });
}

async function openDiskModal(device) {
  const seq = ++diskSeq;
  const body = $("#disk-modal-body");
  const cached = diskDetails.get(device);
  const req = fetchDiskDetail(device);
  const early = cached ? null
    : await Promise.race([req, new Promise((r) => setTimeout(r, DISK_OPEN_WAIT_MS, null))]);
  if (seq !== diskSeq) return;
  const known = knownDisk(device);
  const view = (r) => r.detail ? renderDiskDetail(r.detail)
    : renderDiskDetail(cached || { ...present(r.info), ...present(known) }, { noSmart: !cached, note: known.standby ? "The disk is asleep: SMART is not read, so as not to wake it" : r.error });
  body.innerHTML = early ? view(early)
    : cached ? renderDiskDetail(cached) : renderDiskDetail(known, { loading: true });
  showModal("#disk-modal");
  if (early) return;
  const late = await req;
  if (seq === diskSeq) swapModalBody(body, view(late));
}

function closeDiskModal() {
  diskSeq++;
  hideModal("#disk-modal");
}

function initDiskModal() {
  $("#storage-table").addEventListener("click", (e) => {
    const tr = e.target.closest("tr.clickable");
    if (tr && tr.dataset.device) openDiskModal(tr.dataset.device);
  });
  $("#disk-modal-close").addEventListener("click", closeDiskModal);
  $("#disk-modal").addEventListener("click", (e) => {
    if (e.target.id === "disk-modal") closeDiskModal();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") closeDiskModal();
  });
}

function storageChip(d) {
  if (d.kind === "raid") return ` <span class="disk-chip raid">RAID</span>`;
  if (d.kind === "zpool") return ` <span class="disk-chip zfs">ZFS</span>`;
  if (d.bus === "nvme") return ` <span class="disk-chip">NVMe</span>`;
  if (d.bus) return ` <span class="disk-chip">${escapeHTML(d.bus.toUpperCase())}</span>`;
  return "";
}

function addStorageRow(tb, d, fs, member) {
  const temp = d.temp_celsius != null
    ? `<span class="${diskTempClass(d.temp_celsius, d)}">${d.temp_celsius.toFixed(0)} °C</span>`
    : "—";
  let usageCell;
  if (fs) {
    const pct = fs.used_percent;
    const uc = usageClass(pct);
    usageCell =
      `<td class="${uc}">` +
      `<div class="usage-text">${fmtBytes(fs.used_bytes)} / ${fmtBytes(fs.total_bytes)} · ` +
      `<span class="usage-pct">${pct.toFixed(0)}%</span></div>` +
      `<div class="usage-bar"><span style="width:${Math.min(pct, 100).toFixed(0)}%"></span></div>` +
      `</td>`;
  } else if (d.size_bytes) {
    usageCell = `<td>${fmtBytes(d.size_bytes)}</td>`;
  } else {
    usageCell = `<td>—</td>`;
  }
  let name = d.model || d.name || d.device;
  if (!member && fs && fs.volume && d.kind === "raid") name = fs.volume + " · " + name;
  const mountHint = !member && fs && fs.mount ? ` title="${escapeHTML(fs.mount)}"` : "";
  const chip = member ? "" : storageChip(d);
  const tr = document.createElement("tr");
  if (member) tr.className = "member";
  const smartHint = isSmartDevice(d) ? `<span class="smart-hint">${d.smart_ok == null ? "Details" : "SMART"} ›</span>` : "";
  if (isSmartDevice(d)) {
    tr.classList.add("clickable");
    tr.dataset.device = d.device;
    tr.tabIndex = 0;
    tr.title = "Disk details";
  }
  tr.innerHTML =
    `<td${mountHint}>${healthDot(d)}${escapeHTML(name || "")}${chip}${smartHint}</td>` +
    `<td>${escapeHTML(d.device || "")}</td>` +
    usageCell +
    `<td>${temp}</td>`;
  tb.appendChild(tr);
}

function isSmartDevice(d) {
  if (d.kind === "raid" || d.kind === "zpool") return false;
  return /^\/dev\/[a-z0-9]+$/.test(d.device || "");
}

const OFFLINE_AFTER_MS = 8000;
const CONNECT_TIMEOUT_MS = 5000;
const STREAM_STALE_MS = 5000;

let mainStream = null;
let streamTimer = 0;
let streamFails = 0;
let streamAliveAt = 0;
let offlineTimer = 0;
let reconnecting = false;

function connectStream() {
  clearTimeout(streamTimer);
  if (mainStream) mainStream.close();
  const es = mainStream = new EventSource("/api/stream");
  streamAliveAt = Date.now();
  armOffline();
  const retry = () => {
    if (es !== mainStream) return;
    es.close();
    mainStream = null;
    setReconnecting();
    checkSession();
    clearTimeout(streamTimer);
    streamTimer = setTimeout(connectStream, Math.min(3000, 500 * 2 ** streamFails++));
  };
  streamTimer = setTimeout(retry, CONNECT_TIMEOUT_MS);
  es.onmessage = (e) => {
    if (es !== mainStream) return;
    clearTimeout(streamTimer);
    streamFails = 0;
    streamAliveAt = Date.now();
    setOnline();
    try { applySnapshot(JSON.parse(e.data)); } catch (_) {}
  };
  es.onerror = retry;
}

function armOffline() {
  if (offlineTimer) return;
  const started = Date.now();
  offlineTimer = setTimeout(() => {
    offlineTimer = 0;
    if (document.hidden) return;
    if (Date.now() - started > OFFLINE_AFTER_MS + 2000) { armOffline(); return; }
    document.body.classList.add("offline");
    $("#live-dot").className = "live-dot off";
  }, OFFLINE_AFTER_MS);
}

function setReconnecting() {
  reconnecting = true;
  if (!document.body.classList.contains("offline")) $("#live-dot").className = "live-dot wait";
}

function setOnline() {
  clearTimeout(offlineTimer);
  offlineTimer = 0;
  document.body.classList.remove("offline");
  $("#live-dot").className = "live-dot";
  if (!reconnecting) return;
  reconnecting = false;
  refreshHistoryIfStale();
  resumeDetailStream();
}

function resumeStreams() {
  if (document.hidden) return;
  resumeDetailStream();
  if (mainStream && Date.now() - streamAliveAt < STREAM_STALE_MS) return;
  clearTimeout(offlineTimer);
  offlineTimer = 0;
  streamFails = 0;
  document.body.classList.remove("offline");
  setReconnecting();
  connectStream();
}

function initStreams() {
  document.addEventListener("visibilitychange", resumeStreams);
  window.addEventListener("pageshow", (e) => { if (e.persisted) resumeStreams(); });
  window.addEventListener("online", resumeStreams);
  connectStream();
}

let healthSig = "";

const HEALTH_LABEL = { critical: "Critical", warning: "Warning", ok: "OK" };

function healthSummary(h) {
  return [h.critical ? `${h.critical} critical` : "",
    h.warnings ? `${h.warnings} warning${h.warnings === 1 ? "" : "s"}` : ""].filter(Boolean).join(", ");
}

function renderHealth(h) {
  if (!h) return;
  const sig = JSON.stringify(h);
  if (sig === healthSig) return;
  healthSig = sig;
  const summary = healthSummary(h);
  const badge = $("#health-badge");
  badge.hidden = !summary;
  badge.textContent = h.critical + h.warnings;
  badge.title = summary;
  badge.classList.toggle("critical", h.critical > 0);
  document.querySelector(".tabs .tab.active").scrollIntoView({ block: "nearest", inline: "nearest" });
  const icon = (st) => `<svg class="icon st-${st}" role="img" aria-label="${HEALTH_LABEL[st]}"><use href="#i-${st}"/></svg>`;
  const worst = h.critical ? "critical" : h.warnings ? "warning" : "ok";
  $("#health-head").innerHTML = "<h2>Health</h2>" + (h.checks.length
    ? `<div class="health-total">${icon(worst)}<span>${summary ? escapeHTML(summary) : "Everything is fine"}</span></div>` : "");
  const order = { critical: 0, warning: 1, ok: 2 };
  const checks = [...h.checks].sort((a, b) => order[a.status] - order[b.status]);
  const item = (it) => `<div class="health-item${it.muted ? " muted-item" : ""}">` +
    `<div class="item-main"><strong>${escapeHTML(it.target)}</strong><div>${escapeHTML(it.message)}` +
    `${it.link ? ` · <a href="${escapeHTML(it.link)}">${escapeHTML(it.link_text)}</a>` : ""}</div></div>` +
    `<button type="button" class="btn btn-small" data-mute="${escapeHTML(it.id)}" data-muted="${!!it.muted}" ` +
    `title="${it.muted ? "Count this problem again" : "Keep it in the list, but do not count it"}">${it.muted ? "Unmute" : "Mute"}</button></div>`;
  keepFocus($("#health-list"), "data-mute", () => {
    $("#health-list").innerHTML = checks.map((c) =>
      `<div class="health-check">${icon(c.status)}<div class="health-body"><div class="health-title">${escapeHTML(c.title)}</div>` +
      `<div class="hint">${escapeHTML(c.summary)}</div>${c.items.map(item).join("")}</div></div>`).join("") ||
      '<div class="item hint">No sources to check on this host</div>';
  });
}

// Rereads the list: it may hold problems that are not shown now, such as those of a stopped VM.
async function toggleMute(btn) {
  btn.disabled = true;
  try {
    const cur = await fetch("/api/settings");
    if (!cur.ok) throw new Error(String(cur.status));
    const muted = new Set((await cur.json()).settings.health_muted || []);
    if (btn.dataset.muted === "true") muted.delete(btn.dataset.mute);
    else muted.add(btn.dataset.mute);
    const res = await fetch("/api/settings", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ health_muted: [...muted] }),
    });
    if (!res.ok) throw new Error(String(res.status));
  } catch (_) {
    btn.disabled = false;
    btn.textContent = "Failed, try again";
  }
}

function initHealth() {
  $("#health-list").addEventListener("click", (e) => {
    const btn = e.target.closest("[data-mute]");
    if (btn) toggleMute(btn);
  });
}

function keepFocus(root, attr, render) {
  const a = document.activeElement;
  const id = a && root.contains(a) ? a.getAttribute(attr) : null;
  render();
  if (id == null) return;
  const el = root.querySelector(`[${attr}="${CSS.escape(id)}"]`);
  if (el) el.focus({ preventScroll: true });
}

let modalReturn = "";

function showModal(sel) {
  const a = document.activeElement;
  modalReturn = a && a.dataset.pid ? `[data-pid="${CSS.escape(a.dataset.pid)}"]`
    : a && a.dataset.device ? `[data-device="${CSS.escape(a.dataset.device)}"]` : "";
  $(sel).style.display = "";
  $(sel + " .modal-close").focus();
}
function hideModal(sel) {
  if ($(sel).style.display === "none") return;
  $(sel).style.display = "none";
  const back = modalReturn && document.querySelector("tr" + modalReturn);
  if (back) back.focus({ preventScroll: true });
}

function initKeyboard() {
  document.addEventListener("keydown", (e) => {
    if (e.defaultPrevented) return;
    if (e.key === "Tab" && e.target.closest(".modal-overlay")) { e.preventDefault(); return; }
    if ((e.key === "Enter" || e.key === " ") && e.target.matches("tr.clickable, th.sortable")) {
      e.preventDefault();
      e.target.click();
      return;
    }
    if ((e.key === "ArrowRight" || e.key === "ArrowLeft") && e.target.matches(".tabs .tab")) {
      const tabs = [...document.querySelectorAll(".tabs .tab:not([hidden])")];
      const next = tabs[(tabs.indexOf(e.target) + (e.key === "ArrowRight" ? 1 : -1) + tabs.length) % tabs.length];
      e.preventDefault();
      next.focus();
      next.click();
    }
  });
}

const HISTORY_REFRESH_MS = 60000;
let charts = {};
let lastPoints = null;
const pad2 = (n) => String(n).padStart(2, "0");
const MONTHS_SHORT = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

let uiTZ;
let uiTZFmt = null;

function tzFormatter(tz) {
  return new Intl.DateTimeFormat("en-US", {
    timeZone: tz, hourCycle: "h23",
    year: "numeric", month: "numeric", day: "numeric",
    hour: "numeric", minute: "numeric", second: "numeric",
  });
}

function setUITimezone(tz) {
  let next = tz || undefined, fmt;
  try { fmt = tzFormatter(next); } catch (_) { next = undefined; fmt = tzFormatter(undefined); }
  if (uiTZFmt && next === uiTZ) return false;
  uiTZ = next;
  uiTZFmt = fmt;
  return true;
}

function zonedParts(ms) {
  if (!uiTZFmt) setUITimezone(undefined);
  const p = {};
  for (const x of uiTZFmt.formatToParts(ms)) if (x.type !== "literal") p[x.type] = Number(x.value);
  return { y: p.year, mo: p.month, d: p.day, h: p.hour % 24, mi: p.minute, s: p.second };
}

function tzOffset(ms) {
  const t = Math.floor(ms / 1000) * 1000;
  const p = zonedParts(t);
  return Date.UTC(p.y, p.mo - 1, p.d, p.h, p.mi, p.s) - t;
}

// A repeated hour at a DST change is the first of the two; a missing one shifts forward.
function fromZoned(y, mo, d, h = 0, mi = 0) {
  const local = Date.UTC(y, mo - 1, d, h, mi);
  const before = tzOffset(local - 86400000), after = tzOffset(local + 86400000);
  const fits = [local - before, local - after].filter((t) => tzOffset(t) === local - t);
  return fits.length ? Math.min(...fits) : local - before;
}

const fmtDayMon = (p) => p.d + " " + MONTHS_SHORT[p.mo - 1];
const fmtHM = (p) => pad2(p.h) + ":" + pad2(p.mi);
const hhmm = (t) => fmtHM(zonedParts(+t));
function fmtShortDate(t) {
  const p = zonedParts(+t);
  return fmtDayMon(p) + " " + fmtHM(p);
}
function fmtDateTime(iso) {
  const ms = Date.parse(iso);
  if (isNaN(ms)) return "";
  const p = zonedParts(ms);
  if (p.y < 2000) return "";
  return fmtDayMon(p) + " " + p.y + ", " + fmtHM(p);
}
function fmtISOZoned(t) {
  const ms = Math.floor(+t / 1000) * 1000;
  const p = zonedParts(ms);
  const off = Math.round(tzOffset(ms) / 60000), a = Math.abs(off);
  return p.y + "-" + pad2(p.mo) + "-" + pad2(p.d) + "T" + fmtHM(p) + ":" + pad2(p.s) +
    (off < 0 ? "-" : "+") + pad2(Math.floor(a / 60)) + ":" + pad2(a % 60);
}
function chartTzDate(ts) {
  const ms = ts * 1000;
  if (!uiTZ) return new Date(ms);
  const p = zonedParts(ms);
  return new Date(p.y, p.mo - 1, p.d, p.h, p.mi, p.s, Math.round(ms - Math.floor(ms / 1000) * 1000));
}

function fmtTick(t, incr) {
  const p = zonedParts(t * 1000);
  if (incr >= 86400 || (p.h === 0 && p.mi === 0 && p.s === 0)) return fmtDayMon(p);
  return incr < 60 ? fmtHM(p) + ":" + pad2(p.s) : fmtHM(p);
}
const RANGE_SEC = { "1h": 3600, "6h": 6 * 3600, "24h": 86400, "7d": 7 * 86400 };
function periodBounds() {
  const p = historyPeriod;
  if (p.range) {
    const to = (historyLoadedAt || Date.now()) / 1000;
    return [to - (RANGE_SEC[p.range] || 3600), to];
  }
  if (p.from && p.to) return [+p.from / 1000, Math.min(+p.to, Date.now()) / 1000];
  return null;
}
const xScale = {
  time: true,
  range: (u, min, max) => {
    const b = periodBounds();
    if (!b) return [min, max];
    return [min == null ? b[0] : Math.min(min, b[0]), max == null ? b[1] : Math.max(max, b[1])];
  },
};
const xAxisValues = (u, splits, ai, space, incr) => splits.map((t) => fmtTick(t, incr));
function fmtTs(t) {
  if (t == null) return "--";
  const p = zonedParts(t * 1000);
  return fmtDayMon(p) + " " + fmtHM(p) + ":" + pad2(p.s);
}

// uPlot's own ticks are decimal and become fractional after dividing by 1024.
function binarySplits(min, max) {
  if (!isFinite(max) || max <= 0) return [0, 1];
  let n = 0;
  while (Math.pow(1024, n + 1) <= max && n < 5) n++;
  const unit = Math.pow(1024, n);
  const target = max / 5 / unit;
  const nices = [1, 2, 5, 10, 20, 50, 100, 200, 500, 1000];
  const step = (nices.find((x) => x >= target) || 1000) * unit;
  const out = [];
  for (let v = 0; v <= max + step * 0.001; v += step) out.push(v);
  return out;
}

function tooltipPlugin() {
  let tip;
  function init(u) {
    tip = document.createElement("div");
    tip.className = "u-tooltip";
    tip.style.display = "none";
    u.over.appendChild(tip);
  }
  function setCursor(u) {
    const { idx, left, top } = u.cursor;
    if (idx == null || left < 0) { tip.style.display = "none"; return; }
    const x = u.data[0][idx];
    let rows = "";
    for (let i = 1; i < u.series.length; i++) {
      const s = u.series[i];
      if (s.show === false) continue;
      const raw = u.data[i][idx];
      const val = s.value ? s.value(u, raw, i, idx) : (raw == null ? "--" : raw);
      // uPlot wraps series.stroke in a function.
      const color = typeof s.stroke === "function" ? s.stroke(u, i) : s.stroke;
      rows += `<div class="u-tt-row"><span class="u-tt-k" style="color:${color}">${escapeHTML(s.label)}</span>` +
        `<span class="u-tt-v">${val}</span></div>`;
    }
    tip.innerHTML = `<div class="u-tt-t">${fmtTs(x)}</div>${rows}`;
    tip.style.display = "block";
    const tw = tip.offsetWidth, th = tip.offsetHeight;
    let lx = left + 14; if (lx + tw > u.over.clientWidth) lx = left - tw - 14;
    const ly = Math.max(0, top - th - 10);
    tip.style.transform = `translate(${Math.max(0, lx)}px, ${ly}px)`;
  }
  return { hooks: { init, setCursor } };
}

// destroy() removes the window and document listeners of the old chart.
function chartHost(key) {
  if (charts[key]) {
    charts[key].destroy();
    charts[key] = null;
  }
  const el = $("#chart-" + key);
  el.innerHTML = "";
  return el;
}

function stepDecimals(step) {
  if (!(step > 0)) return 0;
  let d = 0;
  while (d < 6 && Math.abs(Math.round(step * 10 ** d) - step * 10 ** d) > 1e-6 * 10 ** d) d++;
  return d;
}

function niceCeil(x) {
  if (!(x > 0)) return 1;
  const p = 10 ** Math.floor(Math.log10(x));
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= x - 1e-9) return m * p;
  return 10 * p;
}

const Y_RANGES = {
  fromZero: (u, min, max) => [0, niceCeil(max > 0 ? max * 1.1 : 1)],
  percent: () => [0, 100],
  celsius: (u, min, max) => {
    if (min == null || max == null) return [0, 100];
    let lo = Math.max(0, Math.floor((min - 5) / 5) * 5);
    let hi = Math.ceil((max + 5) / 5) * 5;
    if (hi - lo < 10) hi = lo + 10;
    return [lo, hi];
  },
};

const fmtW = (v, d) => v.toFixed(d != null ? d : Math.abs(v) < 10 ? 1 : 0) + " W";
const fmtC = (v, d) => v.toFixed(d != null ? d : 0) + " °C";
const fmtPct = (v, d) => v.toFixed(d != null ? d : 0) + "%";

const narrowScreen = matchMedia("(max-width: 640px)");
const xAxisSize = () => (narrowScreen.matches ? 34 : 50);
const chartPadding = () => (narrowScreen.matches ? [null, 14, null, null] : undefined);
function yAxisSize(u, labels) {
  if (!narrowScreen.matches) return 72;
  const longest = Math.max(4, ...(labels || []).map((l) => String(l == null ? "" : l).length));
  return Math.min(72, 18 + longest * 6.5);
}

function yAxisFor(kind, fmt, binary) {
  const axis = cssVar("--muted") || "#8b90a0";
  const grid = cssVar("--line") || "#2a2e3a";
  const yAxis = { stroke: axis, grid: { stroke: grid }, size: yAxisSize };
  if (binary) {
    yAxis.splits = (u, ai, min, max) => binarySplits(min, max);
    yAxis.values = (u, vals) => vals.map((v) => fmt(v));
  } else {
    yAxis.values = (u, vals, ai, space, incr) => vals.map((v) => fmt(v, stepDecimals(incr)));
  }
  return { scale: { range: Y_RANGES[kind] }, axis: yAxis };
}

function makeChart(elId, title, seriesList, yFormat, y) {
  const el = chartHost(elId.replace(/^chart-/, ""));
  const axis = cssVar("--muted") || "#8b90a0";
  const grid = cssVar("--line") || "#2a2e3a";
  const series = [{ value: (u, ts) => fmtTs(ts) }];
  seriesList.forEach((s) =>
    series.push({
      label: s.label,
      stroke: s.color,
      width: s.width || 2,
      fill: s.fill ? s.color + "22" : undefined,
      value: yFormat ? (u, v) => (v == null ? "--" : yFormat(v)) : undefined,
    })
  );
  const opts = {
    width: chartWidth(el), height: 180, padding: chartPadding(), title,
    cursor: { drag: { x: true, y: false } },
    scales: { x: xScale, y: y.scale },
    tzDate: chartTzDate,
    plugins: [tooltipPlugin()],
    series,
    axes: [
      { stroke: axis, grid: { stroke: grid }, size: xAxisSize, values: xAxisValues },
      y.axis,
    ],
  };
  const data = [[], ...seriesList.map(() => [])];
  return new uPlot(opts, data, el);
}

// clientWidth includes the padding and would make the chart wider than its container.
function chartWidth(el) {
  const cs = getComputedStyle(el);
  const w = el.clientWidth - parseFloat(cs.paddingLeft || 0) - parseFloat(cs.paddingRight || 0);
  return w > 0 ? Math.floor(w) : 800;
}

function lineChart(key, title, label, color, fmt, kind, peak, fill, axisFmt) {
  const dim = (c) => c + "80";
  const list = peak
    ? [{ label: "Max " + label, color, fill }, { label: "Avg " + label, color: dim(color), width: 1 }]
    : [{ label, color, fill }];
  return makeChart("chart-" + key, title, list, fmt, yAxisFor(kind, axisFmt || fmt));
}

let historyPeriod = { range: "1h" };

function historyQuery(p) {
  if (p.range) return "range=" + encodeURIComponent(p.range);
  return "from=" + encodeURIComponent(fmtISOZoned(p.from)) +
    "&to=" + encodeURIComponent(fmtISOZoned(p.to));
}

const CHART_IDS = ["cpu", "power", "gpu", "ram", "net"];

const RAM_TITLE = "RAM (%)";

function fmtRam(v) {
  const total = lastSnap && lastSnap.mem && lastSnap.mem.total_bytes;
  return total ? `${fmtPct(v)} · ${fmtBytes(v / 100 * total)}` : fmtPct(v);
}

const CPU_METRICS = {
  pct: { title: "CPU %", label: "CPU %", color: () => cssVar("--blue") || "#5aa0ff",
    avg: "cpu_percent", max: "cpu_percent_max", fmt: fmtPct, kind: "percent", fill: true, dash: "—%" },
  temp: { title: "CPU (°C)", label: "CPU °C", color: () => cssVar("--red") || "#e5616a",
    avg: "cpu_temp", max: "cpu_temp_max", fmt: fmtC, kind: "celsius", pick: (v) => tempOrNull(v), dash: "— °C" },
  watts: { title: "CPU (W)", label: "CPU W", color: () => cssVar("--accent") || "#ffb454",
    avg: "cpu_watts", max: "cpu_watts_max", fmt: fmtW, kind: "fromZero", dash: "— W" },
};
let cpuMetric = "pct";

const POWER_VIEWS = ["stacked", "total", "disks"];
let powerView = "stacked";

const PREF_CPU = "chart.cpu", PREF_POWER = "chart.power", PREF_GPU = "chart.gpu";

function syncSwitch(sel, attr, value) {
  document.querySelectorAll(sel + " button").forEach((b) => b.classList.toggle("active", b.dataset[attr] === value));
}

function bindSwitch(sel, attr, onPick) {
  document.querySelectorAll(sel + " button").forEach((b) => {
    b.addEventListener("click", () => onPick(b.dataset[attr]));
  });
}

function valueChip(values, agg, fmt, dash) {
  return anyValue(values) ? fmt(agg(values)) : dash;
}

function buildCpuChart(peak) {
  const m = CPU_METRICS[cpuMetric] || CPU_METRICS.pct;
  charts.cpu = lineChart("cpu", m.title, m.label, m.color(), m.fmt, m.kind, peak, m.fill);
}

function renderCPU(points, xs, thr, peak) {
  const m = CPU_METRICS[cpuMetric] || CPU_METRICS.pct;
  const pick = m.pick || ((v) => (v == null ? null : v));
  const mean = points.map((p) => pick(p[m.avg]));
  if (peak) {
    const top = points.map((p) => pick(p[m.max]));
    charts.cpu.setData(insertGaps(xs, [top, mean], thr));
    setChartTitle(charts.cpu, m.title, "peak", valueChip(top, maxOf, m.fmt, m.dash));
    return;
  }
  charts.cpu.setData(insertGaps(xs, [mean], thr));
  setChartTitle(charts.cpu, m.title, "avg", valueChip(mean, avg, m.fmt, m.dash));
}

const tempOrNull = (v) => (v != null && v > 0 ? v : null);

function activeMode() {
  return ($(".modes button.active") || {}).dataset?.mode || "avg";
}

function rebuildCharts() {
  const blue = cssVar("--blue") || "#5aa0ff";
  const green = cssVar("--green") || "#5cd6a0";
  const peak = activeMode() === "peak";
  buildCpuChart(peak);
  charts.power = makePowerChart([], peak);
  if (charts.gpu) charts.gpu._sig = null;
  charts.ram = lineChart("ram", RAM_TITLE, "RAM", green, fmtRam, "percent", peak, undefined, fmtPct);
  charts.net = makeChart("chart-net", "Network", [
    { label: "Down", color: green },
    { label: "Up", color: blue },
  ], (v) => fmtRate(v), yAxisFor("fromZero", (v) => fmtRate0(v), true));
  renderHistory();
}

function avg(arr) {
  const xs = arr.filter((v) => v != null);
  if (!xs.length) return 0;
  return xs.reduce((a, v) => a + v, 0) / xs.length;
}

function maxOf(arr) {
  let m = null;
  for (const v of arr) if (v != null && (m == null || v > m)) m = v;
  return m == null ? 0 : m;
}

// null draws a break instead of a misleading line across downtime.
function insertGaps(xs, series, thr) {
  const X = [];
  const S = series.map(() => []);
  for (let i = 0; i < xs.length; i++) {
    if (i > 0 && xs[i] - xs[i - 1] > thr) {
      X.push((xs[i] + xs[i - 1]) / 2);
      S.forEach((a) => a.push(null));
    }
    X.push(xs[i]);
    series.forEach((src, k) => S[k].push(src[i]));
  }
  return [X, ...S];
}

function gapThreshold(xs) {
  if (xs.length < 3) return Infinity;
  const steps = [];
  for (let i = 1; i < xs.length; i++) steps.push(xs[i] - xs[i - 1]);
  steps.sort((a, b) => a - b);
  return Math.max(steps[steps.length >> 1] * 3, 30);
}

// Answers can arrive out of order: only the latest request is drawn.
let historySeq = 0;
let historyLoadedAt = 0;
let historyLoadingSince = 0;
let pendingRange = null;
async function loadHistory(period, closeForm) {
  const seq = ++historySeq;
  historyLoadingSince = Date.now();
  const q = historyQuery(period);
  const gpuReq = fetch("/api/gpu/history?" + q)
    .then((r) => (r.ok ? r.json() : []))
    .catch(() => []);
  try {
    const res = await fetch("/api/metrics/history?" + q);
    if (seq !== historySeq) return;
    if (!res.ok) {
      const body = await res.json().catch(() => null);
      if (seq !== historySeq) return;
      if (res.status === 400) setPeriodError((body && body.error) || "Invalid period");
      return;
    }
    const points = await res.json();
    const gpu = await gpuReq;
    if (seq !== historySeq) return;
    lastGPU = Array.isArray(gpu) ? gpu : [];
    historyPeriod = period;
    lastPoints = points || [];
    historyLoadedAt = Date.now();
    if (closeForm) showPeriodForm(false);
    renderHistory();
    loadEnergy(period);
  } catch (_) {
  } finally {
    if (seq === historySeq) {
      historyLoadingSince = 0;
      pendingRange = null;
      syncRangeButtons();
    }
  }
}

function historyBusy() {
  return historyLoadingSince > 0 && Date.now() - historyLoadingSince < HISTORY_REFRESH_MS;
}

function syncRangeButtons() {
  const shown = historyPeriod.range || "period";
  const formOpen = !$("#period-form").hidden;
  document.querySelectorAll(".ranges button").forEach((b) => {
    const r = b.dataset.range;
    b.classList.toggle("active", r === shown);
    b.classList.toggle("open", r === "period" && formOpen && shown !== "period");
    b.classList.toggle("pending", r === pendingRange && r !== shown);
    b.setAttribute("aria-pressed", r === shown ? "true" : "false");
  });
}

function setPeriodError(msg) {
  const el = $("#period-error");
  if (el) el.textContent = msg;
}

const MONTHS_LONG = ["January", "February", "March", "April", "May", "June", "July",
  "August", "September", "October", "November", "December"];
const cal = {
  month: null,
  start: null, end: null,
  hover: null,
  focus: null,
  data: new Set(),
  loaded: new Set(),
  bounds: null,
  edited: { from: false, to: false },
};
// Calendar days are UTC midnights, so neither the browser's zone nor DST moves the grid.
const civilDay = (y, m, d) => new Date(Date.UTC(y, m, d));
const dayKey = (d) => d.getUTCFullYear() + "-" + pad2(d.getUTCMonth() + 1) + "-" + pad2(d.getUTCDate());
const keyDay = (k) => { const [y, m, d] = k.split("-").map(Number); return civilDay(y, m - 1, d); };
const addDays = (d, n) => civilDay(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate() + n);
const monthOf = (d) => civilDay(d.getUTCFullYear(), d.getUTCMonth(), 1);
const zonedDay = (t) => { const p = zonedParts(+t); return civilDay(p.y, p.mo - 1, p.d); };
const calToday = () => zonedDay(Date.now());
const calGridStart = (month) => addDays(month, -((month.getUTCDay() + 6) % 7));

function calMinDay() {
  if (!cal.bounds) return null;
  return cal.bounds.oldest ? keyDay(cal.bounds.oldest) : calToday();
}

function calDisabled(d) {
  if (d > calToday()) return true;
  const min = calMinDay();
  return min != null && d < min;
}

function calRange() {
  if (!cal.start) return [null, null];
  let b = cal.end || cal.start;
  if (!cal.end && cal.hover && !calDisabled(cal.hover)) b = cal.hover;
  const a = cal.start;
  return a <= b ? [dayKey(a), dayKey(b)] : [dayKey(b), dayKey(a)];
}

function parseHHMM(v) {
  const m = /^\s*(\d{1,2}):?(\d{2})\s*$/.exec(v || "");
  if (!m) return null;
  const h = Number(m[1]), min = Number(m[2]);
  return h < 24 && min < 60 ? { h, m: min } : null;
}

const defaultEndTime = (d) => (dayKey(d) === dayKey(calToday()) ? hhmm(Date.now()) : "23:59");
const fmtCalDay = (d) => d.getUTCDate() + " " + MONTHS_SHORT[d.getUTCMonth()];

function renderCal() {
  const m = cal.month;
  $("#cal-title").textContent = MONTHS_LONG[m.getUTCMonth()] + " " + m.getUTCFullYear();
  const first = calGridStart(m);
  let html = "";
  for (let i = 0; i < 42; i++) {
    const d = addDays(first, i);
    html += `<button type="button" class="cal-day" role="gridcell" data-day="${dayKey(d)}" tabindex="-1">${d.getUTCDate()}</button>`;
  }
  $("#cal-grid").innerHTML = html;
  paintCal();
  fetchCalDays(m);
}

function paintCal() {
  const today = dayKey(calToday());
  const [lo, hi] = calRange();
  const preview = !!cal.start && !cal.end;
  const focusKey = cal.focus ? dayKey(cal.focus) : "";
  const month = cal.month.getUTCMonth();
  document.querySelectorAll("#cal-grid .cal-day").forEach((b) => {
    const k = b.dataset.day, d = keyDay(k);
    const dis = calDisabled(d), has = cal.data.has(k);
    const inRange = lo != null && k >= lo && k <= hi;
    b.classList.toggle("out", d.getUTCMonth() !== month);
    b.classList.toggle("today", k === today);
    b.classList.toggle("data", has);
    b.classList.toggle("disabled", dis);
    b.classList.toggle("in-range", inRange);
    b.classList.toggle("preview", inRange && preview);
    b.classList.toggle("start", inRange && k === lo);
    b.classList.toggle("end", inRange && k === hi);
    b.setAttribute("aria-disabled", dis ? "true" : "false");
    b.setAttribute("aria-selected", inRange ? "true" : "false");
    b.setAttribute("aria-label", MONTHS_LONG[d.getUTCMonth()] + " " + d.getUTCDate() + ", " + d.getUTCFullYear() +
      (has ? ", has data" : "") + (k === today ? ", today" : ""));
    b.tabIndex = k === focusKey ? 0 : -1;
  });
  const min = calMinDay();
  $("#cal-prev").disabled = min != null && cal.month <= monthOf(min);
  $("#cal-next").disabled = cal.month >= monthOf(calToday());
  let sum = "Pick the start day";
  if (cal.start && !cal.end) sum = "From " + fmtCalDay(cal.start) + " · pick the end day";
  else if (cal.start) {
    const n = Math.round((cal.end - cal.start) / 86400000) + 1;
    sum = (n === 1 ? fmtCalDay(cal.start) : fmtCalDay(cal.start) + " – " + fmtCalDay(cal.end)) +
      " · " + n + (n === 1 ? " day" : " days");
  }
  $("#cal-summary").textContent = sum;
}

async function fetchCalDays(month) {
  const mk = dayKey(month);
  if (cal.loaded.has(mk)) return;
  cal.loaded.add(mk);
  const from = calGridStart(month), to = addDays(from, 41);
  try {
    const res = await fetch("/api/metrics/days?from=" + dayKey(from) + "&to=" + dayKey(to));
    if (!res.ok) { cal.loaded.delete(mk); return; }
    const body = await res.json();
    (body.days || []).forEach((k) => cal.data.add(k));
    cal.bounds = { oldest: body.oldest || null };
    if (!$("#period-form").hidden) paintCal();
  } catch (_) {
    cal.loaded.delete(mk);
  }
}

function calPick(d) {
  if (calDisabled(d)) return;
  cal.focus = d;
  cal.hover = null;
  if (!cal.start || cal.end) {
    cal.start = d;
    cal.end = null;
    if (!cal.edited.from) $("#period-time-from").value = "00:00";
  } else {
    if (d < cal.start) { cal.end = cal.start; cal.start = d; } else cal.end = d;
    if (!cal.edited.to) $("#period-time-to").value = defaultEndTime(cal.end);
  }
  setPeriodError("");
  paintCal();
}

function calGo(d, focusDay) {
  const min = calMinDay(), today = calToday();
  if (min && d < min) d = min;
  if (d > today) d = today;
  cal.focus = d;
  if (cal.start && !cal.end) cal.hover = d;
  if (monthOf(d).getTime() !== cal.month.getTime()) {
    cal.month = monthOf(d);
    renderCal();
  } else {
    paintCal();
  }
  if (focusDay) {
    const b = document.querySelector(`#cal-grid .cal-day[data-day="${dayKey(d)}"]`);
    if (b) b.focus({ preventScroll: true });
  }
}

function calShiftMonth(n) {
  const base = cal.focus || cal.month;
  const target = civilDay(cal.month.getUTCFullYear(), cal.month.getUTCMonth() + n, 1);
  const last = civilDay(target.getUTCFullYear(), target.getUTCMonth() + 1, 0).getUTCDate();
  calGo(civilDay(target.getUTCFullYear(), target.getUTCMonth(), Math.min(base.getUTCDate(), last)), false);
}

const CAL_KEYS = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 };

function initCalendar() {
  const grid = $("#cal-grid");
  grid.addEventListener("click", (e) => {
    const b = e.target.closest(".cal-day");
    if (b) calPick(keyDay(b.dataset.day));
  });
  grid.addEventListener("mouseover", (e) => {
    const b = e.target.closest(".cal-day");
    if (!b || !cal.start || cal.end) return;
    cal.hover = keyDay(b.dataset.day);
    paintCal();
  });
  grid.addEventListener("mouseleave", () => {
    if (!cal.hover) return;
    cal.hover = null;
    paintCal();
  });
  grid.addEventListener("keydown", (e) => {
    const b = e.target.closest(".cal-day");
    if (!b) return;
    const d = keyDay(b.dataset.day);
    if (e.key in CAL_KEYS) {
      e.preventDefault();
      calGo(addDays(d, CAL_KEYS[e.key]), true);
    } else if (e.key === "PageUp" || e.key === "PageDown") {
      e.preventDefault();
      calShiftMonth(e.key === "PageUp" ? -1 : 1);
      const f = document.querySelector('#cal-grid .cal-day[tabindex="0"]');
      if (f) f.focus({ preventScroll: true });
    }
  });
  $("#cal-prev").addEventListener("click", () => calShiftMonth(-1));
  $("#cal-next").addEventListener("click", () => calShiftMonth(1));
  ["from", "to"].forEach((k) => {
    const el = $("#period-time-" + k);
    el.addEventListener("input", () => { cal.edited[k] = true; setPeriodError(""); });
    el.addEventListener("blur", () => {
      const t = parseHHMM(el.value);
      if (t) el.value = pad2(t.h) + ":" + pad2(t.m);
    });
  });
}

function showPeriodForm(show) {
  const form = $("#period-form");
  if (show !== form.hidden) return;
  form.hidden = !show;
  setPeriodError("");
  cal.hover = null;
  if (!show) return;
  const now = Date.now();
  if (historyPeriod.from) {
    cal.start = zonedDay(historyPeriod.from);
    cal.end = zonedDay(historyPeriod.to);
    $("#period-time-from").value = hhmm(historyPeriod.from);
    $("#period-time-to").value = hhmm(historyPeriod.to);
    cal.edited = { from: false, to: false };
  } else if (!cal.start) {
    cal.start = cal.end = calToday();
    $("#period-time-from").value = "00:00";
    $("#period-time-to").value = hhmm(now);
    cal.edited = { from: false, to: false };
  }
  cal.data.clear();
  cal.loaded.clear();
  cal.focus = cal.end || cal.start || calToday();
  cal.month = monthOf(cal.focus);
  renderCal();
  const f = document.querySelector('#cal-grid .cal-day[tabindex="0"]');
  if (f) f.focus({ preventScroll: true });
}

function resetPeriod() {
  cal.start = cal.end = null;
  cal.edited = { from: false, to: false };
  $("#period-time-from").value = "";
  $("#period-time-to").value = "";
  showPeriodForm(false);
  if (historyPeriod.range) { syncRangeButtons(); return; }
  pendingRange = "1h";
  syncRangeButtons();
  loadHistory({ range: "1h" });
}

function submitPeriod(e) {
  e.preventDefault();
  if (!cal.start) { setPeriodError("Pick the start day"); return; }
  const tf = parseHHMM($("#period-time-from").value), tt = parseHHMM($("#period-time-to").value);
  if (!tf || !tt) { setPeriodError("Enter the times as HH:MM"); return; }
  const a = cal.start, b = cal.end || cal.start;
  const from = new Date(fromZoned(a.getUTCFullYear(), a.getUTCMonth() + 1, a.getUTCDate(), tf.h, tf.m));
  const to = new Date(fromZoned(b.getUTCFullYear(), b.getUTCMonth() + 1, b.getUTCDate(), tt.h, tt.m));
  if (from >= to) { setPeriodError("Period start must be before its end"); return; }
  setPeriodError("");
  pendingRange = "period";
  syncRangeButtons();
  loadHistory({ from, to }, true);
}

function historyVisible() {
  return !document.hidden && ["overview", "energy"].includes(currentTab());
}

function refreshHistoryIfStale() {
  if (!charts.cpu) return;
  if (historyVisible() && !historyBusy() && Date.now() - historyLoadedAt >= HISTORY_REFRESH_MS) {
    loadHistory(historyPeriod);
  }
}

function renderHistory() {
  if (!lastPoints) return;
  const points = lastPoints;
  const xs = points.map((p) => new Date(p.time).getTime() / 1000);
  const thr = gapThreshold(xs);
  const peak = activeMode() === "peak";
  renderCPU(points, xs, thr, peak);
  renderPower(points, xs, thr, peak);
  renderGPU(xs, thr, peak);

  if (peak) {
    const rxMax = points.map((p) => p.net_rx_max);
    const txMax = points.map((p) => p.net_tx_max);
    charts.net.setData(insertGaps(xs, [rxMax, txMax], thr));
    const mMax = points.map((p) => p.mem_percent_max);
    charts.ram.setData(insertGaps(xs, [mMax, points.map((p) => p.mem_percent)], thr));
    setChartTitle(charts.ram, RAM_TITLE, "peak", fmtRam(maxOf(mMax)));
    setChartTitle(charts.net, "Network", "peak", `↓ ${fmtRate(maxOf(rxMax))} ↑ ${fmtRate(maxOf(txMax))}`);
    return;
  }

  const rx = points.map((p) => p.net_rx);
  const tx = points.map((p) => p.net_tx);
  charts.net.setData(insertGaps(xs, [rx, tx], thr));
  const mem = points.map((p) => p.mem_percent);
  charts.ram.setData(insertGaps(xs, [mem], thr));
  setChartTitle(charts.ram, RAM_TITLE, "avg", fmtRam(avg(mem)));
  setChartTitle(charts.net, "Network", "avg", `↓ ${fmtRate(avg(rx))} ↑ ${fmtRate(avg(tx))}`);
}

let lastGPU = [];
let gpuMetric = "watts";

const POWER_TITLE = "Power (W)";

function gpuColor(i) {
  const pal = [cssVar("--blue") || "#5aa0ff", "#b07cff", "#4fd1d9", "#ff7eb6", "#9bd35a"];
  return pal[i % pal.length];
}

const anyValue = (arr) => arr.some((v) => v != null);

let cardPrefs = {};
const cardPref = (key) => cardPrefs[key] || {};

function applyCardPrefs(cards) {
  const changed = JSON.stringify(cards || {}) !== JSON.stringify(cardPrefs);
  cardPrefs = cards || {};
  if (changed && lastPoints && charts.cpu) renderHistory();
}

function gpuLabel(s) {
  if (cardPref(s.key).alias) return cardPref(s.key).alias;
  return s.source && s.key.includes("#") ? `${s.name} · ${s.source}` : s.name;
}

function alignToXs(xs, pts, pick) {
  const out = new Array(xs.length).fill(null);
  if (!xs.length) return out;
  const best = new Array(xs.length).fill(Infinity);
  const steps = [];
  for (let i = 1; i < xs.length; i++) steps.push(xs[i] - xs[i - 1]);
  steps.sort((a, b) => a - b);
  const tol = steps.length ? Math.max(steps[steps.length >> 1] * 0.6, 1) : 30;
  let j = 0;
  for (const p of pts) {
    const t = new Date(p.time).getTime() / 1000;
    while (j + 1 < xs.length && Math.abs(xs[j + 1] - t) <= Math.abs(xs[j] - t)) j++;
    const d = Math.abs(xs[j] - t);
    const v = pick(p);
    if (v != null && d <= tol && d < best[j]) { out[j] = v; best[j] = d; }
  }
  return out;
}

function powerLayers(points, gpuSeries, xs) {
  const layers = [];
  const add = (key, label, color, values) => {
    if (anyValue(values)) layers.push({ key, label, color, values });
  };
  add("cpu", "CPU", cssVar("--accent") || "#ffb454", points.map((p) => p.cpu_watts));
  const cards = gpuSeries
    .map((s, i) => ({ s, i, values: alignToXs(xs, s.points || [], (p) => p.watts) }))
    .filter((c) => anyValue(c.values));
  if (cards.length) cards.forEach((c) => add("gpu:" + c.s.key, gpuLabel(c.s), gpuColor(c.i), c.values));
  else add("gpu", "GPU", gpuColor(0), points.map((p) => p.gpu_watts));
  add("disks", "Disks", cssVar("--green") || "#54d6a0", points.map((p) => p.disk_watts));
  add("other", "Other", cssVar("--muted") || "#888fa0", points.map((p) => p.other_watts));
  return layers;
}

function makePowerChart(layers, peak) {
  const el = chartHost("power");
  const axis = cssVar("--muted") || "#8b90a0";
  const grid = cssVar("--line") || "#2a2e3a";
  const y = yAxisFor("fromZero", fmtW);
  const fg = cssVar("--fg") || "#e8eaf0";
  const red = cssVar("--red") || "#e5616a";
  const wOrDash = (v) => (v == null ? "--" : fmtW(v));
  const layerValue = (u, v, si, idx) => {
    const raw = u._layerRaw && u._layerRaw[si - 1];
    return wOrDash(raw && idx != null ? raw[idx] : v);
  };
  const series = [{ value: (u, ts) => fmtTs(ts) }];
  layers.forEach((l, k) => series.push({
    label: l.label, stroke: l.color, width: 1,
    fill: k === 0 ? l.color + "55" : undefined,
    value: layerValue,
  }));
  series.push({ label: "Total", stroke: fg, width: 1.5, value: (u, v) => wOrDash(v) });
  if (peak) series.push({ label: "Max total", stroke: red, width: 1.5, dash: [5, 4], value: (u, v) => wOrDash(v) });
  const opts = {
    width: chartWidth(el), height: 180, padding: chartPadding(), title: POWER_TITLE,
    cursor: { drag: { x: true, y: false } },
    scales: { x: xScale, y: y.scale },
    tzDate: chartTzDate,
    plugins: [tooltipPlugin()],
    series,
    bands: layers.slice(1).map((l, k) => ({ series: [k + 2, k + 1], fill: l.color + "55" })),
    axes: [
      { stroke: axis, grid: { stroke: grid }, size: xAxisSize, values: xAxisValues },
      y.axis,
    ],
  };
  return new uPlot(opts, [[], ...series.slice(1).map(() => [])], el);
}

function stackLayers(layers, n) {
  const stacked = layers.map(() => new Array(n));
  const total = new Array(n);
  for (let i = 0; i < n; i++) {
    const any = layers.some((l) => l.values[i] != null);
    let acc = 0;
    layers.forEach((l, k) => {
      acc += l.values[i] || 0;
      stacked[k][i] = any ? acc : null;
    });
    total[i] = any ? acc : null;
  }
  return { stacked, total };
}

function renderPower(points, xs, thr, peak) {
  const layers = powerLayers(points, lastGPU, xs);
  const hasDisks = layers.some((l) => l.key === "disks");
  const disksBtn = $('#power-view [data-power-view="disks"]');
  if (disksBtn) disksBtn.hidden = !hasDisks;
  const view = powerView === "disks" && !hasDisks ? "stacked" : powerView;
  syncSwitch("#power-view", "powerView", view);
  if (view === "stacked") renderPowerStacked(points, layers, xs, thr, peak);
  else renderPowerLine(view, points, layers, xs, thr, peak);
}

function renderPowerLine(view, points, layers, xs, thr, peak) {
  const disks = view === "disks";
  const color = disks ? cssVar("--green") || "#54d6a0" : cssVar("--fg") || "#e8eaf0";
  const label = disks ? "Disks" : "Total";
  const sig = view + (peak ? "|peak|" : "|avg|") + color;
  if (!charts.power || charts.power._sig !== sig) {
    charts.power = lineChart("power", POWER_TITLE, label, color, fmtW, "fromZero", peak);
    charts.power._sig = sig;
  }
  let mean, top;
  if (disks) {
    mean = points.map((p) => p.disk_watts);
    top = points.map((p) => p.disk_watts_max);
  } else {
    const tw = points.map((p) => p.total_watts);
    mean = anyValue(tw) ? tw : stackLayers(layers, xs.length).total;
    top = points.map((p) => p.total_watts_max);
  }
  if (!anyValue(top)) top = mean;
  if (peak) {
    charts.power.setData(insertGaps(xs, [top, mean], thr));
    setChartTitle(charts.power, POWER_TITLE, "peak", valueChip(top, maxOf, fmtW, ""));
    return;
  }
  charts.power.setData(insertGaps(xs, [mean], thr));
  setChartTitle(charts.power, POWER_TITLE, "avg", valueChip(mean, avg, fmtW, ""));
}

function renderPowerStacked(points, layers, xs, thr, peak) {
  const sig = (peak ? "stacked|peak|" : "stacked|avg|") + layers.map((l) => l.key + "=" + l.label + "=" + l.color).join(",");
  if (!charts.power || charts.power._sig !== sig) {
    charts.power = makePowerChart(layers, peak);
    charts.power._sig = sig;
  }
  const { stacked, total } = stackLayers(layers, xs.length);
  const maxTotal = points.map((p) => p.total_watts_max);
  const drawn = peak ? [...stacked, total, maxTotal] : [...stacked, total];
  const g = insertGaps(xs, [...drawn, ...layers.map((l) => l.values)], thr);
  charts.power._layerRaw = g.slice(1 + drawn.length);
  charts.power.setData(g.slice(0, 1 + drawn.length));
  const chip = peak ? fmtW(maxOf(anyValue(maxTotal) ? maxTotal : total)) : fmtW(avg(total));
  setChartTitle(charts.power, POWER_TITLE, peak ? "peak" : "avg", anyValue(total) ? chip : "");
}

const GPU_METRICS = {
  watts: { title: "GPU (W)", avg: "watts", max: "watts_max", fmt: fmtW, kind: "fromZero", sum: true },
  temp: { title: "GPU (°C)", avg: "temp", max: "temp_max", fmt: fmtC, kind: "celsius" },
  util: { title: "GPU (%)", avg: "util", max: "util_max", fmt: fmtPct, kind: "percent" },
};

function renderGPU(xs, thr, peak) {
  const box = $("#gpu-history");
  const visible = lastGPU.some((s) => (s.points || []).length > 0 && !cardPref(s.key).hidden);
  box.hidden = !visible;
  if (!visible) return;
  const m = GPU_METRICS[gpuMetric] || GPU_METRICS.watts;
  const field = peak ? m.max : m.avg;
  const cards = lastGPU
    .map((s, i) => ({ s, color: gpuColor(i), values: alignToXs(xs, s.points || [], (p) => p[field]) }))
    .filter((c) => anyValue(c.values) && !cardPref(c.s.key).hidden);
  const sig = gpuMetric + (peak ? "|peak|" : "|avg|") + cards.map((c) => c.s.key + "=" + gpuLabel(c.s) + "=" + c.color).join(",");
  if (!charts.gpu || charts.gpu._sig !== sig) {
    charts.gpu = makeChart("chart-gpu", m.title,
      cards.map((c) => ({ label: (peak ? "Max " : "") + gpuLabel(c.s), color: c.color })), m.fmt,
      yAxisFor(m.kind, m.fmt));
    charts.gpu._sig = sig;
  }
  charts.gpu.setData(insertGaps(xs, cards.map((c) => c.values), thr));
  const agg = xs.map((_, i) => {
    const vs = cards.map((c) => c.values[i]).filter((v) => v != null);
    if (!vs.length) return null;
    return m.sum ? vs.reduce((a, v) => a + v, 0) : Math.max(...vs);
  });
  const chip = anyValue(agg) ? m.fmt(peak ? maxOf(agg) : avg(agg)) : "";
  setChartTitle(charts.gpu, m.title, peak ? "peak" : "avg", chip);
}

function setChartTitle(chart, base, label, value) {
  if (!chart || !chart.root) return;
  const el = chart.root.querySelector(".u-title");
  if (!el) return;
  el.innerHTML = value
    ? `${base} <span class="chart-avg"><span class="k">${label}</span><span class="v">${value}</span></span>`
    : base;
}

function initHistory() {
  cpuMetric = prefGet(PREF_CPU, "pct", Object.keys(CPU_METRICS));
  powerView = prefGet(PREF_POWER, "stacked", POWER_VIEWS);
  gpuMetric = prefGet(PREF_GPU, "watts", Object.keys(GPU_METRICS));
  syncSwitch("#cpu-metric", "cpuMetric", cpuMetric);
  syncSwitch("#power-view", "powerView", powerView);
  syncSwitch("#gpu-metric", "gpuMetric", gpuMetric);
  rebuildCharts();
  loadHistory(historyPeriod);
  document.querySelectorAll(".ranges button").forEach((b) => {
    b.addEventListener("click", () => {
      const range = b.dataset.range;
      if (range === "period") {
        showPeriodForm($("#period-form").hidden);
        syncRangeButtons();
        return;
      }
      showPeriodForm(false);
      pendingRange = range;
      syncRangeButtons();
      loadHistory({ range });
    });
  });
  $("#period-form").addEventListener("submit", submitPeriod);
  $("#period-reset").addEventListener("click", resetPeriod);
  initCalendar();
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !$("#period-form").hidden) resetPeriod();
  });
  document.addEventListener("pointerdown", (e) => {
    const form = $("#period-form");
    if (form.hidden || form.contains(e.target) || e.target.closest('.ranges button[data-range="period"]')) return;
    showPeriodForm(false);
    syncRangeButtons();
  });
  bindSwitch("#cpu-metric", "cpuMetric", (v) => {
    cpuMetric = v;
    prefSet(PREF_CPU, v);
    syncSwitch("#cpu-metric", "cpuMetric", v);
    buildCpuChart(activeMode() === "peak");
    renderHistory();
  });
  bindSwitch("#power-view", "powerView", (v) => {
    powerView = v;
    prefSet(PREF_POWER, v);
    renderHistory();
  });
  bindSwitch("#gpu-metric", "gpuMetric", (v) => {
    gpuMetric = v;
    prefSet(PREF_GPU, v);
    syncSwitch("#gpu-metric", "gpuMetric", v);
    renderHistory();
  });
  document.querySelectorAll(".modes button").forEach((b) => {
    b.addEventListener("click", () => {
      document.querySelectorAll(".modes button").forEach((x) => x.classList.remove("active"));
      b.classList.add("active");
      rebuildCharts();
    });
  });
  setInterval(() => { if (historyVisible() && !historyBusy()) loadHistory(historyPeriod); }, HISTORY_REFRESH_MS);
  document.addEventListener("visibilitychange", refreshHistoryIfStale);
  observeChartSizes();
}

function observeChartSizes() {
  if (typeof ResizeObserver === "undefined") return;
  const ro = new ResizeObserver((entries) => {
    for (const e of entries) {
      const key = e.target.id.replace("chart-", "");
      const w = Math.floor(e.contentRect.width);
      if (charts[key] && w > 0 && charts[key].width !== w) {
        charts[key].setSize({ width: w, height: 180 });
      }
    }
  });
  CHART_IDS.forEach((id) => {
    const el = $("#chart-" + id);
    if (el) ro.observe(el);
  });
}

const CURRENCY_SIGN = { RUB: "₽", USD: "$", EUR: "€", BYN: "BYN" };
const SIGN_AFTER = { RUB: true, BYN: true };

function currencySignHTML(cur) {
  if (cur === "BYN") return '<span class="cur-byn" role="img" aria-label="BYN" title="BYN"></span>';
  return escapeHTML(CURRENCY_SIGN[cur] || cur);
}

function fmtKWh(wh) { return (wh / 1000).toFixed(2); }

function fmtMoney(v, cur, digits, plain) {
  const n = v.toFixed(digits == null ? 2 : digits);
  if (!CURRENCY_SIGN[cur]) return `${n} ${plain ? cur : escapeHTML(cur)}`;
  const sign = plain ? CURRENCY_SIGN[cur] : currencySignHTML(cur);
  return SIGN_AFTER[cur] ? `${n} ${sign}` : `${sign}${n}`;
}

let energyCurrency = "";

function settingsCurrency(s) {
  const e = (s && s.energy) || {};
  const tariff = e.price_day > 0 || (e.two_zone && e.price_night > 0);
  return tariff ? e.currency || "" : "";
}

function withCurrent(cost) {
  const out = Object.assign({}, cost || {});
  if (energyCurrency && !(energyCurrency in out)) out[energyCurrency] = 0;
  return out;
}

function costText(cost, plain) {
  return Object.keys(cost || {}).sort()
    .map((c) => fmtMoney(cost[c], c, null, plain)).join(" · ");
}

const COMP_LABELS = { cpu: "CPU", disks: "Disks", other: "Other" };
const compLabel = (c) => COMP_LABELS[c.key] || c.label || c.key;
function compLabelHTML(c) {
  return escapeHTML(compLabel(c));
}

function tailDigits(v, digits) {
  const s = v.toFixed(digits);
  return escapeHTML(s.slice(0, -2)) + `<span class="tail">${escapeHTML(s.slice(-2))}</span>`;
}

function componentsHTML(comps) {
  if (!comps || !comps.length) return '<div class="parts-empty">Nothing yet</div>';
  return comps.map((c) =>
    `<div class="part-row"><span class="part-k">${compLabelHTML(c)}</span>` +
    `<span class="part-v">${fmtKWh(c.wh)} kWh</span>` +
    `<span class="part-c">${costText(c.cost)}</span></div>`).join("");
}

let lastCounter = null;
let energyCardOn = null;
let energyCardReady = false;

function syncOverviewCards() {
  const energy = !!energyCardOn && energyCardReady;
  $("#card-energy").hidden = !energy;
  $("#overview-cards").classList.toggle("six", energy && !!lastCounter);
}

function applyOverviewCard(s) {
  energyCardOn = !(s && s.energy && s.energy.overview_card === false);
  syncOverviewCards();
}

function renderCounter(c) {
  lastCounter = c || null;
  const card = $("#card-counter");
  syncOverviewCards();
  if (!c) { card.style.display = "none"; return; }
  card.style.display = "";
  $("#counter-kwh").innerHTML = tailDigits(c.wh / 1000, 5);
  const cost = withCurrent(c.cost);
  $("#counter-cost").innerHTML = Object.keys(cost).sort()
    .map((cur) => {
      const sign = currencySignHTML(cur);
      const v = tailDigits(cost[cur], 4);
      return `<span class="counter-money">${SIGN_AFTER[cur] || !CURRENCY_SIGN[cur] ? v + " " + sign : sign + v}</span>`;
    }).join("");
  const since = fmtDateTime(c.since);
  $("#counter-since").textContent = since ? "since " + since : "";
  if (!$("#counter-parts").hidden) $("#counter-parts").innerHTML = componentsHTML(c.components);
}

function initCounter() {
  const btn = $("#counter-reset");
  let timer = null;
  const disarm = () => {
    clearTimeout(timer);
    timer = null;
    btn.textContent = "Reset";
    btn.classList.remove("armed");
  };
  btn.addEventListener("click", async () => {
    if (!timer) {
      btn.textContent = "Really reset?";
      btn.classList.add("armed");
      timer = setTimeout(disarm, 5000);
      return;
    }
    disarm();
    btn.disabled = true;
    try {
      const res = await fetch("/api/energy/counter/reset", {
        method: "POST",
        headers: { "X-Requested-With": "fetch" },
      });
      if (!res.ok) throw new Error(String(res.status));
      renderCounter(await res.json());
    } catch (_) {
      btn.textContent = "Failed";
      setTimeout(() => { if (!timer) btn.textContent = "Reset"; }, 2000);
    } finally {
      btn.disabled = false;
    }
  });
  const toggle = $("#counter-toggle");
  toggle.addEventListener("click", () => {
    const parts = $("#counter-parts");
    parts.hidden = !parts.hidden;
    toggle.setAttribute("aria-expanded", parts.hidden ? "false" : "true");
    if (!parts.hidden && lastCounter) parts.innerHTML = componentsHTML(lastCounter.components);
  });
}

function periodLabel(p) {
  if (p.range) return "Last " + p.range;
  return fmtShortDate(p.from) + " – " + fmtShortDate(p.to);
}

let energySeq = 0;
const openMonths = new Set();

async function loadEnergy(period) {
  const seq = ++energySeq;
  try {
    const [er, mr] = await Promise.all([
      fetch("/api/energy?" + historyQuery(period)),
      fetch("/api/energy/months"),
    ]);
    if (!er.ok || !mr.ok) return;
    const [data, months] = await Promise.all([er.json(), mr.json()]);
    if (seq !== energySeq) return;
    renderEnergy(data, months || [], period);
  } catch (_) {}
}

let lastEnergy = null;

function renderEnergy(data, months, period) {
  lastEnergy = { data, months, period };
  energyCurrency = data.has_tariff ? data.currency || "" : "";
  const cols = [
    ["Today", data.today, true], ["Yesterday", data.yesterday],
    ["This month", data.this_month, true], ["Last month", data.last_month],
    [periodLabel(period), data.period, !!period.range],
  ];
  $("#energy-tiles").innerHTML = cols.map(([label, t, live], i) => {
    const cost = costText(live ? withCurrent(t.cost) : t.cost);
    return `<div class="energy-tile${i === cols.length - 1 ? " period-tile" : ""}">` +
      `<div class="et-k">${escapeHTML(label)}</div>` +
      `<div class="et-v">${fmtKWh(t.wh)}<span class="unit">kWh</span></div>` +
      (cost ? `<div class="et-c">${cost}</div>` : "") + "</div>";
  }).join("");
  $("#energy-hint").hidden = !!data.has_tariff;
  renderEnergyCard(data);

  const keys = [];
  const byKey = {};
  cols.forEach(([, t]) => (t.components || []).forEach((c) => {
    if (!byKey[c.key]) { byKey[c.key] = c; keys.push(c.key); }
  }));
  const table = $("#energy-breakdown");
  table.querySelector("thead").innerHTML = "<tr><th>Component, kWh</th>" +
    cols.map(([label]) => `<th class="num">${escapeHTML(label)}</th>`).join("") + "</tr>";
  const cell = (t, key) => {
    const c = (t.components || []).find((x) => x.key === key);
    return `<td class="num" title="${escapeHTML(costText(c && c.cost, true))}">${c ? fmtKWh(c.wh) : "—"}</td>`;
  };
  const row = (k, cls) => `<tr${cls || ""}><td>${compLabelHTML(byKey[k])}</td>${cols.map(([, t]) => cell(t, k)).join("")}</tr>`;
  const inactive = inactiveGPUs(keys, data, onlineGPUs());
  const active = keys.filter((k) => !inactive.includes(k));
  const tail = active.findIndex((k) => k === "disks" || k === "other");
  const at = tail < 0 ? active.length : tail;
  const collapsed = inactive.length
    ? `<tr class="expand-row${inactiveOpen ? " open" : ""}" tabindex="0" aria-expanded="${inactiveOpen}"><td>Inactive GPUs (${inactive.length})</td>` +
      cols.map(([, t]) => sumCell(t, inactive)).join("") + "</tr>" +
      inactive.map((k) => row(k, ` class="expand-part"${inactiveOpen ? "" : " hidden"}`)).join("")
    : "";
  table.querySelector("tbody").innerHTML = keys.length
    ? active.slice(0, at).map((k) => row(k)).join("") + collapsed + active.slice(at).map((k) => row(k)).join("") +
      `<tr class="total"><td>Total</td>${cols.map(([, t]) => `<td class="num">${fmtKWh(t.wh)}</td>`).join("")}</tr>`
    : `<tr><td colspan="${cols.length + 1}" class="muted">No data yet: energy accumulates with every tick</td></tr>`;

  renderMonths(months);
}

function onlineGPUs() {
  return new Set(((lastSnap && lastSnap.gpus) || []).map((g) => "gpu:" + g.key));
}

function inactiveGPUs(keys, data, online) {
  const used = (t, key) => ((t && t.components) || []).some((c) => c.key === key && c.wh > 0);
  return keys.filter((k) => k.startsWith("gpu:") && !online.has(k) && !used(data.today, k) && !used(data.yesterday, k));
}

function sumCell(t, keys) {
  const cost = {};
  let wh = 0, any = false;
  (t.components || []).filter((c) => keys.includes(c.key)).forEach((c) => {
    any = true;
    wh += c.wh;
    Object.keys(c.cost || {}).forEach((cur) => { cost[cur] = (cost[cur] || 0) + c.cost[cur]; });
  });
  return `<td class="num" title="${escapeHTML(costText(cost, true))}">${any ? fmtKWh(wh) : "—"}</td>`;
}

let inactiveOpen = false;
let onlineSig = null;

function syncInactive() {
  const sig = [...onlineGPUs()].sort().join();
  if (sig === onlineSig) return;
  onlineSig = sig;
  if (lastEnergy) renderEnergy(lastEnergy.data, lastEnergy.months, lastEnergy.period);
}

function renderEnergyCard(data) {
  energyCardReady = true;
  syncOverviewCards();
  $("#energy-today").textContent = fmtKWh(data.today.wh);
  $("#energy-month").textContent = fmtKWh(data.this_month.wh) + " kWh";
  setRow("#energy-today-cost-row", "#energy-today-cost", costText(withCurrent(data.today.cost)) || null);
  setRow("#energy-month-cost-row", "#energy-month-cost", costText(withCurrent(data.this_month.cost)) || null);
}

function monthName(m) {
  const [y, mo] = m.split("-").map(Number);
  const d = new Date(y, mo - 1, 1);
  try {
    const s = d.toLocaleDateString("en-US", { month: "long", year: "numeric" });
    return s.charAt(0).toUpperCase() + s.slice(1);
  } catch (_) { return m; }
}

function renderMonths(months) {
  const tb = $("#energy-months tbody");
  tb.innerHTML = months.map((m) => {
    const open = openMonths.has(m.month);
    const status = m.closed
      ? `<span class="month-badge" title="Closed ${escapeHTML(fmtDateTime(m.closed_at))}">closed</span>` +
        (m.partial ? ' <span class="month-badge partial" title="Accounting started after the month began (e.g. after an update, only CPU from recent history): the total is lower than actual">partial</span>' : "")
      : '<span class="month-badge live">in progress</span>';
    return `<tr class="clickable month-row${open ? " open" : ""}" data-month="${escapeHTML(m.month)}" tabindex="0" aria-expanded="${open}">` +
      `<td>${escapeHTML(monthName(m.month))}</td><td>${status}</td>` +
      `<td class="num">${fmtKWh(m.wh)}</td><td class="num">${costText(m.cost) || "—"}</td></tr>` +
      `<tr class="month-parts"${open ? "" : " hidden"}><td colspan="4">${componentsHTML(m.components)}</td></tr>`;
  }).join("");
}

function initEnergy() {
  const bd = $("#energy-breakdown tbody");
  const toggleInactive = (row) => {
    inactiveOpen = !inactiveOpen;
    row.classList.toggle("open", inactiveOpen);
    row.setAttribute("aria-expanded", String(inactiveOpen));
    bd.querySelectorAll(".expand-part").forEach((tr) => { tr.hidden = !inactiveOpen; });
  };
  bd.addEventListener("click", (e) => {
    const row = e.target.closest(".expand-row");
    if (row) toggleInactive(row);
  });
  bd.addEventListener("keydown", (e) => {
    const row = e.target.closest(".expand-row");
    if (row && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); toggleInactive(row); }
  });
  const tb = $("#energy-months tbody");
  const toggle = (row) => {
    const m = row.dataset.month;
    const parts = row.nextElementSibling;
    const open = parts.hidden;
    parts.hidden = !open;
    row.classList.toggle("open", open);
    row.setAttribute("aria-expanded", open ? "true" : "false");
    if (open) openMonths.add(m); else openMonths.delete(m);
  };
  tb.addEventListener("click", (e) => {
    const row = e.target.closest("tr.month-row");
    if (row) toggle(row);
  });
  tb.addEventListener("keydown", (e) => {
    const row = e.target.closest("tr.month-row");
    if (row && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); toggle(row); }
  });
}

const SETTINGS_INT_FIELDS = ["raw_retention_days", "rollup_retention_days",
  "sample_interval_sec", "process_interval_sec", "process_count", "session_days"];
let settingsData = null;
let settingsDirty = false;
let settingsBase = null;

const SETTINGS_PANELS = ["general", "data", "gpus", "energy", "power", "about"];

function openSettingsPanel() {
  const p = location.hash.split("/")[1];
  const panel = SETTINGS_PANELS.includes(p) ? p : "general";
  document.documentElement.dataset.settings = panel;
  document.querySelectorAll(".settings-nav a").forEach((a) => {
    if (a.dataset.panel === panel) {
      a.setAttribute("aria-current", "page");
      a.scrollIntoView({ block: "nearest", inline: "nearest" });
    } else a.removeAttribute("aria-current");
  });
  loadSettings();
  if (panel === "energy") loadTariffs();
  if (panel === "about") loadAbout();
}

function savedForm() {
  const f = readSettingsForm();
  f.gpu_cards = cardEdits(f.gpu_cards);
  return f;
}

function cardEdits(cards) {
  return Object.fromEntries(Object.entries(cards || {}).filter(([, c]) => c.alias || c.hidden).sort()
    .map(([key, c]) => [key, { alias: c.alias || "", hidden: !!c.hidden }]));
}

function syncDirty() {
  settingsDirty = settingsBase != null && JSON.stringify(savedForm()) !== JSON.stringify(settingsBase);
  setSettingsStatus(settingsDirty ? "Unsaved changes" : "");
}

async function loadSettings() {
  if (settingsDirty) return;
  try {
    const res = await fetch("/api/settings");
    if (!res.ok) throw new Error(String(res.status));
    const body = await res.json();
    applyUITimezone(body.settings && body.settings.timezone);
    applyCardPrefs(body.settings && body.settings.gpu_cards);
    applyOverviewCard(body.settings);
    setVMTab(body.settings && body.settings.vm_tab);
    renderEnvOnly(body.env_only || []);
    if (settingsDirty) return;
    settingsData = body.settings;
    fillSettingsForm(body.settings);
    loadCards();
  } catch (_) {
    setSettingsStatus("Failed to load settings", true);
  }
}

function initTimezoneSelect() {
  const sel = $("#set-timezone");
  let zones = [];
  try { zones = Intl.supportedValuesOf("timeZone"); } catch (_) {}
  const groups = new Map();
  zones.forEach((z) => {
    if (z === "UTC") return;
    const i = z.indexOf("/");
    const region = i > 0 ? z.slice(0, i) : "Other";
    if (!groups.has(region)) groups.set(region, []);
    groups.get(region).push(z);
  });
  const opt = (z, text) => `<option value="${escapeHTML(z)}">${escapeHTML(text)}</option>`;
  sel.innerHTML = opt("UTC", "UTC") + [...groups.keys()].sort().map((r) =>
    `<optgroup label="${escapeHTML(r)}">` +
    groups.get(r).sort().map((z) => opt(z, z.replace(/_/g, " "))).join("") +
    "</optgroup>").join("");
}

function selectTimezone(tz) {
  const sel = $("#set-timezone");
  if (tz && ![...sel.options].some((o) => o.value === tz)) {
    const o = document.createElement("option");
    o.value = tz;
    o.textContent = tz;
    sel.insertBefore(o, sel.firstChild);
  }
  sel.value = tz || "UTC";
}

function fillSettingsForm(s) {
  SETTINGS_INT_FIELDS.forEach((f) => { $("#set-" + f).value = s[f] ?? ""; });
  $("#agent-list").innerHTML = (s.gpu_agents || []).map(agentRowHTML).join("");
  renderCardList(true);
  $("#set-host_gpu").checked = s.host_gpu !== false;
  $("#set-vm_tab").checked = !!s.vm_tab;
  $("#set-update_check").checked = !!s.update_check;
  selectTimezone(s.timezone || "");
  document.querySelectorAll('#settings-form [data-field^="energy."]').forEach((el) => {
    const v = getPath(s, el.dataset.field);
    if (el.type === "checkbox") el.checked = !!v;
    else el.value = v ?? "";
  });
  syncTwoZone();
  clearSettingsErrors();
  settingsBase = savedForm();
  syncDirty();
  syncGPUSettings();
}

let knownCards = [];

function agentRowHTML(url) {
  return `<div class="item agent-row"><span class="state-dot"></span>` +
    `<div class="item-main"><input type="url" data-agent value="${escapeHTML(url)}" spellcheck="false" autocomplete="off" ` +
    `placeholder="http://host:9101" aria-label="Agent address"><div class="hint agent-state"></div></div>` +
    `<button type="button" class="btn btn-small agent-update" hidden>Update</button>` +
    `<button type="button" class="btn btn-small agent-remove">Remove</button></div>`;
}

const AGENT_UPDATE_WAIT_MS = 10000;
const agentRequests = new Map();

// Agents report their release since v1.1.0.
const NO_BUILD_TEXT = "older than v1.1.0";
let agentLatest = "";
let agentCheckError = "";

function setAgentLatest(release) {
  if (!release) return;
  agentLatest = release.version;
  syncGPUSettings();
}

function releaseParts(v) {
  const m = /^v(\d+)\.(\d+)\.(\d+)$/.exec(v || "");
  return m && m.slice(1).map(Number);
}

function newerRelease(candidate, current) {
  const a = releaseParts(candidate), b = releaseParts(current);
  if (!a || !b) return false;
  const i = a.findIndex((n, k) => n !== b[k]);
  return i >= 0 && a[i] > b[i];
}

function agentBehind(a, latest) {
  if (!a || a.state !== "online") return false;
  return releaseParts(latest) && releaseParts(a.build) ? newerRelease(latest, a.build) : !!a.outdated;
}

function agentBuildText(a) {
  return a.build || (a.outdated ? NO_BUILD_TEXT : "unknown version");
}

function agentCheckNote(agents, latest) {
  const online = agents.filter((a) => a.state === "online");
  const behind = online.filter((a) => agentBehind(a, latest)).length;
  const unknown = online.filter((a) => !agentBehind(a, latest) && !releaseParts(a.build)).length;
  const off = agents.length - online.length;
  const main = !online.length || unknown && !behind ? `The latest release is ${latest}`
    : behind ? `The latest release is ${latest}: ${behind} of ${online.length} connected agents ${behind === 1 ? "is" : "are"} older`
    : `Every connected agent is up to date, the latest release is ${latest}`;
  return main + (unknown ? `. ${unknown} with an unknown version` : "") + (off ? `. ${off} offline, not checked` : "");
}

async function checkAgents() {
  const btn = $("#agent-check");
  btn.disabled = true;
  btn.textContent = "Checking…";
  agentCheckError = "";
  try {
    const res = await fetch("/api/update/check", { method: "POST", headers: { "X-Requested-With": "fetch" } });
    const body = await res.json().catch(() => null);
    if (res.ok && body && body.latest) setAgentLatest(body.latest);
    else agentCheckError = "Check failed: " + ((body && body.error) || "the server refused the request");
  } catch (_) {
    agentCheckError = "No connection to the server";
  }
  btn.disabled = false;
  btn.textContent = "Check for updates";
  syncGPUSettings();
}

function agentUpdateView(a, request, now, latest) {
  if (!a || a.state !== "online") return { note: "", button: "" };
  const updating = { note: "updating, the card will be back in a moment", button: "busy" };
  const failed = a.update === "failed" ? `update failed: ${a.update_error || "see the agent log"}` : "";
  if (a.update === "busy") return updating;
  if (!agentBehind(a, latest)) return { note: failed || (a.outdated ? "its new version is not released yet" : ""), button: "" };
  const recent = request && now - request.at < AGENT_UPDATE_WAIT_MS ? request : null;
  if (recent && !recent.error) return updating;
  if (a.update !== "ready" && a.update !== "failed") return { note: "install the new version by hand", button: "" };
  if (recent) return { note: recent.error, button: "ready" };
  if (failed) return { note: failed, button: "ready" };
  return { note: `${latest || "new agent version"} available`, button: "ready" };
}

async function updateAgent(url) {
  const note = (error) => {
    agentRequests.set(url, { at: Date.now(), error });
    syncGPUSettings();
  };
  note();
  try {
    const res = await fetch("/api/gpu/agents/update", {
      method: "POST",
      headers: { "X-Requested-With": "fetch", "Content-Type": "application/json" },
      body: JSON.stringify({ url }),
    });
    if (!res.ok) {
      const body = await res.json().catch(() => null);
      note((body && body.error) || "failed to start the update");
    }
  } catch (_) {
    note("no connection to the server");
  }
}

async function loadCards() {
  try {
    const res = await fetch("/api/gpu/cards");
    if (!res.ok) return;
    knownCards = (await res.json()) || [];
    renderCardList();
  } catch (_) {}
}

function renderCardList(reset) {
  const list = $("#card-list");
  const edits = reset ? {} : readCardRows();
  const saved = (settingsData && settingsData.gpu_cards) || {};
  const byKey = new Map();
  ((lastSnap && lastSnap.gpus) || []).forEach((g) => byKey.set(g.key, { key: g.key, name: g.name, source: g.source }));
  knownCards.forEach((c) => byKey.set(c.key, Object.assign({}, c, byKey.get(c.key))));
  Object.keys(saved).forEach((key) => { if (!byKey.has(key)) byKey.set(key, { key }); });
  list.innerHTML = [...byKey.values()].map((c) => {
    const v = edits[c.key] || saved[c.key] || {};
    const name = c.name || "GPU " + c.key;
    return `<div class="item card-row" data-key="${escapeHTML(c.key)}"><span class="state-dot"></span>` +
      `<div class="item-main"><div>${escapeHTML(name)}</div><div class="hint card-state" data-source="${escapeHTML(c.source || "")}" ` +
      `data-seen="${escapeHTML(c.last_seen || "")}"></div></div>` +
      `<input type="text" class="card-alias" maxlength="60" value="${escapeHTML(v.alias || "")}" placeholder="Custom name" aria-label="Custom name for ${escapeHTML(name)}">` +
      `<label class="card-show"><input type="checkbox" class="switch"${v.hidden ? "" : " checked"} aria-label="Show ${escapeHTML(name)}">Show</label>` +
      `<button type="button" class="btn btn-small card-remove off" aria-label="Remove ${escapeHTML(name)}">Remove</button></div>`;
  }).join("") || '<div class="item hint">No cards seen yet</div>';
  syncGPUSettings();
}

function readCardRows() {
  const out = {};
  document.querySelectorAll("#card-list .card-row").forEach((r) => {
    out[r.dataset.key] = { alias: r.querySelector(".card-alias").value.trim(), hidden: !r.querySelector(".switch").checked };
  });
  return out;
}

function mergeTargets(key, cards) {
  const card = cards.find((c) => c.key === key);
  return card && card.name ? cards.filter((c) => c.key !== key && c.name === card.name) : [];
}

function openCardRemove(row) {
  closeCardRemove();
  const key = row.dataset.key;
  const targets = mergeTargets(key, knownCards);
  const place = (c) => [cardPref(c.key).alias || c.name, c.source].filter(Boolean).join(" · ");
  const box = document.createElement("div");
  box.className = "card-confirm";
  box.innerHTML = `<div class="hint">${targets.length
    ? "Merge: the same card, its history and energy join the other record. " : ""}` +
    "Delete: the history is erased, the energy stays in the totals as Removed GPUs. This cannot be undone</div>" +
    `<div class="card-confirm-actions">` +
    targets.map((c) => `<button type="button" class="btn btn-small" data-into="${escapeHTML(c.key)}">Merge into ${escapeHTML(place(c))}</button>`).join("") +
    `<button type="button" class="btn btn-small btn-danger" data-delete>Delete</button>` +
    `<button type="button" class="btn btn-small" data-cancel>Cancel</button></div><div class="field-error" role="alert"></div>`;
  row.append(box);
  row.querySelector(".card-remove").setAttribute("aria-expanded", "true");
  box.querySelector("[data-into], [data-cancel]").focus();
}

function closeCardRemove() {
  document.querySelectorAll("#card-list .card-confirm").forEach((box) => {
    box.parentElement.querySelector(".card-remove").removeAttribute("aria-expanded");
    box.remove();
  });
}

async function removeCard(row, into) {
  const key = row.dataset.key;
  const box = row.querySelector(".card-confirm");
  const err = box.querySelector(".field-error");
  const busy = (on) => box.querySelectorAll("button").forEach((b) => { b.disabled = on; });
  busy(true);
  err.textContent = "";
  try {
    const headers = { "X-Requested-With": "fetch" };
    const url = "/api/gpu/cards/" + encodeURIComponent(key);
    const res = await (into
      ? fetch(url + "/merge", { method: "POST", headers: Object.assign({ "Content-Type": "application/json" }, headers), body: JSON.stringify({ into }) })
      : fetch(url, { method: "DELETE", headers }));
    const body = await res.json().catch(() => null);
    if (!res.ok || !body) {
      err.textContent = (body && body.error) || "Failed to remove the card";
      busy(false);
      return;
    }
    applyCardRemoval(key, into, body);
    loadHistory(historyPeriod);
  } catch (_) {
    err.textContent = "No connection to the server";
    busy(false);
  }
}

function applyCardRemoval(key, into, body) {
  const old = cardEdits((settingsData || {}).gpu_cards), form = cardEdits(readCardRows());
  document.querySelectorAll("#card-list .card-row").forEach((r) => {
    const k = r.dataset.key;
    if (k === key || (k === into && JSON.stringify(form[k]) === JSON.stringify(old[k]))) r.remove();
  });
  knownCards = body.cards || [];
  settingsData = Object.assign({}, settingsData || {}, { gpu_cards: body.gpu_cards || {} });
  applyCardPrefs(body.gpu_cards);
  renderCardList();
  if (settingsBase) {
    settingsBase.gpu_cards = cardEdits(body.gpu_cards);
    syncDirty();
  }
}

function syncGPUSettings() {
  if (!lastSnap || currentTab() !== "settings") return;
  const setText = (el, s) => { if (el.textContent !== s) el.textContent = s; };
  const agents = lastSnap.gpu_agents || [];
  document.querySelectorAll("#agent-list .agent-row").forEach((r) => {
    const url = r.querySelector("[data-agent]").value.trim();
    const a = agents.find((x) => x.url === url);
    const seen = a && a.last_seen ? ", last reply " + fmtDateTime(a.last_seen) : "";
    const upd = agentUpdateView(a, agentRequests.get(url), Date.now(), agentLatest);
    const btn = r.querySelector(".agent-update");
    btn.hidden = !upd.button;
    btn.disabled = upd.button === "busy";
    r.querySelector(".state-dot").dataset.state = a ? a.state : "";
    setText(r.querySelector(".agent-state"), !a ? "Polled after saving"
      : a.state === "online" ? [`Online, ${a.cards} card${a.cards === 1 ? "" : "s"}`, agentBuildText(a), upd.note].filter(Boolean).join(" · ")
      : a.state === "offline" ? `Offline: ${a.error || "no response"}${seen}` : "Connecting…");
  });
  $("#agent-check").hidden = !agents.length;
  setText($("#agent-check-note"), agentCheckError || (agentLatest && agents.length ? agentCheckNote(agents, agentLatest) : ""));
  const live = new Map((lastSnap.gpus || []).map((g) => [g.key, g]));
  const rows = [...document.querySelectorAll("#card-list .card-row")];
  if ([...live.keys()].some((k) => !rows.some((r) => r.dataset.key === k))) { renderCardList(); return; }
  rows.forEach((r) => {
    const g = live.get(r.dataset.key), el = r.querySelector(".card-state");
    const st = g && gpuStatus(g);
    r.querySelector(".card-remove").classList.toggle("off", !!g);
    if (g && r.querySelector(".card-confirm")) closeCardRemove();
    r.querySelector(".state-dot").dataset.state = !g ? "" : st ? "warning" : "online";
    const seen = el.dataset.seen ? "last seen " + fmtDateTime(el.dataset.seen) : "not connected";
    setText(el, [el.dataset.source, !g ? seen : st ? st.badge : "online"].filter(Boolean).join(" · "));
  });
}

async function loadAbout() {
  try {
    const res = await fetch("/api/about");
    if (!res.ok) return;
    const a = await res.json();
    const row = (k, v) => `<div><dt>${k}</dt><dd>${escapeHTML(v)}</dd></div>`;
    $("#about-list").innerHTML = row("Version", a.version) + row("Running since", fmtDateTime(a.started_at)) +
      row("Database", `${fmtBytes(a.db_bytes)} · ${a.db_path}`) + row("Build", `${a.go} · ${a.platform}`);
  } catch (_) {}
}

function getPath(obj, path) {
  return path.split(".").reduce((o, k) => (o == null ? undefined : o[k]), obj);
}
function setPath(obj, path, value) {
  const keys = path.split(".");
  let o = obj;
  keys.slice(0, -1).forEach((k) => { o[k] = Object.assign({}, o[k]); o = o[k]; });
  o[keys[keys.length - 1]] = value;
}

function syncTwoZone() {
  const two = $("#set-energy-two_zone").checked;
  const cur = $("#set-energy-currency").value;
  const sign = ", " + currencySignHTML(cur);
  $("#night-fields").hidden = !two;
  $("#price-day-label").innerHTML = (two ? "Day price per kWh" : "Price per kWh") + sign;
  $("#price-night-label").innerHTML = "Night price per kWh" + sign;
}

function renderEnvOnly(names) {
  $("#settings-env").textContent = names.length
    ? `${names.join(", ")} are set only through environment variables: the server needs them before it starts. ` +
      "Other variables only give the initial values on the first start."
    : "";
}

function readSettingsForm() {
  const out = Object.assign({}, settingsData || {});
  SETTINGS_INT_FIELDS.forEach((f) => {
    const raw = $("#set-" + f).value.trim();
    const n = Number(raw);
    out[f] = raw !== "" && Number.isFinite(n) ? n : raw;
  });
  delete out.health_muted;
  out.gpu_agents = [...document.querySelectorAll("#agent-list [data-agent]")].map((el) => el.value.trim()).filter(Boolean);
  out.gpu_cards = readCardRows();
  out.host_gpu = $("#set-host_gpu").checked;
  out.vm_tab = $("#set-vm_tab").checked;
  out.update_check = $("#set-update_check").checked;
  out.timezone = $("#set-timezone").value;
  out.energy = JSON.parse(JSON.stringify(out.energy || {}));
  document.querySelectorAll('#settings-form [data-field^="energy."]').forEach((el) => {
    let v;
    if (el.type === "checkbox") v = el.checked;
    else if (el.type === "number") {
      const raw = el.value.trim();
      const n = Number(raw);
      v = raw === "" && el.dataset.empty != null ? Number(el.dataset.empty)
        : raw !== "" && Number.isFinite(n) ? n : raw;
    } else v = el.value.trim();
    setPath(out, el.dataset.field, v);
  });
  return out;
}

function changedSettings() {
  const form = readSettingsForm();
  const now = savedForm();
  const changed = (a, b) => Object.keys(a).filter((k) => JSON.stringify(a[k]) !== JSON.stringify((b || {})[k]));
  const pick = (from, keys) => Object.fromEntries(keys.map((k) => [k, from[k]]));
  const out = pick(form, changed(now, settingsBase));
  if (out.energy) out.energy = pick(form.energy, changed(now.energy, settingsBase && settingsBase.energy));
  return out;
}

function clearSettingsErrors() {
  document.querySelectorAll("#settings-form [data-error-for]").forEach((el) => { el.textContent = ""; });
  document.querySelectorAll(".settings-nav a").forEach((a) => a.classList.remove("has-error"));
  document.querySelectorAll("#settings-form .invalid").forEach((el) => {
    el.classList.remove("invalid");
    el.removeAttribute("aria-invalid");
  });
}

function showSettingsErrors(errors) {
  const general = [];
  const panels = new Set();
  errors.forEach((e) => {
    const input = document.querySelector(`#settings-form [data-field="${CSS.escape(e.field || "")}"]`);
    const slot = document.querySelector(`#settings-form [data-error-for="${CSS.escape(e.field || "")}"]`) ||
      (input && input.closest(".field") && input.closest(".field").querySelector(".field-error"));
    if (slot && e.field) {
      panels.add(slot.closest(".settings-panel").dataset.panel);
      slot.textContent = slot.textContent ? slot.textContent + "; " + e.message : e.message;
      if (input) { input.classList.add("invalid"); input.setAttribute("aria-invalid", "true"); }
    } else {
      general.push(e.field ? `${e.field}: ${e.message}` : e.message);
    }
  });
  $('#settings-form [data-error-for=""]').textContent = general.join("; ");
  document.querySelectorAll(".settings-nav a").forEach((a) => a.classList.toggle("has-error", panels.has(a.dataset.panel)));
  if (panels.size && !panels.has(document.documentElement.dataset.settings)) location.hash = "settings/" + [...panels][0];
}

function setSettingsStatus(msg, isError) {
  const el = $("#settings-status");
  clearTimeout(savedTimer);
  el.textContent = msg;
  el.classList.toggle("error", !!isError);
  el.classList.toggle("ok", !isError && !settingsDirty);
  $("#settings-discard").hidden = $("#settings-save").hidden = !settingsDirty;
  $("#save-bar").hidden = !msg;
}

let savedTimer = null;
let energyAfterSaveTimer = null;
async function saveSettings(e) {
  e.preventDefault();
  const btn = $("#settings-save");
  clearSettingsErrors();
  setSettingsStatus("Saving…");
  btn.disabled = true;
  try {
    const res = await fetch("/api/settings", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(changedSettings()),
    });
    const body = await res.json().catch(() => null);
    if (res.status === 400 && body && body.errors) {
      showSettingsErrors(body.errors);
      setSettingsStatus("Fix the errors: saved settings were not changed", true);
      return;
    }
    if (!res.ok || !body) {
      setSettingsStatus((body && body.error) || "Failed to save", true);
      return;
    }
    settingsData = body;
    fillSettingsForm(body);
    applyUITimezone(body.timezone);
    applyCardPrefs(body.gpu_cards);
    applyOverviewCard(body);
    setVMTab(body.vm_tab);
    setSettingsStatus("Saved");
    savedTimer = setTimeout(() => setSettingsStatus(""), 3000);
    loadCards();
    energyCurrency = settingsCurrency(body);
    if (lastCounter) renderCounter(lastCounter);
    loadEnergy(historyPeriod);
    loadTariffs();
    clearTimeout(energyAfterSaveTimer);
    energyAfterSaveTimer = setTimeout(() => loadEnergy(historyPeriod), (body.sample_interval_sec || 2) * 1000 + 500);
  } catch (_) {
    setSettingsStatus("No connection to the server", true);
  } finally {
    btn.disabled = false;
  }
}

const TARIFF_FIELDS = ["currency", "price_day", "two_zone", "price_night", "night_start", "night_end"];
let tariffSeq = 0;
let tariffArmed = null;

async function loadTariffs() {
  const seq = ++tariffSeq;
  try {
    const res = await fetch("/api/tariffs");
    if (!res.ok) return;
    const list = await res.json();
    if (seq === tariffSeq) renderTariffs(list || []);
  } catch (_) {}
}

function fmtPrice(v, cur) {
  const frac = (String(v).split(".")[1] || "").length;
  return fmtMoney(v, cur, Math.min(4, Math.max(2, frac)));
}

function tariffText(t) {
  const cur = t.currency || "";
  if (t.two_zone && (t.price_day > 0 || t.price_night > 0)) {
    return `<span class="nowrap">Day ${fmtPrice(t.price_day, cur)}</span> ` +
      `<span class="nowrap">Night ${fmtPrice(t.price_night, cur)}</span> ` +
      `<span class="muted nowrap">${escapeHTML(t.night_start)}–${escapeHTML(t.night_end)}</span>`;
  }
  if (t.price_day > 0) return `<span class="nowrap">${fmtPrice(t.price_day, cur)}</span>`;
  return '<span class="muted">No price</span>';
}

let lastTariffs = null;

function renderTariffs(list) {
  lastTariffs = list;
  disarmTariff();
  const only = list.length === 1;
  $("#tariff-history tbody").innerHTML = list.length ? list.map((t) => {
    const badges = (t.current ? '<span class="month-badge live">current</span>' : "") +
      (t.initial ? '<span class="month-badge">initial</span>' : "");
    const action = only ? ""
      : `<button type="button" class="counter-btn tariff-delete" data-id="${escapeHTML(String(t.id))}">Delete</button>`;
    const [date, time] = fmtDateTime(t.entered_at).split(", ");
    return `<tr><td><span class="nowrap">${escapeHTML(date || "")}</span> <span class="nowrap">${escapeHTML(time || "")}</span>` +
      (badges ? `<div class="tariff-badges">${badges}</div>` : "") + "</td>" +
      `<td>${tariffText(t)}</td><td class="num">${action}</td></tr>`;
  }).join("") : '<tr><td colspan="3" class="muted">No entries yet</td></tr>';
}

function disarmTariff() {
  if (!tariffArmed) return;
  clearTimeout(tariffArmed.timer);
  const btn = document.querySelector(`#tariff-history .tariff-delete[data-id="${CSS.escape(tariffArmed.id)}"]`);
  if (btn) { btn.textContent = "Delete"; btn.classList.remove("armed"); }
  tariffArmed = null;
}

function setTariffMsg(msg, isError) {
  const el = $("#tariff-msg");
  el.textContent = msg;
  el.classList.toggle("error", !!isError);
}

function applyTariffSettings(s) {
  if (!s) return;
  settingsData = Object.assign({}, settingsData || {}, { energy: Object.assign({}, (settingsData || {}).energy, s.energy) });
  TARIFF_FIELDS.forEach((f) => {
    const el = document.querySelector(`#settings-form [data-field="energy.${f}"]`);
    if (!el) return;
    const v = s.energy ? s.energy[f] : undefined;
    if (el.type === "checkbox") el.checked = !!v;
    else el.value = v ?? "";
  });
  syncTwoZone();
  if (settingsBase) {
    const now = savedForm();
    TARIFF_FIELDS.forEach((f) => { settingsBase.energy[f] = now.energy[f]; });
    syncDirty();
  }
  energyCurrency = settingsCurrency(s);
  if (lastCounter) renderCounter(lastCounter);
}

async function deleteTariff(btn) {
  const id = btn.dataset.id;
  if (!tariffArmed || tariffArmed.id !== id) {
    disarmTariff();
    btn.textContent = "Really delete?";
    btn.classList.add("armed");
    tariffArmed = { id, timer: setTimeout(disarmTariff, 5000) };
    return;
  }
  disarmTariff();
  btn.disabled = true;
  setTariffMsg("Deleting…");
  try {
    const res = await fetch("/api/tariffs/" + encodeURIComponent(id), {
      method: "DELETE",
      headers: { "X-Requested-With": "fetch" },
    });
    const body = await res.json().catch(() => null);
    if (!res.ok || !body) {
      setTariffMsg((body && body.error) || "Failed to delete", true);
      loadTariffs();
      return;
    }
    renderTariffs(body.tariffs || []);
    applyTariffSettings(body.settings);
    const n = body.recalculated_hours || 0;
    setTariffMsg(`Recalculated ${n} hour${n === 1 ? "" : "s"} of open months; closed months unchanged`);
    loadEnergy(historyPeriod);
  } catch (_) {
    setTariffMsg("No connection to the server", true);
  } finally {
    btn.disabled = false;
  }
}

function initSettings() {
  $("#tariff-history").addEventListener("click", (e) => {
    const btn = e.target.closest(".tariff-delete");
    if (btn) deleteTariff(btn);
  });
  initTimezoneSelect();
  const form = $("#settings-form");
  form.addEventListener("submit", saveSettings);
  form.addEventListener("input", syncDirty);
  $("#settings-discard").addEventListener("click", () => { if (settingsData) fillSettingsForm(settingsData); });
  $("#agent-add").addEventListener("click", () => {
    $("#agent-list").insertAdjacentHTML("beforeend", agentRowHTML(""));
    syncGPUSettings();
    $("#agent-list .agent-row:last-child input").focus();
  });
  $("#agent-check").addEventListener("click", checkAgents);
  $("#card-list").addEventListener("click", (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    const row = btn.closest(".card-row");
    if (btn.matches(".card-remove")) {
      if (row.querySelector(".card-confirm")) closeCardRemove();
      else openCardRemove(row);
    } else if (btn.matches("[data-cancel]")) {
      closeCardRemove();
      row.querySelector(".card-remove").focus();
    } else removeCard(row, btn.dataset.into);
  });
  $("#agent-list").addEventListener("input", syncGPUSettings);
  $("#agent-list").addEventListener("click", (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    const row = btn.closest(".agent-row");
    if (btn.matches(".agent-update")) {
      updateAgent(row.querySelector("[data-agent]").value.trim());
      return;
    }
    row.remove();
    syncDirty();
  });
  $("#set-energy-two_zone").addEventListener("change", syncTwoZone);
  $("#set-energy-currency").addEventListener("change", syncTwoZone);
  $("#tz-browser").addEventListener("click", () => {
    let tz = "";
    try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch (_) {}
    if (!tz) { setSettingsStatus("The browser does not report its time zone", true); return; }
    selectTimezone(tz);
    syncDirty();
  });
}

function applyUITimezone(tz) {
  if (!setUITimezone(tz)) return;
  if (charts.cpu) rebuildCharts();
  if (lastCounter) renderCounter(lastCounter);
  if (lastEnergy) renderEnergy(lastEnergy.data, lastEnergy.months, lastEnergy.period);
  if (lastTariffs) renderTariffs(lastTariffs);
  if (!$("#period-form").hidden) {
    cal.data.clear();
    cal.loaded.clear();
    renderCal();
  }
}

async function initUITimezone() {
  try {
    const res = await fetch("/api/settings");
    if (!res.ok) { applyOverviewCard(null); return; }
    const body = await res.json();
    applyUITimezone(body.settings && body.settings.timezone);
    applyCardPrefs(body.settings && body.settings.gpu_cards);
    applyOverviewCard(body.settings);
    setVMTab(body.settings && body.settings.vm_tab);
    applyTab(currentTab());
  } catch (_) {
    applyOverviewCard(null);
  }
}

function bootData() {
  try { return JSON.parse($("#boot").textContent) || {}; } catch (_) { return {}; }
}

function applyBoot(boot) {
  $("#version").textContent = boot.version || "";
  if (boot.settings) {
    applyUITimezone(boot.settings.timezone);
    applyCardPrefs(boot.settings.gpu_cards);
    applyOverviewCard(boot.settings);
  } else initUITimezone();
  if (boot.energy) {
    energyCurrency = boot.energy.has_tariff ? boot.energy.currency || "" : "";
    renderEnergyCard(boot.energy);
  }
  if (boot.snapshot) applySnapshot(boot.snapshot);
  renderCoreSlots(boot.cores);
}

const boot = bootData();
setVMTab(boot.settings && boot.settings.vm_tab);
initTheme();
initSettings();
initHealth();
initKeyboard();
initCounter();
initEnergy();
initVMs();
initTabs();
initDiskModal();
initProcSort();
initProcModal();
initProcSearch();
try { applyBoot(boot); } finally { document.documentElement.classList.remove("booting"); }
initStreams();
initHistory();
