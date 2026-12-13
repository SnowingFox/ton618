import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { PixelStarfield } from "./pixel-starfield"
import {
  DARK_INK_PROFILE,
  DEFAULT_STARFIELD_SEED,
  LIGHT_INK_PROFILE,
  bayerThreshold8x8,
  buildStarfieldScene,
  computeGalaxyGeometry,
  computeNebulae,
  evaluateStar,
  getActiveMeteor,
  sampleCornerVeilDensity,
  sampleGalaxyDensity,
  sampleNebulaDensity,
  sanctuaryClearance,
} from "./pixel-starfield-model"

describe("PixelStarfield", () => {
  test("renders an accessible, non-interactive pixelated canvas", () => {
    const html = renderToStaticMarkup(React.createElement(PixelStarfield))
    expect(html).toContain("<canvas")
    expect(html).toContain('data-slot="pixel-starfield"')
    expect(html).toContain('aria-hidden="true"')
    expect(html).toContain("pointer-events-none")
    expect(html).toContain("[image-rendering:pixelated]")
    expect(html).toContain("text-foreground")
  })

  test("keeps the center composer sanctuary clear while lighting the top-left corner veil", () => {
    const aspect = 1.4
    expect(sanctuaryClearance(0.5, 0.49, aspect)).toBe(0)
    expect(sanctuaryClearance(0.02, 0.02, aspect)).toBe(1)
    expect(sanctuaryClearance(0.95, 0.95, aspect)).toBe(1)

    const centerDensity = sampleCornerVeilDensity(0.5, 0.49, aspect)
    const topLeftDensity = sampleCornerVeilDensity(0.02, 0.02, aspect)
    const bottomRightDensity = sampleCornerVeilDensity(0.98, 0.98, aspect)

    expect(centerDensity).toBe(0)
    expect(topLeftDensity).toBeGreaterThan(0.3)
    expect(bottomRightDensity).toBeGreaterThan(0.1)
    expect(topLeftDensity).toBeGreaterThan(bottomRightDensity)
  })

  test("positions the tilted 2-arm spiral galaxy in the upper-right sky with a bright core", () => {
    const cols = 400
    const rows = 280
    const galaxy = computeGalaxyGeometry(cols, rows)

    expect(galaxy.cx).toBeGreaterThan(cols * 0.7)
    expect(galaxy.cy).toBeLessThan(rows * 0.35)

    const coreDensity = sampleGalaxyDensity(
      Math.round(galaxy.cx),
      Math.round(galaxy.cy),
      galaxy,
      cols,
      rows
    )
    const farDensity = sampleGalaxyDensity(10, 10, galaxy, cols, rows)
    const centerPageDensity = sampleGalaxyDensity(
      Math.round(cols * 0.5),
      Math.round(rows * 0.5),
      galaxy,
      cols,
      rows
    )

    expect(coreDensity).toBeGreaterThan(0.75)
    expect(farDensity).toBe(0)
    expect(centerPageDensity).toBe(0)
  })

  test("produces deterministic starfield scenes with field stars, clusters, and galaxy knots", () => {
    const sceneA = buildStarfieldScene(400, 280, DEFAULT_STARFIELD_SEED)
    const sceneB = buildStarfieldScene(400, 280, DEFAULT_STARFIELD_SEED)

    expect(sceneA).toEqual(sceneB)
    expect(sceneA.stars.length).toBeGreaterThan(100)

    const kinds = new Set(sceneA.stars.map((s) => s.kind))
    expect(kinds.has("dot")).toBe(true)
    expect(kinds.has("cross")).toBe(true)
    expect(kinds.has("diamond")).toBe(true)

    const lockedStars = sceneA.stars.filter((s) => s.locked)
    const driftingStars = sceneA.stars.filter((s) => !s.locked)
    expect(lockedStars.length).toBeGreaterThan(20)
    expect(driftingStars.length).toBeGreaterThan(80)
  })

  test("drifts, wraps, twinkles, and applies parallax without leaving grid bounds", () => {
    const scene = buildStarfieldScene(360, 240)
    const drifting = scene.stars.find((s) => !s.locked && s.layer === 2)
    expect(drifting).toBeDefined()

    const t0 = evaluateStar(drifting!, 0, scene.cols, scene.rows, 0, 0)
    const tLater = evaluateStar(drifting!, 15, scene.cols, scene.rows, 0, 0)
    const tParallax = evaluateStar(drifting!, 0, scene.cols, scene.rows, 1, -1)

    expect(tLater.gx !== t0.gx || tLater.gy !== t0.gy).toBe(true)
    expect(tParallax.gx).not.toBe(t0.gx)

    // Large timestamp still wraps cleanly inside the grid
    const tFar = evaluateStar(drifting!, 10_000, scene.cols, scene.rows, 0, 0)
    expect(tFar.gx).toBeGreaterThanOrEqual(0)
    expect(tFar.gx).toBeLessThanOrEqual(scene.cols)
    expect(tFar.gy).toBeGreaterThanOrEqual(0)
    expect(tFar.gy).toBeLessThanOrEqual(scene.rows)
  })

  test("schedules occasional shooting stars outside the composer center", () => {
    const cols = 400
    const rows = 280
    // Quiet at t = 0
    expect(getActiveMeteor(0, cols, rows)).toBeNull()
    // Active during first scheduled meteor window
    const meteor = getActiveMeteor(2.55, cols, rows)
    expect(meteor).not.toBeNull()
    expect(meteor!.intensity).toBeGreaterThan(0.5)
    expect(meteor!.tailLength).toBeGreaterThanOrEqual(8)
    // Stays clear of the center composer sanctuary
    const clearance = sanctuaryClearance(
      meteor!.headX / cols,
      meteor!.headY / rows,
      cols / rows
    )
    expect(clearance).toBeGreaterThan(0.5)
    // Quiet again after meteor finishes
    expect(getActiveMeteor(5.0, cols, rows)).toBeNull()
  })

  test("bayerThreshold8x8 handles negative padded indices cleanly", () => {
    for (let r = -4; r < 12; r++) {
      for (let c = -4; c < 12; c++) {
        const threshold = bayerThreshold8x8(c, r)
        expect(threshold).toBeGreaterThan(0)
        expect(threshold).toBeLessThan(1)
      }
    }
  })

  test("two compact nebulae, top and lower-right, have wispy structure and never enter the composer sanctuary", () => {
    const cols = 400
    const rows = 280
    const nebulae = computeNebulae(cols, rows)
    expect(nebulae.length).toBe(2)
    const [top, lowerRight] = nebulae
    expect(top!.cy).toBeLessThan(rows * 0.2)
    expect(lowerRight!.cx).toBeGreaterThan(cols * 0.6)
    expect(lowerRight!.cy).toBeGreaterThan(rows * 0.6)
    // Compact: each stays within an eighth of the width
    for (const nebula of nebulae) expect(nebula.rx).toBeLessThanOrEqual(cols * 0.125)

    for (const nebula of nebulae) {
      let lit = 0
      let dark = 0
      for (let dy = -nebula.ry; dy <= nebula.ry; dy += 2) {
        for (let dx = -nebula.rx; dx <= nebula.rx; dx += 2) {
          const density = sampleNebulaDensity(
            Math.floor(nebula.cx + dx),
            Math.floor(nebula.cy + dy),
            nebula,
            cols,
            rows
          )
          if (density > 0.3) lit++
          else if (density < 0.05) dark++
        }
      }
      // Filaments and gaps both exist: wispy, not a flat blob
      expect(lit).toBeGreaterThan(10)
      expect(dark).toBeGreaterThan(10)
    }

    for (const nebula of nebulae) {
      expect(
        sampleNebulaDensity(Math.round(cols * 0.5), Math.round(rows * 0.49), nebula, cols, rows)
      ).toBe(0)
    }
  })

  test("nebulae stay quiet: fainter than the galaxy in both themes", () => {
    for (const profile of [LIGHT_INK_PROFILE, DARK_INK_PROFILE]) {
      expect(profile.nebulaAlpha).toBeLessThan(profile.galaxyAlpha * 0.5)
      expect(profile.nebulaCoreAlpha).toBeLessThan(profile.galaxyCoreAlpha * 0.5)
      expect(profile.nebulaAlpha).toBeLessThan(profile.veilAlpha)
    }
  })

  test("the scene has no black holes: only nebulae, the galaxy, the veil and stars", () => {
    const scene = buildStarfieldScene(400, 280)
    expect(Object.keys(scene).sort()).toEqual(["cols", "galaxy", "nebulae", "rows", "stars"])
    expect(scene.nebulae.length).toBe(2)
    expect(scene.stars.every((s) => !("orbit" in s))).toBe(true)
  })
})
