import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CAPTAIN_BACKGROUNDS,
  CaptainAvatar,
  defaultCaptainAvatar,
} from "./captain-avatar";
import { PIXEL_FACE_IDS, PIXEL_FACES, getPixelFace } from "./pixel-faces";

const render = (props: React.ComponentProps<typeof CaptainAvatar>) =>
  renderToStaticMarkup(React.createElement(CaptainAvatar, props));

describe("defaultCaptainAvatar", () => {
  test("is deterministic and returns a pixel face from the palette", () => {
    for (const seed of ["thr_01", "Atlas", "", "bot-9f2c"]) {
      const a = defaultCaptainAvatar(seed);
      expect(defaultCaptainAvatar(seed)).toEqual(a);
      expect(a.kind).toBe("pixel");
      expect(PIXEL_FACE_IDS).toContain(a.value);
      expect(CAPTAIN_BACKGROUNDS.map((b) => b.value)).toContain(a.background!);
    }
  });

  test("spreads seeds across faces", () => {
    const faces = new Set(
      Array.from({ length: 200 }, (_, i) => defaultCaptainAvatar(`bot-${i}`).value),
    );
    expect(faces).toEqual(new Set(PIXEL_FACE_IDS));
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

  test("saved robot IDs and aliases render the same art as their celestial replacements", () => {
    const legacy = {
      visor: "black-hole", "twin-lens": "spiral-galaxy", antenna: "saturn", cyclops: "jupiter",
      grille: "venus", monocle: "uranus", boxy: "mercury", crt: "neptune",
      headset: "earth", sleepy: "moon", grin: "sun", glitch: "nebula",
      mask: "mars", periscope: "comet", bolt: "pulsar", dial: "supernova",
      smile: "sun", cat: "moon", bot: "black-hole",
    };
    const markup = (value: string) => render({
      avatar: { kind: "pixel", value, background: "oklch(96% 0.003 286)" },
      name: "Atlas",
    });
    for (const [oldId, newId] of Object.entries(legacy)) {
      expect(getPixelFace(oldId)?.id).toBe(newId);
      expect(markup(oldId)).toBe(markup(newId));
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
