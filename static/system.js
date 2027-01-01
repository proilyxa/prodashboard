"use strict";
(() => {
  const POST = { method: "POST", headers: { "X-Requested-With": "fetch" } };

  let passwordSet = null;
  let update = null;
  let updating = false;

  async function call(url, options) {
    const res = await fetch(url, options);
    const body = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(body.error || "The server refused the request");
    return body;
  }

  async function loadAccess() {
    try { renderAccess((await call("/api/auth")).enabled); } catch (_) {}
  }

  function renderAccess(enabled) {
    passwordSet = enabled;
    $("#password-hint").textContent = enabled
      ? "Asked once in every browser"
      : "Not set: anyone on your network can open this page and change settings";
    $("#password-set").textContent = enabled ? "Change" : "Set password";
    $("#password-remove").hidden = !enabled;
    document.querySelectorAll("[data-with-password]").forEach((el) => { el.hidden = !enabled; });
  }

  const dialog = $("#password-dialog");
  const passwordForm = $("#password-form");
  let removing = false;

  function openPasswordDialog(remove) {
    removing = remove;
    passwordForm.reset();
    $("#password-error").textContent = "";
    $("#password-title").textContent = remove ? "Remove password" : passwordSet ? "Change password" : "Set password";
    $("#password-current-row").hidden = !passwordSet;
    $("#password-new-rows").hidden = remove;
    $("#password-save").textContent = remove ? "Remove" : "Save";
    $("#password-note").textContent = remove
      ? "Anyone on your network will be able to open this page"
      : "Other browsers will have to log in again";
    dialog.showModal();
    (passwordSet ? $("#password-current") : $("#password-new")).focus();
  }

  async function savePassword(e) {
    e.preventDefault();
    const next = removing ? "" : $("#password-new").value;
    const error = $("#password-error");
    if (!removing && !next) { error.textContent = "Enter a new password"; return; }
    if (!removing && next !== $("#password-repeat").value) { error.textContent = "The passwords do not match"; return; }
    const save = $("#password-save");
    save.disabled = true;
    try {
      const body = await call("/api/auth/password", {
        method: "PUT",
        headers: { "Content-Type": "application/json", "X-Requested-With": "fetch" },
        body: JSON.stringify({ current: $("#password-current").value, new: next }),
      });
      renderAccess(body.enabled);
      dialog.close();
    } catch (err) {
      error.textContent = err.message;
    }
    save.disabled = false;
  }

  async function logout() {
    try {
      await call("/api/auth/logout", POST);
      location.reload();
    } catch (err) {
      setSettingsStatus(err.message, true);
    }
  }

  async function loadUpdate() {
    if (updating) return;
    let state;
    try { state = await call("/api/update"); } catch (_) { return; }
    if (updating) return;
    renderUpdate(state);
    if (state.busy) followUpdate(async () => {});
  }

  function renderUpdate(state) {
    update = state;
    const latest = state.latest;
    setAgentLatest(latest);
    const fresh = state.available && latest;
    document.documentElement.toggleAttribute("data-update", !!fresh);
    const notes = fresh ? ` · <a href="${escapeHTML(latest.url)}" target="_blank" rel="noopener">What's new</a>` : "";
    let title = "No update found yet";
    let hint = "";
    if (state.mode === "dev") {
      title = "Development build";
      hint = "Only release builds can update";
    } else if (fresh) {
      title = `${latest.version} is available`;
      hint = state.mode === "docker"
        ? `Run next to your compose file: <code>docker compose pull && docker compose up -d</code>`
        : `Now ${escapeHTML(state.current)}. The server restarts, history and settings stay`;
    } else if (latest) {
      title = "You have the latest version";
      hint = "Checked " + escapeHTML(fmtDateTime(state.checked_at));
    } else if (justUpdated(state.current)) {
      title = `Updated to ${state.current}`;
    }
    $("#update-title").innerHTML = escapeHTML(title) + notes;
    $("#update-hint").innerHTML = hint;
    $("#update-error").textContent = state.error || "";
    $("#update-install").hidden = !(fresh && state.mode === "native");
    $("#update-check").hidden = state.mode === "dev";
  }

  async function checkUpdate() {
    const btn = $("#update-check");
    btn.disabled = true;
    btn.textContent = "Checking…";
    try { renderUpdate(await call("/api/update/check", POST)); } catch (err) { $("#update-error").textContent = err.message; }
    btn.disabled = false;
    btn.textContent = "Check now";
  }

  function updateProgressView(state, version, lastStep) {
    const p = state ? state.progress || {} : {};
    if (!state && lastStep === "download") return { text: "No connection to the server, still trying", percent: null };
    if (!state || p.step === "restart") return { text: "Step 3 of 3 · Restarting, the page will reload by itself", percent: null };
    if (p.step === "install") return { text: `Step 2 of 3 · Checking and installing ${version}`, percent: null };
    const size = p.done ? " · " + fmtBytes(p.done) + (p.total ? " of " + fmtBytes(p.total) : "") : "";
    return { text: `Step 1 of 3 · Downloading ${version}${size}`, percent: p.total ? Math.floor(p.done / p.total * 100) : null };
  }

  function showProgress(view) {
    const bar = $("#update-progress");
    bar.hidden = !view;
    if (!view) return;
    const known = view.percent !== null;
    bar.classList.toggle("waiting", !known);
    bar.firstElementChild.style.width = known ? view.percent + "%" : "";
    if (known) bar.setAttribute("aria-valuenow", view.percent);
    else bar.removeAttribute("aria-valuenow");
    $("#update-hint").textContent = view.text;
  }

  function installUpdate() {
    return followUpdate(() => call("/api/update", POST));
  }

  async function followUpdate(start) {
    if (updating) return;
    const from = update.current;
    const version = update.latest ? update.latest.version : "the new version";
    updating = true;
    $("#update-install").disabled = $("#update-check").disabled = true;
    $("#update-error").textContent = "";
    $("#update-title").textContent = `Updating ${from} to ${version}`;
    showProgress(updateProgressView({}, version));
    let failure = "";
    try {
      await start();
      failure = await waitForUpdate(from, version);
    } catch (err) {
      failure = err.message;
    }
    if (!failure) { location.reload(); return; }
    updating = false;
    $("#update-install").disabled = $("#update-check").disabled = false;
    showProgress(null);
    await loadUpdate();
    $("#update-error").textContent = failure;
  }

  async function waitForUpdate(from, version) {
    let step = "";
    for (const deadline = Date.now() + 12 * 60e3; Date.now() < deadline;) {
      await new Promise((done) => setTimeout(done, 400));
      let state = null;
      try { state = await call("/api/update"); } catch (_) {}
      if (state && state.current !== from) {
        try { sessionStorage.setItem("updated", state.current); } catch (_) {}
        return "";
      }
      if (state && !state.busy) return state.error || "The update did not finish. Try again";
      if (state && state.progress) step = state.progress.step;
      showProgress(updateProgressView(state, version, step));
    }
    return "The server does not answer. Check its log";
  }

  function justUpdated(current) {
    try { return sessionStorage.getItem("updated") === current; } catch (_) { return false; }
  }

  function openPanel() {
    if (currentTab() !== "settings") return;
    const panel = document.documentElement.dataset.settings;
    if (panel === "general") loadAccess();
    if (panel === "about") loadUpdate();
  }

  $("#password-set").addEventListener("click", () => openPasswordDialog(false));
  $("#password-remove").addEventListener("click", () => openPasswordDialog(true));
  $("#password-cancel").addEventListener("click", () => dialog.close());
  passwordForm.addEventListener("submit", savePassword);
  $("#logout").addEventListener("click", logout);
  $("#update-check").addEventListener("click", checkUpdate);
  $("#update-install").addEventListener("click", installUpdate);
  window.addEventListener("hashchange", openPanel);
  openPanel();
  loadUpdate();
})();
