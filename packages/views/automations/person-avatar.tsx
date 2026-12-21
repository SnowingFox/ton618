import * as React from "react";
import { UserRound } from "lucide-react";
import { cn } from "@ton618/ui";

/** Soft, low-chroma tints for generated faces (readable in light and dark, never saturated). */
const FACE_TINTS: readonly { bg: string; ink: string }[] = [
  { bg: "oklch(90% 0.035 60)", ink: "oklch(45% 0.05 50)" },
  { bg: "oklch(90% 0.03 240)", ink: "oklch(44% 0.05 250)" },
  { bg: "oklch(91% 0.035 150)", ink: "oklch(44% 0.05 150)" },
  { bg: "oklch(90% 0.03 330)", ink: "oklch(45% 0.05 340)" },
  { bg: "oklch(90% 0.03 290)", ink: "oklch(44% 0.05 290)" },
  { bg: "oklch(92% 0.04 90)", ink: "oklch(46% 0.05 80)" },
  { bg: "oklch(91% 0.03 200)", ink: "oklch(43% 0.04 210)" },
  { bg: "oklch(90% 0.02 20)", ink: "oklch(45% 0.04 25)" },
];

function hash(seed: string): number {
  let h = 2166136261;
  for (let i = 0; i < seed.length; i++) {
    h ^= seed.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

/** The generated tint for a person (stable per seed). */
export function personFaceTint(seed: string): { bg: string; ink: string } {
  return FACE_TINTS[hash(seed) % FACE_TINTS.length]!;
}

/**
 * A person's picture (their GitHub / Google account avatar). Without one: a neutral generated
 * face when a `seed` (their id) is given (soft tint + silhouette, never a letter tile), else the
 * plain person glyph.
 */
export function PersonAvatar({
  url,
  size = 16,
  seed,
  className,
}: {
  url?: string;
  size?: number;
  /** A stable id (user id) for the generated fallback face. */
  seed?: string;
  className?: string;
}) {
  const [failedUrl, setFailedUrl] = React.useState<string | null>(null);
  if (url && failedUrl !== url) {
    return (
      <img
        src={url}
        alt=""
        width={size}
        height={size}
        referrerPolicy="no-referrer"
        onError={() => setFailedUrl(url)}
        className={cn("shrink-0 rounded-full object-cover", className)}
        style={{ width: size, height: size }}
      />
    );
  }
  if (seed) {
    const tint = personFaceTint(seed);
    return (
      <span
        aria-hidden="true"
        data-slot="person-face"
        className={cn("inline-flex shrink-0 items-center justify-center overflow-hidden rounded-full", className)}
        style={{ width: size, height: size, background: tint.bg }}
      >
        <svg viewBox="0 0 32 32" width={size} height={size} className="size-full" fill={tint.ink} fillOpacity={0.72}>
          <circle cx="16" cy="13" r="5.6" />
          <path d="M5.5 31c1.2-6.4 5.4-9.6 10.5-9.6S25.3 24.6 26.5 31z" />
        </svg>
      </span>
    );
  }
  return (
    <span
      aria-hidden="true"
      className={cn("inline-flex shrink-0 items-center justify-center rounded-full bg-secondary text-muted-foreground-2", className)}
      style={{ width: size, height: size }}
    >
      <UserRound style={{ width: Math.round(size * 0.68), height: Math.round(size * 0.68) }} strokeWidth={1.75} />
    </span>
  );
}
