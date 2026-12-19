import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "../platform/storage";
import type {
  BackgroundEffect,
  DiffColorPalette,
  DiffViewMode,
  ThemeMode,
  UserPreferences,
} from "../protocol/providers";

export const CODE_FONT_SIZE_MIN = 11;
export const CODE_FONT_SIZE_MAX = 16;
export const CODE_FONT_SIZE_DEFAULT = 13;

export function clampCodeFontSize(size: number): number {
  if (!Number.isFinite(size)) return CODE_FONT_SIZE_DEFAULT;
  return Math.min(
    CODE_FONT_SIZE_MAX,
    Math.max(CODE_FONT_SIZE_MIN, Math.round(size)),
  );
}

export interface ThemeSettings {
  mode: ThemeMode;
  codeFontSize: number;
  diffView: DiffViewMode;
  diffColors: DiffColorPalette;
  bgEffect: BackgroundEffect;
  enterToSend: boolean;
}

export interface ThemeActions {
  setMode: (mode: ThemeMode) => void;
  setCodeFontSize: (size: number) => void;
  setDiffView: (diffView: DiffViewMode) => void;
  setDiffColors: (diffColors: DiffColorPalette) => void;
  setBgEffect: (bgEffect: BackgroundEffect) => void;
  setEnterToSend: (enterToSend: boolean) => void;
  applyFromPreferences: (prefs: UserPreferences) => void;
  reset: () => void;
}

export type ThemeStore = ThemeSettings & ThemeActions;

export const DEFAULT_THEME_SETTINGS: ThemeSettings = {
  mode: "system",
  codeFontSize: CODE_FONT_SIZE_DEFAULT,
  diffView: "unified",
  diffColors: "red-green",
  bgEffect: "none",
  enterToSend: true,
};

export function resolveThemeMode(mode: ThemeMode): "light" | "dark" {
  if (mode === "light" || mode === "dark") {
    return mode;
  }
  try {
    if (
      typeof globalThis !== "undefined" &&
      typeof globalThis.matchMedia === "function"
    ) {
      return globalThis.matchMedia("(prefers-color-scheme: dark)").matches
        ? "dark"
        : "light";
    }
  } catch {
    // Ignore environments without matchMedia.
  }
  return "dark";
}

export function applyThemeToDocument(
  settings?: ThemeSettings,
  doc?: Document,
): "light" | "dark" {
  const current = settings ?? useThemeStore.getState();
  const resolved = resolveThemeMode(current.mode);

  const targetDoc =
    doc ?? (typeof document !== "undefined" ? document : undefined);
  if (!targetDoc) {
    return resolved;
  }

  const root = targetDoc.documentElement;
  root.classList.toggle("dark", resolved === "dark");
  root.style.colorScheme = resolved;
  root.removeAttribute("data-color-theme");

  root.setAttribute("data-diff-colors", current.diffColors);
  root.setAttribute("data-bg-effect", current.bgEffect);
  root.style.setProperty(
    "--code-font-size",
    `${clampCodeFontSize(current.codeFontSize)}px`,
  );

  return resolved;
}

export function subscribeSystemTheme(
  onChange: (resolved: "light" | "dark") => void,
): () => void {
  if (
    typeof globalThis === "undefined" ||
    typeof globalThis.matchMedia !== "function"
  ) {
    return () => {};
  }
  const media = globalThis.matchMedia("(prefers-color-scheme: dark)");
  const handler = (event: MediaQueryListEvent) => {
    onChange(event.matches ? "dark" : "light");
  };
  media.addEventListener("change", handler);
  return () => {
    media.removeEventListener("change", handler);
  };
}

export const useThemeStore = create<ThemeStore>()(
  persist(
    (set) => ({
      ...DEFAULT_THEME_SETTINGS,

      setMode: (mode) => set({ mode }),

      setCodeFontSize: (size) =>
        set({ codeFontSize: clampCodeFontSize(size) }),

      setDiffView: (diffView) => set({ diffView }),

      setDiffColors: (diffColors) => set({ diffColors }),

      setBgEffect: (bgEffect) => set({ bgEffect }),

      setEnterToSend: (enterToSend) => set({ enterToSend }),

      applyFromPreferences: (prefs) =>
        set({
          mode: prefs.themeMode,
          codeFontSize: clampCodeFontSize(prefs.codeFontSize),
          diffView: prefs.diffView,
          diffColors: prefs.diffColors,
          bgEffect: prefs.bgEffect,
          enterToSend: prefs.enterToSend,
        }),

      reset: () => set({ ...DEFAULT_THEME_SETTINGS }),
    }),
    {
      name: "galaxia.theme",
      storage: createJSONStorage(() => createCoreZustandStorage()),
    },
  ),
);
