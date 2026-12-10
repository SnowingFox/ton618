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

export const CAPTAIN_EMOJIS: readonly string[] = [
  "🧭", "⚓️", "🚢", "🛰️", "🔭", "🚀", "🤖", "🧠",
  "🦉", "🐙", "🦊", "🐺", "🦁", "🐻", "🐼", "🐧",
  "🦦", "🦫", "🐢", "🦔", "🐝", "🦋", "🌵", "🍀",
  "🔥", "⚡️", "🌙", "⭐️", "🪐", "💎", "🛠️", "🧪",
  "📦", "🗺️", "🎯", "🧩", "🎲", "🪄", "🏴‍☠️", "👾",
];

/** Restrained, theme-safe tile backgrounds (graphite ramp + muted earth tones; no blue). */
export const CAPTAIN_BACKGROUNDS: readonly { id: string; label: string; value: string }[] = [
  { id: "graphite", label: "Graphite", value: "oklch(30% 0.004 286)" },
  { id: "ink", label: "Ink", value: "oklch(18% 0.003 286)" },
  { id: "stone", label: "Stone", value: "oklch(88% 0.004 286)" },
  { id: "paper", label: "Paper", value: "oklch(96% 0.003 286)" },
  { id: "sand", label: "Sand", value: "oklch(88% 0.035 80)" },
  { id: "clay", label: "Clay", value: "oklch(76% 0.07 45)" },
  { id: "rose", label: "Rose", value: "oklch(85% 0.045 10)" },
  { id: "lilac", label: "Lilac", value: "oklch(84% 0.04 320)" },
  { id: "sage", label: "Sage", value: "oklch(84% 0.045 150)" },
  { id: "olive", label: "Olive", value: "oklch(78% 0.06 115)" },
];

function hashString(input: string): number {
  let h = 2166136261;
  for (let i = 0; i < input.length; i += 1) {
    h ^= input.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

/** Deterministic default avatar for a captain name (used until the user picks one). */
export function defaultCaptainAvatar(seed: string): CaptainAvatarValue {
  const h = hashString(seed || "captain");
  const glyph = CAPTAIN_PRESET_GLYPHS[h % CAPTAIN_PRESET_GLYPHS.length]!;
  const bg = CAPTAIN_BACKGROUNDS[(h >>> 8) % CAPTAIN_BACKGROUNDS.length]!;
  return { kind: "preset", value: glyph.id, background: bg.value };
}

/** Parse the lightness of an `oklch(L% …)` / hex color to choose glyph ink. */
function isDarkBackground(color: string | undefined): boolean {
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

/* -------------------------------------------------------------------------- */
/* Avatar                                                                      */
/* -------------------------------------------------------------------------- */

export interface CaptainAvatarProps {
  avatar?: CaptainAvatarValue | null;
  name: string;
  /** Pixel size of the square tile. */
  size?: number;
  className?: string;
}

export function CaptainAvatar({
  avatar,
  name,
  size = 32,
  className,
}: CaptainAvatarProps): React.JSX.Element {
  const resolved = avatar?.value ? avatar : defaultCaptainAvatar(name);
  const background = resolved.background || "oklch(30% 0.004 286)";
  const dark = isDarkBackground(background);
  const radius = Math.max(4, Math.round(size * 0.24));

  let content: React.ReactNode;
  if (resolved.kind === "emoji") {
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
