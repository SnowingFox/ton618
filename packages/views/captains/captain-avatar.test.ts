import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CAPTAIN_BACKGROUNDS,
  CaptainAvatar,
  defaultCaptainAvatar,
} from "./captain-avatar";
import { LEGACY_ROBOT_FACE_IDS, PIXEL_FACES, getPixelFace, pixelBackground } from "./pixel-faces";

const render = (props: React.ComponentProps<typeof CaptainAvatar>) =>
  renderToStaticMarkup(React.createElement(CaptainAvatar, props));

describe("defaultCaptainAvatar", () => {
  test("is deterministic and persists a compact seed without the name", () => {
    for (const seed of ["thr_01", "Atlas", "", "bot-9f2c"]) {
      const a = defaultCaptainAvatar(seed);
      expect(defaultCaptainAvatar(seed)).toEqual(a);
      expect(a.kind).toBe("pixel");
      expect(a.value).toMatch(/^celestial2:[a-f0-9]{8}$/);
      expect(getPixelFace(a.value)?.id).toBe(a.value);
      expect(CAPTAIN_BACKGROUNDS.map((b) => b.value)).toContain(a.background!);
    }
  });

  test("trims names, normalizes Unicode, and keeps the saved seed stable", () => {
    expect(defaultCaptainAvatar(" Atlas ").value).toBe("celestial2:734f216c");
    expect(defaultCaptainAvatar("星河").value).toBe("celestial2:87007327");
    expect(defaultCaptainAvatar("é")).toEqual(defaultCaptainAvatar("e\u0301"));
    expect(defaultCaptainAvatar("  ")).toEqual(defaultCaptainAvatar("captain"));
  });

  test("keeps the artwork for an already saved first-catalog seed stable", () => {
    const atlas = getPixelFace("celestial:734f216c")!;
    expect(atlas.label).toBe("Comet");
    expect(atlas.palette).toEqual(["#2857a9", "#5090ed", "#65e3f3", "#defeff"]);
    expect(atlas.rows).toEqual([
      "................",
      "................",
      "................",
      "................",
      "..........111...",
      "........111.....",
      ".......11..2222.",
      ".....11.33322...",
      "....2233333...1.",
      "...244233..111..",
      "..244442.11.....",
      "..2444421...24..",
      "...2442.........",
      "...322..........",
      "................",
      "................",
    ]);
  });

  test("keeps the artwork for a saved second-catalog seed stable", () => {
    const atlas = getPixelFace("celestial2:734f216c")!;
    expect(atlas.label).toBe("Planetary nebula");
    expect(atlas.palette).toEqual(["#5d4dbe", "#cd65be", "#ffa09d", "#ffebd5"]);
    expect(atlas.rows).toEqual([
      "................",
      ".......2........",
      "..............3.",
      "......3333......",
      ".....3333331....",
      "....33111133....",
      "...3311111122...",
      "...3311131122.3.",
      "...3311343122...",
      ".4.3311131122...",
      "...1221111221...",
      ".....222222.....",
      "......2222......",
      "................",
      "................",
      "................",
    ]);
  });

  test("recognizes only exact generated IDs", () => {
    for (const id of [
      "celestial:", "celestial:123", "celestial:abcd1234extra", "celestial:zzzzzzzz",
      "celestial2:", "celestial3:734f216c", "celestial2:734F216C", "celestial22:734f216c",
    ]) {
      expect(getPixelFace(id)).toBeUndefined();
    }
  });

  test("varies the drawing across names and reproduces it after cache eviction", () => {
    const id = defaultCaptainAvatar("Atlas").value;
    const atlas = getPixelFace(id)!;
    const shapes = new Set<string>();
    const kinds = new Set<string>();
    for (let i = 0; i < 300; i++) {
      const face = getPixelFace(defaultCaptainAvatar(`captain-${i}`).value)!;
      kinds.add(face.label);
      shapes.add(face.rows.join(""));
      expect(face.rows).toHaveLength(16);
      expect(face.rows.every((row) => /^\.[.1-4]{14}\.$/.test(row))).toBe(true);
      expect(face.rows[0] + face.rows[15]).toBe(".".repeat(32));
      expect(new Set(face.rects.map((r) => r.fill))).toEqual(new Set(face.palette));
    }
    expect(shapes.size).toBeGreaterThan(290);
    expect(kinds.size).toBeGreaterThan(24);
    expect(getPixelFace(id)).toEqual(atlas);
  });
});

describe("CaptainAvatar", () => {
  test("keeps the slot, role, label, and borderless surface (no inset hairline shadow)", () => {
    const html = render({ name: "Atlas", size: 32 });
    expect(html).toContain('data-slot="captain-avatar"');
    expect(html).toContain('role="img"');
    expect(html).toContain('aria-label="Atlas"');
    expect(html).not.toContain("shadow-[inset_0_0_0_0.5px");
  });

  test("all 16 sprites render crisp, full-color runs from chips to dialog previews", () => {
    expect(PIXEL_FACES).toHaveLength(16);
    for (const face of PIXEL_FACES) {
      for (const size of [16, 24, 28, 32, 40, 72, 80]) {
        const html = render({ avatar: { kind: "pixel", value: face.id }, name: face.label, size });
        expect(html).toContain(`width="${size}" height="${size}" viewBox="0 0 16 16"`);
        expect(html).toContain('shape-rendering="crispEdges"');
        expect(html.match(/<rect /g)).toHaveLength(face.rects.length);
        for (const color of face.palette) expect(html).toContain(`fill="${color}"`);
        expect(html).not.toContain("inset_0_0_0_0.5px");
      }
    }
  });

  test("saved robot IDs draw a body from the captain's seed and keep the saved sky", () => {
    const sky = "oklch(84% 0.04 320)";
    const markup = (value: string, seed: string) => render({
      avatar: { kind: "pixel", value, background: sky },
      name: "Atlas",
      seed,
    });
    const seeded = (seed: string) => render({
      avatar: { ...defaultCaptainAvatar(seed), background: sky },
      name: "Atlas",
      seed: "unused",
    });
    for (const oldId of LEGACY_ROBOT_FACE_IDS) {
      expect(getPixelFace(oldId)).toBeUndefined();
      expect(markup(oldId, "8ae5e3ba-ef25")).toBe(seeded("8ae5e3ba-ef25"));
      expect(markup(oldId, "8ae5e3ba-ef25")).toContain(pixelBackground(sky));
    }
  });

  test("the seed, not the label, picks the default face", () => {
    const seeded = render({ name: "Renamed", seed: "thr_abc", size: 32 });
    const sameSeed = render({ name: "Other name", seed: "thr_abc", size: 32 });
    const strip = (s: string) => s.replace(/aria-label="[^"]*"/, "");
    expect(strip(seeded)).toBe(strip(sameSeed));
    const viaName = render({ name: "thr_abc", size: 32 });
    expect(strip(viaName)).toBe(strip(seeded));
  });

  test("unknown pixel ids fall back to a real face instead of an empty tile", () => {
    const html = render({ avatar: { kind: "pixel", value: "gone", background: "" }, name: "X" });
    expect(html).toContain("<rect");
  });

  test("persisted generated art is independent of the current name and fallback seed", () => {
    const avatar = defaultCaptainAvatar("Atlas");
    for (const size of [16, 24, 40, 80]) {
      const first = render({ avatar, name: "Atlas", size });
      const renamed = render({ avatar, name: "Orbit", seed: "new-id", size });
      expect(renamed).toBe(first.replace('aria-label="Atlas"', 'aria-label="Orbit"'));
      expect(renamed).toContain('shape-rendering="crispEdges"');
    }
  });

  test("saved image values stay images without loading arbitrary external URLs", () => {
    const image = (value: string) => render({ avatar: { kind: "image", value }, name: "Atlas" });
    for (const src of ["/api/attachments/att-123", "data:image/png;base64,iVBORw0KGgo="]) {
      expect(image(src)).toContain(`src="${src}"`);
    }
    expect(image("https://example.org/tracker")).not.toContain("<img");
  });

  test("legacy preset avatars still render their Lucide icon", () => {
    const html = render({
      avatar: { kind: "preset", value: "rocket", background: "oklch(30% 0.004 286)" },
      name: "Atlas",
      size: 32,
    });
    expect(html).toContain("lucide-rocket");
    expect(html).not.toContain("crispEdges");
    expect(html).toContain("text-white/92");
  });

  test("legacy emoji avatars still render the emoji", () => {
    const html = render({
      avatar: { kind: "emoji", value: "🧭", background: "oklch(88% 0.035 80)" },
      name: "Atlas",
      size: 32,
    });
    expect(html).toContain("🧭");
    expect(html).toContain("font-size:18px");
    expect(html).toContain("text-black/75");
    expect(html).not.toContain("<svg");
  });

  test("legacy hex backgrounds still render", () => {
    const html = render({
      avatar: { kind: "emoji", value: "🚀", background: "#0f172a" },
      name: "Atlas",
    });
    expect(html).toContain("background:#0f172a");
    expect(html).toContain("text-white/92");
  });
});
