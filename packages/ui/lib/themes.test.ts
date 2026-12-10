import { afterEach, describe, expect, test } from "bun:test"
import { applyDiffColorMode, applyThemeMode } from "./themes"

function createMockElement() {
  const classes = new Set<string>()
  const attributes = new Map<string, string>()

  const element = {
    classList: {
      toggle(token: string, force?: boolean): boolean {
        const shouldAdd = force ?? !classes.has(token)
        if (shouldAdd) {
          classes.add(token)
        } else {
          classes.delete(token)
        }
        return classes.has(token)
      },
      contains(token: string): boolean {
        return classes.has(token)
      },
    },
    setAttribute(name: string, value: string): void {
      attributes.set(name, value)
    },
    removeAttribute(name: string): void {
      attributes.delete(name)
    },
    getAttribute(name: string): string | null {
      return attributes.get(name) ?? null
    },
  }

  return element
}

describe("applyThemeMode", () => {
  const originalWindow = globalThis.window

  afterEach(() => {
    if (originalWindow === undefined) {
      // @ts-expect-error restoring undefined global in Bun test runtime
      delete globalThis.window
    } else {
      globalThis.window = originalWindow
    }
  })

  test("applies explicit dark and light modes to target element", () => {
    const el = createMockElement()

    expect(applyThemeMode("dark", el as unknown as HTMLElement)).toBe("dark")
    expect(el.classList.contains("dark")).toBe(true)

    expect(applyThemeMode("light", el as unknown as HTMLElement)).toBe("light")
    expect(el.classList.contains("dark")).toBe(false)
  })

  test("resolves system mode using prefers-color-scheme media query", () => {
    const el = createMockElement()

    globalThis.window = {
      matchMedia: () => ({ matches: true }),
    } as unknown as Window & typeof globalThis

    expect(applyThemeMode("system", el as unknown as HTMLElement)).toBe("dark")
    expect(el.classList.contains("dark")).toBe(true)

    globalThis.window = {
      matchMedia: () => ({ matches: false }),
    } as unknown as Window & typeof globalThis

    expect(applyThemeMode("system", el as unknown as HTMLElement)).toBe("light")
    expect(el.classList.contains("dark")).toBe(false)
  })

  test("handles null target gracefully", () => {
    expect(applyThemeMode("dark", null)).toBe("dark")
    expect(applyThemeMode("light", null)).toBe("light")
  })
})

describe("applyDiffColorMode", () => {
  test("sets data-diff-colors for blue-orange and removes it for default", () => {
    const el = createMockElement()

    applyDiffColorMode("blue-orange", el as unknown as HTMLElement)
    expect(el.getAttribute("data-diff-colors")).toBe("blue-orange")

    applyDiffColorMode("default", el as unknown as HTMLElement)
    expect(el.getAttribute("data-diff-colors")).toBeNull()
  })

  test("handles null target gracefully", () => {
    expect(() => applyDiffColorMode("blue-orange", null)).not.toThrow()
    expect(() => applyDiffColorMode("default", null)).not.toThrow()
  })
})
