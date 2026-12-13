import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { PixelStarfield } from "./pixel-starfield"
import {
  DEFAULT_STARFIELD_SEED,
  bayerThreshold8x8,
  buildStarfieldScene,
  computeBlackHoles,
  computeGalaxyGeometry,
  computeNebulae,
  evaluateStar,
  getActiveMeteor,
  isInsideBlackHoleShadow,
  orbitPosition,
  sampleBlackHole,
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

  test("places black holes outside the composer: two on wide screens, one on narrow", () => {
    const wide = computeBlackHoles(400, 280)
    expect(wide.length).toBe(2)
    const narrow = computeBlackHoles(130, 280)
    expect(narrow.length).toBe(1)

    for (const [cols, rows, holes] of [
      [400, 280, wide],
      [130, 280, narrow],
    ] as const) {
      for (const hole of holes) {
        expect(hole.cx).toBeGreaterThan(0)
        expect(hole.cx).toBeLessThan(cols)
        expect(hole.cy).toBeGreaterThan(0)
        expect(hole.cy).toBeLessThan(rows)
        expect(hole.diskReach).toBeGreaterThan(hole.shadowRadius * 2)
        expect(sanctuaryClearance(hole.cx / cols, hole.cy / rows, cols / rows)).toBeGreaterThan(0.6)
      }
    }
  })

  test("draws a black hole as an empty shadow, a photon ring and a disk crossing in front", () => {
    const cols = 400
    const rows = 280
    const hole = computeBlackHoles(cols, rows)[0]!
    const at = (dx: number, dy: number) =>
      sampleBlackHole(
        Math.floor(hole.cx + dx),
        Math.floor(hole.cy + dy),
        hole,
        cols,
        rows
      )

    // Upper shadow: empty but hides what is behind it
    const shadowTop = at(0, -hole.shadowRadius * 0.6)
    expect(shadowTop.occludes).toBe(true)
    expect(shadowTop.density).toBe(0)

    // Photon ring right above the shadow edge
    const ring = at(0, -hole.shadowRadius - 0.6)
    expect(ring.tier).toBe(2)
    expect(ring.density).toBeGreaterThan(0.9)

    // The disk crosses in front of the shadow center
    expect(at(0, 0).density).toBeGreaterThan(0.4)

    // The disk band reaches well beyond the shadow on both sides
    const reach = hole.shadowRadius * 2
    const cosT = Math.cos(hole.tilt)
    const sinT = Math.sin(hole.tilt)
    expect(at(reach * cosT, reach * sinT).density).toBeGreaterThan(0.2)
    expect(at(-reach * cosT, -reach * sinT).density).toBeGreaterThan(0.2)

    // Far away: nothing
    expect(at(hole.diskReach * 2, hole.diskReach * 2).density).toBe(0)
  })

  test("nebulae have wispy structure and never enter the composer sanctuary", () => {
    const cols = 400
    const rows = 280
    const nebulae = computeNebulae(cols, rows)
    expect(nebulae.length).toBe(2)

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

  test("accretion-disk hot spots orbit and hide while behind the shadow", () => {
    const scene = buildStarfieldScene(400, 280)
    expect(scene.blackHoles.length).toBe(2)
    expect(scene.nebulae.length).toBe(2)

    const knots = scene.stars.filter((s) => s.orbit)
    expect(knots.length).toBe(10)

    const knot = knots[0]!
    const a = evaluateStar(knot, 0, scene.cols, scene.rows, 0, 0)
    const b = evaluateStar(knot, 3, scene.cols, scene.rows, 0, 0)
    expect(a.gx !== b.gx || a.gy !== b.gy).toBe(true)

    // Put the knot directly behind the black hole: hidden
    const orbit = { ...knot.orbit!, radius: knot.orbit!.shadowRadius * 0.5, phase: -Math.PI / 2 }
    expect(orbitPosition(orbit, 0).hidden).toBe(true)
    expect(evaluateStar({ ...knot, orbit }, 0, scene.cols, scene.rows, 0, 0).alpha).toBe(0)
    // Directly in front: visible
    const front = { ...orbit, phase: Math.PI / 2 }
    expect(orbitPosition(front, 0).hidden).toBe(false)

    const hole = scene.blackHoles[0]!
    expect(isInsideBlackHoleShadow(Math.floor(hole.cx), Math.floor(hole.cy), scene.blackHoles)).toBe(true)
    expect(isInsideBlackHoleShadow(2, 2, scene.blackHoles)).toBe(false)
  })
})
