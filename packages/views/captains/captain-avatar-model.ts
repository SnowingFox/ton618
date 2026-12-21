import type { CaptainAvatar as CaptainAvatarValue } from "@ton618/core";
import { LEGACY_ROBOT_FACE_IDS, PIXEL_BACKGROUNDS, getPixelFace } from "./pixel-faces";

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

/** The fallback from before TON-337: a first-catalog drawing seeded by the captain. */
function firstCatalogAvatar(seed: string): CaptainAvatarValue {
  return { ...defaultCaptainAvatar(seed), value: `celestial:${seedHex(seed)}` };
}

/**
 * What a captain actually shows. A saved curated face, generated seed, image, emoji or
 * glyph stays as saved. A pre-celestial robot face such as "sleepy" becomes a body seeded
 * by this captain's own ID, so two captains that stored the same old value no longer look
 * alike (TON-337). Anything else unknown, and a missing avatar, keeps the first-catalog
 * fallback it always had. A saved background survives. This is display only: callers
 * must never save the result unless the user picks it.
 */
export function resolveCaptainAvatar(
  avatar: CaptainAvatarValue | null | undefined,
  seed: string,
): CaptainAvatarValue {
  if (!avatar?.value) return firstCatalogAvatar(seed);
  if (avatar.kind !== "pixel" || getPixelFace(avatar.value)) return avatar;
  const seeded = LEGACY_ROBOT_FACE_IDS.includes(avatar.value)
    ? defaultCaptainAvatar(seed)
    : firstCatalogAvatar(seed);
  return { ...seeded, background: avatar.background || seeded.background };
}

/** True when `value` is the seed "Match name" gives `name`, in either catalog version. */
export function isNameSeed(value: string, name: string): boolean {
  const hex = seedHex(name);
  return value === `celestial2:${hex}` || value === `celestial:${hex}`;
}

/** The sky a tile shows: its own background, or midnight when none was saved. */
export function shownSky(avatar: CaptainAvatarValue | null | undefined): string {
  return avatar?.background || PIXEL_BACKGROUNDS[0]!.value;
}

/**
 * A sky-only edit of a saved avatar: keep the stored body (a legacy id stays that id) and
 * swap the background. A missing avatar keeps the drawing it showed. Undefined when the
 * sky is already the one shown, so a click on the current swatch saves nothing.
 */
export function withSky(
  stored: CaptainAvatarValue | null | undefined,
  seed: string,
  color: string,
): CaptainAvatarValue | undefined {
  const shown = resolveCaptainAvatar(stored, seed);
  if (color === shownSky(shown)) return undefined;
  return { ...(stored?.value ? stored : shown), background: color };
}
