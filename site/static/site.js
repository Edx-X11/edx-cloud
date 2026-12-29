// Shows the download for this visitor's system, and switches between night and day.
const ua = navigator.userAgent;
const os = /Android/.test(ua) ? "android" : /iPhone|iPad/.test(ua) || (/Mac/.test(ua) && navigator.maxTouchPoints > 1) ? "ios" : /Mac/.test(ua) ? "mac" : /Windows/.test(ua) ? "windows" : "linux";
document.querySelector(`.cta [data-os="${os}"]`)?.classList.add("on");
const root = document.documentElement, b = document.getElementById("theme");
const say = () => b.textContent = root.dataset.theme === "light" ? "Night" : "Day";
b.addEventListener("click", () => {
  if (root.dataset.theme === "light") delete root.dataset.theme; else root.dataset.theme = "light";
  try { localStorage.setItem("edx-theme", root.dataset.theme || "dark"); } catch {}
  say();
});
say();
