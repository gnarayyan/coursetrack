// Watch page: resume, heartbeat, speed, subtitles, up-next, keyboard, tabs.
import { api, toast, paint, setLectureDone, toggleLecture, fmtClock, fmtDur } from "./core.js";
import { initNotes } from "./notes.js";

const cfg = JSON.parse(document.getElementById("cfg").textContent);
const prefs = JSON.parse(document.getElementById("prefs").textContent);
const video = document.getElementById("player");
const wrap = document.getElementById("player-wrap");
const speedSel = document.getElementById("speed");
const subsSel = document.getElementById("subs");
const timeLeft = document.querySelector("#time-left span");
let done = cfg.done;

// ---------- tabs ----------
const tabs = [...document.querySelectorAll('[role="tab"]')];
export function selectTab(id) {
  tabs.forEach((t) => {
    const on = t.id === id;
    t.setAttribute("aria-selected", String(on));
    t.tabIndex = on ? 0 : -1;
    document.getElementById(t.getAttribute("aria-controls")).hidden = !on;
  });
  sessionStorage.setItem("ct:tab", id);
}
tabs.forEach((t, i) => {
  t.addEventListener("click", () => selectTab(t.id));
  t.addEventListener("keydown", (e) => {
    const d = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
    if (d) { const n = tabs[(i + d + tabs.length) % tabs.length]; selectTab(n.id); n.focus(); }
  });
});
const hashTab = { "#notes": "tab-notes", "#resources": "tab-resources" }[location.hash];
const savedTab = hashTab || sessionStorage.getItem("ct:tab");
if (savedTab && document.getElementById(savedTab)) selectTab(savedTab);

// ---------- curriculum ----------
const cur = document.getElementById("curriculum");
if (matchMedia("(max-width: 1100px)").matches) cur.open = false;
else {
  cur.querySelector(".cur-head").addEventListener("click", (e) => e.preventDefault()); // always open on desktop
  const body = cur.querySelector(".cur-body"), here = cur.querySelector("a[aria-current]");
  if (here) body.scrollTop = here.offsetTop - body.offsetTop - body.clientHeight / 2 + here.offsetHeight / 2;
}

// ---------- resume ----------
video.addEventListener("loadedmetadata", () => {
  const dur = video.duration || cfg.durationMs / 1000;
  let start = cfg.startMs / 1000;
  if (!cfg.explicitStart && (start < 5 || start > dur - 10)) start = 0;
  if (start > 0) {
    video.currentTime = start;
    if (!cfg.explicitStart) toast(`Resumed at ${fmtClock(start)}`, { action: "Start over", onAction: () => { video.currentTime = 0; } });
  }
  applySubs(initialSub());
  updateTimeLeft();
  video.play().catch(() => {}); // may need a click if the browser blocks autoplay
}, { once: true });

// ---------- heartbeat ----------
const hbURL = `/api/lectures/${cfg.id}/heartbeat`;
let lastT = null, lastWall = 0, media = 0, wall = 0, lastSent = -1, sending = false;

video.addEventListener("timeupdate", () => {
  const t = video.currentTime, now = performance.now();
  if (!video.paused && !video.seeking && lastT !== null) {
    const dt = t - lastT, dw = (now - lastWall) / 1000;
    if (dt > 0 && dt < 3 * Math.max(1, video.playbackRate)) media += dt;
    if (dw > 0 && dw < 3) wall += dw;
  }
  lastT = t; lastWall = now;
  updateTimeLeft();
});
video.addEventListener("seeking", () => { lastT = null; });
video.addEventListener("play", () => { lastT = null; });
video.addEventListener("pause", () => { lastT = null; flush(); });

function body() {
  return { positionMs: Math.round(video.currentTime * 1000), mediaMs: Math.round(media * 1000), wallMs: Math.round(wall * 1000) };
}
async function flush(beacon = false) {
  const b = body();
  if (!b.mediaMs && !b.wallMs && b.positionMs === lastSent) return;
  media = 0; wall = 0; lastSent = b.positionMs;
  if (beacon) {
    navigator.sendBeacon(hbURL, new Blob([JSON.stringify(b)], { type: "application/json" }));
    return;
  }
  if (sending) { media += b.mediaMs / 1000; wall += b.wallMs / 1000; return; }
  sending = true;
  try {
    const res = await api(hbURL, b);
    paint(res);
    if (res.justCompleted && !done) {
      done = true;
      setLectureDone(cfg.id, true);
      toast("Lecture completed", { action: "Undo", onAction: () => toggleLecture(cfg.id, false, { quiet: true }) });
    }
  } catch {
    media += b.mediaMs / 1000; wall += b.wallMs / 1000; // retry with the next beat
  } finally { sending = false; }
}
setInterval(() => { if (!video.paused) flush(); }, 10_000);
document.addEventListener("visibilitychange", () => { if (document.visibilityState === "hidden") flush(true); });
addEventListener("pagehide", () => flush(true));
document.addEventListener("lecture-done", (e) => { if (e.detail.id === cfg.id) done = e.detail.done; });

// ---------- speed ----------
const SPEEDS = [...speedSel.options].map((o) => Number(o.value));
function setSpeed(r, save = true) {
  r = Math.min(2, Math.max(0.5, Math.round(r * 100) / 100));
  video.playbackRate = r; video.defaultPlaybackRate = r;
  if (![...speedSel.options].some((o) => Number(o.value) === r)) speedSel.add(new Option(r + "×", r));
  speedSel.value = String(r);
  updateTimeLeft();
  if (save) api("/api/settings", { speed: String(r) }).catch(() => {});
}
setSpeed(prefs.speed || 1, false);
speedSel.addEventListener("change", () => setSpeed(Number(speedSel.value)));
function stepSpeed(dir) {
  const r = video.playbackRate;
  const next = dir > 0 ? SPEEDS.find((s) => s > r + 0.001) : [...SPEEDS].reverse().find((s) => s < r - 0.001);
  if (next) { setSpeed(next); toast(`Speed ${next}×`, { timeout: 1200 }); }
}

function updateTimeLeft() {
  const dur = video.duration || cfg.durationMs / 1000;
  const left = (dur - video.currentTime) / (video.playbackRate || 1);
  timeLeft.textContent = video.playbackRate !== 1 ? `${fmtDur(left)} left at ${video.playbackRate}×` : `${fmtDur(left)} left`;
}

// ---------- subtitles ----------
const tracks = () => [...video.textTracks];
function initialSub() {
  const want = (prefs.subLang || "off").toLowerCase();
  if (want === "off") return -1;
  const els = [...video.querySelectorAll("track")];
  return els.findIndex((t) => (t.dataset.lang || "").toLowerCase().startsWith(want));
}
function applySubs(i, save = false) {
  tracks().forEach((t, k) => { t.mode = k === i ? "showing" : "disabled"; });
  if (subsSel) subsSel.value = i < 0 ? "off" : String(i);
  if (save) {
    const el = video.querySelectorAll("track")[i];
    const lang = i < 0 ? "off" : (el?.dataset.lang || "").split(/[_-]/)[0].toLowerCase() || "off";
    api("/api/settings", { sub_lang: lang }).catch(() => {});
  }
}
subsSel?.addEventListener("change", () => applySubs(subsSel.value === "off" ? -1 : Number(subsSel.value), true));
function cycleSubs() {
  const n = tracks().length;
  if (!n) { toast("No subtitles for this lecture", { timeout: 1500 }); return; }
  const cur = tracks().findIndex((t) => t.mode === "showing");
  const next = cur + 1 >= n ? -1 : cur + 1;
  applySubs(next, true);
  toast(next < 0 ? "Subtitles off" : `Subtitles: ${tracks()[next].label}`, { timeout: 1200 });
}

// ---------- up next ----------
const upnext = document.getElementById("upnext");
let countdown;
video.addEventListener("ended", () => {
  flush();
  upnext.hidden = false;
  const go = document.getElementById("upnext-go");
  const count = document.getElementById("upnext-count");
  if (cfg.next && prefs.autonext && go) {
    let n = 5;
    count.textContent = `in ${n}`;
    countdown = setInterval(() => {
      n -= 1;
      count.textContent = `in ${n}`;
      if (n <= 0) { clearInterval(countdown); location.href = cfg.next.url; }
    }, 1000);
  }
  (go || document.getElementById("upnext-cancel"))?.focus();
});
document.getElementById("upnext-cancel")?.addEventListener("click", () => {
  clearInterval(countdown);
  upnext.hidden = true;
  document.getElementById("upnext-count").textContent = "";
});
video.addEventListener("play", () => { clearInterval(countdown); upnext.hidden = true; });

// ---------- keyboard ----------
const notes = initNotes({ video, lectureId: cfg.id, selectTab });
function seek(d) { video.currentTime = Math.min(Math.max(0, video.currentTime + d), video.duration || Infinity); }
document.addEventListener("keydown", (e) => {
  if (e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented) return;
  const t = e.target;
  if (t.closest?.("input, textarea, select, [contenteditable=true]")) return;
  if (document.querySelector("dialog[open]") && e.key !== "?") return;
  const onVideo = t === video, onButton = t.closest?.("button, a, summary");
  const k = e.key.length === 1 ? e.key.toLowerCase() : e.key;
  const handled = () => e.preventDefault();
  switch (k) {
    case " ": if (onVideo || onButton) return; handled(); video.paused ? video.play() : video.pause(); break;
    case "k": handled(); video.paused ? video.play() : video.pause(); break;
    case "ArrowLeft": if (onVideo) return; handled(); seek(-5); break;
    case "ArrowRight": if (onVideo) return; handled(); seek(5); break;
    case "j": handled(); seek(-10); break;
    case "l": handled(); seek(10); break;
    case ",": case "<": handled(); stepSpeed(-1); break;
    case ".": case ">": handled(); stepSpeed(1); break;
    case "n": if (cfg.next) { handled(); location.href = cfg.next.url; } break;
    case "p": if (cfg.prev) { handled(); location.href = cfg.prev.url; } break;
    case "d": handled(); toggleLecture(cfg.id, !done).catch((err) => toast(err.message, { error: true })); break;
    case "m": handled(); notes.startNote(); break;
    case "c": handled(); cycleSubs(); break;
    case "f": handled(); document.fullscreenElement ? document.exitFullscreen() : wrap.requestFullscreen?.(); break;
    case "?": handled(); document.getElementById("help-dialog").showModal(); break;
  }
});
