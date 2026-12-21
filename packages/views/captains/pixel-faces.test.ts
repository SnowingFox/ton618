import { describe, expect, test } from "bun:test";
import {
  PIXEL_BACKGROUNDS,
  PIXEL_FACE_GROUPS,
  PIXEL_FACE_IDS,
  PIXEL_FACES,
  PIXEL_GRID,
  getPixelFace,
  pixelBackground,
  pixelFaceRects,
} from "./pixel-faces";

describe("PIXEL_FACES", () => {
  test("groups the eight planets in orbital order, then eight other celestial objects", () => {
    expect(PIXEL_FACE_GROUPS.map(({ label, faces }) => [label, faces.map((f) => f.id)])).toEqual([
      ["Planets", ["mercury", "venus", "earth", "mars", "jupiter", "saturn", "uranus", "neptune"]],
      ["Other celestial objects", ["black-hole", "spiral-galaxy", "nebula", "sun", "moon", "comet", "pulsar", "supernova"]],
    ]);
    expect(PIXEL_FACE_IDS).toEqual(PIXEL_FACES.map((f) => f.id));
    expect(new Set(PIXEL_FACE_IDS).size).toBe(16);
    expect(new Set(PIXEL_FACES.map((f) => f.label)).size).toBe(16);
    expect(new Set(PIXEL_FACES.map((f) => f.rows.join(""))).size).toBe(16);
  });

  test("every sprite fits the 16px viewBox and uses all four palette entries", () => {
    expect(PIXEL_GRID).toBe(16);
    for (const face of PIXEL_FACES) {
      expect(face.rows).toHaveLength(PIXEL_GRID);
      for (const row of face.rows) {
        expect(row).toHaveLength(PIXEL_GRID);
        expect(row).toMatch(/^[.1-4]+$/);
      }
      expect(new Set(face.palette).size).toBe(4);
      for (const color of face.palette) expect(color).toMatch(/^#[0-9a-f]{6}$/i);
      expect(new Set(face.rects.map((r) => r.fill))).toEqual(new Set(face.palette));
    }
  });

  test("canonical IDs resolve directly and missing IDs leave the seed fallback available", () => {
    for (const face of PIXEL_FACES) expect(getPixelFace(face.id)).toBe(face);
    for (const id of ["nope", "", "constructor", undefined, null]) {
      expect(getPixelFace(id)).toBeUndefined();
    }
  });
});

describe("pixelBackground", () => {
  test("offers distinct dark swatches that render as picked", () => {
    expect(new Set(PIXEL_BACKGROUNDS.map((b) => b.id)).size).toBe(PIXEL_BACKGROUNDS.length);
    expect(new Set(PIXEL_BACKGROUNDS.map((b) => b.value)).size).toBe(PIXEL_BACKGROUNDS.length);
    for (const bg of PIXEL_BACKGROUNDS) {
      expect(pixelBackground(bg.value)).toBe(bg.value);
      const lightness = /oklch\((\d+)%/.exec(bg.value);
      expect(Number(lightness?.[1])).toBeLessThan(40);
    }
  });

  test("keeps the hue of old backgrounds against a dark sky", () => {
    expect(pixelBackground(undefined)).toBe(PIXEL_BACKGROUNDS[0].value);
    for (const color of ["oklch(96% 0.003 286)", "#fffacd"]) {
      expect(pixelBackground(color)).toContain(PIXEL_BACKGROUNDS[0].value);
      expect(pixelBackground(color)).toContain(color);
    }
  });
});

describe("pixelFaceRects", () => {
  test("merges adjacent cells of the same color and skips transparent runs", () => {
    expect(pixelFaceRects({
      rows: ["1122.1..", "........", "..4....."],
      palette: ["red", "gold", "green", "blue"],
    })).toEqual([
      { x: 0, y: 0, width: 2, fill: "red" },
      { x: 2, y: 0, width: 2, fill: "gold" },
      { x: 5, y: 0, width: 1, fill: "red" },
      { x: 2, y: 2, width: 1, fill: "blue" },
    ]);
  });

  test("the rectangles reproduce the drawings pixel for pixel", () => {
    for (const face of PIXEL_FACES) {
      const pixels = face.rows.map(() => Array(PIXEL_GRID).fill("."));
      for (const { x, y, width, fill } of face.rects) {
        pixels[y]!.fill(String(face.palette.indexOf(fill) + 1), x, x + width);
      }
      expect(face.rows).toEqual(pixels.map((row) => row.join("")));
    }
  });
});
