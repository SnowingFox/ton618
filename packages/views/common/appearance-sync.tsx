import * as React from "react";
import {
  clampCodeFontSize,
  subscribeSystemTheme,
  useAuthMe,
  useBootstrap,
  useComposerStore,
  usePlatform,
  usePreferences,
  useThemeStore,
} from "@galaxia/core";
import { applyDiffColorMode, applyThemeMode } from "@galaxia/ui";

/**
 * Synchronizes local Zustand theme/composer state with server preferences,
 * applies live DOM attributes/CSS custom properties, listens for OS color-scheme
 * changes, and reports chrome appearance to Electron desktop hosts.
 */
export function AppearanceSync(): null {
  const platform = usePlatform();
  const mode = useThemeStore((s) => s.mode);
  const codeFontSize = useThemeStore((s) => s.codeFontSize);
  const diffColors = useThemeStore((s) => s.diffColors);
  const bgEffect = useThemeStore((s) => s.bgEffect);

  // Server preferences need a session; signed out (the sign-in page) there are none to read
  // (TON-130 F10). `auth/me` is the gate's own query, so this adds no request.
  const me = useAuthMe({ retry: false });
  const signedIn = Boolean(me.data);
  const bootstrapQuery = useBootstrap({ enabled: signedIn });
  const prefsQuery = usePreferences({ enabled: signedIn });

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
    root.removeAttribute("data-color-theme");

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
  }, [mode, codeFontSize, diffColors, bgEffect, platform]);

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
