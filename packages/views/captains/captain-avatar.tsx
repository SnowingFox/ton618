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
  PIXEL_FACES,
  PIXEL_GRID,
  getPixelFace,
  pixelCellSize,
  pixelFaceRects,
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

/**
 * Tile backgrounds: the restrained graphite ramp and muted earth tones the presets always
 * used, plus a few saturated-but-tasteful tones that hold up in both themes. No blue.
 */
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
 * Deterministic default avatar for a Bot (used until the user picks one). Seed it with the
 * bot id so renaming a bot does not change its face; the name works as a fallback.
 */
export function defaultCaptainAvatar(seed: string): CaptainAvatarValue {
  const h = hashString(seed || "captain");
  const face = PIXEL_FACES[h % PIXEL_FACES.length]!;
  const bg = PIXEL_BACKGROUNDS[(h >>> 8) % PIXEL_BACKGROUNDS.length]!;
  return { kind: "pixel", value: face.id, background: bg.value };
}

function parseOklch(color: string): { l: number; c: number; h: number } | null {
  const m = /oklch\(\s*([\d.]+)(%?)\s+([\d.]+)\s+([\d.]+)/i.exec(color);
  if (!m) return null;
  const raw = Number(m[1]);
  return { l: m[2] === "%" ? raw / 100 : raw, c: Number(m[3]), h: Number(m[4]) };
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

const round3 = (n: number) => Math.round(n * 1000) / 1000;

/**
 * Ink and accent colours for a pixel face on `background`. Ink is near-white on dark tiles
 * and near-black on light ones; the accent sits between ink and tile and borrows the tile's
 * hue with a little more chroma, so a neutral tile gets a grey accent and a tinted tile a
 * deeper (or lighter) tone of its own colour. Non-oklch colours fall back to the ink at
 * reduced opacity.
 */
export function pixelFacePalette(background: string | undefined): {
  ink: string;
  accent: string;
  accentOpacity: number;
} {
  const dark = isDarkBackground(background);
  const ok = background ? parseOklch(background) : null;
  if (!ok) {
    const ink = dark ? "oklch(97% 0 0)" : "oklch(22% 0 0)";
    return { ink, accent: ink, accentOpacity: 0.55 };
  }
  const { c, h } = ok;
  if (dark) {
    return {
      ink: `oklch(96% ${round3(Math.min(c * 0.25, 0.02))} ${h})`,
      accent: `oklch(78% ${round3(Math.min(c * 1.1 + 0.01, 0.13))} ${h})`,
      accentOpacity: 1,
    };
  }
  return {
    ink: `oklch(24% ${round3(Math.min(c * 0.5, 0.04))} ${h})`,
    accent: `oklch(50% ${round3(Math.min(c * 1.8 + 0.01, 0.16))} ${h})`,
    accentOpacity: 1,
  };
}

function PixelFaceSvg({
  rows,
  size,
  background,
}: {
  rows: readonly string[];
  size: number;
  background: string;
}): React.JSX.Element {
  const cell = pixelCellSize(size);
  const offset = Math.floor((size - cell * PIXEL_GRID) / 2);
  const { ink, accent, accentOpacity } = pixelFacePalette(background);
  const rects = pixelFaceRects(rows, cell, offset);
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox={`0 0 ${size} ${size}`}
      shapeRendering="crispEdges"
      className="absolute inset-0 size-full"
    >
      {rects.map((r) => (
        <rect
          key={`${r.x}-${r.y}`}
          x={r.x}
          y={r.y}
          width={r.width}
          height={r.height}
          fill={r.tone === "ink" ? ink : accent}
          fillOpacity={r.tone === "accent" && accentOpacity < 1 ? accentOpacity : undefined}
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
  const background = resolved.background || "oklch(30% 0.004 286)";
  const dark = isDarkBackground(background);
  const radius = captainAvatarRadius(size);

  let content: React.ReactNode;
  if (resolved.kind === "pixel") {
    const face = getPixelFace(resolved.value) ?? getPixelFace(fallback().value)!;
    content = <PixelFaceSvg rows={face.rows} size={size} background={background} />;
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
        "relative inline-grid shrink-0 place-items-center overflow-hidden shadow-[inset_0_0_0_0.5px_oklch(0%_0_0/0.12)]",
        dark ? "text-white/92" : "text-black/75",
        className,
      )}
      style={{ width: size, height: size, borderRadius: radius, background }}
    >
      {content}
    </span>
  );
}
