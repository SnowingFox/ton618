// Pre-paint appearance boot, copied verbatim from apps/web/index.html: applies the stored theme,
// diff colours, code font size, background effect and sidebar width before React mounts, so
// the app never flashes the wrong theme or jumps its sidebar. Keep the two in sync.
export const APP_BOOT_SCRIPT = `(function () {
        try {
          var root = document.documentElement;
          var themeRaw = (localStorage.getItem("galaxia.theme") || localStorage.getItem("ton618.theme"));
          var shellRaw = (localStorage.getItem("galaxia.shell") || localStorage.getItem("ton618.shell"));
          var mode = "system";
          var diffColors = "red-green";
          var codeFontSize = 13;
          var bgEffect = "none";

          if (themeRaw) {
            var parsedTheme = JSON.parse(themeRaw);
            var st = parsedTheme && parsedTheme.state ? parsedTheme.state : parsedTheme;
            if (st) {
              if (st.mode === "light" || st.mode === "dark" || st.mode === "system") {
                mode = st.mode;
              }
              if (st.diffColors === "blue-orange") {
                diffColors = "blue-orange";
              }
              if (typeof st.codeFontSize === "number" && Number.isFinite(st.codeFontSize)) {
                codeFontSize = Math.min(16, Math.max(11, Math.round(st.codeFontSize)));
              }
              if (st.bgEffect === "grain") {
                bgEffect = "grain";
              }
            }
          }

          var prefersDark =
            window.matchMedia &&
            window.matchMedia("(prefers-color-scheme: dark)").matches;
          var resolved = mode === "system" ? (prefersDark ? "dark" : "light") : mode;

          root.classList.toggle("dark", resolved === "dark");
          root.style.colorScheme = resolved;
          root.removeAttribute("data-color-theme");
          if (diffColors === "blue-orange") {
            root.setAttribute("data-diff-colors", "blue-orange");
          }
          root.setAttribute("data-bg-effect", bgEffect);
          root.style.setProperty("--code-font-size", codeFontSize + "px");

          if (shellRaw) {
            var parsedShell = JSON.parse(shellRaw);
            var sh = parsedShell && parsedShell.state ? parsedShell.state : parsedShell;
            if (sh && typeof sh.sidebarWidth === "number" && Number.isFinite(sh.sidebarWidth)) {
              var w = Math.min(330, Math.max(224, Math.round(sh.sidebarWidth)));
              root.style.setProperty("--sidebar-width", w + "px");
            }
          }
        } catch (e) {
          // Ignore storage/parse errors during early boot.
        }
      })();`
