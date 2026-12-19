// Pre-hydration theme: applies the saved light/dark mode before React mounts, so the window
// never flashes the wrong theme. Loaded as a file (not inline) because the app's CSP allows
// scripts only from the app bundle (TON-115).
(function () {
  try {
    var raw = window.localStorage.getItem("galaxia.theme");
    var parsed = raw ? JSON.parse(raw) : null;
    var state = parsed && typeof parsed === "object" ? parsed.state || parsed : null;
    var mode = state && state.mode ? state.mode : "system";
    var prefersDark =
      window.matchMedia &&
      window.matchMedia("(prefers-color-scheme: dark)").matches;
    var resolved =
      mode === "light" || mode === "dark"
        ? mode
        : prefersDark
          ? "dark"
          : "light";
    var root = document.documentElement;
    root.classList.toggle("dark", resolved === "dark");
    root.style.colorScheme = resolved;
    root.removeAttribute("data-color-theme");
    if (state && state.diffColors === "blue-orange") {
      root.setAttribute("data-diff-colors", "blue-orange");
    }
    if (state && state.bgEffect) {
      root.setAttribute("data-bg-effect", String(state.bgEffect));
    }
    if (state && typeof state.codeFontSize === "number") {
      var clamped = Math.min(16, Math.max(11, Math.round(state.codeFontSize)));
      root.style.setProperty("--code-font-size", clamped + "px");
    }
  } catch (_e) {
    // Ignore storage access errors during pre-hydration.
  }
})();
