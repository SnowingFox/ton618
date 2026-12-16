import * as React from "react"

/** One single-key accelerator inside an open menu (Capy-style "U", "A"). */
export interface MenuShortcut {
  /** The key, case-insensitive (`"u"`, `"a"`). */
  key: string
  /** Runs when the key is pressed while the menu is open. */
  run: () => void
  /** A disabled shortcut is ignored (and its row should be disabled too). */
  disabled?: boolean
}

/** Shortcut table → lowercase key map; later duplicates lose. Pure, for tests. */
export function menuShortcutMap(shortcuts: readonly MenuShortcut[]): Map<string, MenuShortcut> {
  const out = new Map<string, MenuShortcut>()
  for (const s of shortcuts) {
    const k = s.key.trim().toLowerCase()
    if (k.length !== 1 || out.has(k)) continue
    out.set(k, s)
  }
  return out
}

/** True for a bare key press a menu accelerator may claim (no modifiers, not typing). */
export function isMenuAcceleratorEvent(e: Pick<KeyboardEvent, "key" | "metaKey" | "ctrlKey" | "altKey" | "isComposing">): boolean {
  if (e.metaKey || e.ctrlKey || e.altKey || e.isComposing) return false
  return e.key.length === 1
}

/**
 * Single-key accelerators for an open menu: while `open`, pressing a listed key runs its action
 * and closes the menu (`close`). Keys are captured on `window` in the capture phase so the menu's
 * own type-ahead never sees them; every other key falls through to the menu. Inputs inside the
 * menu (a search field) keep their keys.
 */
export function useMenuShortcuts(open: boolean, shortcuts: readonly MenuShortcut[], close: () => void): void {
  const ref = React.useRef({ shortcuts, close })
  ref.current = { shortcuts, close }
  React.useEffect(() => {
    if (!open || typeof window === "undefined") return
    const onKey = (e: KeyboardEvent) => {
      if (!isMenuAcceleratorEvent(e)) return
      const t = e.target as HTMLElement | null
      if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.isContentEditable)) return
      const hit = menuShortcutMap(ref.current.shortcuts).get(e.key.toLowerCase())
      if (!hit || hit.disabled) return
      e.preventDefault()
      e.stopPropagation()
      ref.current.close()
      hit.run()
    }
    window.addEventListener("keydown", onKey, true)
    return () => window.removeEventListener("keydown", onKey, true)
  }, [open])
}
