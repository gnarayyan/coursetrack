// Course page: filter, hide completed, expand/collapse.
const filter = document.getElementById("filter");
const hideDone = document.getElementById("hide-done");
const sections = [...document.querySelectorAll("details.section")];
const empty = document.getElementById("filter-empty");
const main = document.querySelector(".sections");
const openState = new Map();

function applyFilter() {
  const q = filter.value.trim().toLowerCase();
  if (!q) {
    main.classList.remove("filtering");
    sections.forEach((s) => {
      s.querySelectorAll(".lecture").forEach((l) => l.classList.remove("no-match"));
      s.classList.remove("has-match");
      if (openState.has(s)) s.open = openState.get(s);
    });
    openState.clear();
    empty.hidden = true;
    return;
  }
  main.classList.add("filtering");
  let any = false;
  sections.forEach((s) => {
    if (!openState.has(s)) openState.set(s, s.open);
    const title = s.querySelector(".sec-name").textContent.toLowerCase();
    let match = false;
    s.querySelectorAll(".lecture").forEach((l) => {
      const hit = title.includes(q) || l.dataset.search.toLowerCase().includes(q);
      l.classList.toggle("no-match", !hit);
      match ||= hit;
    });
    s.classList.toggle("has-match", match);
    if (match) s.open = true;
    any ||= match;
  });
  empty.hidden = any;
}

filter?.addEventListener("input", applyFilter);
filter?.addEventListener("keydown", (e) => { if (e.key === "Escape") { filter.value = ""; applyFilter(); } });
document.addEventListener("keydown", (e) => {
  if (e.key === "/" && !e.target.closest("input, textarea, select")) { e.preventDefault(); filter?.focus(); }
});

const KEY = "ct:hide-done";
hideDone.checked = localStorage.getItem(KEY) === "1";
const applyHide = () => { main.classList.toggle("hide-done", hideDone.checked); localStorage.setItem(KEY, hideDone.checked ? "1" : "0"); };
hideDone.addEventListener("change", applyHide);
applyHide();

document.getElementById("expand-all")?.addEventListener("click", () => sections.forEach((s) => (s.open = true)));
document.getElementById("collapse-all")?.addEventListener("click", () => sections.forEach((s) => (s.open = false)));

// Deep link to a section (#s12) opens it.
if (location.hash.startsWith("#s")) {
  const s = document.getElementById(location.hash.slice(1));
  if (s) { s.open = true; s.scrollIntoView({ block: "start" }); }
}
