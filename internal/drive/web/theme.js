// Runs before anything is drawn, so the page never flashes the wrong colours. Night is E_DX Rose's own; day is Rose Dawn.
try {
  const t = localStorage.getItem("edx-theme");
  if (t) document.documentElement.dataset.theme = t;
} catch (e) {}
