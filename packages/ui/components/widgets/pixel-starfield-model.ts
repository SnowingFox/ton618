import { bayerThreshold8x8, mulberry32 } from "./bayer-dither"

export { bayerThreshold8x8, mulberry32 }

export type PixelStarKind = "dot" | "cross" | "diamond"

export interface PixelStar {
  /** Base horizontal coordinate in canvas grid cells. */
  x: number
  /** Base vertical coordinate in canvas grid cells. */
  y: number
  /** Depth layer: 0 = far, 1 = mid, 2 = near. */
  layer: 0 | 1 | 2
  /** Visual pixel-art archetype. */
  kind: PixelStarKind
  /** Base brightness scalar in (0, 1]. */
  brightness: number
  /** Twinkle phase offset in radians. */
  phase: number
  /** Twinkle angular velocity in rad/s. */
  speed: number
  /** Twinkle modulation amplitude in [0, 1]. */
  twinkleDepth: number
  /** Horizontal drift speed in grid cells/sec (0 for galaxy-locked / veil-locked sparkles). */
  driftX: number
  /** Vertical drift speed in grid cells/sec. */
  driftY: number
  /** Whether this star is locked to the static galaxy/veil layer parallax rather than free-drifting. */
  locked?: boolean
  /** Hot spot riding a black hole's accretion disk instead of sitting at (x, y). */
  orbit?: StarOrbit
}

export interface StarOrbit {
  /** Black-hole center in grid cells. */
  cx: number
  cy: number
  /** Orbit radius in the disk plane, in grid cells. */
  radius: number
  /** Shadow radius of the host black hole; the knot hides while it passes behind it. */
  shadowRadius: number
  /** Disk tilt in radians (negative rises to the right). */
  tilt: number
  /** Angular speed in rad/s (negative moves the near side of the disk leftward). */
  angularSpeed: number
  /** Starting angle in radians. */
  phase: number
}

export interface BlackHoleGeometry {
  cx: number
  cy: number
  /** Radius of the empty event-horizon shadow in grid cells. */
  shadowRadius: number
  /** Accretion-disk tilt in radians (negative rises to the right, like the mark). */
  tilt: number
  /** Outer radius of the accretion disk in grid cells. */
  diskReach: number
  /** Overall density multiplier in (0, 1]. */
  intensity: number
}

export interface NebulaGeometry {
  cx: number
  cy: number
  /** Envelope semi-axes in grid cells. */
  rx: number
  ry: number
  rotation: number
  /** Noise seed so each nebula gets its own filaments. */
  seed: number
  /** Peak density multiplier. */
  strength: number
}

export interface BlackHoleSample {
  /** Dither density in [0, 1]. */
  density: number
  /** 2 = photon ring, 1 = hot inner disk / halo, 0 = faint outskirts. */
  tier: 0 | 1 | 2
  /** True inside the shadow where nothing in front covers it: hides what lies behind. */
  occludes: boolean
}

export interface GalaxyGeometry {
  cx: number
  cy: number
  radius: number
  tilt: number
  inclination: number
  winding: number
  companionCx: number
  companionCy: number
  companionRadius: number
}

export interface StarfieldScene {
  cols: number
  rows: number
  galaxy: GalaxyGeometry
  blackHoles: readonly BlackHoleGeometry[]
  nebulae: readonly NebulaGeometry[]
  stars: readonly PixelStar[]
}

export interface ActiveMeteor {
  /** Normalized progress in [0, 1]. */
  progress: number
  /** Eased head position in canvas grid cells. */
  headX: number
  headY: number
  /** Unit direction vector of motion. */
  dirX: number
  dirY: number
  /** Number of trailing pixel steps behind the head. */
  tailLength: number
  /** Envelope intensity in [0, 1]. */
  intensity: number
}

export interface InkProfile {
  veilAlpha: number
  galaxyAlpha: number
  galaxyCoreAlpha: number
  nebulaAlpha: number
  nebulaCoreAlpha: number
  blackHoleAlpha: number
  blackHoleCoreAlpha: number
  photonRingAlpha: number
  starMaxAlpha: number
  meteorAlpha: number
}

export const LIGHT_INK_PROFILE: InkProfile = {
  veilAlpha: 0.08,
  galaxyAlpha: 0.13,
  galaxyCoreAlpha: 0.215,
  nebulaAlpha: 0.085,
  nebulaCoreAlpha: 0.145,
  blackHoleAlpha: 0.13,
  blackHoleCoreAlpha: 0.22,
  photonRingAlpha: 0.32,
  starMaxAlpha: 0.42,
  meteorAlpha: 0.5,
}

export const DARK_INK_PROFILE: InkProfile = {
  veilAlpha: 0.095,
  galaxyAlpha: 0.165,
  galaxyCoreAlpha: 0.275,
  nebulaAlpha: 0.11,
  nebulaCoreAlpha: 0.185,
  blackHoleAlpha: 0.17,
  blackHoleCoreAlpha: 0.29,
  photonRingAlpha: 0.42,
  starMaxAlpha: 0.58,
  meteorAlpha: 0.72,
}

/** Edge-on squash of black-hole accretion disks (minor / major axis). */
export const DISK_INCLINATION = 0.15

export const DEFAULT_STARFIELD_SEED = 0x618a57a4

export function clamp01(value: number): number {
  if (value <= 0) return 0
  if (value >= 1) return 1
  return value
}

export function smoothstep(edge0: number, edge1: number, x: number): number {
  if (edge0 === edge1) return x < edge0 ? 0 : 1
  const t = clamp01((x - edge0) / (edge1 - edge0))
  return t * t * (3 - 2 * t)
}

/**
 * Elliptical clear zone around the centered Ton618 mark, composer card, and
 * suggestion pills so background texture never competes with legibility.
 * Returns 0 in the heart of the composer and smoothly reaches 1 outside.
 */
export function sanctuaryClearance(
  nx: number,
  ny: number,
  aspect: number
): number {
  const isWide = aspect >= 1.05
  const cx = 0.5
  const cy = isWide ? 0.49 : 0.5
  const rx = isWide ? 0.31 : 0.42
  const ry = isWide ? 0.25 : 0.22
  const d = Math.hypot((nx - cx) / rx, (ny - cy) / ry)
  return smoothstep(0.68, 1.34, d)
}

/**
 * Compute galaxy placement and scale so the tilted 2-arm pixel spiral sits
 * cleanly in the open upper-right sky on both desktop and narrow viewports.
 */
export function computeGalaxyGeometry(
  cols: number,
  rows: number
): GalaxyGeometry {
  const aspect = cols / Math.max(1, rows)
  const minDim = Math.min(cols, rows)
  const isWide = aspect >= 1.05

  const cx = cols * (isWide ? 0.81 : 0.77)
  const cy = rows * (isWide ? 0.21 : 0.14)
  const radius = Math.max(
    22,
    Math.min(isWide ? 62 : 42, Math.round(minDim * (isWide ? 0.215 : 0.22)))
  )

  return {
    cx,
    cy,
    radius,
    // Gentle upward-right tilt echoing Ton618Mark's tilted accretion disk
    tilt: -0.36,
    inclination: 0.48,
    winding: 3.15,
    companionCx: cx - radius * 1.12,
    companionCy: cy + radius * 0.62,
    companionRadius: Math.max(6, Math.round(radius * 0.18)),
  }
}

/**
 * Corner Bayer-dithered stardust veil density in [0, 1] for normalized (nx, ny):
 * - Primary diagonal fade sweeping out from the top-left corner (Capy homage)
 *   with subtle cosmic dust filament undulation.
 * - Quiet counter-balancing wisp tucked into the bottom-right corner.
 */
export function sampleCornerVeilDensity(
  nx: number,
  ny: number,
  aspect: number
): number {
  const clearance = sanctuaryClearance(nx, ny, aspect)
  if (clearance <= 0.001) return 0

  // Top-left primary dither fade (long gentle tail for 8x8 Bayer dissolution)
  const u = nx * 0.88 + ny * 0.62
  const tlRamp = smoothstep(0.68, 0.0, u)
  let topLeft = 0
  if (tlRamp > 0) {
    const wave =
      0.86 +
      0.14 *
        Math.sin(nx * 9.2 - ny * 7.1 + 0.5) *
        Math.cos(nx * 4.6 + ny * 6.2)
    topLeft = Math.pow(tlRamp, 1.55) * 0.38 * wave
  }

  // Bottom-right quiet counter-wisp
  const v = (1 - nx) * 0.92 + (1 - ny) * 0.84
  const brRamp = smoothstep(0.46, 0.0, v)
  const bottomRight = brRamp > 0 ? Math.pow(brRamp, 1.75) * 0.19 : 0

  return clamp01((topLeft + bottomRight) * clearance)
}

/**
 * Tilted 2-arm logarithmic spiral galaxy + companion dwarf density in [0, 1]
 * evaluated at grid cell (col, row).
 */
export function sampleGalaxyDensity(
  col: number,
  row: number,
  galaxy: GalaxyGeometry,
  cols: number,
  rows: number
): number {
  const aspect = cols / Math.max(1, rows)
  const nx = (col + 0.5) / cols
  const ny = (row + 0.5) / rows

  // Keep the galaxy out of the core composer sanctuary on very cramped screens
  const guard = smoothstep(0.52, 1.05, sanctuaryClearance(nx, ny, aspect) * 1.35)
  if (guard <= 0.001) return 0

  const cosT = Math.cos(-galaxy.tilt)
  const sinT = Math.sin(-galaxy.tilt)

  let mainDensity = 0
  const dx = col + 0.5 - galaxy.cx
  const dy = row + 0.5 - galaxy.cy
  const bound = galaxy.radius * 1.24
  if (Math.abs(dx) <= bound && Math.abs(dy) <= bound) {
    const lx = dx * cosT - dy * sinT
    const ly = (dx * sinT + dy * cosT) / galaxy.inclination
    const rho = Math.hypot(lx, ly) / galaxy.radius

    if (rho < 1.18) {
      const theta = Math.atan2(ly, lx)
      const logRho = Math.log(Math.max(rho, 0.035))
      const phi = theta - galaxy.winding * logRho
      // Crisp 2-arm logarithmic spiral with clear dark inter-arm dust lanes
      const arms = Math.pow(0.5 + 0.5 * Math.cos(2 * phi), 2.95)
      const clump =
        0.82 + 0.18 * Math.cos(5 * theta - 2.1 * galaxy.winding * logRho)
      const armEnv =
        smoothstep(0.06, 0.18, rho) *
        Math.exp(-Math.pow(rho / 0.62, 1.45)) *
        smoothstep(1.15, 0.72, rho)
      const bulge = Math.exp(-Math.pow(rho / 0.135, 1.9))
      const halo = Math.exp(-Math.pow(rho / 0.42, 2.1)) * 0.08
      mainDensity = clamp01(bulge * 0.86 + arms * armEnv * clump * 0.72 + halo)
    }
  }

  let companionDensity = 0
  const cdx = col + 0.5 - galaxy.companionCx
  const cdy = row + 0.5 - galaxy.companionCy
  const cBound = galaxy.companionRadius * 1.3
  if (Math.abs(cdx) <= cBound && Math.abs(cdy) <= cBound) {
    const clx = cdx * 0.88 - cdy * 0.47
    const cly = (cdx * 0.47 + cdy * 0.88) / 0.64
    const crho = Math.hypot(clx, cly) / galaxy.companionRadius
    if (crho < 1.15) {
      companionDensity =
        Math.exp(-Math.pow(crho / 0.48, 1.95)) *
        smoothstep(1.12, 0.68, crho) *
        0.48
    }
  }

  return clamp01(Math.max(mainDensity, companionDensity) * guard)
}

/**
 * Place the black holes: a hero in the open lower-left sky and, on wide screens,
 * a smaller one silhouetted against the lower-right nebula. Both tilt like the
 * Ton618 mark and stay clear of the centered composer.
 */
export function computeBlackHoles(cols: number, rows: number): BlackHoleGeometry[] {
  const aspect = cols / Math.max(1, rows)
  const minDim = Math.min(cols, rows)
  const isWide = aspect >= 1.05

  const heroShadow = isWide
    ? Math.max(8, Math.min(18, Math.round(minDim * 0.042)))
    : Math.max(7, Math.min(14, Math.round(minDim * 0.05)))
  const holes: BlackHoleGeometry[] = [
    {
      cx: cols * (isWide ? 0.165 : 0.24),
      cy: rows * (isWide ? 0.7 : 0.86),
      shadowRadius: heroShadow,
      tilt: -0.32,
      diskReach: heroShadow * 3.4,
      intensity: 1,
    },
  ]

  if (isWide) {
    const smallShadow = Math.max(4, Math.round(heroShadow * 0.45))
    holes.push({
      cx: cols * 0.715,
      cy: rows * 0.8,
      shadowRadius: smallShadow,
      tilt: 0.24,
      diskReach: smallShadow * 3.2,
      intensity: 0.82,
    })
  }
  return holes
}

/**
 * Two wispy emission nebulae: one stretched across the open top sky, one
 * around the lower-right star cluster (behind the small black hole).
 */
export function computeNebulae(cols: number, rows: number): NebulaGeometry[] {
  const aspect = cols / Math.max(1, rows)
  const isWide = aspect >= 1.05
  if (isWide) {
    return [
      { cx: cols * 0.47, cy: rows * 0.1, rx: cols * 0.15, ry: rows * 0.075, rotation: -0.12, seed: 0x5eed1, strength: 0.66 },
      { cx: cols * 0.75, cy: rows * 0.8, rx: cols * 0.12, ry: rows * 0.11, rotation: 0.35, seed: 0x5eed2, strength: 0.72 },
    ]
  }
  return [
    { cx: cols * 0.32, cy: rows * 0.09, rx: cols * 0.26, ry: rows * 0.06, rotation: -0.1, seed: 0x5eed1, strength: 0.62 },
    { cx: cols * 0.7, cy: rows * 0.91, rx: cols * 0.22, ry: rows * 0.065, rotation: 0.18, seed: 0x5eed2, strength: 0.66 },
  ]
}

function hash2(ix: number, iy: number, seed: number): number {
  let h = (Math.imul(ix, 374761393) + Math.imul(iy, 668265263) + Math.imul(seed, 2147483647)) | 0
  h = Math.imul(h ^ (h >>> 13), 1274126177)
  h ^= h >>> 16
  return (h >>> 0) / 4294967296
}

function valueNoise(x: number, y: number, seed: number): number {
  const ix = Math.floor(x)
  const iy = Math.floor(y)
  const fx = x - ix
  const fy = y - iy
  const ux = fx * fx * (3 - 2 * fx)
  const uy = fy * fy * (3 - 2 * fy)
  const a = hash2(ix, iy, seed)
  const b = hash2(ix + 1, iy, seed)
  const c = hash2(ix, iy + 1, seed)
  const d = hash2(ix + 1, iy + 1, seed)
  return a + (b - a) * ux + (c - a) * uy + (a - b - c + d) * ux * uy
}

function fbm(x: number, y: number, seed: number): number {
  let sum = 0
  let amp = 0.5
  let freq = 1
  for (let i = 0; i < 4; i++) {
    sum += amp * valueNoise(x * freq, y * freq, seed + i * 101)
    freq *= 2.03
    amp *= 0.5
  }
  return sum / 0.9375
}

/**
 * Wispy nebula density in [0, 1] at grid cell (col, row): a soft elliptical
 * envelope carved into filaments by domain-warped value noise, with dark dust
 * lanes running through it.
 */
export function sampleNebulaDensity(
  col: number,
  row: number,
  nebula: NebulaGeometry,
  cols: number,
  rows: number
): number {
  const dx = col + 0.5 - nebula.cx
  const dy = row + 0.5 - nebula.cy
  const bound = Math.max(nebula.rx, nebula.ry) * 2.1
  if (Math.abs(dx) > bound || Math.abs(dy) > bound) return 0

  const cosR = Math.cos(nebula.rotation)
  const sinR = Math.sin(nebula.rotation)
  const lx = (dx * cosR + dy * sinR) / nebula.rx
  const ly = (-dx * sinR + dy * cosR) / nebula.ry
  const q = lx * lx + ly * ly
  if (q > 4) return 0

  const aspect = cols / Math.max(1, rows)
  const guard = sanctuaryClearance((col + 0.5) / cols, (row + 0.5) / rows, aspect)
  if (guard <= 0.001) return 0

  const envelope = Math.exp(-q * 1.05)
  const warp = fbm(lx * 1.1 + 3.7, ly * 1.1 - 1.9, nebula.seed + 7)
  const n = fbm(lx * 1.9 + warp * 1.6, ly * 1.9 - warp * 1.0, nebula.seed)
  const filaments = smoothstep(0.34, 0.72, n)
  const dust = 0.35 + 0.65 * smoothstep(0.3, 0.6, fbm(lx * 3.1 - 5.1, ly * 3.1 + 2.3, nebula.seed + 13))
  return clamp01(nebula.strength * envelope * filaments * dust * 2.05 * guard)
}

/**
 * Pixel black hole at grid cell (col, row): an empty event-horizon shadow, a
 * thin photon ring hugging it, a lensed glow arching over the top and under the
 * bottom, and a nearly edge-on accretion disk whose near half crosses in front
 * of the shadow. The approaching (left) side is brighter.
 */
export function sampleBlackHole(
  col: number,
  row: number,
  hole: BlackHoleGeometry,
  cols: number,
  rows: number
): BlackHoleSample {
  const empty: BlackHoleSample = { density: 0, tier: 0, occludes: false }
  const dx = col + 0.5 - hole.cx
  const dy = row + 0.5 - hole.cy
  const reach = hole.diskReach + 1
  if (Math.abs(dx) > reach || Math.abs(dy) > reach) return empty

  const aspect = cols / Math.max(1, rows)
  const guard = smoothstep(
    0.52,
    1.05,
    sanctuaryClearance((col + 0.5) / cols, (row + 0.5) / rows, aspect) * 1.35
  )
  if (guard <= 0.001) return empty

  const rs = hole.shadowRadius
  const r = Math.hypot(dx, dy)
  const cosT = Math.cos(hole.tilt)
  const sinT = Math.sin(hole.tilt)
  const u = dx * cosT + dy * sinT
  const v = -dx * sinT + dy * cosT
  const d = Math.hypot(u, v / DISK_INCLINATION)
  const doppler = clamp01(0.78 - 0.32 * (u / Math.max(d, 1)))

  // Edge-on accretion disk: a bright band through the middle that tapers to
  // points well outside the shadow.
  let disk = 0
  const along = Math.abs(u)
  if (along <= hole.diskReach) {
    const halfThick = Math.max(0.9, rs * 0.2) * (1 - 0.65 * smoothstep(rs, hole.diskReach, along))
    const across = Math.abs(v) / halfThick
    if (across <= 1.6) {
      const core = Math.exp(-across * across * 1.4)
      const radial =
        smoothstep(hole.diskReach, hole.diskReach * 0.55, along) *
        (0.55 + 0.45 * smoothstep(rs * 2.4, rs * 0.9, along))
      const striation = 0.82 + 0.18 * Math.cos(along * 1.3)
      disk = clamp01(core * radial * striation * (0.6 + 0.6 * doppler) * 1.25)
    }
  }

  const inFront = v > 0
  if (r < rs) {
    // Inside the shadow only the near half of the disk shows; it still hides
    // whatever lies behind the black hole.
    const front = inFront ? disk : 0
    return {
      density: clamp01(front * hole.intensity * guard),
      tier: front > 0.45 ? 1 : 0,
      occludes: true,
    }
  }

  // Lensed photon ring: one pixel, slightly fuller on the approaching side.
  const ringWidth = 0.75 + 0.6 * doppler
  if (r - rs <= ringWidth) {
    return { density: clamp01(0.97 * hole.intensity * guard), tier: 2, occludes: false }
  }

  // Lensed glow of the far disk, bent over the top and under the bottom.
  const vertical = Math.abs(dy) / Math.max(r, 1)
  const halo =
    0.78 *
    Math.exp(-(r - rs - ringWidth) / (rs * 0.45)) *
    (0.55 + 0.45 * vertical) *
    (0.7 + 0.45 * doppler) *
    smoothstep(rs * 2.3, rs * 1.45, r)
  const density = clamp01(Math.max(halo, disk) * hole.intensity * guard)
  return { density, tier: density > 0.45 ? 1 : 0, occludes: false }
}

/** Position of an accretion-disk hot spot at time t, and whether the shadow hides it. */
export function orbitPosition(
  orbit: StarOrbit,
  elapsedSec: number
): { x: number; y: number; hidden: boolean; approach: number } {
  const angle = orbit.phase + orbit.angularSpeed * elapsedSec
  const u = orbit.radius * Math.cos(angle)
  const v = orbit.radius * Math.sin(angle) * DISK_INCLINATION
  const cosT = Math.cos(orbit.tilt)
  const sinT = Math.sin(orbit.tilt)
  const dx = u * cosT - v * sinT
  const dy = u * sinT + v * cosT
  const behind = v < 0
  return {
    x: orbit.cx + dx,
    y: orbit.cy + dy,
    hidden: behind && Math.hypot(dx, dy) < orbit.shadowRadius + 0.5,
    approach: -Math.cos(angle),
  }
}

/**
 * Deterministically build the complete starfield scene (background field stars,
 * curated open star clusters, spiral-arm star knots, galactic nucleus, and
 * dither-veil shimmer stars) for a given grid size.
 */
export function buildStarfieldScene(
  cols: number,
  rows: number,
  seed: number = DEFAULT_STARFIELD_SEED
): StarfieldScene {
  const safeCols = Math.max(1, Math.floor(cols))
  const safeRows = Math.max(1, Math.floor(rows))
  const aspect = safeCols / safeRows
  const minDim = Math.min(safeCols, safeRows)
  const rng = mulberry32(seed)
  const galaxy = computeGalaxyGeometry(safeCols, safeRows)
  const blackHoles = computeBlackHoles(safeCols, safeRows)
  const nebulae = computeNebulae(safeCols, safeRows)
  const stars: PixelStar[] = []

  // Layer drift velocities (cells/sec): gentle shallow diagonal cosmic drift
  const layerDrift: readonly [number, number][] = [
    [0.28, 0.08],
    [0.58, 0.16],
    [0.98, 0.27],
  ]

  // 1. Background multi-layer field stars
  const areaScale = Math.min(1.4, Math.max(0.45, (safeCols * safeRows) / 110_000))
  const fieldTarget = Math.round(92 * areaScale)
  const heroPositions: Array<{ x: number; y: number }> = []
  const minHeroDist = Math.max(18, minDim * 0.16)

  let attempts = 0
  let added = 0
  while (added < fieldTarget && attempts < fieldTarget * 6) {
    attempts++
    const x = rng() * safeCols
    const y = rng() * safeRows
    const nx = x / safeCols
    const ny = y / safeRows
    const clearance = sanctuaryClearance(nx, ny, aspect)
    if (clearance < 0.35) continue

    const roll = rng()
    const layer: 0 | 1 | 2 = roll < 0.55 ? 0 : roll < 0.88 ? 1 : 2
    let kind: PixelStarKind = "dot"
    if (layer === 1 && rng() < 0.24) {
      kind = "cross"
    } else if (layer === 2) {
      const canPlaceHero =
        clearance > 0.85 &&
        heroPositions.length < 4 &&
        rng() < 0.45 &&
        heroPositions.every((p) => Math.hypot(p.x - x, p.y - y) >= minHeroDist)
      if (canPlaceHero) {
        kind = "diamond"
        heroPositions.push({ x, y })
      } else {
        kind = rng() < 0.72 ? "cross" : "dot"
      }
    }

    const [driftX, driftY] = layerDrift[layer]!
    const brightness =
      layer === 0
        ? 0.26 + rng() * 0.28
        : layer === 1
          ? 0.42 + rng() * 0.34
          : 0.65 + rng() * 0.32

    stars.push({
      x,
      y,
      layer,
      kind,
      brightness,
      phase: rng() * Math.PI * 2,
      speed: 0.85 + rng() * 1.45,
      twinkleDepth: 0.32 + rng() * 0.42,
      driftX,
      driftY,
    })
    added++
  }

  // 2. Curated open star clusters (coherent slow drift per cluster)
  const clusterSpecs: ReadonlyArray<{
    nx: number
    ny: number
    radiusRatio: number
    count: number
    layer: 0 | 1 | 2
    hasDiamond: boolean
  }> = [
    // Upper-left open cluster nestled inside the Capy dither fade
    { nx: 0.14, ny: 0.22, radiusRatio: 0.075, count: 10, layer: 1, hasDiamond: true },
    // Lower-left-of-center cluster, east of the hero black hole
    { nx: 0.31, ny: 0.9, radiusRatio: 0.06, count: 7, layer: 1, hasDiamond: true },
    // Lower-right cluster: young stars lighting the lower-right nebula
    { nx: 0.87, ny: 0.82, radiusRatio: 0.055, count: 6, layer: 0, hasDiamond: false },
  ]

  for (const spec of clusterSpecs) {
    const cx = spec.nx * safeCols
    const cy = spec.ny * safeRows
    const clusterRadius = Math.max(8, spec.radiusRatio * minDim)
    const [driftX, driftY] = layerDrift[spec.layer]!

    for (let i = 0; i < spec.count; i++) {
      // Concentrated toward cluster center with gentle Gaussian-like falloff
      const angle = rng() * Math.PI * 2
      const dist = Math.pow(rng(), 0.72) * clusterRadius
      const x = Math.min(safeCols - 2, Math.max(1, cx + Math.cos(angle) * dist))
      const y = Math.min(safeRows - 2, Math.max(1, cy + Math.sin(angle) * dist))
      const kind: PixelStarKind =
        i === 0 && spec.hasDiamond
          ? "diamond"
          : i <= 2
            ? "cross"
            : "dot"
      stars.push({
        x,
        y,
        layer: spec.layer,
        kind,
        brightness: kind === "diamond" ? 0.92 : kind === "cross" ? 0.72 : 0.4 + rng() * 0.34,
        phase: rng() * Math.PI * 2,
        speed: 0.95 + rng() * 1.4,
        twinkleDepth: 0.36 + rng() * 0.36,
        driftX,
        driftY,
      })
    }
  }

  // 3. Spiral galaxy luminous core + embedded spiral-arm star knots (locked to galaxy layer)
  stars.push({
    x: galaxy.cx,
    y: galaxy.cy,
    layer: 1,
    kind: "diamond",
    brightness: 0.96,
    phase: 0.4,
    speed: 0.85,
    twinkleDepth: 0.28,
    driftX: 0,
    driftY: 0,
    locked: true,
  })

  // Companion dwarf galaxy bright pixel heart
  stars.push({
    x: galaxy.companionCx,
    y: galaxy.companionCy,
    layer: 0,
    kind: "dot",
    brightness: 0.68,
    phase: 1.9,
    speed: 0.95,
    twinkleDepth: 0.25,
    driftX: 0,
    driftY: 0,
    locked: true,
  })

  const cosT = Math.cos(galaxy.tilt)
  const sinT = Math.sin(galaxy.tilt)
  const armKnotCount = 22
  for (let i = 0; i < armKnotCount; i++) {
    const armIndex = i % 2
    const frac = (i + 0.5) / armKnotCount
    const rho = 0.2 + frac * 0.74
    const jitter = (rng() - 0.5) * 0.42
    const theta = armIndex * Math.PI + galaxy.winding * Math.log(rho) + jitter
    const lx = Math.cos(theta) * rho * galaxy.radius
    const ly = Math.sin(theta) * rho * galaxy.radius * galaxy.inclination
    const gx = galaxy.cx + lx * cosT - ly * sinT
    const gy = galaxy.cy + lx * sinT + ly * cosT
    if (gx < 1 || gx >= safeCols - 1 || gy < 1 || gy >= safeRows - 1) continue

    stars.push({
      x: gx,
      y: gy,
      layer: 0,
      kind: i % 5 === 1 ? "cross" : "dot",
      brightness: (0.48 + rng() * 0.4) * (1 - 0.32 * frac),
      phase: rng() * Math.PI * 2,
      speed: 0.8 + rng() * 1.35,
      twinkleDepth: 0.38 + rng() * 0.38,
      driftX: 0,
      driftY: 0,
      locked: true,
    })
  }

  // 4. Shimmering stardust sparkles aligned to active Bayer cells inside the corner veils
  const veilTarget = Math.round(34 * areaScale)
  let veilAdded = 0
  let veilTries = 0
  while (veilAdded < veilTarget && veilTries < veilTarget * 12) {
    veilTries++
    const col = Math.floor(rng() * safeCols)
    const row = Math.floor(rng() * safeRows)
    const density = sampleCornerVeilDensity(
      (col + 0.5) / safeCols,
      (row + 0.5) / safeRows,
      aspect
    )
    if (density < 0.04) continue
    if (density <= bayerThreshold8x8(col, row)) continue

    stars.push({
      x: col,
      y: row,
      layer: 0,
      kind: "dot",
      brightness: 0.34 + rng() * 0.3,
      phase: rng() * Math.PI * 2,
      speed: 1.05 + rng() * 1.55,
      twinkleDepth: 0.55 + rng() * 0.35,
      driftX: 0,
      driftY: 0,
      locked: true,
    })
    veilAdded++
  }

  // 5. Hot spots riding each black hole's accretion disk
  for (let h = 0; h < blackHoles.length; h++) {
    const hole = blackHoles[h]!
    const knots = h === 0 ? 6 : 4
    for (let i = 0; i < knots; i++) {
      const frac = (i + 0.5) / knots
      stars.push({
        x: hole.cx,
        y: hole.cy,
        layer: 1,
        kind: i === 0 ? "cross" : "dot",
        brightness: 0.62 + rng() * 0.3,
        phase: rng() * Math.PI * 2,
        speed: 1.1 + rng() * 1.2,
        twinkleDepth: 0.3 + rng() * 0.3,
        driftX: 0,
        driftY: 0,
        locked: true,
        orbit: {
          cx: hole.cx,
          cy: hole.cy,
          radius: hole.shadowRadius * (1.75 + frac * 1.25),
          shadowRadius: hole.shadowRadius,
          tilt: hole.tilt,
          // Inner knots orbit faster, like a Keplerian disk
          angularSpeed: -(h === 0 ? 0.42 : 0.55) / Math.sqrt(1 + frac * 1.6),
          phase: rng() * Math.PI * 2,
        },
      })
    }
  }

  return {
    cols: safeCols,
    rows: safeRows,
    galaxy,
    blackHoles,
    nebulae,
    stars,
  }
}

/** True when grid cell (col, row) lies inside any black hole's shadow. */
export function isInsideBlackHoleShadow(
  col: number,
  row: number,
  holes: readonly BlackHoleGeometry[]
): boolean {
  for (const hole of holes) {
    if (Math.hypot(col + 0.5 - hole.cx, row + 0.5 - hole.cy) < hole.shadowRadius) {
      return true
    }
  }
  return false
}

interface MeteorTrajectory {
  startNx: number
  startNy: number
  deltaNx: number
  deltaNy: number
  durationSec: number
  tailLength: number
}

const METEOR_TRAJECTORIES: readonly MeteorTrajectory[] = [
  // Upper-left-center sweeping gracefully across the open top sky above the heading
  { startNx: 0.24, startNy: 0.07, deltaNx: 0.27, deltaNy: 0.13, durationSec: 0.95, tailLength: 19 },
  // Upper-right sweeping diagonally past the galaxy
  { startNx: 0.93, startNy: 0.08, deltaNx: -0.22, deltaNy: 0.12, durationSec: 0.9, tailLength: 17 },
  // Far-left upper sky diagonal graze
  { startNx: 0.04, startNy: 0.26, deltaNx: 0.2, deltaNy: 0.13, durationSec: 0.95, tailLength: 16 },
  // Lower-right subtle counter-streak
  { startNx: 0.94, startNy: 0.72, deltaNx: -0.19, deltaNy: 0.12, durationSec: 0.85, tailLength: 15 },
]

/**
 * Deterministic schedule of occasional shooting stars:
 * First meteor appears around t = 2.1s, then every ~9-12s across curated
 * outer-sky trajectories so the composer center is never crossed.
 */
const METEOR_CYCLE_STARTS_SEC: readonly number[] = [2.1, 11.2, 22.0, 32.4]
const METEOR_CYCLE_PERIOD_SEC = 44.0

export function getActiveMeteor(
  elapsedSec: number,
  cols: number,
  rows: number
): ActiveMeteor | null {
  if (elapsedSec < 0 || cols <= 0 || rows <= 0) return null
  const cycleTime = elapsedSec % METEOR_CYCLE_PERIOD_SEC

  for (let i = 0; i < METEOR_CYCLE_STARTS_SEC.length; i++) {
    const start = METEOR_CYCLE_STARTS_SEC[i]!
    const traj = METEOR_TRAJECTORIES[i % METEOR_TRAJECTORIES.length]!
    const local = cycleTime - start
    if (local >= 0 && local <= traj.durationSec) {
      const progress = local / traj.durationSec
      const eased = 1 - Math.pow(1 - progress, 1.65)
      const dx = traj.deltaNx * cols
      const dy = traj.deltaNy * rows
      const dist = Math.hypot(dx, dy) || 1
      return {
        progress,
        headX: traj.startNx * cols + dx * eased,
        headY: traj.startNy * rows + dy * eased,
        dirX: dx / dist,
        dirY: dy / dist,
        tailLength: Math.max(8, Math.min(traj.tailLength, Math.round(dist * 0.22))),
        intensity: Math.sin(progress * Math.PI),
      }
    }
  }
  return null
}

/**
 * Evaluate a star's animated grid position and instantaneous alpha scalar [0, 1]
 * at animation timestamp `elapsedSec` and damped pointer parallax `(px, py)` in [-1, 1].
 */
export function evaluateStar(
  star: PixelStar,
  elapsedSec: number,
  cols: number,
  rows: number,
  parallaxX: number,
  parallaxY: number
): { gx: number; gy: number; alpha: number; glint: number } {
  const parallaxScale = star.locked
    ? 1.5
    : star.layer === 0
      ? 1.8
      : star.layer === 1
        ? 3.4
        : 5.2

  const rawWave = 0.5 + 0.5 * Math.sin(elapsedSec * star.speed + star.phase)
  const glint = Math.pow(rawWave, 1.55)
  const twinkleFactor = 1 - star.twinkleDepth + star.twinkleDepth * glint

  if (star.orbit) {
    const pos = orbitPosition(star.orbit, elapsedSec)
    const approachBoost = 0.7 + 0.3 * pos.approach
    return {
      gx: Math.round(pos.x + parallaxX * parallaxScale),
      gy: Math.round(pos.y + parallaxY * parallaxScale * 0.7),
      alpha: pos.hidden ? 0 : clamp01(star.brightness * twinkleFactor * approachBoost),
      glint,
    }
  }

  let x = star.x + star.driftX * elapsedSec + parallaxX * parallaxScale
  let y = star.y + star.driftY * elapsedSec + parallaxY * parallaxScale * 0.7

  // Wrap drifting stars smoothly around the grid
  if (!star.locked) {
    x = ((x % cols) + cols) % cols
    y = ((y % rows) + rows) % rows
  }

  const aspect = cols / Math.max(1, rows)
  const clearance = star.locked
    ? 1
    : sanctuaryClearance((x + 0.5) / cols, (y + 0.5) / rows, aspect)

  const alpha = clamp01(star.brightness * twinkleFactor * clearance)

  return {
    gx: Math.round(x),
    gy: Math.round(y),
    alpha,
    glint,
  }
}
