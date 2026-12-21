// Service worker: cache the app shell so the UI opens instantly; pages,
// API calls and videos always come from the local server.
const ASSETS = "__ASSETS__"; // versioned static path, filled in by the server
const CACHE = "ct-shell-" + ASSETS.split("/").pop();
const SHELL = ["app.css", "core.js", "course.js", "player.js", "notes.js", "icon.svg"].map((f) => `${ASSETS}/${f}`);

self.addEventListener("install", (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(SHELL)).then(() => self.skipWaiting()));
});
self.addEventListener("activate", (e) => {
  e.waitUntil(caches.keys().then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
    .then(() => self.clients.claim()));
});

const offline = () => new Response(`<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Course Tracker is not running</title>
<style>body{font:16px/1.5 system-ui,sans-serif;display:grid;place-items:center;min-height:100vh;margin:0;background:#f4f6f9;color:#121826}
main{max-width:420px;padding:2rem;text-align:center}code{background:#e8ebf0;padding:.1em .4em;border-radius:5px}
@media(prefers-color-scheme:dark){body{background:#0e1015;color:#eef1f5}code{background:#252a34}}</style>
<main><h1>Course Tracker isn't running</h1><p>Start the server with <code>ct serve</code> (or <code>ct service install</code> to start it at login), then reload.</p>
<p><button onclick="location.reload()">Reload</button></p></main>`, { status: 503, headers: { "Content-Type": "text/html; charset=utf-8" } });

self.addEventListener("fetch", (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== "GET" || url.origin !== location.origin) return;
  if (url.pathname.startsWith(ASSETS + "/")) {
    // stale-while-revalidate
    e.respondWith(caches.open(CACHE).then(async (c) => {
      const hit = await c.match(e.request);
      const net = fetch(e.request).then((r) => { if (r.ok) c.put(e.request, r.clone()); return r; }).catch(() => hit);
      return hit || net;
    }));
    return;
  }
  if (e.request.mode === "navigate") {
    e.respondWith(fetch(e.request).catch(offline));
  }
});
