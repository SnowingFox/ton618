/**
 * Hand-authored 8×8 pixel faces for Bot avatars.
 *
 * Each face is eight rows of eight cells:
 *   `.` transparent (the tile background shows through)
 *   `#` ink
 *   `o` accent (a tinted variant of the ink)
 *
 * Faces are original robot / abstract heads (no animals, no mascots). They are drawn so
 * the silhouette alone tells them apart at 16px and the details hold up at 72px.
 */

export type PixelCell = "." | "#" | "o";

export interface PixelFace {
  id: string;
  label: string;
  rows: readonly string[];
}

export const PIXEL_GRID = 8;

export const PIXEL_FACES: readonly PixelFace[] = [
  {
    id: "visor",
    label: "Visor",
    rows: [
      ".######.",
      "########",
      "#oooooo#",
      "#oooooo#",
      "########",
      "###..###",
      "########",
      ".######.",
    ],
  },
  {
    id: "twin-lens",
    label: "Twin lens",
    rows: [
      ".######.",
      "########",
      "ooo##ooo",
      "o.o##o.o",
      "ooo##ooo",
      "########",
      "##....##",
      ".######.",
    ],
  },
  {
    id: "antenna",
    label: "Antenna",
    rows: [
      "...oo...",
      "...##...",
      ".######.",
      "##.##.##",
      "########",
      "##....##",
      "########",
      ".######.",
    ],
  },
  {
    id: "cyclops",
    label: "Cyclops",
    rows: [
      ".######.",
      "##....##",
      "#..oo..#",
      "#..oo..#",
      "##....##",
      "########",
      "###..###",
      ".######.",
    ],
  },
  {
    id: "grille",
    label: "Grille",
    rows: [
      ".######.",
      "########",
      "##o##o##",
      "########",
      "#......#",
      "########",
      "#......#",
      ".######.",
    ],
  },
  {
    id: "monocle",
    label: "Monocle",
    rows: [
      ".######.",
      "########",
      "#..#ooo#",
      "#..#o.o#",
      "####ooo#",
      "########",
      "##...###",
      ".######.",
    ],
  },
  {
    id: "boxy",
    label: "Boxy",
    rows: [
      "########",
      "#......#",
      "#.o..o.#",
      "#.o..o.#",
      "#......#",
      "#.####.#",
      "#......#",
      "########",
    ],
  },
  {
    id: "crt",
    label: "CRT",
    rows: [
      "########",
      "#oooooo#",
      "#o#oo#o#",
      "#oooooo#",
      "#oo##oo#",
      "#oooooo#",
      "########",
      ".#....#.",
    ],
  },
  {
    id: "headset",
    label: "Headset",
    rows: [
      "..####..",
      ".#....#.",
      "o######o",
      "o#.##.#o",
      "o######o",
      "o##..##o",
      ".######.",
      "..####..",
    ],
  },
  {
    id: "sleepy",
    label: "Sleepy",
    rows: [
      "....oooo",
      "......o.",
      ".....o..",
      "....oooo",
      "#######.",
      "#..#..#.",
      "#######.",
      ".#####..",
    ],
  },
  {
    id: "grin",
    label: "Grin",
    rows: [
      ".######.",
      "########",
      "##.##.##",
      "##.##.##",
      "########",
      "#o####o#",
      "##oooo##",
      ".######.",
    ],
  },
  {
    id: "glitch",
    label: "Glitch",
    rows: [
      ".#####..",
      "#######o",
      "#..#..#.",
      "#######.",
      ".#######",
      "o##..###",
      ".#######",
      "..#####.",
    ],
  },
  {
    id: "mask",
    label: "Mask",
    rows: [
      ".oooooo.",
      "oooooooo",
      "########",
      "#..##..#",
      "########",
      ".oooooo.",
      "..oooo..",
      "...oo...",
    ],
  },
  {
    id: "periscope",
    label: "Periscope",
    rows: [
      "..ooooo.",
      "..#..oo.",
      ".....oo.",
      ".######.",
      "##.##.##",
      "########",
      "##....##",
      ".######.",
    ],
  },
  {
    id: "bolt",
    label: "Bolt",
    rows: [
      "..####..",
      ".#o##o#.",
      "########",
      "#..##..#",
      "########",
      "##oooo##",
      ".######.",
      "..####..",
    ],
  },
  {
    id: "dial",
    label: "Dial",
    rows: [
      "..####..",
      ".#....#.",
      "#.o..o.#",
      "#......#",
      "#..##..#",
      "#......#",
      ".#....#.",
      "..####..",
    ],
  },
];

export const PIXEL_FACE_IDS: readonly string[] = PIXEL_FACES.map((f) => f.id);

const FACE_BY_ID = new Map(PIXEL_FACES.map((f) => [f.id, f] as const));

export function getPixelFace(id: string | undefined | null): PixelFace | undefined {
  return id ? FACE_BY_ID.get(id) : undefined;
}

/**
 * Tile backgrounds. The first ten are the restrained graphite ramp and muted earth tones
 * the presets always used; the rest are saturated-but-tasteful tones that hold up in both
 * themes. No blue.
 */
export const PIXEL_BACKGROUNDS: readonly { id: string; label: string; value: string }[] = [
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
  { id: "ember", label: "Ember", value: "oklch(56% 0.15 38)" },
  { id: "mustard", label: "Mustard", value: "oklch(82% 0.12 92)" },
  { id: "moss", label: "Moss", value: "oklch(50% 0.09 150)" },
  { id: "lagoon", label: "Lagoon", value: "oklch(54% 0.08 200)" },
  { id: "plum", label: "Plum", value: "oklch(44% 0.1 340)" },
  { id: "coral", label: "Coral", value: "oklch(74% 0.11 25)" },
];

export interface PixelRect {
  x: number;
  y: number;
  width: number;
  height: number;
  tone: "ink" | "accent";
}

/**
 * Turn a face into rects: one rect per horizontal run of the same tone in a row, scaled
 * by an integer `cell` size and shifted by `offset` so the art sits centered in the tile.
 */
export function pixelFaceRects(
  rows: readonly string[],
  cell: number,
  offset = 0,
): PixelRect[] {
  const rects: PixelRect[] = [];
  rows.forEach((row, y) => {
    let x = 0;
    while (x < row.length) {
      const ch = row[x];
      if (ch !== "#" && ch !== "o") {
        x += 1;
        continue;
      }
      let end = x + 1;
      while (end < row.length && row[end] === ch) end += 1;
      rects.push({
        x: offset + x * cell,
        y: offset + y * cell,
        width: (end - x) * cell,
        height: cell,
        tone: ch === "#" ? "ink" : "accent",
      });
      x = end;
    }
  });
  return rects;
}

/** Integer cell size so the 8×8 art covers about 75% of a `size`px tile. */
export function pixelCellSize(size: number): number {
  return Math.max(1, Math.floor((size * 0.75) / PIXEL_GRID));
}
