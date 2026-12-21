// Timestamped notes on the watch page.
import { api, toast, fmtClock } from "./core.js";

export function initNotes({ video, lectureId, selectTab }) {
  const form = document.getElementById("note-form");
  const bodyEl = document.getElementById("note-body");
  const tsBtn = document.getElementById("note-ts");
  const list = document.getElementById("note-list");
  const empty = document.getElementById("notes-empty");
  const count = document.getElementById("notes-count");
  let pinned = false; // timestamp fixed once the user starts typing

  const setTs = (ms) => { tsBtn.dataset.ms = ms; tsBtn.textContent = fmtClock(ms / 1000); };
  const follow = () => { if (!pinned) setTs(Math.round(video.currentTime * 1000)); };
  video.addEventListener("timeupdate", follow);
  video.addEventListener("seeked", follow);
  bodyEl.addEventListener("focus", () => { if (!bodyEl.value) { pinned = true; setTs(Math.round(video.currentTime * 1000)); } });
  bodyEl.addEventListener("input", () => { if (!bodyEl.value) pinned = false; });
  tsBtn.addEventListener("click", () => { video.currentTime = Number(tsBtn.dataset.ms) / 1000; });

  const refresh = () => {
    const n = list.children.length;
    count.textContent = n;
    empty.hidden = n > 0;
  };

  const ICON = (n) => `<svg class="i" aria-hidden="true"><use href="#i-${n}"/></svg>`;
  function render(n) {
    const li = document.createElement("li");
    li.className = "note flash-in";
    li.dataset.note = n.id;
    li.dataset.ms = n.atMs;
    li.innerHTML = `<button type="button" class="ts" data-seek="${n.atMs}"></button><div class="note-body"></div>
      <div class="note-actions"><button type="button" class="icon-btn" data-edit aria-label="Edit note">${ICON("edit")}</button>
      <button type="button" class="icon-btn" data-delete aria-label="Delete note">${ICON("trash")}</button></div>`;
    li.querySelector(".ts").textContent = n.clock;
    li.querySelector(".note-body").innerHTML = n.html; // server-escaped, links only
    li.dataset.raw = n.body;
    return li;
  }
  function insert(li) {
    const ms = Number(li.dataset.ms);
    const after = [...list.children].find((x) => Number(x.dataset.ms) > ms);
    list.insertBefore(li, after || null);
    refresh();
  }

  async function save() {
    const text = bodyEl.value.trim();
    if (!text) { bodyEl.focus(); return; }
    try {
      const n = await api("/api/notes", { lectureId, atMs: Number(tsBtn.dataset.ms), body: text });
      insert(render(n));
      bodyEl.value = "";
      pinned = false;
      toast(`Note saved at ${n.clock}`);
    } catch (err) { toast(err.message, { error: true }); }
  }
  form.addEventListener("submit", (e) => { e.preventDefault(); save(); });
  bodyEl.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); save(); }
    if (e.key === "Escape") { bodyEl.blur(); video.focus(); }
  });

  list.addEventListener("click", async (e) => {
    const li = e.target.closest(".note");
    if (!li) return;
    if (e.target.closest("[data-seek]")) {
      video.currentTime = Number(li.dataset.ms) / 1000;
      video.play().catch(() => {});
      return;
    }
    const id = li.dataset.note;
    if (e.target.closest("[data-delete]")) {
      const raw = li.dataset.raw ?? li.querySelector(".note-body").innerText;
      const at = Number(li.dataset.ms);
      try {
        await api(`/api/notes/${id}`, undefined, "DELETE");
        li.remove();
        refresh();
        toast("Note deleted", {
          action: "Undo",
          onAction: async () => {
            try { insert(render(await api("/api/notes", { lectureId, atMs: at, body: raw }))); }
            catch (err) { toast(err.message, { error: true }); }
          },
        });
      } catch (err) { toast(err.message, { error: true }); }
      return;
    }
    if (e.target.closest("[data-edit]")) {
      const bodyDiv = li.querySelector(".note-body");
      if (bodyDiv.querySelector("textarea")) return;
      const raw = li.dataset.raw ?? bodyDiv.innerText;
      const old = bodyDiv.innerHTML;
      bodyDiv.innerHTML = `<textarea rows="3" aria-label="Edit note"></textarea><div class="note-edit-foot"><button type="button" class="btn ghost small" data-cancel>Cancel</button><button type="button" class="btn primary small" data-save>Save</button></div>`;
      const ta = bodyDiv.querySelector("textarea");
      ta.value = raw;
      ta.focus();
      const cancel = () => { bodyDiv.innerHTML = old; };
      const commit = async () => {
        try {
          const n = await api(`/api/notes/${id}`, { body: ta.value }, "PATCH");
          bodyDiv.innerHTML = n.html;
          li.dataset.raw = n.body;
          toast("Note updated");
        } catch (err) { toast(err.message, { error: true }); }
      };
      bodyDiv.querySelector("[data-cancel]").onclick = cancel;
      bodyDiv.querySelector("[data-save]").onclick = commit;
      ta.addEventListener("keydown", (ev) => {
        if (ev.key === "Enter" && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); commit(); }
        if (ev.key === "Escape") { ev.preventDefault(); cancel(); }
      });
    }
  });

  return {
    startNote() {
      video.pause();
      selectTab("tab-notes");
      pinned = true;
      setTs(Math.round(video.currentTime * 1000));
      bodyEl.focus({ preventScroll: true });
      form.scrollIntoView({ block: "nearest", behavior: "smooth" });
    },
  };
}
