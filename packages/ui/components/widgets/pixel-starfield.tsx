"use client"

import * as React from "react"
import { cn } from "../../lib/utils"
import {
  DARK_INK_PROFILE,
  DEFAULT_STARFIELD_SEED,
  LIGHT_INK_PROFILE,
  bayerThreshold8x8,
  buildStarfieldScene,
  evaluateStar,
  getActiveMeteor,
  sampleCornerVeilDensity,
  sampleGalaxyDensity,
  sampleNebulaDensity,
  type InkProfile,
  type StarfieldScene,
} from "./pixel-starfield-model"

export interface PixelStarfieldProps {
  /** Pixel size of each grid cell in CSS px. Default: 3. */
  cell?: number
  /** Deterministic seed for star placement and twinkle phases. */
  seed?: number
  className?: string
}

const FRAME_INTERVAL_MS = 1000 / 30
const OFFSCREEN_PAD = 4
/** Resume twinkling this long after the last scroll event. */
const SCROLL_IDLE_MS = 160

function drawPixelStar(
  ctx: CanvasRenderingContext2D,
  gx: number,
  gy: number,
  kind: "dot" | "cross" | "diamond",
  alpha: number,
  glint: number
): void {
  if (alpha < 0.015) return

  // Core pixel
  ctx.globalAlpha = alpha
  ctx.fillRect(gx, gy, 1, 1)

  if (kind === "dot") return

  // Cardinal inner arms
  const armAlpha = alpha * (kind === "diamond" ? 0.56 : 0.25 + 0.35 * glint)
  if (armAlpha >= 0.015) {
    ctx.globalAlpha = armAlpha
    ctx.fillRect(gx - 1, gy, 1, 1)
    ctx.fillRect(gx + 1, gy, 1, 1)
    ctx.fillRect(gx, gy - 1, 1, 1)
    ctx.fillRect(gx, gy + 1, 1, 1)
  }

  if (kind === "diamond") {
    // Outer cardinal tips + soft diagonal shoulders when sparkling near peak
    const tipAlpha = alpha * (0.18 + 0.22 * glint)
    if (tipAlpha >= 0.015) {
      ctx.globalAlpha = tipAlpha
      ctx.fillRect(gx - 2, gy, 1, 1)
      ctx.fillRect(gx + 2, gy, 1, 1)
      ctx.fillRect(gx, gy - 2, 1, 1)
      ctx.fillRect(gx, gy + 2, 1, 1)
    }

    const shoulderAlpha = alpha * (0.08 + 0.16 * glint)
    if (shoulderAlpha >= 0.018) {
      ctx.globalAlpha = shoulderAlpha
      ctx.fillRect(gx - 1, gy - 1, 1, 1)
      ctx.fillRect(gx + 1, gy - 1, 1, 1)
      ctx.fillRect(gx - 1, gy + 1, 1, 1)
      ctx.fillRect(gx + 1, gy + 1, 1, 1)
    }
  }
}

/** Ink level of each cell of the static layer: 0 = empty. */
const LEVEL_GALAXY_CORE = 1
const LEVEL_GALAXY = 2
const LEVEL_NEBULA_CORE = 3
const LEVEL_NEBULA = 4
const LEVEL_VEIL = 5

/**
 * Classifies every cell of the padded static layer (galaxy, nebulae, corner
 * veil) once per size. The density math is the expensive part (tens of ms on
 * a wide screen), so a theme change only repaints these levels in new ink.
 */
function classifyStaticLayer(scene: StarfieldScene): Uint8Array {
  const { cols, rows, galaxy, nebulae } = scene
  const paddedCols = cols + OFFSCREEN_PAD * 2
  const paddedRows = rows + OFFSCREEN_PAD * 2
  const levels = new Uint8Array(paddedCols * paddedRows)
  const aspect = cols / Math.max(1, rows)

  for (let row = -OFFSCREEN_PAD; row < rows + OFFSCREEN_PAD; row++) {
    const ny = (row + 0.5) / rows
    const clampedNy = Math.min(1, Math.max(0, ny))
    const base = (row + OFFSCREEN_PAD) * paddedCols + OFFSCREEN_PAD

    for (let col = -OFFSCREEN_PAD; col < cols + OFFSCREEN_PAD; col++) {
      const nx = (col + 0.5) / cols
      const clampedNx = Math.min(1, Math.max(0, nx))
      const threshold = bayerThreshold8x8(col, row)

      const galaxyDensity = sampleGalaxyDensity(col, row, galaxy, cols, rows)
      if (galaxyDensity > threshold) {
        levels[base + col] = galaxyDensity > 0.52 ? LEVEL_GALAXY_CORE : LEVEL_GALAXY
        continue
      }

      let nebulaDensity = 0
      for (const nebula of nebulae) {
        nebulaDensity = Math.max(
          nebulaDensity,
          sampleNebulaDensity(col, row, nebula, cols, rows)
        )
      }
      if (nebulaDensity > threshold) {
        levels[base + col] = nebulaDensity > 0.5 ? LEVEL_NEBULA_CORE : LEVEL_NEBULA
        continue
      }

      const veilDensity = sampleCornerVeilDensity(clampedNx, clampedNy, aspect)
      if (veilDensity > threshold) levels[base + col] = LEVEL_VEIL
    }
  }
  return levels
}

function renderStaticBayerLayer(
  offscreen: HTMLCanvasElement,
  scene: StarfieldScene,
  levels: Uint8Array,
  inkColor: string,
  profile: InkProfile
): void {
  const paddedCols = scene.cols + OFFSCREEN_PAD * 2
  const paddedRows = scene.rows + OFFSCREEN_PAD * 2
  if (offscreen.width !== paddedCols || offscreen.height !== paddedRows) {
    offscreen.width = paddedCols
    offscreen.height = paddedRows
  }

  const octx = offscreen.getContext("2d")
  if (!octx) return

  octx.clearRect(0, 0, paddedCols, paddedRows)
  octx.fillStyle = inkColor

  const alphaByLevel = [
    0,
    profile.galaxyCoreAlpha,
    profile.galaxyAlpha,
    profile.nebulaCoreAlpha,
    profile.nebulaAlpha,
    profile.veilAlpha,
  ]
  // One pass per level keeps globalAlpha changes to five per repaint.
  for (let level = 1; level < alphaByLevel.length; level++) {
    octx.globalAlpha = alphaByLevel[level]!
    for (let i = 0; i < levels.length; i++) {
      if (levels[i] === level) octx.fillRect(i % paddedCols, (i / paddedCols) | 0, 1, 1)
    }
  }

  octx.globalAlpha = 1
}

/**
 * Animated pixel-art starfield backdrop for the Galaxia home (`/new`) page.
 *
 * Combines a Capy-inspired Bayer 8x8 ordered-dither corner fade with twinkling
 * pixel stars, open star clusters, a tilted 2-arm logarithmic pixel spiral
 * galaxy, two wispy nebulae, slow multi-layer cosmic drift / damped pointer
 * parallax, and occasional shooting stars.
 *
 * Uses `currentColor` (`text-foreground`) so light and dark themes automatically
 * match existing design tokens, freezes to a calm static frame under
 * `prefers-reduced-motion: reduce`, and pauses completely when `document.hidden`,
 * when scrolled out of view, and while any scroller on the page is scrolling.
 */
export function PixelStarfield({
  cell = 3,
  seed = DEFAULT_STARFIELD_SEED,
  className,
}: PixelStarfieldProps): React.JSX.Element {
  const canvasRef = React.useRef<HTMLCanvasElement>(null)

  React.useEffect(() => {
    const canvas = canvasRef.current
    const ctx = canvas?.getContext("2d")
    if (!canvas || !ctx || typeof window === "undefined") return

    const offscreen = document.createElement("canvas")
    let scene: StarfieldScene | null = null
    let levels: Uint8Array | null = null
    let inkColor = ""
    let isDark = false
    let profile: InkProfile = LIGHT_INK_PROFILE

    let rafId = 0
    let lastFrameWallMs = 0
    let elapsedSec = 0

    // Damped pointer parallax state in [-1, 1]
    let targetPx = 0
    let targetPy = 0
    let currentPx = 0
    let currentPy = 0

    const motionQuery = window.matchMedia?.("(prefers-reduced-motion: reduce)")
    let reducedMotion = Boolean(motionQuery?.matches)
    const finePointer = Boolean(window.matchMedia?.("(pointer: fine)").matches)

    const syncTheme = (): boolean => {
      const nextInk = getComputedStyle(canvas).color
      const nextDark =
        typeof document !== "undefined" &&
        document.documentElement.classList.contains("dark")
      if (nextInk === inkColor && nextDark === isDark) return false
      inkColor = nextInk
      isDark = nextDark
      profile = isDark ? DARK_INK_PROFILE : LIGHT_INK_PROFILE
      return true
    }

    const rebuildSceneAndStaticLayer = (): boolean => {
      const width = canvas.offsetWidth
      const height = canvas.offsetHeight
      const cols = Math.ceil(width / cell)
      const rows = Math.ceil(height / cell)
      if (cols <= 0 || rows <= 0) return false

      const themeChanged = syncTheme()
      const sizeChanged =
        !scene || scene.cols !== cols || scene.rows !== rows

      if (!sizeChanged && !themeChanged) return false

      if (sizeChanged) {
        canvas.width = cols
        canvas.height = rows
        scene = buildStarfieldScene(cols, rows, seed)
        levels = classifyStaticLayer(scene)
      }

      if (scene && levels) {
        renderStaticBayerLayer(offscreen, scene, levels, inkColor, profile)
      }
      return true
    }

    const drawFrame = (tSec: number, px: number, py: number) => {
      if (!scene) return
      const { cols, rows, stars } = scene

      ctx.clearRect(0, 0, cols, rows)

      // 1. Blit cached Bayer-dithered corner veil + spiral galaxy
      const layerShiftX = Math.round(px * 1.5)
      const layerShiftY = Math.round(py * 1.05)
      ctx.globalAlpha = 1
      ctx.drawImage(
        offscreen,
        OFFSCREEN_PAD - layerShiftX,
        OFFSCREEN_PAD - layerShiftY,
        cols,
        rows,
        0,
        0,
        cols,
        rows
      )

      // 2. Twinkling multi-layer pixel stars, clusters, galaxy knots & veil sparkles
      ctx.fillStyle = inkColor
      for (let i = 0; i < stars.length; i++) {
        const star = stars[i]!
        const { gx, gy, alpha, glint } = evaluateStar(
          star,
          tSec,
          cols,
          rows,
          px,
          py
        )
        drawPixelStar(
          ctx,
          gx,
          gy,
          star.kind,
          alpha * profile.starMaxAlpha,
          glint
        )
      }

      // 3. Occasional pixel-art shooting star with dithered tapering tail
      if (!reducedMotion) {
        const meteor = getActiveMeteor(tSec, cols, rows)
        if (meteor && meteor.intensity > 0.02) {
          const hx = Math.round(meteor.headX)
          const hy = Math.round(meteor.headY)
          const headAlpha = meteor.intensity * profile.meteorAlpha

          ctx.globalAlpha = headAlpha
          ctx.fillRect(hx, hy, 1, 1)

          // Crisp 3x3 glint around meteor head near peak intensity
          if (meteor.intensity > 0.5) {
            ctx.globalAlpha = headAlpha * 0.38
            ctx.fillRect(hx - 1, hy, 1, 1)
            ctx.fillRect(hx + 1, hy, 1, 1)
            ctx.fillRect(hx, hy - 1, 1, 1)
            ctx.fillRect(hx, hy + 1, 1, 1)
          }

          let lastTx = hx
          let lastTy = hy
          for (let step = 1; step <= meteor.tailLength; step++) {
            const tx = Math.round(meteor.headX - meteor.dirX * step)
            const ty = Math.round(meteor.headY - meteor.dirY * step)
            if (tx === lastTx && ty === lastTy) continue
            lastTx = tx
            lastTy = ty

            // Subtle pixel-dither breakup along the outer half of the trail
            const frac = step / meteor.tailLength
            if (frac > 0.55 && (step & 1) === 1) continue

            const tailAlpha =
              Math.pow(1 - frac, 1.9) * headAlpha * 0.78
            if (tailAlpha < 0.015) break
            ctx.globalAlpha = tailAlpha
            ctx.fillRect(tx, ty, 1, 1)
          }
        }
      }

      ctx.globalAlpha = 1
    }

    const stopLoop = () => {
      if (rafId !== 0) {
        cancelAnimationFrame(rafId)
        rafId = 0
      }
    }

    // Paused while scrolled out of view, and while the page scrolls (the
    // field holds still for that moment, so scrolling never competes with it).
    let onScreen = true
    let scrolling = false
    let scrollTimer = 0
    const canRun = () =>
      !reducedMotion &&
      onScreen &&
      !scrolling &&
      !(typeof document !== "undefined" && document.hidden)

    const tick = (nowMs: number) => {
      rafId = 0
      if (!canRun()) {
        lastFrameWallMs = 0
        return
      }

      if (lastFrameWallMs === 0) {
        lastFrameWallMs = nowMs
      }

      const deltaMs = nowMs - lastFrameWallMs
      if (deltaMs >= FRAME_INTERVAL_MS) {
        // Clamp delta so waking from sleep never causes a sudden leap
        const clampedDtSec = Math.min(0.12, deltaMs / 1000)
        elapsedSec += clampedDtSec
        lastFrameWallMs = nowMs

        // Smoothly damp pointer parallax
        currentPx += (targetPx - currentPx) * 0.07
        currentPy += (targetPy - currentPy) * 0.07

        drawFrame(elapsedSec, currentPx, currentPy)
      }

      rafId = requestAnimationFrame(tick)
    }

    const startOrRenderStatic = () => {
      stopLoop()
      if (reducedMotion) {
        currentPx = 0
        currentPy = 0
        drawFrame(0, 0, 0)
        return
      }
      lastFrameWallMs = 0
      if (!canRun()) return
      drawFrame(elapsedSec, currentPx, currentPy)
      rafId = requestAnimationFrame(tick)
    }

    /** Restarts the loop if it stopped and may run again; never draws twice. */
    const resume = () => {
      if (rafId === 0 && canRun()) {
        lastFrameWallMs = 0
        rafId = requestAnimationFrame(tick)
      }
    }

    rebuildSceneAndStaticLayer()
    startOrRenderStatic()

    const onResize = () => {
      if (rebuildSceneAndStaticLayer()) {
        drawFrame(
          reducedMotion ? 0 : elapsedSec,
          reducedMotion ? 0 : currentPx,
          reducedMotion ? 0 : currentPy
        )
      }
    }

    const resizeObserver =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(onResize)
        : undefined
    resizeObserver?.observe(canvas)

    let themeObserver: MutationObserver | undefined
    if (typeof document !== "undefined" && typeof MutationObserver !== "undefined") {
      themeObserver = new MutationObserver(() => {
        if (rebuildSceneAndStaticLayer()) {
          drawFrame(
            reducedMotion ? 0 : elapsedSec,
            reducedMotion ? 0 : currentPx,
            reducedMotion ? 0 : currentPy
          )
        }
      })
      themeObserver.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ["class", "data-color-theme", "style"],
      })
    }

    const onVisibilityChange = () => {
      if (document.hidden) {
        stopLoop()
        lastFrameWallMs = 0
      } else {
        resume()
      }
    }

    const intersectionObserver =
      typeof IntersectionObserver !== "undefined"
        ? new IntersectionObserver(([entry]) => {
            onScreen = Boolean(entry?.isIntersecting)
            if (onScreen) resume()
            else stopLoop()
          })
        : undefined
    intersectionObserver?.observe(canvas)

    const onScroll = () => {
      if (!scrolling) {
        scrolling = true
        stopLoop()
      }
      window.clearTimeout(scrollTimer)
      scrollTimer = window.setTimeout(() => {
        scrolling = false
        resume()
      }, SCROLL_IDLE_MS)
    }
    window.addEventListener("scroll", onScroll, { passive: true, capture: true })
    if (typeof document !== "undefined") {
      document.addEventListener("visibilitychange", onVisibilityChange)
    }

    const onMotionChange = (event: MediaQueryListEvent) => {
      reducedMotion = event.matches
      startOrRenderStatic()
    }
    motionQuery?.addEventListener?.("change", onMotionChange)

    const onPointerMove = (event: PointerEvent) => {
      if (reducedMotion) return
      const w = window.innerWidth || 1
      const h = window.innerHeight || 1
      targetPx = (event.clientX / w - 0.5) * 2
      targetPy = (event.clientY / h - 0.5) * 2
    }
    if (finePointer) {
      window.addEventListener("pointermove", onPointerMove, { passive: true })
    }

    return () => {
      stopLoop()
      window.clearTimeout(scrollTimer)
      window.removeEventListener("scroll", onScroll, { capture: true })
      intersectionObserver?.disconnect()
      resizeObserver?.disconnect()
      themeObserver?.disconnect()
      if (typeof document !== "undefined") {
        document.removeEventListener("visibilitychange", onVisibilityChange)
      }
      motionQuery?.removeEventListener?.("change", onMotionChange)
      if (finePointer) {
        window.removeEventListener("pointermove", onPointerMove)
      }
    }
  }, [cell, seed])

  return (
    <canvas
      ref={canvasRef}
      data-slot="pixel-starfield"
      aria-hidden="true"
      className={cn(
        "pointer-events-none absolute inset-0 size-full text-foreground [image-rendering:pixelated]",
        className
      )}
    />
  )
}
