import { describe, expect, test } from "bun:test";
import { CELESTIAL_ARCHETYPE_COUNT, generateCelestialSpriteV2 } from "./celestial-archetypes";
import { generateCelestialSprite } from "./celestial-generator";
import { ALL_CELESTIAL_PALETTES, CORONA_PALETTES, LENS_PALETTES } from "./celestial-palettes";
import { defaultCaptainAvatar } from "./captain-avatar-model";
import { getPixelFace } from "./pixel-faces";

const SAMPLE = 4000;
const faceFor = (seed: string) => getPixelFace(defaultCaptainAvatar(seed).value)!;

/** OKLab lightness of an sRGB hex color. */
function lightness(hex: string): number {
  const n = Number.parseInt(hex.slice(1), 16);
  const [r, g, b] = [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((v) => {
    const c = v / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  return 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s;
}

describe("generateCelestialSpriteV2", () => {
  test("is a pure function of the seed", () => {
    for (const seed of [0, 1, 2, 0x734f216c, 0xffffffff, 123456789]) {
      const first = generateCelestialSpriteV2(seed);
      generateCelestialSpriteV2(seed + 1);
      expect(generateCelestialSpriteV2(seed)).toEqual(first);
    }
  });

  test("leaves the first catalog's output untouched", () => {
    // Saved `celestial:` IDs keep rendering what they rendered before TON-337.
    const atlas = generateCelestialSprite(0x734f216c);
    expect(atlas.label).toBe("Comet");
    expect(atlas.rows[9]).toBe("...244233..111..");
  });

  test("every sprite keeps the 1-cell margin and shows all four tones", () => {
    for (let i = 0; i < SAMPLE; i++) {
      const face = faceFor(`captain-${i}`);
      expect(face.rows).toHaveLength(16);
      expect(face.rows.every((row) => /^\.[.1-4]{14}\.$/.test(row))).toBe(true);
      expect(face.rows[0] + face.rows[15]).toBe(".".repeat(32));
      expect(new Set(face.rows.join("").replace(/\./g, "")).size).toBe(4);
      // Never an empty speck or a solid square: enough body to read at 16px, enough sky around it.
      const filled = face.rows.join("").replace(/\./g, "").length;
      expect(filled).toBeGreaterThan(20);
      expect(filled).toBeLessThan(150);
    }
  });

  test("spreads seeds across many archetypes without one dominating", () => {
    const labels = new Map<string, number>();
    const shapes = new Set<string>();
    for (let i = 0; i < SAMPLE; i++) {
      const face = faceFor(`8ae5e3ba-${i}`);
      labels.set(face.label, (labels.get(face.label) ?? 0) + 1);
      shapes.add(face.rows.join(""));
    }
    expect(CELESTIAL_ARCHETYPE_COUNT).toBeGreaterThanOrEqual(20);
    expect(labels.size).toBeGreaterThanOrEqual(28);
    expect(Math.max(...labels.values()) / SAMPLE).toBeLessThan(0.09);
    expect(shapes.size).toBeGreaterThan(SAMPLE * 0.99);
    for (const label of [
      "Binary star", "Ringed ice giant", "Cratered moon", "Asteroid belt", "Planetary nebula",
      "Open cluster", "Globular cluster", "Protoplanetary disk", "Moon system", "Eclipse",
    ]) {
      expect(labels.get(label) ?? 0).toBeGreaterThan(SAMPLE * 0.01);
    }
  });

  test("neighbouring IDs rarely share both body and palette", () => {
    let same = 0;
    for (let i = 0; i < SAMPLE; i++) {
      const a = faceFor(`captain-${i}`);
      const b = faceFor(`captain-${i + 1}`);
      expect(a.rows.join("")).not.toBe(b.rows.join(""));
      if (a.label === b.label && a.palette.join() === b.palette.join()) same++;
    }
    expect(same / SAMPLE).toBeLessThan(0.02);
  });
});

describe("celestial palettes", () => {
  test("ramp from a visible shadow to a near-white highlight", () => {
    for (const palette of ALL_CELESTIAL_PALETTES) {
      expect(new Set(palette).size).toBe(4);
      const [l1, l2, l3, l4] = palette.map(lightness) as [number, number, number, number];
      expect(l2).toBeGreaterThan(l1);
      expect(l3).toBeGreaterThan(l2 + 0.08);
      expect(l4).toBeGreaterThan(l3 + 0.08);
      // Sky swatches sit at L≈0.23–0.32; tone 2 must clear them, tone 4 must pop.
      expect(l2).toBeGreaterThan(0.54);
      expect(l4).toBeGreaterThan(0.9);
      const voids = LENS_PALETTES.includes(palette) || CORONA_PALETTES.includes(palette);
      expect(l1).toBeGreaterThan(voids ? 0 : 0.4);
      if (voids) expect(l1).toBeLessThan(0.22);
    }
  });
});
