// Shared behaviour for every page: API calls, toasts, dialogs, tooltips,
// in-place progress updates, done toggles, settings and PWA install.

export async function api(url, body, method = "POST") {
  const opts = { method, headers: { Accept: "application/json" } };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(url, opts);
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `Request failed (${res.status})`);
  return data;
}

const ICON = (name) => `<svg class="i" aria-hidden="true"><use href="#i-${name}"/></svg>`;

export function toast(message, { error = false, action, onAction, timeout = 4500 } = {}) {
  const box = document.getElementById("toasts");
  if (!box) return;
  const el = document.createElement("div");
  el.className = "toast" + (error ? " err" : "");
  el.setAttribute("role", error ? "alert" : "status");
  el.innerHTML = ICON(error ? "alert" : "check") + "<span></span>";
  el.querySelector("span").textContent = message;
  const close = () => { el.classList.add("out"); setTimeout(() => el.remove(), 180); };
  if (action) {
    const b = document.createElement("button");
    b.type = "button";
    b.textContent = action;
    b.addEventListener("click", () => { close(); onAction?.(); });
    el.append(b);
  }
  box.append(el);
  if (box.children.length > 3) box.firstElementChild.remove();
  setTimeout(close, timeout);
  return close;
}

export const fmtClock = (sec) => {
  sec = Math.max(0, Math.round(sec));
  const h = Math.floor(sec / 3600), m = Math.floor(sec / 60) % 60, s = sec % 60;
  return (h ? `${h}:${String(m).padStart(2, "0")}` : `${m}`) + `:${String(s).padStart(2, "0")}`;
};

export const fmtDur = (sec) => {
  sec = Math.max(0, Math.round(sec));
  const h = Math.floor(sec / 3600), m = Math.floor(sec / 60) % 60, s = sec % 60;
  if (h) return `${h}h ${String(m).padStart(2, "0")}m`;
  if (m) return `${m}m ${String(s).padStart(2, "0")}s`;
  return `${s}s`;
};

// ---- progress painting ----

function bindRoot(root, p) {
  const own = (el) => el.closest("[data-progress], [data-nav-course]") === root;
  root.querySelectorAll("[data-bind]").forEach((el) => {
    if (!own(el)) return;
    const k = el.dataset.bind;
    if (k === "bar") el.style.width = Math.min(100, p.percent) + "%";
    else if (k in p) el.textContent = p[k];
  });
  root.querySelectorAll("[data-ring]").forEach((c) => {
    if (!own(c)) return;
    c.style.strokeDashoffset = 100 - Math.min(100, p.percent);
    c.closest("svg")?.classList.toggle("full", p.percent >= 100);
  });
  root.classList.toggle("complete", !!p.complete);
}

/** Repaint every view of a course's and section's progress. */
export function paint(data) {
  if (!data) return;
  if (data.course) {
    document.querySelectorAll(`[data-progress="course"][data-course="${data.courseId}"], [data-nav-course="${data.courseId}"]`)
      .forEach((r) => bindRoot(r, data.course));
  }
  if (data.section) {
    document.querySelectorAll(`[data-progress="section"][data-section="${data.sectionId}"]`).forEach((r) => bindRoot(r, data.section));
  }
}

/** Reflect a lecture's done state everywhere it is shown. */
export function setLectureDone(id, done) {
  document.querySelectorAll(`[data-lecture-row="${id}"]`).forEach((row) => {
    row.classList.toggle("done", done);
    if (done) row.querySelectorAll("[data-partial]").forEach((p) => p.remove());
  });
  document.querySelectorAll(`form.js-done[data-id="${id}"]`).forEach((f) => {
    f.elements.done.value = done ? "0" : "1";
    const b = f.querySelector("button");
    if (b.hasAttribute("aria-checked")) {
      b.setAttribute("aria-checked", String(done));
      if (done) { b.classList.remove("pop"); void b.offsetWidth; b.classList.add("pop"); }
    }
    if (b.hasAttribute("aria-pressed")) b.setAttribute("aria-pressed", String(done));
  });
}

export async function toggleLecture(id, done, { quiet = false } = {}) {
  const data = await api(`/lectures/${id}/done`, { done });
  setLectureDone(id, done);
  paint(data);
  document.dispatchEvent(new CustomEvent("lecture-done", { detail: { id, done } }));
  if (!quiet) {
    toast(done ? "Marked as done" : "Marked as not done", {
      action: "Undo", onAction: () => toggleLecture(id, !done, { quiet: true }).catch((e) => toast(e.message, { error: true })),
    });
  }
  return data;
}

document.addEventListener("submit", async (e) => {
  const f = e.target;
  if (f.matches("form.js-done")) {
    e.preventDefault();
    const done = f.elements.done.value === "1";
    try { await toggleLecture(Number(f.dataset.id), done); } catch (err) { toast(err.message, { error: true }); }
    return;
  }
  if (f.matches("form.js-section")) {
    e.preventDefault();
    const done = f.elements.done.value === "1";
    const sid = f.dataset.id;
    const rows = [...document.querySelectorAll(`[data-section="${sid}"] [data-lecture-row]`)];
    const changed = rows.filter((r) => r.classList.contains("done") !== done).map((r) => Number(r.dataset.lectureRow));
    if (!changed.length) { toast(done ? "Every lecture here is already done" : "Nothing to reset"); return; }
    try {
      const data = await api(f.action, { done });
      changed.forEach((id) => setLectureDone(id, done));
      paint(data);
      toast(done ? `Marked ${changed.length} ${changed.length === 1 ? "lecture" : "lectures"} done` : `Reset ${changed.length} ${changed.length === 1 ? "lecture" : "lectures"}`, {
        action: "Undo",
        onAction: async () => {
          try { for (const id of changed) await toggleLecture(id, !done, { quiet: true }); }
          catch (err) { toast(err.message, { error: true }); }
        },
      });
    } catch (err) { toast(err.message, { error: true }); }
    return;
  }
  if (f.dataset.confirm && !confirm(f.dataset.confirm)) { e.preventDefault(); return; }
  if (f.dataset.busy) {
    const b = f.querySelector("button:not([type=button])");
    if (b) { b.setAttribute("aria-busy", "true"); b.lastChild.textContent = " " + f.dataset.busy; }
  }
});

// ---- dialogs, flash, print ----

document.addEventListener("click", (e) => {
  const open = e.target.closest("[data-open]");
  if (open) {
    const d = document.getElementById(open.dataset.open);
    if (d?.showModal) { d.showModal(); d.querySelector("input:not([type=hidden])")?.focus(); }
    return;
  }
  if (e.target.closest("[data-close]")) { e.target.closest("dialog")?.close(); return; }
  if (e.target.matches("dialog")) { e.target.close(); return; } // backdrop click
  if (e.target.closest("[data-dismiss]")) { e.target.closest(".flash")?.remove(); return; }
  if (e.target.closest("[data-print]")) { window.print(); return; }
  // close open popover menus when clicking elsewhere
  document.querySelectorAll("details.menu[open], details.table-toggle[open]").forEach((d) => { if (!d.contains(e.target)) d.open = false; });
});
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") document.querySelectorAll("details.menu[open], details.table-toggle[open]").forEach((d) => (d.open = false));
});

// Flash messages come from ?msg= / ?err=; drop them from the URL so a reload doesn't repeat them.
if (location.search.match(/[?&](msg|err)=/)) {
  const u = new URL(location.href);
  u.searchParams.delete("msg"); u.searchParams.delete("err");
  history.replaceState(null, "", u.pathname + u.search + u.hash);
}

// ---- tooltips (data-tip) ----

let tip;
function showTip(el) {
  if (!el.dataset.tip) return;
  tip ??= Object.assign(document.createElement("div"), { className: "tooltip", role: "tooltip" });
  tip.textContent = el.dataset.tip;
  document.body.append(tip);
  const r = el.getBoundingClientRect();
  const half = tip.offsetWidth / 2 + 8;
  tip.style.left = Math.min(Math.max(r.left + r.width / 2, half), innerWidth - half) + "px";
  tip.style.top = Math.max(r.top, tip.offsetHeight + 12) + "px";
}
const hideTip = () => tip?.remove();
document.addEventListener("pointerover", (e) => { const el = e.target.closest?.("[data-tip]"); if (el) showTip(el); });
document.addEventListener("pointerout", (e) => { if (e.target.closest?.("[data-tip]")) hideTip(); });
document.addEventListener("focusin", (e) => { const el = e.target.closest?.("[data-tip]"); if (el) showTip(el); });
document.addEventListener("focusout", hideTip);
addEventListener("scroll", hideTip, { passive: true });

// ---- settings: save on change ----

const theme = (v) => document.documentElement.setAttribute("data-theme", v);
document.querySelectorAll("[data-setting]").forEach((input) => {
  input.addEventListener("change", async () => {
    const key = input.dataset.setting;
    let value = input.type === "checkbox" ? input.checked : input.value;
    if (key === "daily_goal_min" && (value === "" || Number(value) < 0)) return;
    try {
      await api("/api/settings", { [key]: value });
      if (key === "theme") theme(value);
      toast("Saved");
    } catch (err) { toast(err.message, { error: true }); }
  });
});
document.querySelectorAll("form[data-settings-form]").forEach((f) => f.addEventListener("submit", (e) => {
  if (f.querySelector("[data-setting]")) { e.preventDefault(); f.querySelector("[data-setting]").dispatchEvent(new Event("change")); }
}));

// ---- PWA ----

if ("serviceWorker" in navigator && (location.protocol === "https:" || location.hostname === "localhost" || location.hostname === "127.0.0.1")) {
  navigator.serviceWorker.register("/sw.js").catch(() => {});
}
let deferredInstall;
addEventListener("beforeinstallprompt", (e) => {
  e.preventDefault();
  deferredInstall = e;
  const b = document.getElementById("install-btn");
  if (b) b.hidden = false;
});
document.getElementById("install-btn")?.addEventListener("click", async () => {
  if (!deferredInstall) return;
  deferredInstall.prompt();
  await deferredInstall.userChoice;
  deferredInstall = null;
  document.getElementById("install-btn").hidden = true;
});

// Heatmaps and wide tables open scrolled to their most recent end.
document.querySelectorAll(".heatmap-scroll").forEach((el) => { el.scrollLeft = el.scrollWidth; });
