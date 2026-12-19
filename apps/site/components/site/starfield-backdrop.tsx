"use client"

import { PixelStarfield } from "@galaxia/ui/components/widgets/pixel-starfield"

/**
 * The app's pixel starfield (nebula, twinkling stars, the odd meteor) as a
 * quiet backdrop. It inks with `currentColor`, so it follows the theme, and
 * fades out before the product window.
 */
export function StarfieldBackdrop() {
  return (
    <div
      aria-hidden
      className="pointer-events-none absolute inset-x-0 top-0 h-[760px] text-foreground opacity-70 [mask-image:linear-gradient(180deg,#000_0%,#000_45%,transparent_100%)] dark:opacity-90"
    >
      <PixelStarfield />
    </div>
  )
}
