import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import { describe, expect, test } from "bun:test"

// The exit glyph only mounts after a value change, so static markup never shows it; check the
// class on the element itself. With reduced motion the roll animation is removed, and the old
// digit/label would otherwise stay painted over the new one until it unmounts (~320ms).
describe("reduced motion · roll exit glyph", () => {
  for (const [file, exitClass] of [
    ["number-roll.tsx", "glass-number-roll-exit"],
    ["text-roll.tsx", "glass-text-roll-exit"],
  ] as const) {
    test(`${file} hides ${exitClass} under prefers-reduced-motion`, () => {
      const source = readFileSync(resolve(import.meta.dir, file), "utf8")
      const className = new RegExp(`className="${exitClass}\\b[^"]*"`).exec(source)?.[0]
      expect(className).toBeDefined()
      expect(className).toContain("motion-reduce:invisible")
    })
  }
})
