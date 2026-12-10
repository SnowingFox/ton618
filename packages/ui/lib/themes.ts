export type ThemeMode = "light" | "dark" | "system"
export type DiffColorMode = "default" | "blue-orange"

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
