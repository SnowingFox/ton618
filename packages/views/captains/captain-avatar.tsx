import * as React from "react";
import {
  Anchor,
  Atom,
  Bot,
  Brain,
  Bug,
  Compass,
  Cpu,
  Feather,
  Flame,
  Hammer,
  Leaf,
  Map as MapIcon,
  Mountain,
  Orbit,
  Radar,
  Rocket,
  Shield,
  Ship,
  Sparkles,
  Telescope,
  Terminal,
  Wrench,
  Zap,
  type LucideIcon,
} from "lucide-react";
import type { CaptainAvatar as CaptainAvatarValue } from "@ton618/core";
import { cn } from "@ton618/ui";
import {
  PIXEL_BACKGROUNDS,
  PIXEL_GRID,
  getPixelFace,
  pixelBackground,
  type PixelFace,
} from "./pixel-faces";

/* -------------------------------------------------------------------------- */
/* Presets                                                                     */
/* -------------------------------------------------------------------------- */

export interface CaptainPresetGlyph {
  id: string;
  label: string;
  icon: LucideIcon;
}

export const CAPTAIN_PRESET_GLYPHS: readonly CaptainPresetGlyph[] = [
  { id: "ship", label: "Ship", icon: Ship },
  { id: "anchor", label: "Anchor", icon: Anchor },
  { id: "compass", label: "Compass", icon: Compass },
  { id: "radar", label: "Radar", icon: Radar },
  { id: "telescope", label: "Telescope", icon: Telescope },
  { id: "rocket", label: "Rocket", icon: Rocket },
  { id: "bot", label: "Bot", icon: Bot },
  { id: "brain", label: "Brain", icon: Brain },
  { id: "orbit", label: "Orbit", icon: Orbit },
  { id: "atom", label: "Atom", icon: Atom },
  { id: "cpu", label: "Chip", icon: Cpu },
  { id: "terminal", label: "Terminal", icon: Terminal },
  { id: "wrench", label: "Wrench", icon: Wrench },
  { id: "hammer", label: "Hammer", icon: Hammer },
  { id: "bug", label: "Bug", icon: Bug },
  { id: "shield", label: "Shield", icon: Shield },
  { id: "map", label: "Map", icon: MapIcon },
  { id: "mountain", label: "Mountain", icon: Mountain },
  { id: "leaf", label: "Leaf", icon: Leaf },
  { id: "feather", label: "Feather", icon: Feather },
  { id: "flame", label: "Flame", icon: Flame },
  { id: "zap", label: "Bolt", icon: Zap },
  { id: "sparkles", label: "Sparkles", icon: Sparkles },
];

export const CAPTAIN_BACKGROUNDS = PIXEL_BACKGROUNDS;

function hashString(input: string): number {
  let h = 2166136261;
  for (let i = 0; i < input.length; i += 1) {
    h ^= input.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

/**
 * New drafts follow the name. Save the resulting seed so later renames keep
 * the same drawing. Existing captains without a saved avatar use their ID.
 */
export function defaultCaptainAvatar(seed: string): CaptainAvatarValue {
  const h = hashString(seed.trim().normalize("NFC") || "captain");
  const value = `celestial:${h.toString(16).padStart(8, "0")}`;
  // Midnight gives the full range of generated palettes a consistent contrast.
  const bg = PIXEL_BACKGROUNDS[0]!;
  return { kind: "pixel", value, background: bg.value };
}

/** Parse the lightness of an `oklch(L% …)` / hex color to choose glyph ink. */
export function isDarkBackground(color: string | undefined): boolean {
  if (!color) return true;
  const ok = /oklch\(\s*([\d.]+)(%?)/i.exec(color);
  if (ok) {
    const raw = Number(ok[1]);
    const l = ok[2] === "%" ? raw / 100 : raw;
    return l < 0.6;
  }
  const hex = /^#([0-9a-f]{6})$/i.exec(color.trim());
  if (hex) {
    const n = Number.parseInt(hex[1]!, 16);
    const r = (n >> 16) & 255;
    const g = (n >> 8) & 255;
    const b = n & 255;
    return 0.2126 * r + 0.7152 * g + 0.0722 * b < 140;
  }
  return true;
}

function PixelFaceSvg({ face, size }: { face: PixelFace; size: number }): React.JSX.Element {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox={`0 0 ${PIXEL_GRID} ${PIXEL_GRID}`}
      shapeRendering="crispEdges"
      className="absolute inset-0 size-full"
    >
      {face.rects.map((r) => (
        <rect
          key={`${r.x}-${r.y}`}
          x={r.x}
          y={r.y}
          width={r.width}
          height={1}
          fill={r.fill}
        />
      ))}
    </svg>
  );
}

/* -------------------------------------------------------------------------- */
/* Avatar                                                                      */
/* -------------------------------------------------------------------------- */

export interface CaptainAvatarProps {
  avatar?: CaptainAvatarValue | null;
  /** Accessible label (the bot's name). Also seeds the default avatar when `seed` is absent. */
  name: string;
  /** Stable seed for the default avatar; pass the bot id so renames keep the same face. */
  seed?: string;
  /** Pixel size of the square tile. */
  size?: number;
  className?: string;
}

/** Exact corner radius of a CaptainAvatar tile at `size` px (shared by AvatarEditor triggers). */
export function captainAvatarRadius(size: number): number {
  return Math.max(4, Math.round(size * 0.24));
}

export function CaptainAvatar({
  avatar,
  name,
  seed,
  size = 32,
  className,
}: CaptainAvatarProps): React.JSX.Element {
  const fallback = () => defaultCaptainAvatar(seed || name);
  const resolved = avatar?.value ? avatar : fallback();
  const background = resolved.kind === "pixel"
    ? pixelBackground(resolved.background)
    : resolved.background || "oklch(30% 0.004 286)";
  const dark = resolved.kind === "pixel" || isDarkBackground(background);
  const radius = captainAvatarRadius(size);

  let content: React.ReactNode;
  if (resolved.kind === "pixel") {
    const face = getPixelFace(resolved.value) ?? getPixelFace(fallback().value)!;
    content = <PixelFaceSvg face={face} size={size} />;
  } else if (
    resolved.kind === "image" &&
    /^(?:data:image\/(?:png|jpeg|webp|gif|avif);base64,|\/api\/attachments\/[\w-]+$)/i.test(resolved.value)
  ) {
    content = <img src={resolved.value} alt="" className="size-full object-cover" />;
  } else if (resolved.kind === "emoji") {
    content = (
      <span
        aria-hidden="true"
        className="leading-none select-none"
        style={{ fontSize: Math.round(size * 0.56) }}
      >
        {resolved.value}
      </span>
    );
  } else {
    const glyph =
      CAPTAIN_PRESET_GLYPHS.find((g) => g.id === resolved.value) ??
      CAPTAIN_PRESET_GLYPHS[0]!;
    const Icon = glyph.icon;
    content = (
      <Icon
        aria-hidden="true"
        strokeWidth={size >= 48 ? 1.6 : 1.9}
        style={{ width: Math.round(size * 0.5), height: Math.round(size * 0.5) }}
      />
    );
  }

  return (
    <span
      role="img"
      aria-label={name}
      data-slot="captain-avatar"
      className={cn(
        "relative inline-grid shrink-0 place-items-center overflow-hidden",
        dark ? "text-white/92" : "text-black/75",
        className,
      )}
      style={{ width: size, height: size, borderRadius: radius, background }}
    >
      {content}
    </span>
  );
}
