import { describe, expect, test } from "bun:test";
import {
  PIXEL_BACKGROUNDS,
  PIXEL_FACE_IDS,
  PIXEL_FACES,
  PIXEL_GRID,
  getPixelFace,
  pixelCellSize,
  pixelFaceRects,
} from "./pixel-faces";

describe("PIXEL_FACES", () => {
  test("has 16 faces", () => {
    expect(PIXEL_FACES).toHaveLength(16);
    expect(PIXEL_FACE_IDS).toEqual(PIXEL_FACES.map((f) => f.id));
  });

  test("every face is 8 rows of 8 cells using only . # o", () => {
    for (const face of PIXEL_FACES) {
      expect(face.rows).toHaveLength(PIXEL_GRID);
      for (const row of face.rows) {
        expect(row).toHaveLength(PIXEL_GRID);
        expect(row).toMatch(/^[.#o]{8}$/);
      }
    }
  });

  test("ids and labels are unique", () => {
    expect(new Set(PIXEL_FACES.map((f) => f.id)).size).toBe(PIXEL_FACES.length);
    expect(new Set(PIXEL_FACES.map((f) => f.label)).size).toBe(PIXEL_FACES.length);
  });

  test("every face has at least 10 ink pixels", () => {
    for (const face of PIXEL_FACES) {
      const ink = face.rows.join("").split("").filter((c) => c === "#").length;
      expect(ink).toBeGreaterThanOrEqual(10);
    }
  });

  test("no two faces are identical", () => {
    const art = PIXEL_FACES.map((f) => f.rows.join("\n"));
    expect(new Set(art).size).toBe(art.length);
  });

  test("getPixelFace looks up by id and misses cleanly", () => {
    expect(getPixelFace("visor")?.label).toBe("Visor");
    expect(getPixelFace("nope")).toBeUndefined();
    expect(getPixelFace(undefined)).toBeUndefined();
  });
});

describe("PIXEL_BACKGROUNDS", () => {
  test("ids and values are unique oklch colours", () => {
    expect(new Set(PIXEL_BACKGROUNDS.map((b) => b.id)).size).toBe(PIXEL_BACKGROUNDS.length);
    expect(new Set(PIXEL_BACKGROUNDS.map((b) => b.value)).size).toBe(PIXEL_BACKGROUNDS.length);
    for (const bg of PIXEL_BACKGROUNDS) expect(bg.value).toMatch(/^oklch\(/);
  });

  test("no blue hues (roughly 220–280)", () => {
    for (const bg of PIXEL_BACKGROUNDS) {
      const [, , c, h] = /oklch\(([\d.]+)%\s+([\d.]+)\s+([\d.]+)\)/.exec(bg.value)!;
      if (Number(c) > 0.01) {
        expect(Number(h) >= 220 && Number(h) <= 280).toBe(false);
      }
    }
  });
});

describe("pixelFaceRects", () => {
  test("merges horizontal runs per row and tone", () => {
    const rects = pixelFaceRects(["##oo.#..", "........"], 2, 3);
    expect(rects).toEqual([
      { x: 3, y: 3, width: 4, height: 2, tone: "ink" },
      { x: 7, y: 3, width: 4, height: 2, tone: "accent" },
      { x: 13, y: 3, width: 2, height: 2, tone: "ink" },
    ]);
  });

  test("covers exactly the filled cells of every face", () => {
    for (const face of PIXEL_FACES) {
      const filled = face.rows.join("").replace(/\./g, "").length;
      const area = pixelFaceRects(face.rows, 1).reduce((n, r) => n + r.width * r.height, 0);
      expect(area).toBe(filled);
    }
  });
});

describe("pixelCellSize", () => {
  test("integer cell covering ~75% of the tile, never below 1", () => {
    expect(pixelCellSize(8)).toBe(1);
    expect(pixelCellSize(14)).toBe(1);
    expect(pixelCellSize(16)).toBe(1);
    expect(pixelCellSize(18)).toBe(1);
    expect(pixelCellSize(28)).toBe(2);
    expect(pixelCellSize(36)).toBe(3);
    expect(pixelCellSize(72)).toBe(6);
  });
});
