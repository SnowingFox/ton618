"use client"

import { BayerDitherCanvas } from "@galaxia/ui/components/widgets/bayer-dither"

/**
 * The app's pixel dither, used as a quiet texture behind product shots.
 * Dense at the top, fading out toward the window.
 */
export function DitherField({ className }: { className?: string }) {
  return (
    <div aria-hidden className={className}>
      <BayerDitherCanvas
        from={0.9}
        to={0}
        start={0}
        slant={0.35}
        cell={3}
        className="inset-0 size-full [mask-image:linear-gradient(180deg,#000,transparent_70%)]"
      />
    </div>
  )
}
