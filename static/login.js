"use strict";
(() => {
  const $ = (sel) => document.querySelector(sel);
  const input = $("#password"), error = $("#login-error"), submit = $("#submit"), reveal = $("#reveal");

  const fail = (text) => {
    error.textContent = text;
    input.setAttribute("aria-invalid", "true");
    input.select();
    input.focus();
  };

  reveal.addEventListener("click", () => {
    const show = input.type === "password";
    input.type = show ? "text" : "password";
    reveal.setAttribute("aria-pressed", String(show));
    reveal.setAttribute("aria-label", show ? "Hide password" : "Show password");
    input.focus();
  });

  input.addEventListener("input", () => {
    error.textContent = "";
    input.removeAttribute("aria-invalid");
  });

  $("#login").addEventListener("submit", async (e) => {
    e.preventDefault();
    if (!input.value) { fail("Enter the password"); return; }
    submit.disabled = true;
    submit.textContent = "Checking…";
    try {
      const res = await fetch("/api/auth/login", {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Requested-With": "fetch" },
        body: JSON.stringify({ password: input.value }),
      });
      if (res.ok) { location.reload(); return; }
      const body = await res.json().catch(() => ({}));
      fail(body.error || "Could not log in");
    } catch (_) {
      fail("No connection to the server");
    }
    submit.disabled = false;
    submit.textContent = "Log in";
  });
})();
