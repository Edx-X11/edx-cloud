import { h, fill, icon, call, q, join, parent, base, size, when, things, toast, oops, tried, ask, field, copyText, menu, see, upload, dropped, choose } from "/common.js";

const app = document.getElementById("app");
let S = null, items = [], picked = new Set(), clip = null, seen = new Set(), page, side, tabs;
const remember = (k, v) => { try { if (v === undefined) return localStorage.getItem("edx-" + k); localStorage.setItem("edx-" + k, v); } catch { return null; } };
let look = remember("look") || "list", sort = (remember("sort") || "name").split(" ");

const clouds = { google: "Google Drive", onedrive: "OneDrive", dropbox: "Dropbox", icloud: "iCloud Drive" };
const loc = id => S.locations.find(l => l.id === id);
const can = id => loc(id)?.can === "write";
const isLocal = id => loc(id)?.kind === "folder";
const fileURL = (l, p, view) => "/api/file" + q({ loc: l, path: p, view: view ? 1 : undefined });
const to = (...parts) => "#/" + parts.map(p => String(p).split("/").map(encodeURIComponent).join("/")).join("/");

// ------------------------------------------------------------------------------------------------ start

async function start() {
  if (location.hash.startsWith("#/join/")) { document.getElementById("load").classList.add("gone"); return joining(location.hash.slice(7)); }
  try { S = await call("GET", "/api/state"); }
  catch (e) {
    if (e.code === 401) return gate(await call("GET", "/api/hello"));
    fill(app, h("div.gate", h("div.box", h("p.empty", e.message), h("button.main", { onclick: () => location.reload() }, "Try again"))));
    return;
  } finally { document.getElementById("load").classList.add("gone"); }
  if (S.held) return held();
  side = h("nav.side", { "aria-label": "Places" }); page = h("main.page"); tabs = h("nav.tabs", { "aria-label": "Sections" });
  fill(app, h("div.frame", side, page, tabs));
  drops();
  addEventListener("hashchange", go);
  listen();
  offerUpdate();
  if (S.here && !S.ready && !remember("welcomed")) welcome();
  go();
}

// an invite: they choose their own password, and nobody else ever sees it
async function joining(token) {
  const box = (...k) => fill(app, h("div.gate", h("div.box", h("img", { src: "/edx-logo.png", alt: "" }), k)));
  const away = () => { location.hash = ""; location.reload(); };
  let to; try { to = await call("POST", "/api/join", { token }); } catch (e) { return box(h("h1", "That invite doesn't work"), h("p", e.message), h("button.main", { onclick: away }, "Go to sign in")); }
  document.title = "Join " + to.drive;
  box(h("h1", "Hello, " + to.name), h("p", { style: "text-align:center" }, `You've been invited to ${to.drive}. Choose a password that only you know.`),
    h("form", { async onsubmit(e) {
      e.preventDefault(); const f = e.target, bad = f.querySelector(".bad"), b = f.querySelector("button");
      if (f.password.value !== f.again.value) { bad.textContent = "Those two aren't the same."; return f.again.select(); }
      b.disabled = true;
      try { await call("POST", "/api/join", { token, password: f.password.value }); away(); } catch (x) { bad.textContent = x.message; } finally { b.disabled = false; }
    } }, h("input", { name: "username", value: to.name, autocomplete: "username", hidden: true }), field("Password", "password", { type: "password", minlength: 8, required: true, autocomplete: "new-password" }, "At least 8 characters. Your phone can make a strong one and remember it."), field("The same again", "again", { type: "password", required: true, autocomplete: "new-password" }), h("p.bad", { role: "alert" }), h("button.main", "Join")));
  app.querySelector("[name=password]").focus();
}
function held() {
  document.title = "Two-step sign-in";
  fill(app, h("div.gate", h("div.box", h("img", { src: "/edx-logo.png", alt: "" }), h("h1", "One more step"), h("p", `${S.name} asks everyone for a code from their phone as well as a password. You need an authenticator app, such as Google Authenticator.`),
    h("button.main", { onclick: tried(async () => { if (await twoSteps()) location.reload(); }) }, "Set it up"), h("button.plain", { onclick: tried(async () => { await call("POST", "/api/logout", {}); location.reload(); }) }, "Sign out"))));
}

function gate(hello) {
  document.title = "Sign in to " + hello.name;
  const top = [h("img", { src: "/edx-logo.png", alt: "" }), h("h1", hello.name)];
  if (!hello.ready) {
    fill(app, h("div.gate", h("div.box", top, h("p", hello.here ? "Open EDX Drive from its icon or with the edx-drive command, and this page will know it's you." : "This drive doesn't let other devices in yet. On the computer it runs on, open EDX Drive and make a password under Settings."))));
    return;
  }
  const step = h("div", { hidden: true }, field("Code from your authenticator app", "code", { inputmode: "numeric", autocomplete: "one-time-code" }, "Lost your phone? Use one of your spare codes."));
  fill(app, h("div.gate", h("form", { async onsubmit(e) {
    e.preventDefault();
    const b = e.target.querySelector("button"); b.disabled = true;
    try { await call("POST", "/api/login", { name: e.target.name.value, password: e.target.password.value, code: e.target.code.value }); location.reload(); }
    catch (x) { if (x.code === 428) { step.hidden = false; e.target.code.focus(); e.target.querySelector(".bad").textContent = ""; return; } e.target.querySelector(".bad").textContent = x.message; e.target.password.select(); }
    finally { b.disabled = false; }
  } }, top, field("Name", "name", { required: true, autocomplete: "username", autocapitalize: "none" }), field("Password", "password", { type: "password", required: true, autocomplete: "current-password" }), step, h("p.bad", { role: "alert" }), h("button.main", "Sign in"))));
  app.querySelector("input").focus();
}

async function welcome() {
  await ask("Welcome to EDX Drive", [
    h("p", "Your files are in “" + (S.locations[0]?.name || "Files") + "” already. You can add more folders, USB disks and cloud drives with the + beside Locations."),
    h("p", "To open this drive from your other devices, make a name and password. Without them only this device can get in."),
    field("Name", "name", { autocomplete: "username", required: true, autocapitalize: "none" }), field("Password", "password", { type: "password", autocomplete: "new-password", minlength: 8, required: true }, "At least 8 characters."),
  ], "Make password", { async onsubmit(f) { await call("POST", "/api/users", { ...f, admin: true }); toast("Done. Your other devices can sign in now."); } });
  remember("welcomed", "1");
}

let timer = {}, source;
function soon(k, f, ms = 150) { clearTimeout(timer[k]); timer[k] = setTimeout(() => f().catch?.(() => {}), ms); }
function listen() {
  source = new EventSource("/api/events");
  source.onmessage = e => {
    if (e.data === "files") soon("files", async () => { if (["f", "bin"].includes(route()[0]) && !document.querySelector("dialog[open]")) await go(true); });
    else soon("state", refresh);
  };
  source.onerror = () => { if (source.readyState === 2) setTimeout(listen, 4000); };
  addEventListener("visibilitychange", () => { if (!document.hidden) soon("state", refresh); });
}
async function refresh() {
  try { S = await call("GET", "/api/state"); } catch (e) { if (e.code === 401) location.reload(); return; }
  frame(); requests(); offerUpdate();
  if (route()[0] === "near") near.transfers?.();
  if (["links", "settings", "sync"].includes(route()[0]) && !page.contains(document.activeElement)) go(true);
}

// something is asking to send files here: ask the person, wherever they are
let asking = false;
async function requests() {
  const t = S.admin && S.transfers.find(t => t.state === "asking" && !seen.has(t.id));
  if (!t || asking) return;
  asking = true; seen.add(t.id);
  const ok = await ask(t.text ? `${t.who} sent a message` : `${t.who} wants to send you ${things(t.count, "file")}`,
    t.text ? h("p", { style: "white-space:pre-wrap;overflow-wrap:anywhere" }, t.text) : [h("ul.list", t.files.slice(0, 6).map(f => h("li", h("span.cut", f)))), h("p.dim", `${size(t.total)} in all. They'll go in the “Received” folder.`), t.known && h("label.tick", h("input", { type: "checkbox", name: "trust" }), h("span", "Always accept files from this device", h("small", "It's remembered by its key, so another device can't pretend to be it.")))], t.text ? "Keep" : "Accept", { no: t.text ? "Throw away" : "Decline" });
  asking = false;
  call("POST", "/api/transfer", { id: t.id, do: ok ? (ok.trust ? "trust" : "accept") : "decline" }).catch(() => {});
  if (ok && !t.text) location.hash = to("near");
  requests();
}

// a newer version, mentioned once per visit
let offered = "";
function offerUpdate() {
  const u = S.update; if (!S.admin || !u?.latest || offered === u.latest + u.ready || S.updates === "auto" && !u.ready) return;
  if (S.mobile && !S.here) return;
  offered = u.latest + u.ready;
  if (u.ready && u.how === "self") toast("EDX Drive " + u.latest + " is ready.", tried(startUpdate), "Restart");
  else toast("EDX Drive " + u.latest + " is out.", () => location.hash = to("settings"), "Look");
}
async function startUpdate() {
  await call("POST", "/api/update", { do: "start" }); source.close();
  fill(app, h("div.gate", h("div.box", h("img", { src: "/edx-logo.png", alt: "" }), h("h1", "Starting the new version"), h("p.empty", "This page comes back by itself."))));
  const old = S.version;
  for (let i = 0; i < 90; i++) {
    await new Promise(r => setTimeout(r, 1000));
    try { const x = await fetch("/api/hello"); if (x.ok && (await x.json()).version !== old) return location.reload(); } catch {}
  }
  fill(app, h("div.gate", h("div.box", h("h1", "That's taking a while"), h("p", "Open EDX Drive again from its icon. If the new version won't start, the one before is beside it, with .old at the end of its name."))));
}
const phoneApp = () => window.EDXApp || window.webkit?.messageHandlers?.edx;
function updateCard() {
  const u = S.update, mode = S.updates || "";
  const act = u.problem ? h("p.warn", u.problem + ".") : "";
  const fetchIt = h("button.main", { disabled: u.busy, onclick: tried(async () => { await call("POST", "/api/update", { do: "fetch" }); }) }, icon("down"), u.busy ? "Fetching…" : "Get " + u.latest);
  const what = !u.latest ? h("p.dim", `This is version ${S.version}` + (u.checked && !u.checked.startsWith("0001") ? `, the newest when it last looked (${when(u.checked)}).` : "."))
    : u.how === "self" ? [h("p", `Version ${u.latest} is out. You have ${S.version}.`), u.ready ? h("button.main", { onclick: tried(startUpdate) }, icon("sync"), "Restart into it") : fetchIt]
    : u.how === "android" ? [h("p", `Version ${u.latest} is out. You have ${S.version}.`), u.ready ? (window.EDXApp ? h("button.main", { onclick: () => window.EDXApp.install() }, icon("down"), "Install it") : h("p.dim", "It's ready: open EDX Drive on the phone to install it.")) : fetchIt]
    : u.how === "altstore" ? h("p", `Version ${u.latest} is out. AltStore or SideStore brings it, if you added EDX Drive's source there. `, h("a", { href: "https://github.com/Edx-X11/edx-cloud/wiki/Updates", target: "_blank", rel: "noopener" }, "How"), ".")
    : h("p", `Version ${u.latest} is out. This copy can't replace itself, so `, h("a", { href: u.page, target: "_blank", rel: "noopener" }, "fetch it here"), ".");
  const pick = (v, t, n) => h("label.tick", h("input", { type: "radio", name: "updates", checked: mode === v, style: "width:20px;height:20px;min-height:0;accent-color:var(--deep);flex:none", onchange: tried(async () => { await call("POST", "/api/settings", { updates: v }); toast("Saved."); await refresh(); }) }), h("span", t, h("small", n)));
  return h("div.card", h("h2", "Updates"), what, act, h("div", { style: "margin-top:14px" },
    u.how === "self" || u.how === "android" ? pick("auto", "By themselves", u.how === "self" ? "Fetched, checked and started when nothing is being sent." : "Fetched and checked by themselves. Android may ask before the first one.") : "",
    pick("", "Tell me", "Looks once a day and says when there's a new version."), pick("off", "Don't look", "You won't hear about security fixes.")),
    h("button", { onclick: tried(async () => { await call("POST", "/api/update", { do: "look" }); await refresh(); go(true); if (!S.update.latest) toast("You have the newest version."); }) }, icon("search"), "Look now"));
}

// ------------------------------------------------------------------------------------------- the frame

const route = () => { const r = location.hash.replace(/^#\/?/, "").split("/").map(x => { try { return decodeURIComponent(x); } catch { return x; } }); return r[0] && !(r[0] === "f" && !r[1]) ? r : ["f", remember("last") && loc(remember("last")) ? remember("last") : S.locations[0]?.id || ""]; };
const locIcon = l => l.kind === "network" ? "net" : l.kind !== "folder" || clouds[l.icon] ? "cloud" : "disk";

function frame() {
  const [what, where] = route();
  const busy = S.transfers.filter(t => t.state === "running" || t.state === "asking").length;
  const link = (href, ic, text, on, extra) => h("a", { href, "aria-current": on ? "page" : undefined, class: on ? "on" : "" }, icon(ic), h("span.grow.cut", text), extra);
  fill(side, 
    h("div.brand", h("img", { src: "/edx-logo.png", alt: "" }), h("div.grow", h("b", "EDX Drive"), h("small.cut", S.name))),
    h("div.row", h("h3.grow", "Locations"), S.admin && h("button.plain.icon", { "aria-label": "Add a location", title: "Add a location", onclick: addLocation }, icon("plus"))),
    ...S.locations.map(l => {
      const a = link(to("f", l.id), locIcon(l), h("span", h("span.cut", { style: "display:block" }, l.name), l.disk ? h("div.meter", { title: size(l.free) + " free" }, h("i", { style: `width:${100 - 100 * l.free / l.disk}%` })) : l.broken ? h("small.warn", "Not connected") : ""), what === "f" && where === l.id);
      if (S.admin) a.addEventListener("contextmenu", e => { e.preventDefault(); locMenu(l, e.clientX, e.clientY); });
      return a;
    }),
    h("h3", "Share"), S.admin && link(to("near"), "near", "Nearby and codes", what === "near", busy ? h("span.count", String(busy)) : ""), link(to("links"), "link", "Links", what === "links"),
    h("h3", "Look after"), S.admin && link(to("sync"), "sync", "Sync and backup", what === "sync", S.jobs.some(j => j.bad) ? h("span.count", "!") : ""), link(to("space"), "chart", "Storage", what === "space"), link(to("bin"), "bin", "Bin", what === "bin"),
    h("h3", "This drive"), link(to("settings"), "gear", "Settings", what === "settings"),
  );
  side.onclick = e => { if (e.target.closest("a")) side.classList.remove("open"); };
  const tab = (href, ic, text, on, n) => h("a", { href, class: on ? "on" : "" }, icon(ic), text, n ? h("span.count", String(n)) : "");
  fill(tabs, h("button", { onclick: e => { e.stopPropagation(); side.classList.toggle("open"); } }, icon("menu"), "Places"), tab(to("f", what === "f" ? where : here.loc || S.locations[0]?.id || ""), "folder", "Files", what === "f"),
    S.admin ? tab(to("near"), "near", "Nearby", what === "near", busy) : tab(to("links"), "link", "Links", what === "links"), tab(to("space"), "chart", "Storage", what === "space"), tab(to("settings"), "gear", "Settings", what === "settings"));
}
document.addEventListener("pointerdown", e => { if (side?.classList.contains("open") && !side.contains(e.target) && !e.target.closest(".tabs button")) side.classList.remove("open"); });

let turn = 0;
async function go(quietly) {
  quietly = quietly === true;
  const mine = ++turn, r = route();
  frame();
  if (!quietly) { picked.clear(); page.scrollTop = 0; }
  const views = { f: files, near, links, space, bin, settings, find, sync, activity };
  try { await (views[r[0]] || files)(r.slice(1), () => mine === turn, quietly); }
  catch (e) { if (mine === turn) fill(page, h("div.empty", icon("close"), h("h2", "That can't be shown"), h("p", e.message), h("button", { onclick: () => go() }, "Try again"))); }
}
const title = (t, ...more) => { document.title = t + " · EDX Drive"; return h("div.head", h("h1.grow", t), ...more); };

// ----------------------------------------------------------------------------------------------- files

let here = { loc: "", path: "" };
async function files([id, ...rest], current, quietly) {
  if (!id || !loc(id)) {
    fill(page, h("div.empty", icon("folder"), h("h2", S.locations.length ? "Choose a location" : "Nothing here yet"), h("p", S.admin ? "Add a folder, a disk or a cloud drive to begin." : "Ask whoever runs this drive to share a location with you."), S.admin && h("button.main", { onclick: addLocation }, icon("plus"), "Add a location")));
    here = { loc: "", path: "" }; return;
  }
  const path = rest.filter(Boolean).join("/"), l = loc(id);
  if (!quietly) page.setAttribute("aria-busy", "true");
  let list;
  try { list = await call("GET", "/api/list" + q({ loc: id, path })); } finally { page.removeAttribute("aria-busy"); }
  if (!current()) return;
  here = { loc: id, path }; items = list; remember("last", id);
  picked = new Set([...picked].filter(n => items.some(e => e.name === n)));
  drawFiles(l);
}

function sorted() {
  const [by, down] = sort, d = down ? -1 : 1, names = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });
  return [...items].sort((a, b) => b.dir - a.dir || d * (by === "size" ? a.size - b.size : by === "mod" ? new Date(a.mod) - new Date(b.mod) : 0) || (by === "name" ? d : 1) * names.compare(a.name, b.name));
}

function crumbs(id, path) {
  const out = [h("a.cut", { href: to("f", id) }, loc(id).name)];
  let at = ""; for (const p of path ? path.split("/") : []) { at = join(at, p); out.push(icon("right"), h("a.cut", { href: to("f", id, at) }, p)); }
  return h("nav.crumbs", { "aria-label": "Folder" }, out);
}

function drawFiles(l) {
  const w = l.can === "write";
  document.title = (base(here.path) || l.name) + " · EDX Drive";
  const search = isLocal(l.id) && h("form.find", { role: "search", onsubmit(e) { e.preventDefault(); const s = e.target.s.value.trim(); if (s) location.hash = to("find", l.id, here.path || ".", s); } }, icon("search"), h("input", { name: "s", type: "search", placeholder: "Search here", "aria-label": "Search in this folder" }));
  const head = h("div.head", crumbs(l.id, here.path), search,
    h("button.icon.plain", { "aria-label": look === "list" ? "Show as pictures" : "Show as a list", title: look === "list" ? "Pictures" : "List", onclick() { look = look === "list" ? "grid" : "list"; remember("look", look); drawFiles(l); } }, icon(look === "list" ? "grid" : "list")),
    clip && w && h("button", { onclick: tried(paste) }, icon("copy"), `Put ${things(clip.paths.length, "item")} here`),
    w && h("button.main", { onclick(e) { const r = e.currentTarget.getBoundingClientRect(); menu(r.left, r.bottom + 4, [["up", "Upload files", () => choose().then(put)], !/Android|iPhone|iPad/.test(navigator.userAgent) && ["folder", "Upload a folder", () => choose(true).then(put)], ["plus", "New folder", newFolder], ["text", "New text file", newText]]); } }, icon("plus"), "Add"));
  const kids = sorted();
  if (!kids.length) {
    fill(page, head, h("div.empty", icon("folder"), h("h2", "This folder is empty"), w && h("p", "Drop files here, or use Add.")));
    return;
  }
  const by = (k, t, cls) => h("button" + (cls || ""), { "aria-sort": sort[0] === k ? (sort[1] ? "descending" : "ascending") : undefined, onclick() { sort = sort[0] === k && !sort[1] ? [k, "down"] : [k]; remember("sort", sort.join(" ")); drawFiles(l); } }, t + (sort[0] === k ? (sort[1] ? " ↓" : " ↑") : ""));
  const all = h("input", { type: "checkbox", "aria-label": "Choose everything", checked: picked.size === kids.length, onchange(e) { picked = new Set(e.target.checked ? kids.map(k => k.name) : []); drawFiles(l); } });
  all.indeterminate = picked.size > 0 && picked.size < kids.length;
  const ul = h("ul.files" + (look === "grid" ? ".grid" : ""), h("li.top", all, h("span"), by("name", "Name"), by("size", "Size", ".hide"), by("mod", "Changed", ".hide"), h("span.hide")));
  let last = -1;
  const bar = h("div");
  const mark = () => { for (const li of ul.children) if (li.dataset.name !== undefined) { const on = picked.has(li.dataset.name); li.classList.toggle("picked", on); li.querySelector("input").checked = on; } all.checked = picked.size === kids.length; all.indeterminate = picked.size > 0 && !all.checked; page.classList.toggle("choosing", picked.size > 0); fill(bar, ...(picked.size ? [actions(l)] : [])); };
  const pick = (i, e) => { const n = kids[i].name; if (e.shiftKey && last >= 0) for (let k = Math.min(i, last); k <= Math.max(i, last); k++) picked.add(kids[k].name); else picked.has(n) ? picked.delete(n) : picked.add(n); last = i; mark(); };
  const frag = document.createDocumentFragment();
  kids.forEach((e, i) => {
    const p = join(here.path, e.name), href = e.dir ? to("f", l.id, p) : fileURL(l.id, p, true);
    const pic = h("div.pic", icon(e.type));
    if (e.type === "image" && /\.(jpe?g|png|gif)$/i.test(e.name) && isLocal(l.id)) { const im = h("img", { loading: "lazy", alt: "", src: "/api/thumb" + q({ loc: l.id, path: p, v: e.mod + e.size }), onload: () => fill(pic, im), onerror: () => im.remove() }); im.style.position = "absolute"; im.style.width = "1px"; im.style.height = "1px"; im.addEventListener("load", () => im.removeAttribute("style")); pic.style.position = "relative"; pic.append(im); }
    const li = h("li", { "data-name": e.name, draggable: w ? "true" : undefined, onclick(ev) { if (ev.target.closest("a,button,input")) return; if (ev.ctrlKey || ev.metaKey || ev.shiftKey || picked.size) pick(i, ev); else li.querySelector("a").click(); }, oncontextmenu(ev) { ev.preventDefault(); if (!picked.has(e.name)) { picked = new Set([e.name]); mark(); } fileMenu(l, ev.clientX, ev.clientY); } },
      h("input", { type: "checkbox", "aria-label": "Choose " + e.name, checked: picked.has(e.name), onclick: ev => { ev.stopPropagation(); setTimeout(() => pick(i, ev)); } }), pic,
      h("a.open", { href, draggable: "false", onclick(ev) { if (ev.ctrlKey || ev.metaKey || ev.shiftKey) { ev.preventDefault(); pick(i, ev); } else if (!e.dir) { ev.preventDefault(); openFile(e); } } }, h("span.cut", { style: "display:block" }, e.name), h("small", e.dir ? when(e.mod) : size(e.size) + " · " + when(e.mod))),
      h("span.num", e.dir ? "" : size(e.size)), h("span.num", when(e.mod)), h("button.more", { "aria-label": "More for " + e.name, onclick(ev) { picked = new Set([e.name]); mark(); const r = ev.currentTarget.getBoundingClientRect(); fileMenu(l, r.right - 210, r.bottom); } }, icon("more")));
    if (w) {
      li.addEventListener("dragstart", ev => { if (!picked.has(e.name)) { picked = new Set([e.name]); mark(); } ev.dataTransfer.setData("text/x-edx", "1"); ev.dataTransfer.effectAllowed = "copyMove"; });
      if (e.dir) { li.addEventListener("dragover", ev => { if (ev.dataTransfer.types.includes("text/x-edx")) { ev.preventDefault(); li.classList.add("target"); } }); li.addEventListener("dragleave", () => li.classList.remove("target")); li.addEventListener("drop", ev => { if (!ev.dataTransfer.types.includes("text/x-edx")) return; ev.preventDefault(); ev.stopPropagation(); li.classList.remove("target"); if (!picked.has(e.name)) move(l.id, chosen(), l.id, p, ev.ctrlKey || ev.altKey).catch(oops); }); }
    }
    frag.append(li);
  });
  ul.append(frag);
  const bytes = kids.reduce((n, e) => n + e.size, 0), dirs = kids.filter(e => e.dir).length;
  fill(page, head, ul, h("p.dim", { style: "margin-top:12px" }, [dirs && things(dirs, "folder"), kids.length - dirs && `${things(kids.length - dirs, "file")}, ${size(bytes)}`].filter(Boolean).join(" · ")), bar);
  mark();
}

const chosen = () => [...picked].map(n => join(here.path, n));
function openFile(e) {
  const list = e.type === "image" ? sorted().filter(x => x.type === "image") : [e], l = here.loc, at = here.path;
  see(list, list.indexOf(e), (x, view) => fileURL(l, join(at, x.name), view), { edit: x => can(l) && (text => saveText(l, join(at, x.name), text, "replace")) });
}
async function saveText(l, path, text, exists) {
  const b = new Blob([text]);
  const r = await fetch("/api/upload" + q({ loc: l, path, id: crypto.getRandomValues(new Uint32Array(4)).join("-"), offset: 0, total: b.size, exists }), { method: "PUT", headers: { "X-EDX": "1" }, body: b });
  const j = await r.json(); if (!r.ok) throw new Error(j.error);
  return j.path;
}

function options(l) {
  const one = picked.size === 1 && items.find(e => e.name === [...picked][0]), w = l.can === "write", p = chosen();
  return [
    ["down", "Download", () => { location.href = one && !one.dir ? fileURL(l.id, p[0]) : "/api/zip" + q({ loc: l.id, path: p, name: one ? one.name : base(here.path) || l.name }); }],
    w && one && ["link", "Share a link", () => shareLink(l.id, p[0], one)],
    S.admin && ["send", "Send to a device", () => sendTo(l.id, p)],
    w && one && ["edit", "Rename", rename],
    w && ["move", "Move", () => { clip = { loc: l.id, paths: p }; toast("Open the folder they should go in, then choose Put here."); drawFiles(l); }],
    ["copy", "Copy", () => { clip = { loc: l.id, paths: p, copy: true }; toast("Open the folder the copies should go in, then choose Put here."); drawFiles(l); }],
    w && ["bin", "Delete", remove, "danger"],
  ].filter(Boolean);
}
const fileMenu = (l, x, y) => menu(x, y, options(l));
const actions = l => h("div.bar", { role: "toolbar", "aria-label": "Chosen files" }, h("b", String(picked.size)), options(l).map(([ic, t, f, c]) => h("button" + (c ? "." + c : ""), { title: t, "aria-label": t, onclick: f }, icon(ic), h("span", t))), h("button", { "aria-label": "Choose none", onclick() { picked.clear(); drawFiles(l); } }, icon("close")));

const put = (list, l = here.loc, at = here.path) => upload(list.map(f => ({ file: f.file, path: join(at, f.path), url: o => "/api/upload" + q({ loc: l, ...o }) })), () => soon("files", () => go(true)));
async function newFolder() { const f = await ask("New folder", field("Name", "name", { required: true, maxlength: 255 }), "Make"); if (f) try { await call("POST", "/api/mkdir" + q({ loc: here.loc, path: join(here.path, f.name.trim().replace(/[\/\\]/g, "-")) }), {}); go(true); } catch (e) { oops(e); } }
async function newText() { const f = await ask("New text file", field("Name", "name", { required: true, value: "Notes.txt" }), "Make"); if (f) try { const p = await saveText(here.loc, join(here.path, f.name.trim().replace(/[\/\\]/g, "-")), "", "keep"); await go(true); const e = items.find(x => x.name === base(p)); if (e) openFile(e); } catch (e) { oops(e); } }
async function rename() {
  const n = [...picked][0], f = ask("Rename", field("New name", "name", { value: n, required: true, maxlength: 255 }), "Rename", { onsubmit: v => call("POST", "/api/rename", { loc: here.loc, path: join(here.path, n), name: v.name.trim() }) });
  const i = document.querySelector("dialog input"); if (n.lastIndexOf(".") > 0) i?.setSelectionRange(0, n.lastIndexOf("."));
  if (await f) { picked.clear(); go(true); }
}
async function remove() {
  const p = chosen(), l = here.loc;
  if (!loc(l).bin && !await ask(`Delete ${things(p.length, "item")} for good?`, h("p", "Network drives have no bin, so this can't be undone."), "Delete for good", { danger: true })) return;
  const was = isLocal(l) ? new Set((await call("GET", "/api/bin" + q({ loc: l }))).map(b => b.id)) : null;
  try {
    await call("POST", "/api/delete", { loc: l, paths: p }); picked.clear(); go(true);
    const text = `${things(p.length, "item")} ${loc(l).bin ? "moved to the bin" : "deleted"}.`;
    if (was) toast(text, tried(async () => { const ids = (await call("GET", "/api/bin" + q({ loc: l }))).filter(b => !was.has(b.id) && p.includes(b.from)).map(b => b.id); await call("POST", "/api/bin" + q({ loc: l }), { ids, restore: true }); go(true); }), "Undo");
    else toast(text);
  } catch (e) { oops(e); go(true); }
}
async function move(from, paths, toLoc, dir, copy) { const r = await call("POST", "/api/move", { loc: from, paths, to: toLoc, dir, copy: !!copy }); picked.clear(); if (!r.done) toast("That's a lot: it'll carry on by itself."); go(true); }
async function paste() { const c = clip; await move(c.loc, c.paths, here.loc, here.path, c.copy); clip = null; go(true); }

function drops() {
  let over = null, depth = 0;
  const files = e => e.dataTransfer?.types.includes("Files");
  const stop = () => { depth = 0; over?.remove(); over = null; };
  page.addEventListener("dragenter", e => { if (!files(e) || !can(here.loc) || route()[0] !== "f") return; e.preventDefault(); if (!depth++) page.append(over = h("div.drop", "Drop to upload here")); });
  page.addEventListener("dragleave", e => { if (files(e) && over && !--depth) stop(); });
  addEventListener("dragover", e => { if (files(e)) e.preventDefault(); });
  addEventListener("drop", e => { if (!files(e)) return; e.preventDefault(); const ok = over; stop(); if (ok) { const { loc: l, path } = here; dropped(e.dataTransfer).then(f => put(f, l, path)).catch(oops); } });
}
addEventListener("keydown", e => {
  if (!S || route()[0] !== "f" || document.querySelector("dialog[open],.menu") || /INPUT|TEXTAREA|SELECT/.test(e.target.tagName) && e.target.type !== "checkbox") return;
  const l = loc(here.loc); if (!l) return;
  if (e.key === "Delete" && picked.size && l.can === "write") remove();
  if (e.key === "F2" && picked.size === 1 && l.can === "write") rename();
  if (e.key === "Escape" && picked.size) { picked.clear(); drawFiles(l); }
  if (e.key === "a" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); picked = new Set(items.map(x => x.name)); drawFiles(l); }
  if (e.key === "Backspace" && here.path) location.hash = to("f", here.loc, parent(here.path));
  if (e.key === "/") { e.preventDefault(); page.querySelector(".find input")?.focus(); }
});

function found(l, list) {
  return h("ul.list", list.map(e => h("li", h("div.pic", icon(e.type)), h("div.grow", h("a.cut", { style: "display:block", href: e.dir ? to("f", l, e.path) : fileURL(l, e.path, true), onclick(ev) { if (!e.dir) { ev.preventDefault(); see([e], 0, (x, v) => fileURL(l, e.path, v)); } } }, e.name), h("small.cut", h("a", { href: to("f", l, parent(e.path)) }, parent(e.path) || loc(l).name))), h("span.num", e.dir ? "" : size(e.size)))));
}
async function find([id, ...rest], current) {
  const s = rest.pop(), path = rest.join("/") === "." ? "" : rest.join("/");
  fill(page, h("div.head", crumbs(id, path)), h("p.dim", "Looking…"));
  const list = await call("GET", "/api/search" + q({ loc: id, path, q: s }));
  if (!current()) return;
  document.title = s + " · EDX Drive";
  fill(page, h("div.head", crumbs(id, path)), h("h1", { style: "margin-bottom:10px" }, `“${s}”`), h("p.dim", list.length >= 500 ? "The first 500 matches." : list.length ? things(list.length, "match", "matches") : "Nothing here has that in its name."), found(id, list));
}

// ----------------------------------------------------------------------------------------------- links

const bestBase = () => S.reach.url || (S.here ? S.reach.local[0] || location.origin : location.origin);
const linkURL = id => bestBase() + "/s/" + id;
function linkBox(url, note) {
  return [h("div.qr", h("img", { src: "/api/qr" + q({ text: url }), alt: "QR code for this link" })), h("p.mono", { style: "text-align:center" }, url), h("div.row.wrap", { style: "justify-content:center" }, h("button.main", { type: "button", onclick: () => copyText(url) }, icon("copy"), "Copy"), navigator.share && h("button", { type: "button", onclick: () => navigator.share({ url }).catch(() => {}) }, icon("send"), "Send")), note && h("p.dim", { style: "margin-top:12px" }, note)];
}
const reachNote = () => S.reach.url ? "It opens from anywhere while EDX Drive is running." : S.here || S.admin ? "It opens on your own network only. To share further, turn on “Reach it from anywhere” in Settings." : "";

async function shareLink(l, path, e) {
  const r = await ask("Share " + e.name, [
    e.dir && h("label.field", h("span", "People with the link can"), h("select", { name: "kind" }, h("option", { value: "look" }, "Look and download"), h("option", { value: "drop" }, "Only add files (a drop box)"))),
    h("label.field", h("span", "It ends"), h("select", { name: "hours" }, [["24", "After a day"], ["168", "After a week"], ["720", "After 30 days"], ["0", "When I remove it"]].map(([v, t]) => h("option", { value: v, selected: v === "168" }, t)))),
    field("Password", "password", { autocomplete: "off", placeholder: "None" }, "Optional."), field("Downloads allowed", "limit", { type: "number", min: 0, placeholder: "Any number" }, "Optional."),
  ], "Make link", { onsubmit: f => call("POST", "/api/shares", { loc: l, path, password: f.password, hours: +f.hours, limit: +f.limit || 0, upload: f.kind === "drop" }) });
  if (r) ask("Link to " + e.name, linkBox(linkURL(r.id), reachNote()), null);
}
async function links() {
  fill(page, title("Links"), S.shares.length ? h("div.card", h("ul.list", S.shares.map(s => {
    const over = s.expires && new Date(s.expires) < new Date(), l = loc(s.location);
    return h("li", icon(s.upload ? "up" : "link"), h("div.grow", h("b.cut", { style: "display:block" }, s.name), h("small", [over ? "Ended" : s.expires ? "Ends " + when(s.expires) : "No end date", s.upload ? "drop box" : s.limit ? `${s.used} of ${s.limit} downloads` : things(s.used, "download"), s.password && "password", l?.name, S.admin && s.by && "by " + s.by].filter(Boolean).join(" · "))),
      !over && h("button.plain.icon", { "aria-label": "Show the link to " + s.name, onclick: () => ask("Link to " + s.name, linkBox(linkURL(s.id), reachNote()), null) }, icon("copy")),
      h("button.plain.icon.danger", { "aria-label": "Remove the link to " + s.name, onclick: tried(async () => { await call("POST", "/api/shares/remove", { id: s.id }); await refresh(); go(true); toast("That link no longer works."); }) }, icon("bin")));
  }))) : h("div.empty", icon("link"), h("h2", "No links yet"), h("p", "Choose a file or folder, then “Share a link”. Anyone you give it to can open it, without an account.")));
}

// ---------------------------------------------------------------------------------------------- nearby

const devIcon = d => d.kind === "phone" ? "phone" : "computer";
async function look4() { return (await call("GET", "/api/devices")).sort((a, b) => a.name.localeCompare(b.name)); }

async function sendTo(l, paths) {
  const ul = h("ul.list"), box = h("div", h("p.dim", "Looking for devices on this network…"));
  let stop = false;
  const draw = list => { fill(ul, ...list.map(d => h("li", icon(devIcon(d)), h("div.grow", h("b", d.name), h("small", [d.system, d.ip].filter(Boolean).join(" · "))), h("button.main", { type: "button", onclick: tried(() => deliver(d, { loc: l, paths })) }, "Send")))); fill(box, list.length ? "" : h("p.dim", "No devices yet. Open EDX Drive or LocalSend on the other device, on the same network.")); };
  const d = ask(`Send ${things(paths.length, "item")}`, [h("h3", "With a code"), h("p.dim", "For another EDX Drive, on this network or reaching this one from outside."), h("p", h("button", { type: "button", onclick: tried(async () => { const r = await call("POST", "/api/code/send", { loc: l, paths }); document.querySelector("dialog[open]")?.close(); showCode(r.code); }) }, icon("send"), "Make a code")), h("h3", "To a device nearby"), box, ul], null).then(() => stop = true);
  call("POST", "/api/devices/scan", {}).then(x => { if (!stop) draw(x); }).catch(oops);
  look4().then(x => { if (x.length) draw(x); }).catch(() => {});
  return d;
}
async function deliver(d, what, pin) {
  const at = location.hash;
  try { await call("POST", "/api/devices/send", { to: d.id, pin, ...what }); }
  catch (e) {
    if (e.code !== 428) throw e;
    const f = await ask(d.name + " wants a PIN", field("PIN", "pin", { required: true, autocomplete: "off", inputmode: "numeric" }), "Send");
    if (f) return deliver(d, what, f.pin); return;
  }
  document.querySelector("dialog[open]")?.close(); toast(`Offered to ${d.name}: they'll be asked to accept.`); if (location.hash === at) location.hash = to("near");
}
const showCode = code => ask("Your code", [h("div.code", code), h("div.row", { style: "justify-content:center" }, h("button.main", { type: "button", onclick: () => copyText(code) }, icon("copy"), "Copy")), h("p", { style: "margin-top:14px" }, "On the other device, open EDX Drive, then Nearby and codes, and type it in. Or run ", h("code", "edx-drive receive " + code), "."), h("p.dim", S.reach.url ? `From another network, they also give this address: ${S.reach.url.replace("https://", "")}` : "It works once, for 30 minutes, on this network.")], null);

async function near(_, current) {
  const devs = h("ul.list"), note = h("p.dim"), trans = h("div");
  const drawDevs = l => { note.textContent = l.length ? "" : "None yet. Open EDX Drive or LocalSend on the other device, on the same network."; fill(devs, ...l.map(d => h("li", icon(devIcon(d)), h("div.grow", h("b", d.name), h("small", [d.system, d.via && "with " + d.via, d.ip].filter(Boolean).join(" · "))), !d.via && h("button", { onclick: tried(() => netForm({ name: d.name, url: `https://${d.ip}:${d.port}/dav/` })) }, "Open its files"), h("button", { onclick: async () => { const f = await ask("Message to " + d.name, h("label.field", h("span", "Message"), h("textarea", { name: "text", required: true })), "Send"); if (f) deliver(d, { text: f.text }).catch(oops); } }, "Message")))); };
  near.transfers = () => {
    const l = S.transfers;
    fill(trans, ...(l.length ? [h("div.card", h("div.row", h("h2.grow", "Transfers"), l.some(t => /done|failed/.test(t.state)) && h("button.plain", { onclick: tried(() => call("POST", "/api/transfer", { do: "clear" })) }, "Clear finished")), h("ul.list", l.map(t => {
      const going = t.state === "running" || t.state === "asking", way = { in: "From ", out: "To ", copy: "Copying to ", move: "Moving to ", sync: "Keeping in step: ", note: "Connecting " }[t.way] || "";
      return h("li", icon(t.way === "in" ? "down" : t.way === "out" ? "send" : "copy"), h("div.grow", h("b.cut", { style: "display:block" }, t.text ? "Message" : t.files?.[0] || t.who, t.count > 1 ? ` and ${t.count - 1} more` : ""), t.text && h("div", { style: "white-space:pre-wrap;overflow-wrap:anywhere" }, t.text),
        h("small" + (t.state === "failed" ? ".bad" : ""), way + t.who + " · " + (t.state === "failed" ? t.error : t.state === "asking" ? "waiting for you" : t.state === "done" ? "finished" + (t.total ? ", " + size(t.total) : "") : t.moved ? size(t.moved) + (t.total ? " of " + size(t.total) : "") : "waiting for them")), going && t.total ? h("div.track", h("i", { style: `width:${100 * t.moved / t.total}%` })) : "", t.code && going ? h("div.mono", t.code) : ""),
        t.state === "asking" && h("button.main", { onclick: tried(() => call("POST", "/api/transfer", { id: t.id, do: "accept" })) }, "Accept"), t.text && h("button.plain.icon", { "aria-label": "Copy the message", onclick: () => copyText(t.text) }, icon("copy")),
        going && h("button.plain.icon", { "aria-label": "Stop", onclick: tried(() => call("POST", "/api/transfer", { id: t.id, do: t.state === "asking" ? "decline" : "stop" })) }, icon("close")));
    })))] : []));
  };
  near.transfers();
  const st = S.settings;
  const codeForm = h("form", { onsubmit(e) { e.preventDefault(); const f = e.target; tried(async () => { f.go.disabled = true; try { await call("POST", "/api/code/receive", { code: f.code.value, host: f.host.value }); f.reset(); toast("Receiving into “Received”."); } finally { f.go.disabled = false; } })(); } },
    h("div.row.wrap", h("input.grow", { name: "code", required: true, placeholder: "42-amber-otter", "aria-label": "Code", autocapitalize: "none", autocomplete: "off", spellcheck: "false", style: "flex:1 1 200px" }), h("button.main", { name: "go" }, icon("down"), "Receive")),
    h("details", { style: "margin-top:10px" }, h("summary.dim", "The sender is on another network"), field("Their address", "host", { placeholder: "drive.example.com:8443", autocapitalize: "none" }, "Theirs has to be reachable from outside.")));
  fill(page, title("Nearby and codes"), trans,
    h("div.card", h("h2", "Receive with a code"), h("p.dim", "Type the code the other device is showing."), codeForm),
    h("div.card", h("div.row", h("h2.grow", "Devices on this network"), h("button", { onclick: tried(async () => { note.textContent = "Looking…"; drawDevs(await call("POST", "/api/devices/scan", {})); }) }, icon("search"), "Look")), devs, note,
      st.nearbyProblem && h("p.warn", st.nearbyProblem), h("p.dim", st.nearby ? `This one shows as “${st.name}”. To send files, choose them first, then “Send to a device”.` : "Receiving is off: turn it on in Settings."),
      h("details", h("summary.dim", "Type a device's address"), h("form.row", { style: "margin-top:8px", onsubmit(e) { e.preventDefault(); const ip = e.target.ip.value; tried(async () => drawDevs(await call("POST", "/api/devices/knock", { ip })))(); } }, h("input.grow", { name: "ip", placeholder: "192.168.1.20", "aria-label": "Address", required: true }), h("button", "Find")))));
  drawDevs(await look4());
  const t = setInterval(async () => { if (!current()) return clearInterval(t); try { drawDevs(await look4()); } catch {} }, 5000);
}

// --------------------------------------------------------------------------------------- storage and bin

const shades = { image: ["#e7a3ad", "Pictures"], video: ["#8d6bc4", "Videos"], audio: ["#f0a359", "Music"], document: ["#6fb3d9", "Documents"], text: ["#8fd6a5", "Text and code"], archive: ["#c46b78", "Archives"], file: ["#9e8c99", "Other"] };
const pickLoc = (what, id) => h("select", { "aria-label": "Location", style: "width:auto", onchange: e => location.hash = to(what, e.target.value) }, S.locations.filter(l => l.kind === "folder").map(l => h("option", { value: l.id, selected: l.id === id }, l.name)));
const firstLocal = id => loc(id)?.kind === "folder" ? id : isLocal(here.loc) ? here.loc : S.locations.find(l => l.kind === "folder")?.id;

async function space([id, ...rest], current) {
  id = firstLocal(id); const path = rest.join("/");
  if (!id) return fill(page, title("Storage"), h("div.empty", icon("chart"), h("p", "Add a folder on this computer to see what fills it.")));
  fill(page, title("Storage", pickLoc("space", id)), h("p.dim", "Counting…"));
  const u = await call("GET", "/api/usage" + q({ loc: id, path }));
  if (!current()) return;
  const types = Object.entries(u.types).sort((a, b) => b[1] - a[1]).filter(t => t[1]), top = u.inside[0]?.size || 1;
  const dup = h("div", h("p.dim", "Finds files with exactly the same contents, whatever they're called."), h("button", { onclick: tried(async () => {
    const say = dup.firstChild; say.textContent = "Comparing files…";
    const l = await call("GET", "/api/duplicates" + q({ loc: id, path }));
    const spare = l.reduce((n, g) => n + g.size * (g.files.length - 1), 0);
    fill(dup, h("p", l.length ? `${size(spare)} could be freed. Nothing is deleted unless you choose it.` : "No two files are the same."), ...l.slice(0, 100).map(g => h("details", h("summary", `${g.files[0].name} · ${g.files.length} copies of ${size(g.size)}`), h("ul.list", g.files.map(f => {
      const li = h("li", h("span.grow.mono", f.path), can(id) && h("button.plain.danger", { onclick: tried(async () => { if (li.parentNode.children.length < 2) return toast("That's the last copy, so it stays."); await call("POST", "/api/delete", { loc: id, paths: [f.path] }); li.remove(); toast("Moved to the bin."); }) }, "Delete")); return li;
    })))));
  }) }, icon("search"), "Find duplicates"));
  fill(page, title("Storage", pickLoc("space", id)), path && h("div", crumbsTo("space", id, path)),
    h("div.card", h("div.big", size(u.total)), h("p.dim", `in ${things(u.files, "file")} and ${things(u.folders, "folder")}` + (u.disk ? ` · ${size(u.free)} free of ${size(u.disk)}` : "")), types.length > 0 && h("div.types", { "aria-hidden": "true" }, types.map(([t, n]) => h("i", { style: `flex:${n / u.total};background:${shades[t]?.[0] || "#9e8c99"}` }))), h("ul.key", types.map(([t, n]) => h("li", h("i", { style: "background:" + (shades[t]?.[0] || "#9e8c99") }), (shades[t]?.[1] || t) + " ", h("small", { style: "display:inline" }, size(n)))))),
    u.inside.length > 0 && h("div.card", h("h2", "What's in " + (base(path) || loc(id).name)), h("ul.list", u.inside.slice(0, 40).map(x => h("li", icon(x.dir ? "folder" : "file"), h("div.grow", h("a.cut", { style: "display:block", href: x.dir ? to("space", id, join(path, x.name)) : to("f", id, path) }, x.name), h("div.track", h("i", { style: `width:${100 * x.size / top}%` }))), h("span.num", size(x.size)))))),
    u.biggest.length > 0 && h("div.card", h("h2", "Biggest files"), found(id, u.biggest.slice(0, 10))), h("div.card", h("h2", "Duplicates"), dup),
    !path && h("div.card", h("h2", "Bin"), h("p", u.bin ? `The bin and unfinished uploads hold ${size(u.bin)}.` : "The bin is empty."), u.bin > 0 && h("a.btn", { href: to("bin", id) }, "Open the bin")));
}
function crumbsTo(what, id, path) { const n = crumbs(id, path); let at = ""; [...n.querySelectorAll("a")].forEach((a, i) => { if (i) at = join(at, path.split("/")[i - 1]); a.href = to(what, id, at); }); return n; }

async function bin([id], current) {
  id = firstLocal(id);
  if (!id) return fill(page, title("Bin"), h("div.empty", icon("bin"), h("p", "Files deleted from cloud drives are in the service's own bin.")));
  const l = await call("GET", "/api/bin" + q({ loc: id })); if (!current()) return;
  const act = (ids, restore) => tried(async () => { if (!restore && !await ask("Delete for good?", h("p", `${things(ids.length, "item")} can't be got back after this.`), "Delete for good", { danger: true })) return; await call("POST", "/api/bin" + q({ loc: id }), { ids, restore }); go(true); });
  fill(page, title("Bin", pickLoc("bin", id), l.length > 0 && can(id) && h("button.danger", { onclick: act(l.map(b => b.id), false) }, "Empty bin")),
    l.length ? h("div.card", h("p.dim", "Things leave the bin for good after 30 days."), h("ul.list", l.map(b => h("li", icon(b.dir ? "folder" : "file"), h("div.grow", h("b.cut", { style: "display:block" }, base(b.from)), h("small.cut", `${parent(b.from) || loc(id).name} · ${when(b.when)}`)), can(id) && h("button", { onclick: act([b.id], true) }, icon("back"), "Restore"), can(id) && h("button.plain.icon.danger", { "aria-label": "Delete " + base(b.from) + " for good", onclick: act([b.id], false) }, icon("close")))))) : h("div.empty", icon("bin"), h("h2", "The bin is empty"), h("p", "Deleted and replaced files wait here for 30 days.")));
}

// ------------------------------------------------------------------------------------ locations, settings

function locMenu(l, x, y) {
  menu(x, y, [l.kind === "network" && ["net", "Change how it connects", () => netForm({ id: l.id, name: l.name, url: l.path })], ["edit", "Rename", async () => { const f = await ask("Rename location", field("Name", "name", { value: l.name, required: true }), "Rename", { onsubmit: v => call("POST", "/api/locations", { id: l.id, name: v.name }) }); if (f) refresh(); }], ["close", "Remove from EDX Drive", () => dropLocation(l), "danger"]]);
}
async function dropLocation(l) { if (await ask("Remove " + l.name + "?", h("p", "The files stay where they are. Links to anything in it stop working."), "Remove", { danger: true, onsubmit: () => call("POST", "/api/locations/remove", { id: l.id }) })) { await refresh(); go(); } }

async function pickFolder() {
  let at = ""; const ul = h("ul.list", { style: "max-height:46vh;overflow:auto" }), box = h("input.grow.mono", { "aria-label": "Folder", spellcheck: "false", onkeydown(e) { if (e.key === "Enter") { e.preventDefault(); tried(() => open(box.value))(); } } });
  const open = async p => { const r = await call("GET", "/api/folders" + q({ path: p })); at = r.path; box.value = r.path; fill(ul, ...[r.up && h("li", h("button.plain", { type: "button", onclick: tried(() => open(r.up)) }, icon("back"), "Up")), ...r.folders.map(f => h("li", h("button.plain", { type: "button", style: "overflow:hidden", onclick: tried(() => open(f.path)) }, icon("folder"), h("span.cut", f.name))))].filter(Boolean)); if (!r.folders.length) ul.append(h("li.dim", "No folders in here.")); };
  await open("");
  return ask("Choose a folder", [h("p.dim", "Open the folder you want, then choose “Use this folder”."), h("div.row", box, h("button", { type: "button", onclick: tried(() => open(box.value)) }, "Go")), ul], "Use this folder", { onsubmit() { if (!at) throw new Error("Choose a disk first."); return at; } });
}
async function added(id) { await refresh(); location.hash = to("f", id); }
async function addLocation() {
  const places = await call("GET", "/api/places").catch(() => ({ clouds: [], mounted: [] })), fresh = c => !S.locations.some(l => l.path === c.path), found = places.clouds.filter(fresh), disks = places.mounted.filter(fresh);
  const shut = () => document.querySelector("dialog[open]")?.close();
  await ask("Add a location", [
    h("ul.list", h("li", icon("folder"), h("div.grow", h("b", "Folder or disk"), h("small", "Anywhere on the computer EDX Drive runs on, USB disks too.")), h("button.main", { type: "button", onclick: tried(async () => { shut(); const path = await pickFolder(); if (path) added(await call("POST", "/api/locations", { path })); }) }, "Choose")),
      h("li", icon("net"), h("div.grow", h("b", "Network drive"), h("small", "Another EDX Drive, a NAS or Nextcloud (WebDAV), or an FTP server.")), h("button", { type: "button", onclick: tried(async () => { shut(); await findDrives(); }) }, "Connect")),
      disks.map(c => h("li", icon(c.network ? "net" : "disk"), h("div.grow", h("b", c.name), h("small.cut", (c.network ? "Network share · " : "") + c.path)), h("button", { type: "button", onclick: tried(async () => { shut(); added(await call("POST", "/api/locations", { path: c.path, name: c.name })); }) }, "Add"))),
      found.map(c => h("li", icon("cloud"), h("div.grow", h("b", c.name), h("small.cut", c.path)), h("button", { type: "button", onclick: tried(async () => { shut(); added(await call("POST", "/api/locations", { path: c.path, name: c.name, icon: c.kind })); }) }, "Add"))),
      ["google", "onedrive", "dropbox"].map(k => h("li", icon("cloud"), h("div.grow", h("b", clouds[k] + " account"), h("small", "Signs in on their own page. " + (S.keys[k] ? "" : "Needs a free app ID the first time."))), h("button", { type: "button", onclick: tried(async () => { shut(); await connect(k); }) }, "Connect")))),
    !["windows", "darwin"].includes(S.system) && h("p.dim", "For a Windows or Samba share, connect it in your file manager first and it's listed here."), h("p.dim", "iCloud Drive has no way in for other apps except the folder Apple's own app keeps: once that's on this computer it's listed here."),
  ], null, { wide: true });
}
// findDrives looks for NAS boxes and the like, and offers to connect to each in the way it speaks
async function findDrives() {
  const can = ["windows", "darwin"].includes(S.system), ul = h("ul.list"), note = h("p.dim", "Looking for drives on your network…"), shut = () => document.querySelector("dialog[open]")?.close();
  const use = d => async () => { shut(); if (d.kind === "smb") return can ? smbForm({ share: "\\\\" + d.ip + "\\", name: d.name }) : toast("Connect it in your file manager first: then it's listed under Add a location."); await netForm({ name: d.name, url: `${d.kind}://${d.ip}:${d.port}/${(d.path || "").replace(/^\//, "")}` }); };
  const kinds = { smb: "Shared folders", https: "WebDAV", http: "WebDAV, not encrypted", ftp: "FTP" };
  const done = ask("Network drives", [h("h3", "Found on your network"), note, ul, h("h3", { style: "margin:14px 0 8px" }, "Or type it in"), h("div.row.wrap", can && h("button", { type: "button", onclick: tried(async () => { shut(); await smbForm(); }) }, icon("net"), "Shared folder (Windows, NAS)"), h("button", { type: "button", onclick: tried(async () => { shut(); await netForm(); }) }, icon("cloud"), "WebDAV or FTP"))], null, { wide: true });
  try {
    const l = await call("GET", "/api/nas");
    note.textContent = l.length ? "" : "Nothing announced itself. Plenty of drives don't: type its address below.";
    fill(ul, l.map(d => h("li", icon("net"), h("div.grow", h("b", d.name), h("small", (kinds[d.kind] || d.kind) + " · " + d.ip)), h("button.main", { type: "button", onclick: tried(use(d)) }, "Connect"))));
  } catch (e) { note.textContent = e.message; }
  return done;
}
async function smbForm(was = {}) {
  const mac = S.system === "darwin"; let id;
  const ok = await ask("Connect a shared folder", [
    field("Shared folder", "share", { required: true, value: was.share || "", placeholder: "\\\\nas\\photos", autocapitalize: "none", spellcheck: "false" }, "The computer, then the name of the folder it shares."),
    field("Name", "user", { autocomplete: "off", autocapitalize: "none" }, "Your name on the NAS or that computer. Empty for a folder open to guests."),
    mac ? h("p.dim", "Finder opens and asks for the password. This carries on once you've connected.") : field("Password", "password", { type: "password", autocomplete: "new-password" }), field("Call it", "name", { value: was.name || "", placeholder: "Photos on the NAS" })],
    "Connect", { onsubmit: async f => { if (mac) toast("Connect in the Finder window."); id = await call("POST", "/api/smb", f); return true; } });
  if (ok) { await added(id); toast("Connected."); }
}

// netForm connects to a drive on another computer, checking with the person before trusting anything unproven
async function netForm(was = {}) {
  let last = { ...was };
  for (let extra = {}; ;) {
    const f = extra.again ? last : await ask(was.id ? "Change " + was.name : "Connect a network drive", [
      field("Address", "url", { required: true, value: last.url || "", placeholder: "https://nas.local/dav/ or ftp://nas.local", autocapitalize: "none", spellcheck: "false" }, "https:// for WebDAV, ftp:// or ftps:// for FTP. Another EDX Drive is https://its-address:8443/dav/"),
      field("Name", "user", { value: last.user || "", autocomplete: "off", autocapitalize: "none" }), field("Password", "password", { type: "password", autocomplete: "new-password", placeholder: was.id ? "Leave as it is" : "" }, "With two-step sign-in on that drive, use an app password from its Settings."),
      !was.id && field("Call it", "name", { value: last.name || "", placeholder: "Attic NAS" })], "Connect");
    if (!f) return;
    last = f;
    try {
      const id = await call("POST", "/api/net", { ...f, id: was.id, trust: extra.trust, plain: extra.plain });
      await refresh(); toast("Connected."); location.hash = to("f", id); return;
    } catch (e) {
      extra = {};
      if (e.code !== 428) { oops(e); continue; }
      const go = e.body.fingerprint
        ? await ask("Is this the right server?", [h("p", "Its certificate isn't vouched for by anyone, which is normal for drives at home. Check that its own settings page shows this fingerprint:"), h("p.mono", e.body.fingerprint), h("p.dim", "It's remembered, so you'll be told if it ever changes.")], "It matches")
        : await ask("Connect without encryption?", h("p", "That server doesn't encrypt. Anyone on the way could read your password and files. Only do this on your own network."), "Connect anyway", { danger: true });
      if (go) extra = { again: true, trust: e.body.fingerprint, plain: !!e.body.plain };
    }
  }
}
async function connect(kind) {
  let key = {};
  if (!S.keys[kind]) {
    key = await ask("Connect " + clouds[kind], [h("p", `${clouds[kind]} asks every app to be registered. It's free and takes about five minutes, once: `, h("a", { href: "https://github.com/Edx-X11/edx-cloud/wiki/Cloud-Drives", target: "_blank", rel: "noopener" }, "step by step"), "."), field("App ID", "id", { required: true, autocomplete: "off" }), kind === "google" && field("Client secret", "secret", { autocomplete: "off" }, "Google gives one to desktop apps too.")], "Continue");
    if (!key) return;
  }
  const r = await call("POST", "/api/clouds/connect", { kind, ...key });
  await ask("Sign in to " + clouds[kind], [h("p", "Their page opens in a new tab. Sign in there and allow EDX Drive, then come back."), h("p", h("a.btn.main", { href: r.url, target: "_blank", rel: "noopener" }, "Open " + clouds[kind]))], null);
}

async function invite() {
  const some = S.locations.map(l => h("label.field", h("span", l.name), h("select", { name: "loc-" + l.id }, [["", "Can't see it"], ["read", "Can look"], ["write", "Can change"]].map(([v, t]) => h("option", { value: v }, t)))));
  let token, name;
  const ok = await ask("Invite someone", [h("p.dim", "They get a link and a QR code, and choose their own password."), field("Their name", "name", { required: true, maxlength: 60, autocomplete: "off" }), some], "Make invite", { onsubmit: async f => {
    const access = {}; for (const l of S.locations) if (f["loc-" + l.id]) access[l.id] = f["loc-" + l.id];
    name = f.name.trim(); token = await call("POST", "/api/users/invite", { name, access }); return true;
  } });
  if (ok) { await refresh(); go(true); await showInvite(name, token); }
}
const inviteLink = async (name, again) => showInvite(name, await call("POST", "/api/users/invite", { name, again }));
const showInvite = (name, token) => ask("Invite for " + name, [h("p", "They scan this with their phone's camera, or open the link. It works once, for 48 hours" + (S.reach.url ? "." : ", on your own network.")), linkBox(bestBase() + "/#/join/" + token), h("p.dim", { style: "margin-top:12px" }, "Their browser warns about the certificate first. On an iPhone: Show Details, then visit this website. Only give this to " + name + ": whoever opens it first gets in.")], null);

async function person(u) {
  const boxes = S.locations.map(l => h("label.field", h("span", l.name), h("select", { name: "loc-" + l.id }, [["", "Can't see it"], ["read", "Can look"], ["write", "Can change"]].map(([v, t]) => h("option", { value: v, selected: (u?.access?.[l.id] || "") === v }, t)))));
  const some = h("div", boxes); const first = !S.ready;
  const admin = h("input", { type: "checkbox", name: "admin", checked: first || !!u?.admin, disabled: first, onchange: e => some.hidden = e.target.checked }); some.hidden = admin.checked;
  const r = await ask(u ? "Change " + u.name : first ? "Make your password" : "Add a person", [field("Name", "name", { value: u?.name || "", required: true, autocomplete: "off", autocapitalize: "none" }), field("Password", "password", { type: "password", minlength: 8, required: !u, autocomplete: "new-password", placeholder: u ? "Leave as it is" : "" }, "At least 8 characters."), h("label.tick", admin, h("span", "Admin", h("small", "Can do everything here, including opening any folder on this computer."))), some, u?.totp && h("label.tick", h("input", { type: "checkbox", name: "reset" }), h("span", "Turn off their two-step sign-in", h("small", "For when they've lost their phone.")))], u ? "Save" : first ? "Make password" : "Add",
    { onsubmit(f) { const access = {}; for (const l of S.locations) if (f["loc-" + l.id]) access[l.id] = f["loc-" + l.id]; return call("POST", "/api/users", { was: u?.name || "", name: f.name, password: f.password, admin: admin.checked, access, resetTOTP: !!f.reset }); } });
  if (r) { await refresh(); go(true); }
}

async function settings() {
  const st = S.settings, set = o => call("POST", "/api/settings", o), r = S.reach;
  const tick = (label, note, k, on) => h("label.tick", h("input", { type: "checkbox", checked: !!on, async onchange(e) { const b = e.target; try { await set({ [k]: b.checked }); await refresh(); b.blur(); go(true); } catch (x) { b.checked = !b.checked; oops(x); } } }), h("span", label, h("small", note)));
  const theme = h("div.card", h("h2", "Look"), h("div.row", [["", "Night"], ["light", "Day"]].map(([v, t]) => h(((document.documentElement.dataset.theme || "") === v ? "button.main" : "button"), { onclick() { if (v) document.documentElement.dataset.theme = v; else delete document.documentElement.dataset.theme; remember("theme", v); settings(); } }, t))));
  const you = h("div.card", h("h2", S.user ? "Signed in as " + S.user : "You're at the computer EDX Drive runs on"), S.user ? h("button", { onclick: tried(async () => { await call("POST", "/api/logout", {}); location.reload(); }) }, "Sign out") : h("p.dim", "That makes you its owner: nothing to sign in to here."));
  const where = h("ul.list"), device = a => (/iPhone|iPad|Android|Windows|Mac|FreeBSD|CrOS|Linux/.exec(a)?.[0] || "Something") + ", " + (/Edg|OPR|Firefox|Chrome|CriOS|Safari/.exec(a)?.[0] || "a browser").replace("Edg", "Edge").replace("OPR", "Opera").replace("CriOS", "Chrome");
  const drawWhere = async () => { const l = await call("GET", "/api/me/sessions"); fill(where, l.map(s => h("li", icon(/iPhone|Android/.test(s.agent) ? "phone" : "computer"), h("div.grow", h("b", device(s.agent)), h("small", [s.this ? "This one" : "", s.from, s.made.startsWith("0001") ? "" : "signed in " + when(s.made)].filter(Boolean).join(" · "))), !s.this && h("button.plain", { onclick: tried(async () => { await call("POST", "/api/me/sessions", { id: s.id }); await drawWhere(); }) }, "Sign out")))); others.hidden = l.length < 2; };
  const others = h("button", { hidden: true, onclick: tried(async () => { await call("POST", "/api/me/sessions", { others: true }); await drawWhere(); toast("Only this device is signed in now."); }) }, "Sign out everywhere else");
  if (S.me) drawWhere().catch(() => {});
  const signed = S.me && h("div.card", h("h2", "Where you're signed in"), where, others);
  const mine = S.me && h("div.card", h("h2", "Two-step sign-in"),
    S.me.totp ? [h("p.good", "On. Signing in needs a code from your phone too."), h("p.dim", things(S.me.spare, "spare code") + " left."), h("button", { onclick: tried(async () => { if (await ask("Turn off two-step sign-in", field("Your password", "password", { type: "password", required: true }), "Turn off", { danger: true, onsubmit: f => call("POST", "/api/me/totp", { do: "off", password: f.password }) })) { await refresh(); go(true); } }) }, "Turn off")]
      : [h("p", "With it on, a stolen password isn't enough to get in. You need an authenticator app on your phone, such as Aegis or Google Authenticator."), h("button.main", { onclick: tried(twoSteps) }, "Turn on")],
    h("h3", { style: "margin:18px 0 6px" }, "App passwords"), h("p.dim", "For programs that open this drive over WebDAV or FTP. Each can be taken away by itself."), S.me.apps.length > 0 && h("ul.list", S.me.apps.map(p => h("li", icon("lock"), h("div.grow", h("b", p.name), h("small", "Made " + when(p.made))), h("button.plain", { onclick: tried(async () => { await call("POST", "/api/me/apps", { remove: p.id }); await refresh(); go(true); }) }, "Remove")))),
    h("button", { onclick: tried(async () => { let pass; if (await ask("New app password", field("What it's for", "name", { required: true, maxlength: 60, placeholder: "Finder on my laptop" }), "Make", { onsubmit: async f => { pass = await call("POST", "/api/me/apps", f); return true; } })) { await refresh(); go(true); await ask("Your app password", [h("div.code", { style: "font-size:1.35rem" }, pass), h("p", "Use it with your name, ", h("b", S.user), ". It's shown only this once.")], null); } }) }, icon("plus"), "Make an app password"));
  if (!S.admin) return fill(page, title("Settings"), you, mine, signed, theme, about());
  const save = (label, name, props, note) => h("form", { onsubmit(e) { e.preventDefault(); const i = e.target.elements[0]; tried(async () => { await set({ [name]: i.type === "number" ? +i.value : i.value }); i.blur(); await refresh(); go(true); toast("Saved."); })(); } }, h("label.field", h("span", label), h("div.row", h("input.grow", { name, ...props }), h("button", "Save")), note && h("small", note)));
  const way = r.busy ? h("p.dim", "Asking your router…") : r.url ? [h("p.good", r.via ? `Your router is letting people in (${r.via}).` : "Using the address below."), linkBox(r.url)] : r.shared ? h("p.warn", "Your router opened the port, but your internet provider shares one address between many homes, so nothing outside can reach it. Ask them for a public IP address, or use a VPN such as Tailscale or WireGuard.") : r.problem ? h("p.warn", `Your router didn't open the port: ${r.problem}. Turn on UPnP in the router's settings, or forward port ${st.port} to this computer by hand and give your address below.`) : "";
  fill(page, title("Settings"),
    h("div.card", h("h2", "People"), S.users.length ? h("ul.list", S.users.map(u => h("li", h("div.grow", h("b", u.name), h("small", (u.admin ? "Admin" : things(Object.keys(u.access || {}).length, "location")) + (u.waits ? " · invited, hasn't joined yet" : u.totp ? " · two-step sign-in" : ""))), S.here && !S.user && !u.totp && !u.waits && h("button", { onclick: tried(() => twoSteps(u.name)) }, "Two-step"), h("button.plain.icon", { title: "Invite link", "aria-label": (u.waits ? "New invite for " : "Link for a new password for ") + u.name, onclick: tried(() => inviteLink(u.name, true)) }, icon("link")), h("button", { onclick: () => person(u) }, "Change"), h("button.plain.icon.danger", { "aria-label": "Remove " + u.name, onclick: tried(async () => { if (await ask("Remove " + u.name + "?", h("p", "They're signed out at once, and links they made stop working."), "Remove", { danger: true })) { await call("POST", "/api/users/remove", { name: u.name }); await refresh(); go(true); } }) }, icon("close"))))) : h("p", "Nobody can sign in from other devices yet."), S.ready ? h("div.row.wrap", h("button.main", { onclick: tried(invite) }, icon("plus"), "Invite someone"), h("button", { onclick: () => person() }, "Add with a password")) : h("button.main", { onclick: () => person() }, icon("plus"), "Make a password"),
      S.ready && h("div", { style: "margin-top:16px" }, tick("Everyone needs two-step sign-in", "People without it are asked to set it up before they can see anything. Programs then need app passwords.", "needTOTP", st.needTOTP))),
    h("div.card", h("h2", "On your other devices"), S.ready ? [h("p", "On the same network, open this address and sign in:"), linkBox(r.local[0] || location.origin), h("p.dim", { style: "margin-top:12px" }, "The first time, the browser warns that it doesn't know this drive's certificate, because the drive made its own. It should have this fingerprint:"), h("p.mono", { style: "font-size:.85rem" }, S.fingerprint)] : h("p", "Make a password first."),
      h("p.dim", "As a drive in Finder, Explorer or a file manager: connect to ", h("code", (r.local[0] || location.origin) + "/dav/"), " (WebDAV).")),
    h("div.card", h("h2", "From anywhere"), tick("Reach it from anywhere", S.ready ? "Asks your router to open a port to this drive, for as long as EDX Drive is running. Anyone can then see the sign-in page, so use a long password." : "Make a password first.", "anywhere", st.anywhere), st.anywhere && way,
      save("Your own address", "address", { value: st.address, placeholder: "drive.example.com", autocapitalize: "none" }, "If you have a name that points at your home. Optional."),
      h("details", h("summary", "Use your own certificate"), h("p.dim", { style: "margin-top:8px" }, "With a certificate from Let's Encrypt or another authority, browsers don't warn. Give the files' full paths on this computer. Renewed files are picked up by themselves."), st.certProblem && h("p.bad", st.certProblem),
        h("form", { onsubmit(e) { e.preventDefault(); const f = e.target; tried(async () => { await set({ cert: f.cert.value, key: f.key.value }); f.cert.blur(); await refresh(); toast("Saved."); })(); } }, field("Certificate file", "cert", { value: st.cert, placeholder: "/etc/letsencrypt/live/…/fullchain.pem" }), field("Key file", "key", { value: st.key }), h("button", "Use it")))),
    h("div.card", h("h2", "Nearby"), save("This device's name", "name", { value: st.name, required: true }), tick("Let nearby devices send files here", "Other EDX Drives on your network can offer files and messages. You're asked each time.", "nearby", st.nearby), tick("Accept files without asking", "Only sensible on a network you trust. Messages always ask.", "autoTake", st.autoTake), (st.trusted || []).length > 0 && [h("b", "Always accepted"), h("ul.list", st.trusted.map(t => h("li", icon("check"), h("span.grow", t.name), h("button.plain", { onclick: tried(async () => { await set({ forget: t.id }); await refresh(); go(true); }) }, "Forget"))))], tick("Work with the LocalSend app too", "Finds phones and computers running LocalSend, and can be found by them. EDX Drives always use their own way between themselves.", "localSend", st.localSend), st.localSendProblem && h("p.warn", "LocalSend devices can't reach this one just now. Is the LocalSend app open on this computer? Only one can use its port."), save("PIN for senders", "PIN", { value: st.pin, placeholder: "None", autocomplete: "off" }),
      h("label.field", h("span", "Received files go in"), h("select", { onchange: tried(async e => { await set({ inbox: e.target.value }); toast("Saved."); }) }, S.locations.filter(l => l.can === "write").map(l => h("option", { value: l.id, selected: l.id === st.inbox }, l.name + " → Received"))))),
    !S.mobile && S.system !== "freebsd" && h("div.card", h("h2", { windows: "In File Explorer", darwin: "In Finder" }[S.system] || "In your file manager"),
      tick({ windows: "Show it all as a drive on this PC", darwin: "Show it all as a disk on this Mac" }[S.system] || "Show it all as a disk on this computer", "Everything here, clouds and network drives too, opens in any program. It comes back each time EDX Drive starts.", "mount", st.mount),
      st.mount && (st.mounted ? h("p", h("span.good", "Connected" + (S.system === "windows" ? " as " + st.mounted.slice(0, 2) : "") + ". "), S.here && !S.user && h("button", { onclick: tried(() => call("POST", "/api/mount/open", {})) }, icon("folder"), "Open it")) : st.mountProblem ? h("p.warn", st.mountProblem) : h("p.dim", "Connecting…")),
      S.system === "windows" && h("label.field", h("span", "Drive letter"), h("select", { style: "width:auto", onchange: tried(async e => { await set({ mountLetter: e.target.value }); toast("Saved."); }) }, h("option", { value: "" }, "Any that's free"), [..."DEFGHIJKLMNOPQRSTUVWXYZ"].map(c => h("option", { value: c + ":", selected: st.mountLetter === c + ":" }, c + ":")))),
      S.system === "windows" && h("small", "Windows itself stops at files over about 50 MB this way. ", h("a", { href: "https://github.com/Edx-X11/edx-cloud/wiki/Network-Drives", target: "_blank", rel: "noopener" }, "How to raise that"), ".")),
    h("div.card", h("h2", "FTP"), tick("Offer files over FTP", "For cameras, scanners, TVs and older programs on your own network. It's never opened to the internet.", "ftp", st.ftp), st.ftpProblem && h("p.bad", st.ftpProblem),
      st.ftp && [h("p", "Connect to ", h("code", "ftp://" + (r.local[0] ? new URL(r.local[0]).hostname : location.hostname) + ":" + st.ftpPort), " with your EDX Drive name and password, choosing “FTP over TLS (explicit)”."), tick("Allow it without encryption", "Some devices can do no better. Anyone on your network could then read the password: give the device a person of its own who can see little.", "ftpPlain", st.ftpPlain), save("Port", "ftpPort", { type: "number", min: 1, max: 65535, value: String(st.ftpPort) })]),
    h("div.card", h("h2", "Locations"), h("ul.list", S.locations.map(l => h("li", icon(locIcon(l)), h("div.grow", h("b", l.name), h("small.cut", l.broken || l.path || clouds[l.kind])), h("button.plain.icon", { "aria-label": "More for " + l.name, onclick(e) { const b = e.currentTarget.getBoundingClientRect(); locMenu(l, b.right - 210, b.bottom); } }, icon("more"))))), h("button", { onclick: tried(addLocation) }, icon("plus"), "Add a location")),
    you, updateCard(), !S.mobile && h("div.card", h("h2", "Running"), h("label.tick", h("input", { type: "checkbox", checked: !!st.atLogin, async onchange(e) { const b = e.target; try { await call("POST", "/api/login-item", { on: b.checked }); refresh(); } catch (x) { b.checked = !b.checked; oops(x); } } }), h("span", "Start with this computer", h("small", "EDX Drive starts by itself, without opening a window, when you sign in to the computer."))),
      !S.user && h("button", { onclick: tried(async () => { if (await ask("Turn off EDX Drive?", h("p", "Your other devices can't reach your files until you open it again."), "Turn off")) { source.close(); await call("POST", "/api/quit", {}); fill(app, h("div.gate", h("div.box", h("img", { src: "/edx-logo.png", alt: "" }), h("h1", "EDX Drive is off"), h("p.empty", "You can close this page.")))); } }) }, "Turn off EDX Drive")),
    mine, signed, theme, h("div.card", h("h2", "Activity"), h("p", "Who signed in, what was shared and deleted, and who tried and couldn't."), h("a.btn", { href: to("activity") }, "Look")), h("div.card", h("h2", "Port"), save("Port for other devices", "port", { type: "number", min: 1, max: 65535, value: String(st.port) }, "Takes effect the next time EDX Drive starts.")), about());
}
async function twoSteps(who) { // who is somebody else, set up by the owner at the computer
  const k = await call("POST", "/api/me/totp", { do: "start", for: who }); let spare;
  const ok = await ask("Turn on two-step sign-in", [h("p", "Scan this with Google Authenticator or another authenticator app, or type the key into it."), h("div.qr", h("img", { src: "/api/qr" + q({ text: k.url }), alt: "QR code for your authenticator app" })), h("p.mono", { style: "text-align:center" }, k.secret.match(/.{1,4}/g).join(" ")), field("Then type the code it shows", "code", { required: true, inputmode: "numeric", autocomplete: "one-time-code" })], "Turn on", { onsubmit: async f => { spare = await call("POST", "/api/me/totp", { do: "on", for: who, secret: k.secret, code: f.code }); return true; } });
  if (!ok) return false;
  if (!S.held) { await refresh(); go(true); }
  await ask("Keep these spare codes", [h("p", "Each works once if you lose your phone. Print them, or keep them somewhere safe. They're shown only this once."), h("div.mono", { style: "columns:2;font-size:1.15rem;line-height:1.9" }, spare.map(s => h("div", s))), h("p", { style: "margin-top:12px" }, h("button", { type: "button", onclick: () => copyText(spare.join("\n")) }, icon("copy"), "Copy"))], null);
  return true;
}

async function activity(_, current) {
  const l = await call("GET", "/api/activity"); if (!current()) return;
  fill(page, title("Activity"), l.length ? h("div.card", h("ul.list", l.map(e => h("li", icon(e.bad ? "close" : "check"), h("div.grow", h("div" + (e.bad ? ".bad" : ""), h("b", e.who || "Somebody"), " " + e.what), h("small", [new Date(e.when).toLocaleString(), e.from].filter(Boolean).join(" · "))))))) : h("p.empty", "Nothing yet."));
}

// ------------------------------------------------------------------------------------- sync and backup

const often = [[0, "Only when I ask"], [5, "Every 5 minutes"], [15, "Every 15 minutes"], [30, "Every half hour"], [60, "Every hour"], [360, "Every 6 hours"], [1440, "Every day"], [10080, "Every week"]];
// what the Android app can do that a page can't
const droid = (what, ...a) => { try { return window.EDXApp?.[what]?.(...a); } catch { return undefined; } };
const phoneCard = () => S.phone && window.EDXApp && h("div.card", h("h2", "This phone"), S.phone.files
  ? [h("p", "Keep its photos and files in step with your computer, another EDX Drive, a NAS or a cloud."), h("div.row.wrap", h("button.main", { onclick: tried(syncPhone) }, icon("sync"), "Sync this phone"),
    droid("rested") === false && h("button", { onclick: () => droid("rest") }, "Keep syncing in the background")), droid("rested") === false && h("p.dim", "Until you allow that, Android pauses syncing while the screen is off.")]
  : [h("p", "EDX Drive can only reach a folder of its own. Allow it to use all files, and it can look after and sync everything on this phone."), h("button.main", { onclick: () => droid("files") }, icon("folder"), "Allow all files")]);
async function syncPhone() {
  const me = S.phone.loc, to0 = S.locations.filter(l => l.id !== me && l.can === "write" && l.kind !== "folder"), disks = S.locations.filter(l => l.id !== me && l.can === "write" && l.kind === "folder" && !(l.path || "").startsWith("/storage/emulated/"));
  if (!loc(me)) return addLocation();
  const dest = [...to0, ...disks];
  if (!dest.length) {
    let shut; const ul = h("ul.list", h("li.dim", "Looking…"));
    look4().then(l => { l = l.filter(d => !d.via); fill(ul, l.length ? l.map(d => h("li", icon(devIcon(d)), h("div.grow", h("b", d.name), h("small", [d.system, d.ip].filter(Boolean).join(" · "))), h("button.main", { type: "button", onclick: tried(async () => { shut(); await netForm({ name: d.name, url: `https://${d.ip}:${d.port}/dav/` }); if (S.locations.some(x => x.kind === "network")) await syncPhone(); }) }, "Use this"))) : h("li.dim", "No other EDX Drive found. Open it on your computer, on the same Wi-Fi.")); }).catch(e => { fill(ul, h("li.dim", e.message)); });
    const p = ask("Where should this phone's files go?", [h("p", "Choose your computer. You'll sign in with the name and password you made in EDX Drive there."), ul, h("button", { type: "button", onclick: tried(async () => { shut(); await addLocation(); }) }, icon("cloud"), "A NAS, cloud or SD card instead")], null, { wide: true });
    shut = () => document.querySelector("dialog[open]")?.close(); return p;
  }
  const usual = ["DCIM", "Pictures", "Documents"], names = { DCIM: "Camera (DCIM)" };
  const dirs = (await call("GET", "/api/list" + q({ loc: me, path: "" }))).filter(e => e.dir && e.name !== "Android" && !e.name.startsWith(".")).map(e => e.name).sort((a, b) => usual.includes(b) - usual.includes(a) || a.localeCompare(b));
  const box = (v, label, on, note) => h("label.tick", h("input", { type: "checkbox", name: "dir:" + v, checked: on }), h("span", label, note && h("small", note)));
  const all = box("", "Everything on this phone", false, "All of the folders below. Other apps' private data can't be reached: Android keeps it closed.");
  const r = await ask("Sync this phone", [h("b", "What"), all, h("div", { style: "max-height:32vh;overflow:auto" }, dirs.map(d => box(d, names[d] || d, usual.includes(d)))),
    h("label.field", h("span", "To"), h("select", { name: "to" }, dest.map(l => h("option", { value: l.id }, l.name)))), field("In a folder called", "under", { value: S.name, required: true, maxlength: 100 }),
    h("label.field", h("span", "What it does"), h("select", { name: "mode" }, h("option", { value: "backup" }, "Backup: copy new and changed files, never delete"), h("option", { value: "both" }, "Two-way sync: changes and deletions go both ways"))),
    h("label.field", h("span", "How often"), h("select", { name: "every" }, often.map(([v, t]) => h("option", { value: String(v), selected: v === 15 }, t)))),
    h("label.tick", h("input", { type: "checkbox", name: "data" }), h("span", "Also on mobile data", h("small", "Otherwise it waits for Wi-Fi.")))], "Start", { wide: true, onsubmit: async f => {
    const what = f["dir:"] ? [""] : dirs.filter(d => f["dir:" + d]);
    if (!what.length) throw new Error("Choose at least one folder.");
    const under = f.under.trim().replace(/[\/\\:*?"<>|]/g, "-").replace(/^\.+/, "") || "Phone";
    for (const d of what) {
      if (S.jobs.some(j => j.a.loc === me && (j.a.path === "." ? "" : j.a.path) === d && j.b.loc === f.to)) continue; // it's kept in step already
      await call("POST", "/api/sync", { name: (names[d] || d || "Everything") + " on " + S.name.slice(0, 40), mode: f.mode, every: +f.every, data: !!f.data, a: { loc: me, path: d }, b: { loc: f.to, path: d ? join(under, d) : under } });
    }
    return true;
  } });
  if (r) { await refresh(); location.hash = to("sync"); if (droid("rested") === false && await ask("Keep syncing in the background?", h("p", "Android pauses apps while the screen is off. Allow EDX Drive to carry on, and your files stay in step by themselves."), "Allow")) droid("rest"); }
}
// the app says if the drive stopped by itself last time
async function trouble() {
  const t = droid("trouble"); if (!t) return;
  droid("forget");
  if (await ask("EDX Drive stopped by itself", [h("p", "It has started again. If this keeps happening, a report helps to get it fixed. You see it before it's sent, and it goes to the project's public page on GitHub."), h("details", h("summary.dim", "What happened"), h("pre", { style: "max-height:30vh;overflow:auto;white-space:pre-wrap;font-size:.75rem" }, t))], "Report it", { no: "Not now" }))
    location.href = "https://github.com/Edx-X11/edx-cloud/issues/new" + q({ title: "Android: stopped by itself (" + S.version + ")", body: "What I was doing:\n\n\n```\n" + t.slice(0, 3500) + "\n```" });
}
async function sync() {
  const act = (id, what) => tried(async () => { await call("POST", "/api/sync/do", { id, do: what }); soon("state", refresh, 700); });
  const spot = p => (loc(p.loc)?.name || "?") + (p.path && p.path !== "." ? "/" + p.path : "");
  fill(page, title("Sync and backup", S.jobs.length > 0 && h("button.main", { onclick: tried(newJob) }, icon("plus"), "New")), phoneCard(), S.jobs.length ? S.jobs.map(j => {
    const going = S.transfers.find(t => t.way === "sync" && t.who === j.name && t.state === "running");
    return h("div.card", h("div.row", h("h2.grow.cut", j.name), h("button.plain.icon.danger", { "aria-label": "Remove " + j.name, onclick: tried(async () => { if (await ask("Stop keeping “" + j.name + "”?", h("p", "The files stay where they are, on both sides."), "Remove", { danger: true })) { await call("POST", "/api/sync/do", { id: j.id, do: "remove" }); await refresh(); go(true); } }) }, icon("bin"))),
      h("p", spot(j.a), j.mode === "both" ? "  ⇄  " : "  →  ", spot(j.b)), h("p.dim", (j.mode === "both" ? "Two-way sync" : "Backup") + " · " + (often.find(o => o[0] === j.every)?.[1] || `Every ${j.every} minutes`).replace(/^./, c => c.toLowerCase())),
      going ? h("p", "Working… " + (going.moved ? size(going.moved) : "")) : j.last && !j.last.startsWith("0001") ? h("p" + (j.bad ? ".warn" : ".good"), `${when(j.last)}: ${j.said}`) : h("p.dim", "Not run yet."),
      h("div.row.wrap", h("button", { disabled: !!going, onclick: act(j.id, "run") }, icon("sync"), "Run now"), j.hold && h("button.danger", { onclick: tried(async () => { if (await ask("Go on anyway?", h("p", "Files that have gone from one side will be moved to the bin on the other."), "Go on", { danger: true })) act(j.id, "force")(); }) }, "Go on anyway")));
  }) : h("div.empty", icon("sync"), h("h2", "Keep folders in step"), h("p", "Between any two places: this computer, a USB disk, a cloud, a network drive, or another EDX Drive."), h("button.main", { onclick: tried(newJob) }, icon("plus"), "Set one up")));
}
// folderBox suggests the folders that are really there, a level at a time
function folderBox(n) {
  const dl = h("datalist", { id: "in-" + n }); let shown = null;
  const look = async e => {
    const v = e.target.value, up = v.includes("/") ? parent(v) : "", l = e.target.form[n].value;
    if (shown === l + "|" + up) return; shown = l + "|" + up;
    try { fill(dl, (await call("GET", "/api/list" + q({ loc: l, path: up }))).filter(x => x.dir).map(x => h("option", { value: join(up, x.name) }))); } catch { fill(dl); }
  };
  return h("span", { style: "display:block;font-weight:400" }, h("input", { name: n + "p", placeholder: "All of it", autocapitalize: "none", autocomplete: "off", list: "in-" + n, onfocus: look, oninput: look }), dl);
}
async function newJob() {
  if (S.locations.length < 1) return addLocation();
  const side = (n, label, i) => h("div.row", h("label.field.grow", h("span", label), h("select", { name: n }, S.locations.map((l, k) => h("option", { value: l.id, selected: k === Math.min(i, S.locations.length - 1) }, l.name)))), h("label.field.grow", h("span", "Folder in it"), folderBox(n)));
  const r = await ask("New sync or backup", [h("label.field", h("span", "What it does"), h("select", { name: "mode" }, h("option", { value: "backup" }, "Backup: copy new and changed files, never delete"), h("option", { value: "both" }, "Two-way sync: changes and deletions go both ways"))), side("a", "From", 0), side("b", "To", 1),
    h("label.field", h("span", "How often"), h("select", { name: "every" }, often.map(([v, t]) => h("option", { value: String(v), selected: v === 60 }, t)))), field("Name", "name", { placeholder: "Photos to the NAS" }), h("p.dim", "If a file changes on both sides, both are kept. Replaced and deleted files wait in the bin for 30 days, except on network drives, which have none.")], "Start",
    { wide: true, onsubmit: f => call("POST", "/api/sync", { name: f.name, mode: f.mode, every: +f.every, a: { loc: f.a, path: f.ap }, b: { loc: f.b, path: f.bp } }) });
  if (r) { await refresh(); location.hash = to("sync"); }
}
const about = () => h("p.dim", `EDX Drive ${S.version} · `, h("a", { href: "https://github.com/Edx-X11/edx-cloud/wiki", target: "_blank", rel: "noopener" }, "Help"), " · ", h("a", { href: "https://github.com/Edx-X11/edx-cloud", target: "_blank", rel: "noopener" }, "Source"));

start().then(() => { if (S) return trouble(); }).catch(oops);
