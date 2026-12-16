import { describe, expect, test } from "bun:test"

import { isMenuAcceleratorEvent, menuShortcutMap } from "./menu-shortcuts"

const noop = () => {}

describe("menuShortcutMap", () => {
  test("keys are case-insensitive and the first duplicate wins", () => {
    const a = () => {}
    const map = menuShortcutMap([
      { key: "U", run: a },
      { key: "u", run: noop },
      { key: "a", run: noop },
    ])
    expect([...map.keys()]).toEqual(["u", "a"])
    expect(map.get("u")?.run).toBe(a)
  })

  test("ignores keys that are not a single character", () => {
    expect(menuShortcutMap([{ key: "Esc", run: noop }, { key: "", run: noop }]).size).toBe(0)
  })
})

describe("isMenuAcceleratorEvent", () => {
  const base = { key: "u", metaKey: false, ctrlKey: false, altKey: false, isComposing: false }
  test("bare single keys only", () => {
    expect(isMenuAcceleratorEvent(base)).toBe(true)
    expect(isMenuAcceleratorEvent({ ...base, metaKey: true })).toBe(false)
    expect(isMenuAcceleratorEvent({ ...base, ctrlKey: true })).toBe(false)
    expect(isMenuAcceleratorEvent({ ...base, altKey: true })).toBe(false)
    expect(isMenuAcceleratorEvent({ ...base, isComposing: true })).toBe(false)
    expect(isMenuAcceleratorEvent({ ...base, key: "ArrowDown" })).toBe(false)
  })
})
