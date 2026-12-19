import type * as React from "react";
import { useThemeStore } from "@galaxia/core";

const GRAIN_SVG_URI = `url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='200' height='200'%3E%3Cfilter id='n'%3E%3CfeTurbulence type='fractalNoise' baseFrequency='0.8' numOctaves='3' stitchTiles='stitch'/%3E%3C/filter%3E%3Crect width='100%25' height='100%25' filter='url(%23n)' opacity='0.5'/%3E%3C/svg%3E")`;

export function GrainOverlay(): React.JSX.Element | null {
  const bgEffect = useThemeStore((s) => s.bgEffect);
  if (bgEffect !== "grain") return null;

  return (
    <div
      aria-hidden="true"
      data-slot="grain-overlay"
      className="pointer-events-none absolute inset-0 z-0 opacity-[0.045] mix-blend-overlay dark:opacity-[0.06]"
      style={{
        backgroundImage: GRAIN_SVG_URI,
        backgroundRepeat: "repeat",
        backgroundSize: "180px 180px",
      }}
    />
  );
}
