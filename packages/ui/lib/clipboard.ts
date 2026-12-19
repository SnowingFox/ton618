/**
 * Copy text to the clipboard with a legacy textarea fallback for plain HTTP contexts.
 */
export async function copyText(text: string): Promise<boolean> {
  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // Fall through to legacy path
    }
  }

  if (typeof document === "undefined") return false

  const textarea = document.createElement("textarea")
  textarea.value = text
  textarea.setAttribute("readonly", "")
  textarea.style.position = "fixed"
  textarea.style.top = "0"
  textarea.style.left = "0"
  textarea.style.width = "1px"
  textarea.style.height = "1px"
  textarea.style.padding = "0"
  textarea.style.border = "none"
  textarea.style.opacity = "0"
  textarea.style.pointerEvents = "none"

  const previouslyFocused =
    document.activeElement instanceof HTMLElement ? document.activeElement : null

  document.body.appendChild(textarea)
  try {
    textarea.focus()
    textarea.select()
    return document.execCommand("copy")
  } catch {
    return false
  } finally {
    document.body.removeChild(textarea)
    previouslyFocused?.focus()
  }
}

/**
 * Read plain text from the clipboard when available (returns null on plain-HTTP origins or
 * denied permissions instead of throwing).
 */
export async function readClipboardText(): Promise<string | null> {
  if (typeof navigator === "undefined" || !navigator.clipboard?.readText) {
    return null
  }
  try {
    return await navigator.clipboard.readText()
  } catch {
    return null
  }
}
