"use strict";
(() => {
  const POST = { method: "POST", headers: { "X-Requested-With": "fetch" } };

  let passwordSet = null;
  let update = null;
  let following = false;
  const SILENCE_MS = 5 * 60e3;

  async function call(url, options) {
    const res = await fetch(url, options);
    const body = await res.json().catch(() => ({}));
    if (!res.ok) throw Object.assign(new Error(body.error || "The server refused the request"), { refused: res.status < 500 });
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

  async function updateCall(url, options) {
    const state = await call(url, Object.assign({ signal: AbortSignal.timeout(30e3) }, options));
    if (!state.current) throw new Error("The server's answer was cut off");
    return state;
  }

  async function loadUpdate() {
    try { receiveUpdate(await updateCall("/api/update")); } catch (_) {}
  }

  function receiveUpdate(state) {
    if (following) return;
    renderUpdate(state);
    if (state.busy || state.confirming) followUpdate(state);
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
    let state = null, failure = "";
    try { state = await updateCall("/api/update/check", POST); } catch (err) { failure = err.message; }
    if (state) agentCheckError = "";
    if (following) return;
    btn.disabled = false;
    btn.textContent = "Check now";
    if (state) receiveUpdate(state);
    else $("#update-error").textContent = failure;
  }

  function updateProgressView(state, last) {
    const p = (state || last).progress || {};
    if ((state || last).confirming) return { phase: `Step 3 of 3 · ${(state || last).current} is running, making sure it stays up`, size: "", percent: null };
    if (!state && p.step !== "install" && p.step !== "restart") return { phase: "No connection to the server, still trying", size: "", percent: null };
    if (!state || p.step === "restart") return { phase: "Step 3 of 3 · Restarting, the page will reload by itself", size: "", percent: null };
    if (p.step === "install") return { phase: `Step 2 of 3 · Checking and installing ${p.version}`, size: "", percent: null };
    return {
      phase: "Step 1 of 3 · Downloading" + (p.version ? " " + p.version : ""),
      size: p.done ? " · " + fmtBytes(p.done) + (p.total ? " of " + fmtBytes(p.total) : "") : "",
      percent: p.total ? Math.floor(p.done / p.total * 100) : null,
    };
  }

  function showProgress(view) {
    $("#update-progress").hidden = !view;
    if (!view) return;
    $("#update-hint").textContent = "";
    if ($("#update-phase").textContent !== view.phase) $("#update-phase").textContent = view.phase;
    $("#update-size").textContent = view.size;
    const bar = $("#update-bar");
    const known = view.percent !== null;
    bar.classList.toggle("waiting", !known);
    bar.firstElementChild.style.width = known ? view.percent + "%" : "";
    if (known) bar.setAttribute("aria-valuenow", view.percent);
    else bar.removeAttribute("aria-valuenow");
  }

  function setFollowing(on) {
    following = on;
    $("#update-install").disabled = $("#update-check").disabled = on;
    $("#update-check").textContent = "Check now";
    if (!on) showProgress(null);
  }

  function showUpdating(state, last) {
    const version = last.progress && last.progress.version;
    $("#update-title").textContent = last.confirming ? `Updated to ${last.current}`
      : `Updating ${last.current}` + (version ? ` to ${version}` : "");
    showProgress(updateProgressView(state, last));
  }

  async function installUpdate() {
    if (following) return;
    const before = update;
    setFollowing(true);
    $("#update-error").textContent = "";
    showUpdating(before, before);
    let state = before;
    try {
      state = await updateCall("/api/update", POST);
    } catch (err) {
      if (err.refused) { endUpdate(before, err.message); return; }
    }
    followUpdate(state);
  }

  function endUpdate(state, failure) {
    setFollowing(false);
    renderUpdate(state);
    if (failure) $("#update-error").textContent = failure;
  }

  async function followUpdate(first) {
    setFollowing(true);
    let last = first;
    let heard = Date.now();
    showUpdating(first, last);
    for (;;) {
      await new Promise((done) => setTimeout(done, 400));
      let state = null;
      try { state = await updateCall("/api/update", { signal: AbortSignal.timeout(5e3) }); } catch (_) {}
      if (state) {
        heard = Date.now();
        if (state.current !== first.current) { finishUpdate(state); return; }
        if (!state.busy && !state.confirming) {
          if (!first.confirming) { endUpdate(state, state.error || "The update did not finish. Try again"); return; }
          endUpdate(state);
          if (!state.error) $("#update-title").textContent = `Updated to ${state.current}`;
          return;
        }
        last = state;
      } else if (Date.now() - heard > SILENCE_MS) {
        endUpdate(last, "The server does not answer. Check its log");
        return;
      }
      showUpdating(state, last);
    }
  }

  function finishUpdate(state) {
    if (!settingsDirty && !document.querySelector("dialog[open]")) { location.reload(); return; }
    endUpdate(state);
    $("#update-title").textContent = `The server now runs ${state.current}`;
    $("#update-hint").textContent = "Finish your changes, then reload the page";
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
