import * as React from "react";
import {
  clampCodeFontSize,
  subscribeSystemTheme,
  useBootstrap,
  useComposerStore,
  usePlatform,
  usePreferences,
  useThemeStore,
} from "@ton618/core";
import {
  applyColorTheme,
  applyDiffColorMode,
  applyThemeMode,
  TON_COLOR_THEMES,
  type TonColorThemeId,
} from "@ton618/ui";

function normalizeColorTheme(theme: string): TonColorThemeId {
  const found = TON_COLOR_THEMES.find((item) => item.id === theme);
  return found ? found.id : "default";
}

/**
 * Synchronizes local Zustand theme/composer state with server preferences,
 * applies live DOM attributes/CSS custom properties, listens for OS color-scheme
 * changes, and reports chrome appearance to Electron desktop hosts.
 */
export function AppearanceSync(): null {
  const platform = usePlatform();
  const mode = useThemeStore((s) => s.mode);
  const colorTheme = useThemeStore((s) => s.colorTheme);
  const codeFontSize = useThemeStore((s) => s.codeFontSize);
  const diffColors = useThemeStore((s) => s.diffColors);
  const bgEffect = useThemeStore((s) => s.bgEffect);

  const bootstrapQuery = useBootstrap();
  const prefsQuery = usePreferences();

  const hydratedPrefsRef = React.useRef(false);

  // Hydrate theme & composer defaults once from server bootstrap/preferences
  React.useEffect(() => {
    const prefs = prefsQuery.data ?? bootstrapQuery.data?.preferences;
    if (!prefs || hydratedPrefsRef.current) return;
    hydratedPrefsRef.current = true;

    useThemeStore.getState().applyFromPreferences(prefs);
    useComposerStore.getState().applyFromPreferences(prefs);
  }, [prefsQuery.data, bootstrapQuery.data?.preferences]);

  // Apply all theme settings to <html> and report chrome to desktop shell
  const syncDocument = React.useCallback(() => {
    if (typeof document === "undefined") return;
    const root = document.documentElement;
    const resolved = applyThemeMode(mode, root);
    root.style.colorScheme = resolved;

    const normalizedTheme = normalizeColorTheme(colorTheme);
    applyColorTheme(normalizedTheme, root);
    applyDiffColorMode(
      diffColors === "blue-orange" ? "blue-orange" : "default",
      root,
    );

    root.setAttribute("data-bg-effect", bgEffect);
    root.style.setProperty(
      "--code-font-size",
      `${clampCodeFontSize(codeFontSize)}px`,
    );

    const computedBg = getComputedStyle(root).getPropertyValue("--chrome").trim();
    platform.reportChrome?.({
      themeMode: resolved,
      backgroundColor: computedBg || undefined,
    });
  }, [mode, colorTheme, codeFontSize, diffColors, bgEffect, platform]);

  React.useEffect(() => {
    syncDocument();
  }, [syncDocument]);

  // React to OS theme changes when mode === "system"
  React.useEffect(() => {
    if (mode !== "system") return;
    return subscribeSystemTheme(() => {
      syncDocument();
    });
  }, [mode, syncDocument]);

  return null;
}
