import type { CaptainAvatar as CaptainAvatarValue } from "@ton618/core";
import { PIXEL_BACKGROUNDS, getPixelFace } from "./pixel-faces";

function hashString(input: string): number {
  let h = 2166136261;
  for (let i = 0; i < input.length; i += 1) {
    h ^= input.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

function seedHex(seed: string): string {
  return hashString(seed.trim().normalize("NFC") || "captain").toString(16).padStart(8, "0");
}

/**
 * New drafts follow the name. Save the resulting seed so later renames keep
 * the same drawing. Existing captains without a saved avatar use their ID.
 * Fresh seeds use the wider second catalog; saved `celestial:` seeds keep the first.
 */
export function defaultCaptainAvatar(seed: string): CaptainAvatarValue {
  const value = `celestial2:${seedHex(seed)}`;
  // Midnight gives the full range of generated palettes a consistent contrast.
  const bg = PIXEL_BACKGROUNDS[0]!;
  return { kind: "pixel", value, background: bg.value };
}

/**
 * What a captain actually shows. A saved curated face, generated seed, image, emoji or
 * glyph stays as saved. A missing avatar, or a pixel value the catalog no longer knows
 * (the pre-celestial robot faces such as "sleepy"), becomes a body seeded by this
 * captain's own ID, so two captains that stored the same old value no longer look alike
 * (TON-337). A saved background survives. Nothing is written back.
 */
export function resolveCaptainAvatar(
  avatar: CaptainAvatarValue | null | undefined,
  seed: string,
): CaptainAvatarValue {
  if (!avatar?.value) return defaultCaptainAvatar(seed);
  if (avatar.kind !== "pixel" || getPixelFace(avatar.value)) return avatar;
  const seeded = defaultCaptainAvatar(seed);
  return { ...seeded, background: avatar.background || seeded.background };
}

/** True when `value` is the seed "Match name" gives `name`, in either catalog version. */
export function isNameSeed(value: string, name: string): boolean {
  const hex = seedHex(name);
  return value === `celestial2:${hex}` || value === `celestial:${hex}`;
}
