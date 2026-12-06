// The switcher: the directories the server serves, to go to another. The
// button by the repository's name opens them under it, as a popover, and
// ⌘K (Ctrl+K but on a Mac) opens them in the middle of the page, even
// while typing in a field. The list is read each time it opens, so that it
// has the directories opened since. The server offers it to a page on this
// machine only.

import { page, esc, ICON_DIR, closeOnBackdrop } from "./util.js";

const button = document.getElementById("mini.dirs-open");
const panel = document.getElementById("mini.dirs");
const palette = document.getElementById("mini.dirs-palette");

const svg = (d) => `<svg class="octicon" viewBox="0 0 16 16" width="16" height="16"><path d="${d}"></path></svg>`;
const ICONS = {
  repo: svg("M2 2.5A2.5 2.5 0 0 1 4.5 0h8.75a.75.75 0 0 1 .75.75v12.5a.75.75 0 0 1-.75.75h-2.5a.75.75 0 0 1 0-1.5h1.75v-2h-8a1 1 0 0 0-.714 1.7.75.75 0 1 1-1.072 1.05A2.495 2.495 0 0 1 2 11.5Zm10.5-1h-8a1 1 0 0 0-1 1v6.708A2.486 2.486 0 0 1 4.5 9h8ZM5 12.25a.25.25 0 0 1 .25-.25h3.5a.25.25 0 0 1 .25.25v3.25a.25.25 0 0 1-.4.2l-1.45-1.087a.249.249 0 0 0-.3 0L5.4 15.7a.25.25 0 0 1-.4-.2Z"),
  gist: svg("M0 1.75C0 .784.784 0 1.75 0h12.5C15.216 0 16 .784 16 1.75v12.5A1.75 1.75 0 0 1 14.25 16H1.75A1.75 1.75 0 0 1 0 14.25Zm1.75-.25a.25.25 0 0 0-.25.25v12.5c0 .138.112.25.25.25h12.5a.25.25 0 0 0 .25-.25V1.75a.25.25 0 0 0-.25-.25Zm7.47 3.97a.75.75 0 0 1 1.06 0l2 2a.75.75 0 0 1 0 1.06l-2 2a.749.749 0 0 1-1.275-.326.749.749 0 0 1 .215-.734L10.69 8 9.22 6.53a.75.75 0 0 1 0-1.06ZM6.78 6.53 5.31 8l1.47 1.47a.749.749 0 0 1-.326 1.275.749.749 0 0 1-.734-.215l-2-2a.75.75 0 0 1 0-1.06l2-2a.751.751 0 0 1 1.042.018.751.751 0 0 1 .018 1.042Z"),
  dir: ICON_DIR,
  branch: svg("M9.5 3.25a2.25 2.25 0 1 1 3 2.122V6A2.5 2.5 0 0 1 10 8.5H6a1 1 0 0 0-1 1v1.128a2.251 2.251 0 1 1-1.5 0V5.372a2.25 2.25 0 1 1 1.5 0v1.836A2.493 2.493 0 0 1 6 7h4a1 1 0 0 0 1-1v-.628A2.25 2.25 0 0 1 9.5 3.25Zm-6 0a.75.75 0 1 0 1.5 0 .75.75 0 0 0-1.5 0Zm8.25-.75a.75.75 0 1 0 0 1.5.75.75 0 0 0 0-1.5ZM4.25 12a.75.75 0 1 0 0 1.5.75.75 0 0 0 0-1.5Z"),
  check: svg("M13.78 4.22a.75.75 0 0 1 0 1.06l-7.25 7.25a.75.75 0 0 1-1.06 0L2.22 9.28a.751.751 0 0 1 .018-1.042.751.751 0 0 1 1.042-.018L6 10.94l6.72-6.72a.75.75 0 0 1 1.06 0Z"),
  search: svg("M10.68 11.74a6 6 0 0 1-7.922-8.982 6 6 0 0 1 8.982 7.922l3.04 3.04a.749.749 0 0 1-.326 1.275.749.749 0 0 1-.734-.215ZM11.5 7a4.499 4.499 0 1 0-8.997 0A4.499 4.499 0 0 0 11.5 7Z"),
  list: svg("M5.75 2.5h8.5a.75.75 0 0 1 0 1.5h-8.5a.75.75 0 0 1 0-1.5Zm0 5h8.5a.75.75 0 0 1 0 1.5h-8.5a.75.75 0 0 1 0-1.5Zm0 5h8.5a.75.75 0 0 1 0 1.5h-8.5a.75.75 0 0 1 0-1.5ZM2 14a1 1 0 1 1 0-2 1 1 0 0 1 0 2Zm1-6a1 1 0 1 1-2 0 1 1 0 0 1 2 0ZM2 4a1 1 0 1 1 0-2 1 1 0 0 1 0 2Z"),
};

// rank orders a directory found by the words typed, as the file finder
// does: its name starting with them, its name holding them, then its path
// holding them, then its name holding their letters in order, as "wdg"
// for widgets. A path is not taken by letters alone, which a long one
// holds of almost any word. -1 leaves the directory out.
function rank(d, words) {
  if (!words.length) return 0;
  const name = d.name.toLowerCase();
  const path = d.path.toLowerCase();
  if (name.startsWith(words[0]) && words.every((w) => name.includes(w))) return 0;
  if (words.every((w) => name.includes(w))) return 1;
  if (words.every((w) => name.includes(w) || path.includes(w))) return 2;
  if (words.every((w) => inOrder(name, w))) return 3;
  return -1;
}

// inOrder tells whether s holds the letters of w in their order.
function inOrder(s, w) {
  let at = -1;
  for (const c of w) {
    at = s.indexOf(c, at + 1);
    if (at < 0) return false;
  }
  return true;
}

// The name as the top bar shows it, the owner apart from the repository
function nameHTML(d) {
  const slash = d.kind === "repo" ? d.name.indexOf("/") : -1;
  if (slash < 0) return esc(d.name);
  return `<span class="dirs-owner">${esc(d.name.slice(0, slash))} / </span>${esc(d.name.slice(slash + 1))}`;
}

// A switcher in el: a field, the directories that match it, and the list
// of all at the top of the server
function switcher(el, placeholder) {
  let dirs = null; // null while read, false when they could not be
  let selected = 0;
  el.innerHTML = `<div class="dirs-filter">${ICONS.search}<input type="search" placeholder="${placeholder}" aria-label="${placeholder}" autocomplete="off" spellcheck="false"></div><div class="dirs-list" role="listbox"></div><hr><a class="branch-row dirs-all" href="/">${ICONS.list}<span><b>All directories</b><small>The list at the top of this gh-mini</small></span></a>`;
  const input = el.querySelector("input");
  const list = el.querySelector(".dirs-list");

  // The directories found, by rank, and by name within one, as the server
  // lists them
  const shown = () => {
    const words = input.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
    return (dirs || []).map((d) => [rank(d, words), d]).filter(([r]) => r >= 0)
      .sort((a, b) => a[0] - b[0]).map(([, d]) => d);
  };
  function render() {
    if (dirs === null) {
      list.innerHTML = `<div class="dirs-note">Reading the directories…</div>`;
      return;
    }
    if (dirs === false) {
      list.innerHTML = `<div class="dirs-note">The directories could not be read</div>`;
      return;
    }
    const ds = shown();
    selected = Math.max(0, Math.min(selected, ds.length - 1));
    list.innerHTML = ds.length ? ds.map((d, i) => {
      const current = d.key === page.key;
      const branch = d.branch ? `<span class="dirs-branch" title="${esc(d.branch)}">${ICONS.branch}${esc(d.branch)}</span>` : "";
      return `<a class="branch-row dirs-row${i === selected ? " selected" : ""}" role="option" href="${esc(d.href)}"${current ? ' aria-current="page"' : ""} aria-selected="${i === selected}">${ICONS[d.kind] || ICONS.dir}<span class="dirs-text"><b>${nameHTML(d)}</b><small>${esc(d.path)}</small></span>${branch}<span class="dirs-check">${current ? ICONS.check : ""}</span></a>`;
    }).join("") : `<div class="dirs-note">No directory matches</div>`;
    list.querySelector(".selected")?.scrollIntoView({ block: "nearest" });
  }

  input.addEventListener("input", () => {
    selected = 0;
    render();
  });
  input.addEventListener("keydown", (e) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      selected += e.key === "ArrowDown" ? 1 : -1;
      render();
    } else if (e.key === "Enter") {
      const d = shown()[selected];
      if (d) {
        e.preventDefault();
        location.href = d.href;
      }
    }
  });

  return {
    // open reads the directories again, and leaves the field to type in
    async open() {
      input.value = "";
      selected = 0;
      dirs = dirs || null;
      render();
      input.focus();
      try {
        const r = await fetch("/_mini/dirs", { cache: "no-store" });
        dirs = r.ok ? await r.json() : false;
      } catch (e) {
        dirs = false;
      }
      render();
    },
  };
}

export function initSwitcher() {
  if (!button) return;
  const under = switcher(panel, "Find a directory");
  const middle = switcher(palette, "Switch to a directory");

  // Under the button, as the branch's panel opens under the branch
  panel.addEventListener("beforetoggle", (e) => {
    if (e.newState !== "open") return;
    // Lined up with the repository's name, which it switches
    const r = button.closest(".repo").getBoundingClientRect();
    panel.style.top = r.bottom + 4 + "px";
    const width = Math.min(420, window.innerWidth - 16);
    panel.style.left = Math.max(8, Math.min(r.left, window.innerWidth - width - 8)) + "px";
  });
  panel.addEventListener("toggle", (e) => {
    if (e.newState === "open") under.open();
  });

  closeOnBackdrop(palette);
  document.addEventListener("keydown", (e) => {
    if (e.key.toLowerCase() !== "k" || e.altKey || e.shiftKey) return;
    const mac = /Mac|iPhone|iPad/.test(navigator.platform);
    if (!(mac ? e.metaKey : e.ctrlKey)) return;
    e.preventDefault();
    if (palette.open) {
      palette.close();
      return;
    }
    // Another dialog, such as the settings, is left alone
    if (document.querySelector("dialog[open]")) return;
    if (panel.matches(":popover-open")) panel.hidePopover();
    palette.showModal();
    middle.open();
  });
}
