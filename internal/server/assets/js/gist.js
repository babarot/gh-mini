// A gist's owner, description and whether it is secret are known to
// GitHub only: the page asks gh-mini, which asks gh, once shown.

import { base } from "./util.js";

const body = document.body;

export async function initGist() {
  if (!body.dataset.gist) return;
  const desc = document.querySelector("[data-gist-desc]");
  let d = null;
  try {
    const r = await fetch(base + "/_mini/api/gist", { cache: "no-store" });
    if (r.status === 200) d = await r.json();
  } catch (e) {}
  // Not told, or nothing to tell: the line goes rather than stay empty
  if (!d || !d.description) desc?.remove();
  if (!d) return;
  if (desc) desc.textContent = d.description;
  const owners = document.querySelectorAll("[data-gist-owner]");
  if (owners.length && d.owner) {
    const a = owners[0];
    a.textContent = d.owner;
    a.href = "https://gist.github.com/" + encodeURIComponent(d.owner);
    owners.forEach((el) => (el.hidden = false));
    const open = document.querySelector("[data-gist-open]");
    if (open && !open.pathname.includes("/" + d.owner + "/")) open.href = a.href + open.pathname;
  }
  const secret = document.querySelector("[data-gist-secret]");
  if (secret) secret.hidden = d.public;
}
