// Shared by the drive itself and the pages that links open. Everything from files or people goes in as text, never as HTML.

const paths = {
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2.5h8a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
  file: '<path d="M6 3h8l5 5v11a2 2 0 0 1-2 2H6a2 2 0 0 1-1-2V5a2 2 0 0 1 1-2zM14 3v5h5"/>',
  text: '<path d="M6 3h8l5 5v11a2 2 0 0 1-2 2H6a2 2 0 0 1-1-2V5a2 2 0 0 1 1-2zM14 3v5h5M9 12h6M9 16h6"/>',
  document: '<path d="M6 3h8l5 5v11a2 2 0 0 1-2 2H6a2 2 0 0 1-1-2V5a2 2 0 0 1 1-2zM14 3v5h5M9 13h3M9 17h6"/>',
  image: '<rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="9" cy="10" r="1.6"/><path d="m4 18 5-4 3 2.5 4-4.5 5 5"/>',
  video: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="m10 9 5 3-5 3z"/>',
  audio: '<path d="M9 18V6l10-2v12"/><circle cx="6.5" cy="18" r="2.5"/><circle cx="16.5" cy="16" r="2.5"/>',
  archive: '<rect x="4" y="3" width="16" height="18" rx="2"/><path d="M12 3v2M12 8v2M12 13v5M10.5 18h3"/>',
  disk: '<rect x="3" y="13" width="18" height="7" rx="2"/><path d="m5 13 2.5-8h9L19 13M17 16.5h.01"/>',
  cloud: '<path d="M7 18a4.5 4.5 0 0 1-.6-8.96A6 6 0 0 1 18 10.5a3.8 3.8 0 0 1-.5 7.5z"/>',
  net: '<rect x="8" y="3" width="8" height="6" rx="1.5"/><rect x="2.5" y="15" width="7" height="6" rx="1.5"/><rect x="14.5" y="15" width="7" height="6" rx="1.5"/><path d="M12 9v3M6 15v-3h12v3"/>',
  sync: '<path d="M4 11a8 8 0 0 1 14-4.5L20 8M20 4v4h-4M20 13a8 8 0 0 1-14 4.5L4 16M4 20v-4h4"/>',
  link: '<path d="M10 14a4 4 0 0 0 6 .4l3-3A4 4 0 0 0 13.4 5.7L12 7M14 10a4 4 0 0 0-6-.4l-3 3a4 4 0 0 0 5.6 5.7L12 17"/>',
  near: '<circle cx="12" cy="12" r="2"/><path d="M7.8 16.2a6 6 0 0 1 0-8.4M16.2 7.8a6 6 0 0 1 0 8.4M5 19A10 10 0 0 1 5 5M19 5a10 10 0 0 1 0 14"/>',
  chart: '<path d="M12 3a9 9 0 1 0 9 9h-9z"/><path d="M16 3.9A9 9 0 0 1 20.1 8H16z"/>',
  bin: '<path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5"/>',
  gear: '<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>',
  up: '<path d="M12 16V4M7 9l5-5 5 5M4 20h16"/>', down: '<path d="M12 4v12M7 11l5 5 5-5M4 20h16"/>',
  plus: '<path d="M12 5v14M5 12h14"/>', more: '<path d="M12 5h.01M12 12h.01M12 19h.01" stroke-width="3"/>', close: '<path d="m6 6 12 12M18 6 6 18"/>',
  right: '<path d="m9 5 7 7-7 7"/>', left: '<path d="m15 5-7 7 7 7"/>', search: '<circle cx="11" cy="11" r="6.5"/><path d="m16 16 4.5 4.5"/>',
  list: '<path d="M8 6h12M8 12h12M8 18h12M4 6h.01M4 12h.01M4 18h.01"/>', grid: '<rect x="4" y="4" width="7" height="7" rx="1.5"/><rect x="13" y="4" width="7" height="7" rx="1.5"/><rect x="4" y="13" width="7" height="7" rx="1.5"/><rect x="13" y="13" width="7" height="7" rx="1.5"/>',
  send: '<path d="M21 3 3 10.5l7 3.5 3.5 7z"/><path d="M21 3 10 14"/>', edit: '<path d="M4 20h4L19 9l-4-4L4 16zM13 7l4 4"/>', copy: '<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>',
  move: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2.5h8a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM9 13h6M13 10.5l2.5 2.5-2.5 2.5"/>', back: '<path d="M4 9h10a5 5 0 0 1 0 10h-3M8 5 4 9l4 4"/>',
  menu: '<path d="M4 7h16M4 12h16M4 17h16"/>', moon: '<path d="M20 14.5A8 8 0 0 1 9.5 4 8 8 0 1 0 20 14.5z"/>', phone: '<rect x="7" y="2.5" width="10" height="19" rx="2"/><path d="M11 18.5h2"/>', computer: '<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/>', lock: '<rect x="5" y="11" width="14" height="9" rx="2"/><path d="M8 11V8a4 4 0 0 1 8 0v3"/>', check: '<path d="m5 13 4.5 4.5L19 7"/>',
};

export function icon(name) {
  const t = document.createElement("template");
  t.innerHTML = `<svg class="i" viewBox="0 0 24 24" aria-hidden="true">${paths[name] || paths.file}</svg>`;
  return t.content.firstChild;
}

// h makes an element: h("button.main", {onclick}, "Text", more)
export function h(what, props, ...kids) {
  const [tag, ...cls] = what.split(".");
  const e = document.createElement(tag || "div");
  if (cls.length) e.className = cls.join(" ");
  if (props instanceof Node || typeof props === "string" || Array.isArray(props)) { kids.unshift(props); props = null; }
  for (const [k, v] of Object.entries(props || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (k in e && typeof v !== "string") e[k] = v;
    else if (k === "value") e.value = v;
    else e.setAttribute(k, v === true ? "" : v);
  }
  e.append(...kids.flat(9).filter(k => k !== undefined && k !== null && k !== false && k !== ""));
  return e;
}

// fill puts new things in place of what an element holds
export const fill = (e, ...kids) => e.replaceChildren(...kids.flat(9).filter(k => k !== undefined && k !== null && k !== false && k !== ""));

export class Refused extends Error { constructor(code, text, body) { super(text); this.code = code; this.body = body; } }

export async function call(method, url, body) {
  let r;
  try {
    r = await fetch(url, { method, headers: { "X-EDX": "1", ...(body !== undefined ? { "Content-Type": "application/json" } : {}) }, body: body === undefined ? undefined : JSON.stringify(body) });
  } catch { throw new Refused(0, "EDX Drive can't be reached. Is it still running?"); }
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Refused(r.status, sentence(j.error || "That didn't work."), j);
  return j;
}
export const sentence = s => { s = s.charAt(0).toUpperCase() + s.slice(1); return /[.?!]$/.test(s) ? s : s + "."; };
export const q = o => "?" + new URLSearchParams(Object.entries(o).flatMap(([k, v]) => Array.isArray(v) ? v.map(x => [k, x]) : v === undefined ? [] : [[k, v]]));
export const join = (a, b) => !a || a === "." ? b : a + "/" + b;
export const parent = p => p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "";
export const base = p => p.slice(p.lastIndexOf("/") + 1);

export function size(n) {
  if (n < 1000) return n + " B";
  let i = 0; for (; n >= 999.5 && i < 5; i++) n /= 1000;
  return n.toFixed(n < 9.95 ? 1 : 0) + " " + " kMGTP"[i] + "B";
}
export function when(t) {
  const d = new Date(t); if (d.getFullYear() < 1971) return "";
  const now = new Date();
  if (d.toDateString() === now.toDateString()) return d.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
  return d.toLocaleDateString([], { day: "numeric", month: "short", year: d.getFullYear() === now.getFullYear() ? undefined : "numeric" });
}
export const things = (n, one, many = one + "s") => n.toLocaleString() + " " + (n === 1 ? one : many);

let toasts;
export function toast(text, action, label) {
  if (!toasts) document.body.append(toasts = h("div.toasts", { role: "status", "aria-live": "polite" }));
  // a dialog is in front of everything else on the page
  const top = [...document.querySelectorAll("dialog[open]")].pop() || document.body;
  if (toasts.parentNode !== top) top.append(toasts);
  const t = h("div.toast", h("span", text), action && h("button", { onclick() { t.remove(); action(); } }, label));
  toasts.append(t);
  setTimeout(() => t.remove(), action ? 9000 : 5000);
}
export const oops = e => { console.error(e); toast(e.message || String(e)); };
// tried wraps something a button does, so failures are always said
export const tried = f => async e => { const b = e?.currentTarget; if (b instanceof HTMLButtonElement) b.disabled = true; try { return await f(e); } catch (x) { oops(x); } finally { if (b instanceof HTMLButtonElement) b.disabled = false; } };

// ask shows a dialog, and gives back what its form holds, or null
export function ask(title, body, ok = "OK", { danger, onsubmit, wide, no = "Cancel" } = {}) {
  return new Promise(done => {
    let out = null;
    const d = h("dialog", h("form", { method: "dialog", async onsubmit(e) {
      e.preventDefault();
      const f = Object.fromEntries(new FormData(e.target));
      try { out = onsubmit ? await onsubmit(f, e.target) : f; } catch (x) { return oops(x); }
      if (out === undefined) out = f;
      d.close();
    } }, h("h2", title), body, h("div.row.end", h("button", { type: "button", onclick: () => d.close() }, ok ? no : "Close"), ok && h(danger ? "button.danger" : "button.main", { type: "submit" }, ok))));
    if (wide) d.style.width = "min(640px, calc(100vw - 24px))";
    d.addEventListener("close", () => { if (toasts?.parentNode === d) document.body.append(toasts); d.remove(); done(out); });
    document.body.append(d); d.showModal();
    const first = d.querySelector("input:not([type=checkbox]),select,textarea"); if (first) { first.focus(); first.select?.(); }
  });
}
export const field = (label, name, props, note) => h("label.field", h("span", label), h("input", { name, ...props }), note && h("small", note));

export async function copyText(t) {
  try { await navigator.clipboard.writeText(t); } catch { // not allowed on a plain address
    const a = h("textarea", { value: t }); (document.querySelector("dialog[open]") || document.body).append(a); a.select(); document.execCommand("copy"); a.remove();
  }
  toast("Copied.");
}

export function menu(x, y, items) {
  document.querySelector(".menu")?.remove();
  const back = document.activeElement;
  const m = h("div.menu", { role: "menu" }, items.filter(Boolean).map(([ic, label, f, cls]) => h("button" + (cls ? "." + cls : ""), { role: "menuitem", type: "button", onclick() { shut(); f(); } }, icon(ic), label)));
  const shut = () => { m.remove(); removeEventListener("pointerdown", out, true); removeEventListener("keydown", keys, true); back?.focus?.(); };
  const out = e => { if (!m.contains(e.target)) shut(); };
  const keys = e => {
    const b = [...m.children], i = b.indexOf(document.activeElement);
    if (e.key === "Escape") { e.preventDefault(); shut(); }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); b[(i + (e.key === "ArrowDown" ? 1 : b.length - 1)) % b.length].focus(); }
    if (e.key === "Tab") shut();
  };
  document.body.append(m);
  m.style.left = Math.max(8, Math.min(x, innerWidth - m.offsetWidth - 8)) + "px"; m.style.top = Math.max(8, Math.min(y, innerHeight - m.offsetHeight - 8)) + "px";
  addEventListener("pointerdown", out, true); addEventListener("keydown", keys, true);
  m.firstChild?.focus();
}

// see shows files full screen, with the ones either side a key away
export function see(list, at, url, { edit } = {}) {
  const stage = h("div.stage"), name = h("b.grow.cut"), tools = h("div.row");
  const d = h("dialog.see", { "aria-label": "Preview" }, h("header", h("button.icon", { "aria-label": "Close", onclick: () => d.close() }, icon("close")), name, tools), stage);
  let changed = false;
  const leave = () => !changed || confirm("Close without saving your changes?");
  const go = n => { const to = at + n; if (to >= 0 && to < list.length && leave()) { at = to; show(); } };
  function show() {
    changed = false;
    const e = list[at], view = url(e, true);
    name.textContent = e.name;
    fill(tools, ...[list.length > 1 && h("button.icon", { "aria-label": "Previous", onclick: () => go(-1), disabled: at === 0 }, icon("left")), list.length > 1 && h("button.icon", { "aria-label": "Next", onclick: () => go(1), disabled: at === list.length - 1 }, icon("right")),
      h("a.btn.icon", { href: url(e, false), "aria-label": "Download", download: "" }, icon("down"))].filter(Boolean));
    const cannot = () => fill(stage, h("div.empty", icon(e.type), h("h2", e.name), h("p", `This ${size(e.size)} file can't be shown here.`), h("a.btn.main", { href: url(e, false), download: "" }, "Download")));
    if (e.type === "image") fill(stage, h("img", { src: view, alt: e.name, onerror: cannot }));
    else if (e.type === "video") fill(stage, h("video", { src: view, controls: true, autoplay: true, playsinline: "", onerror: cannot }));
    else if (e.type === "audio") fill(stage, h("div.empty", icon("audio"), h("h2", e.name), h("audio", { src: view, controls: true, autoplay: true, onerror: cannot })));
    else if (/\.pdf$/i.test(e.name) && navigator.pdfViewerEnabled !== false) fill(stage, h("iframe", { src: view, title: e.name }));
    else if (e.type === "text" && e.size < 2e6) {
      fill(stage, );
      fetch(view, { headers: { "X-EDX": "1" } }).then(r => { if (!r.ok) throw new Error("That can't be opened."); return r.arrayBuffer(); }).then(b => {
        let text; try { text = new TextDecoder("utf-8", { fatal: true }).decode(b); } catch { return cannot(); } // saving would spoil it
        const can = edit && edit(e);
        const t = h("textarea", { value: text, readOnly: !can, spellcheck: "false", "aria-label": e.name, oninput() { changed = true; if (save) save.disabled = false; } });
        const crlf = text.includes("\r\n");
        const save = can && h("button", { disabled: true, onclick: tried(async () => { await can(crlf ? t.value.replace(/\n/g, "\r\n") : t.value); changed = false; toast("Saved."); save.blur(); setTimeout(() => save.disabled = !changed); }) }, icon("check"), "Save");
        if (save) tools.prepend(save);
        fill(stage, t);
      }).catch(oops);
    } else cannot();
  }
  d.addEventListener("keydown", e => { if (/TEXTAREA|VIDEO|AUDIO/.test(e.target.tagName)) return; if (e.key === "ArrowRight") go(1); if (e.key === "ArrowLeft") go(-1); });
  d.addEventListener("cancel", e => { if (!leave()) e.preventDefault(); });
  const close = d.close.bind(d); d.close = () => { if (leave()) { changed = false; close(); } };
  d.addEventListener("close", () => { if (toasts?.parentNode === d) document.body.append(toasts); d.remove(); });
  document.body.append(d); d.showModal(); show();
}

// ---------------------------------------------------------------------------------------------- uploads

const PIECE = 8 << 20;
let panel, waiting = [], active = 0, tally = { files: 0, done: 0, failed: 0, bytes: 0, sent: 0 };

function draw() {
  if (!panel) document.body.append(panel = h("div.ups", { role: "status" }));
  const over = tally.done + tally.failed === tally.files;
  fill(panel, h("div.row", h("b.grow", over ? (tally.failed ? things(tally.failed, "file") + " didn't upload" : "Uploaded " + things(tally.done, "file")) : `Uploading ${tally.done + tally.failed + 1} of ${tally.files}`),
    over && h("button.plain.icon", { "aria-label": "Close", onclick: clear }, icon("close"))), h("div.track", h("i", { style: `width:${tally.bytes ? Math.min(100, 100 * tally.sent / tally.bytes) : over ? 100 : 0}%` })), h("small", size(tally.sent) + " of " + size(tally.bytes)));
  if (over && !tally.failed) setTimeout(() => { if (tally.done + tally.failed === tally.files) clear(); }, 4000);
}
function clear() { panel?.remove(); panel = null; tally = { files: 0, done: 0, failed: 0, bytes: 0, sent: 0 }; }

function piece(url, blob, moved) { // fetch can't say how an upload is going
  return new Promise((ok, no) => {
    const x = new XMLHttpRequest();
    x.open("PUT", url); x.setRequestHeader("X-EDX", "1");
    x.upload.onprogress = e => moved(e.loaded);
    x.onload = () => { let j = {}; try { j = JSON.parse(x.responseText); } catch {} x.status < 300 ? ok(j) : no(new Refused(x.status, sentence(j.error || "That didn't work."), j)); };
    x.onerror = x.onabort = () => no(new Refused(0, "The connection was lost."));
    x.send(blob);
  });
}

async function one(u) {
  const f = u.file;
  // the same file sent to the same place again carries on where it stopped
  const id = await sameName(`${u.path}|${f.size}|${f.lastModified}`);
  let at = 0, counted = 0;
  const count = n => { tally.sent += n - counted; counted = n; draw(); };
  try { at = f.size ? Math.min((await call("GET", u.url({ id }))).have, f.size) : 0; } catch {}
  for (let tries = 0; ;) {
    const end = Math.min(f.size, at + PIECE);
    try {
      const r = await piece(u.url({ id, path: u.path, offset: at, total: f.size, exists: u.exists || "keep" }), f.slice(at, end), n => count(at + n));
      at = r.have; tries = 0; count(at);
      if (r.path !== undefined || at >= f.size) return r;
    } catch (e) {
      if (e.code === 409 && e.body?.have !== undefined) { at = e.body.have; continue; }
      if (e.code !== 0 || ++tries > 8) { count(f.size); throw e; }
      await new Promise(r => setTimeout(r, Math.min(20000, 800 * 2 ** tries)));
      try { at = Math.min((await call("GET", u.url({ id }))).have, f.size); } catch {}
    }
  }
}
async function sameName(s) {
  // crypto.subtle isn't there on a plain address, and this needn't be secret, only steady
  let a = 0x811c9dc5, b = 0x1000193, c = 7, d = 0x5bd1e995;
  for (let i = 0; i < s.length; i++) { const k = s.charCodeAt(i); a = Math.imul(a ^ k, 0x01000193); b = Math.imul(b + k, 0x5bd1e995) ^ (b >>> 13); c = Math.imul(c ^ (k + i), 0x9e3779b1); d = Math.imul(d + a, 0x85ebca6b) ^ (d >>> 15); }
  return [a, b, c, d].map(x => (x >>> 0).toString(16).padStart(8, "0")).join("") + browser();
}
function browser() { // so two people sending the same photo to one link don't meet in the middle
  try { let v = localStorage.getItem("edx-up"); if (!v) localStorage.setItem("edx-up", v = [...crypto.getRandomValues(new Uint8Array(12))].map(x => x.toString(16).padStart(2, "0")).join("")); return v; } catch { return "0"; }
}
export function upload(list, after) {
  if (!list.length) return;
  waiting.push(...list.map(u => ({ ...u, after })));
  tally.files += list.length; for (const u of list) tally.bytes += u.file.size;
  draw();
  while (active < 3 && waiting.length) run();
}
async function run() {
  active++;
  for (let u; (u = waiting.shift());) {
    try { await one(u); tally.done++; } catch (e) { tally.failed++; oops(new Error(`${u.file.name}: ${e.message}`)); }
    draw();
    if (!waiting.length || tally.done % 10 === 0) u.after?.();
  }
  active--;
}
addEventListener("beforeunload", e => { if (active) e.preventDefault(); });

// dropped reads files and whole folders out of a drop
export async function dropped(data) {
  const out = [], items = [...data.items].map(i => i.webkitGetAsEntry?.()).filter(Boolean);
  if (!items.length) return [...data.files].map(file => ({ file, path: file.name }));
  const walk = async (e, at) => {
    if (e.isFile) out.push({ file: await new Promise((ok, no) => e.file(ok, no)), path: at + e.name });
    else { const r = e.createReader(); for (let l; (l = await new Promise((ok, no) => r.readEntries(ok, no))).length;) for (const x of l) await walk(x, at + e.name + "/"); }
  };
  for (const e of items) await walk(e, "");
  return out;
}
export function choose(folder) {
  return new Promise(done => { const i = h("input", { type: "file", multiple: true }); if (folder) i.webkitdirectory = true; i.onchange = () => done([...i.files].map(file => ({ file, path: file.webkitRelativePath || file.name }))); i.click(); });
}
