export type TonColorThemeId =
  | "default"
  | "slate"
  | "terracotta"
  | "cobalt"
  | "emerald"
  | "crimson"
  | "amber"
  | "violet"
  | "oled"
  | "catppuccin"
  | "everforest"
  | "gruvbox"

export type ThemeMode = "light" | "dark" | "system"
export type DiffColorMode = "default" | "blue-orange"

export interface TonColorThemeMeta {
  id: TonColorThemeId
  label: string
  lightBg: string
  lightAccent: string
  darkBg: string
  darkAccent: string
}

/**
 * Default + curated color theme presets with light/dark preview swatches
 * matching `styles/tokens.css`.
 */
export const TON_COLOR_THEMES: readonly TonColorThemeMeta[] = [
  {
    id: "default",
    label: "Default",
    lightBg: "#f5f5f7",
    lightAccent: "#1f1f24",
    darkBg: "#121215",
    darkAccent: "#ebebef",
  },
  {
    id: "slate",
    label: "Slate",
    lightBg: "#f1f3f7",
    lightAccent: "#4f5fd1",
    darkBg: "#0c0f16",
    darkAccent: "#7c8cf8",
  },
  {
    id: "terracotta",
    label: "Terracotta",
    lightBg: "#f5f2ee",
    lightAccent: "#b85636",
    darkBg: "#1d1a18",
    darkAccent: "#df7c5d",
  },
  {
    id: "cobalt",
    label: "Cobalt",
    lightBg: "#f2f5f9",
    lightAccent: "#1d5fd6",
    darkBg: "#0d121a",
    darkAccent: "#5c9cff",
  },
  {
    id: "emerald",
    label: "Emerald",
    lightBg: "#f1f6f3",
    lightAccent: "#187a52",
    darkBg: "#0c1713",
    darkAccent: "#4cc38a",
  },
  {
    id: "crimson",
    label: "Crimson",
    lightBg: "#f7f0f2",
    lightAccent: "#a6264c",
    darkBg: "#140a0e",
    darkAccent: "#e36d86",
  },
  {
    id: "amber",
    label: "Amber",
    lightBg: "#f6f3eb",
    lightAccent: "#b56800",
    darkBg: "#16120c",
    darkAccent: "#eba038",
  },
  {
    id: "violet",
    label: "Violet",
    lightBg: "#f4f2f8",
    lightAccent: "#6d44c9",
    darkBg: "#120f1a",
    darkAccent: "#a688f5",
  },
  {
    id: "oled",
    label: "Pure OLED",
    lightBg: "#f0f0f2",
    lightAccent: "#27272a",
    darkBg: "#000000",
    darkAccent: "#e4e4e7",
  },
  {
    id: "catppuccin",
    label: "Catppuccin",
    lightBg: "#eff1f5",
    lightAccent: "#8839ef",
    darkBg: "#11111b",
    darkAccent: "#cba6f7",
  },
  {
    id: "everforest",
    label: "Everforest",
    lightBg: "#f4f0d9",
    lightAccent: "#8da101",
    darkBg: "#252c30",
    darkAccent: "#a7c080",
  },
  {
    id: "gruvbox",
    label: "Gruvbox",
    lightBg: "#f2e5bc",
    lightAccent: "#458588",
    darkBg: "#282828",
    darkAccent: "#83a598",
  },
] as const

export function applyColorTheme(
  theme: TonColorThemeId,
  target: HTMLElement | null = typeof document !== "undefined" ? document.documentElement : null
): void {
  if (!target) return
  if (theme === "default") {
    target.removeAttribute("data-color-theme")
  } else {
    target.setAttribute("data-color-theme", theme)
  }
}

export function applyThemeMode(
  mode: ThemeMode,
  target: HTMLElement | null = typeof document !== "undefined" ? document.documentElement : null
): "light" | "dark" {
  const prefersDark =
    typeof window !== "undefined" &&
    window.matchMedia?.("(prefers-color-scheme: dark)").matches
  const resolved: "light" | "dark" =
    mode === "system" ? (prefersDark ? "dark" : "light") : mode
  if (target) {
    target.classList.toggle("dark", resolved === "dark")
  }
  return resolved
}

export function applyDiffColorMode(
  mode: DiffColorMode,
  target: HTMLElement | null = typeof document !== "undefined" ? document.documentElement : null
): void {
  if (!target) return
  if (mode === "blue-orange") {
    target.setAttribute("data-diff-colors", "blue-orange")
  } else {
    target.removeAttribute("data-diff-colors")
  }
}
