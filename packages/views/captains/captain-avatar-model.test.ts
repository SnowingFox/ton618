import { describe, expect, test } from "bun:test";
import type { CaptainAvatar } from "@ton618/core";
import { defaultCaptainAvatar, isNameSeed, resolveCaptainAvatar, withSky } from "./captain-avatar-model";
import { LEGACY_ROBOT_FACE_IDS, PIXEL_BACKGROUNDS, PIXEL_FACES, getPixelFace } from "./pixel-faces";

const TON618 = "8ae5e3ba-ef25-4fc3-857b-3402ff03a6bd";
const ARCH = "c9ea1cd5-c32e-4514-a75a-0eb3dcf295fc";

describe("resolveCaptainAvatar", () => {
  test("two captains that stored the same legacy face get different bodies", () => {
    const ton618 = resolveCaptainAvatar({ kind: "pixel", value: "sleepy", background: "oklch(18% 0.003 286)" }, TON618);
    const arch = resolveCaptainAvatar({ kind: "pixel", value: "sleepy", background: "oklch(84% 0.04 320)" }, ARCH);
    expect(ton618.value).toMatch(/^celestial2:[0-9a-f]{8}$/);
    expect(arch.value).toMatch(/^celestial2:[0-9a-f]{8}$/);
    expect(ton618.value).not.toBe(arch.value);
    expect(getPixelFace(ton618.value)!.rows).not.toEqual(getPixelFace(arch.value)!.rows);
  });

  test("is deterministic per captain and keeps the saved background", () => {
    for (const legacy of LEGACY_ROBOT_FACE_IDS) {
      const saved: CaptainAvatar = { kind: "pixel", value: legacy, background: "oklch(84% 0.04 320)" };
      const once = resolveCaptainAvatar(saved, TON618);
      expect(resolveCaptainAvatar({ ...saved }, TON618)).toEqual(once);
      expect(once).toEqual({ ...defaultCaptainAvatar(TON618), background: saved.background });
    }
    const noSky = resolveCaptainAvatar({ kind: "pixel", value: "visor" }, ARCH);
    expect(noSky.background).toBe(PIXEL_BACKGROUNDS[0].value);
  });

  test("every legacy value gives the same captain the same body", () => {
    // The body follows the captain, not the old robot, so a re-save never changes it.
    const bodies = new Set(LEGACY_ROBOT_FACE_IDS.map((value) => resolveCaptainAvatar({ kind: "pixel", value }, ARCH).value));
    expect(bodies.size).toBe(1);
  });

  test("many captains on the same legacy value rarely repeat a body", () => {
    const seen = new Set<string>();
    for (let i = 0; i < 500; i++) {
      const avatar = resolveCaptainAvatar({ kind: "pixel", value: "sleepy" }, `thr_${i.toString(36)}`);
      seen.add(getPixelFace(avatar.value)!.rows.join(""));
    }
    expect(seen.size).toBeGreaterThan(495);
  });

  test("explicit picks of the 16 curated bodies stay exactly as saved", () => {
    expect(PIXEL_FACES).toHaveLength(16);
    for (const face of PIXEL_FACES) {
      const saved: CaptainAvatar = { kind: "pixel", value: face.id, background: "oklch(32% 0.092 298)" };
      expect(resolveCaptainAvatar(saved, TON618)).toBe(saved);
      expect(resolveCaptainAvatar(saved, ARCH)).toBe(saved);
    }
  });

  test("saved seeds of either catalog version stay exactly as saved", () => {
    for (const value of ["celestial:734f216c", "celestial2:734f216c", "celestial:00000000"]) {
      const saved: CaptainAvatar = { kind: "pixel", value, background: PIXEL_BACKGROUNDS[3].value };
      expect(resolveCaptainAvatar(saved, TON618)).toBe(saved);
    }
  });

  test("images, emoji and glyph presets are never replaced", () => {
    for (const saved of [
      { kind: "image", value: "/api/attachments/att-1" },
      { kind: "emoji", value: "🧭", background: "#0f172a" },
      { kind: "preset", value: "rocket", background: "oklch(30% 0.004 286)" },
      { kind: "preset", value: "sleepy" },
    ] satisfies CaptainAvatar[]) {
      expect(resolveCaptainAvatar(saved, TON618)).toBe(saved);
    }
  });

  test("no saved avatar and unknown non-robot values keep the pre-TON-337 fallback", () => {
    // Main drew these with the first catalog, seeded by the captain; that must not change.
    const v1 = (seed: string) => defaultCaptainAvatar(seed).value.replace("celestial2:", "celestial:");
    expect(resolveCaptainAvatar(undefined, TON618).value).toBe(v1(TON618));
    expect(resolveCaptainAvatar(null, ARCH).value).toBe(v1(ARCH));
    expect(resolveCaptainAvatar({ kind: "pixel", value: "" }, ARCH).value).toBe(v1(ARCH));
    const unlisted = resolveCaptainAvatar({ kind: "pixel", value: "unlisted-id", background: "#0f172a" }, ARCH);
    expect(unlisted).toEqual({ kind: "pixel", value: v1(ARCH), background: "#0f172a" });
  });
});

describe("isNameSeed", () => {
  test("recognizes the name's seed in both catalog versions only", () => {
    const v2 = defaultCaptainAvatar("Atlas").value;
    expect(isNameSeed(v2, "Atlas")).toBe(true);
    expect(isNameSeed(v2.replace("celestial2:", "celestial:"), " Atlas ")).toBe(true);
    expect(isNameSeed(v2, "Orbit")).toBe(false);
    expect(isNameSeed("moon", "Atlas")).toBe(false);
  });
});

describe("withSky (Settings header sky picks, TON-337 review v2 M1)", () => {
  const PLUM = "oklch(32% 0.081 337)";
  const IRIS = "oklch(32% 0.092 298)";
  for (const value of ["sleepy", "unlisted-id", "saturn", "celestial:734f216c", "celestial2:734f216c"]) {
    test(`${value}: the current sky is a no-op, a new sky keeps the stored body`, () => {
      const stored: CaptainAvatar = { kind: "pixel", value, background: PLUM };
      expect(withSky(stored, TON618, PLUM)).toBeUndefined();
      expect(withSky(stored, TON618, IRIS)).toEqual({ kind: "pixel", value, background: IRIS });
    });
  }

  test("an avatar saved without a sky treats midnight as the current one", () => {
    const stored: CaptainAvatar = { kind: "pixel", value: "sleepy" };
    expect(withSky(stored, TON618, PIXEL_BACKGROUNDS[0].value)).toBeUndefined();
    expect(withSky(stored, TON618, IRIS)).toEqual({ kind: "pixel", value: "sleepy", background: IRIS });
  });

  test("no saved avatar pins the drawing it showed", () => {
    const shown = resolveCaptainAvatar(undefined, ARCH);
    expect(withSky(undefined, ARCH, IRIS)).toEqual({ ...shown, background: IRIS });
  });
});
