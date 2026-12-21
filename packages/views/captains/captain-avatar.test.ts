import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CAPTAIN_BACKGROUNDS,
  CaptainAvatar,
  defaultCaptainAvatar,
  pixelFacePalette,
} from "./captain-avatar";
import { PIXEL_FACE_IDS, getPixelFace } from "./pixel-faces";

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
    expect(faces.size).toBeGreaterThanOrEqual(12);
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

  test("renders a pixel face as crisp merged rects centered in the tile", () => {
    const html = render({
      avatar: { kind: "pixel", value: "visor", background: "oklch(30% 0.004 286)" },
      name: "Atlas",
      size: 72,
    });
    expect(html).toContain("<svg");
    expect(html).toContain('shape-rendering="crispEdges"');
    // 72px tile → 6px cells → 48px art, offset 12px; visor row 0 ".######." is one 36px run.
    expect(html).toContain('<rect x="18" y="12" width="36" height="6"');
    const rects = html.match(/<rect /g) ?? [];
    // One rect per run, never one per cell.
    const cells = getPixelFace("visor")!.rows.join("").replace(/\./g, "").length;
    expect(rects.length).toBeLessThan(cells);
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

describe("pixelFacePalette", () => {
  test("light ink on dark tiles, dark ink on light tiles", () => {
    expect(pixelFacePalette("oklch(18% 0.003 286)").ink).toMatch(/^oklch\(96%/);
    expect(pixelFacePalette("oklch(96% 0.003 286)").ink).toMatch(/^oklch\(24%/);
  });

  test("accent borrows the tile hue", () => {
    expect(pixelFacePalette("oklch(56% 0.15 38)").accent).toMatch(/ 38\)$/);
    expect(pixelFacePalette("oklch(84% 0.045 150)").accent).toMatch(/ 150\)$/);
  });

  test("non-oklch backgrounds fall back to a translucent ink accent", () => {
    const p = pixelFacePalette("#0f172a");
    expect(p.accent).toBe(p.ink);
    expect(p.accentOpacity).toBeLessThan(1);
  });
});
