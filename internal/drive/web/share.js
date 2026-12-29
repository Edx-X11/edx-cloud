import { h, fill, icon, call, q, join, parent, size, when, things, oops, field, see, upload, dropped, choose } from "/common.js";

const root = location.pathname.replace(/\/$/, ""), app = document.getElementById("app");
const brand = () => h("div.brand", h("img", { src: "/edx-logo.png", alt: "" }), h("div", h("b", "EDX Drive"), h("small", "Shared with you")));
let info;
const url = (p, view) => root + "/file" + q({ path: p, view: view ? 1 : undefined });

async function start() {
  try { info = await call("GET", root + "/info"); }
  catch (e) {
    if (e.code !== 401) return fill(app, brand(), h("div.empty", icon("link"), h("h2", e.message), h("p", "Ask whoever sent it for a new one.")));
    fill(app, brand(), h("form.card", { async onsubmit(ev) { ev.preventDefault(); try { await call("POST", root + "/unlock", { password: ev.target.password.value }); start(); } catch (x) { ev.target.querySelector(".bad").textContent = x.message; ev.target.password.select(); } } },
      h("h2", icon("lock"), " This link has a password"), field("Password", "password", { type: "password", required: true, autocomplete: "off" }), h("p.bad", { role: "alert" }), h("button.main", "Open")));
    app.querySelector("input").focus(); return;
  }
  document.title = info.name + " · EDX Drive";
  if (info.upload) box(); else if (info.file.dir) { addEventListener("hashchange", folder); folder(); } else one();
}
const ends = () => [info.expires && !info.expires.startsWith("0001") && "Ends " + when(info.expires), info.limited && things(Math.max(0, info.left), "download") + " left"].filter(Boolean).join(" · ");

function one() {
  const f = info.file;
  fill(app, brand(), h("div.card", { style: "text-align:center" }, h("div.pic", { style: "margin:10px auto" }, icon(f.type)), h("h1", { style: "overflow-wrap:anywhere" }, f.name), h("p.dim", [size(f.size), when(f.mod), ends()].filter(Boolean).join(" · ")),
    h("div.row.wrap", { style: "justify-content:center" }, h("a.btn.main", { href: url(""), download: "" }, icon("down"), "Download"), !info.limited && h("button", { onclick: () => see([f], 0, (_, v) => url("", v)) }, "Look at it"))));
}
async function folder() {
  let path; try { path = decodeURIComponent(location.hash.slice(1)); } catch { path = ""; }
  let l; try { l = await call("GET", root + "/list" + q({ path })); } catch (e) { return oops(e); }
  fill(app, brand(), h("div.head", h("h1.grow", { style: "overflow-wrap:anywhere" }, path ? path.split("/").pop() : info.name), l.length > 0 && h("a.btn.main", { href: root + "/zip" + q({ path }) }, icon("down"), "Download all")), ends() && h("p.dim", ends()),
    path && h("p", h("a.btn", { href: "#" + encodeURIComponent(parent(path)) }, icon("back"), "Back")),
    l.length ? h("ul.list", l.map(e => { const p = join(path, e.name); return h("li", h("div.pic", icon(e.type)), h("a.grow", { style: "overflow-wrap:anywhere", href: e.dir ? "#" + encodeURIComponent(p) : url(p), onclick(ev) { if (e.dir || info.limited) return; ev.preventDefault(); const same = e.type === "image" ? l.filter(x => x.type === "image") : [e]; see(same, same.indexOf(e), (x, v) => url(join(path, x.name), v)); } }, e.name), h("span.num", e.dir ? "" : size(e.size)), !e.dir && h("a.btn.plain.icon", { href: url(p), download: "", "aria-label": "Download " + e.name }, icon("down"))); })) : h("p.empty", "This folder is empty."));
}
function box() {
  const done = h("p.good"), put = l => upload(l.map(f => ({ file: f.file, path: f.path, url: o => root + "/upload" + q(o) })), () => done.textContent = "Your files have arrived. You can add more.");
  fill(app, brand(), h("div.card.empty", icon("up"), h("h1", { style: "overflow-wrap:anywhere" }, "Send files to " + info.name), h("p", "Drop them here, or choose them. Only the person who sent this link will see them."), h("button.main", { onclick: () => choose().then(put) }, "Choose files"), done, ends() && h("p.dim", ends())));
  addEventListener("dragover", e => e.preventDefault());
  addEventListener("drop", e => { e.preventDefault(); dropped(e.dataTransfer).then(put).catch(oops); });
}
start().catch(oops);
