import { generateCelestialSpriteV2 } from "./celestial-archetypes";
import { generateCelestialSprite } from "./celestial-generator";

/**
 * Original 16×16 sprites. The margin is part of each drawing, leaving extra
 * room for rings, flares and tails. Dots reveal the sky, 1–4 index the palette.
 */
export const PIXEL_GRID = 16;

interface Sprite {
  id: string;
  label: string;
  palette: readonly [string, string, string, string];
  rows: readonly string[];
}

const planets = [
  {
    id: "mercury",
    label: "Mercury",
    palette: ["#59637f", "#8995ac", "#becbda", "#edf2f5"],
    rows: [
      "................",
      "................",
      "......4443......",
      "....44333332....",
      "...4333322332...",
      "...4323323332...",
      "..432223333222..",
      "..433333322212..",
      "..333332211112..",
      "..332233221211..",
      "...3211322211...",
      "...2322221111...",
      "....22211111....",
      "......1111......",
      "................",
      "................",
    ],
  },
  {
    id: "venus",
    label: "Venus",
    palette: ["#bd623e", "#ed9850", "#ffcd7b", "#fff1bc"],
    rows: [
      "................",
      "................",
      "......4443......",
      "....44333332....",
      "...4333222332...",
      "...3322444333...",
      "..432443333222..",
      "..444333222211..",
      "..333322233321..",
      "..322233332211..",
      "...3333322112...",
      "...2222111221...",
      "....11122211....",
      "......1111......",
      "................",
      "................",
    ],
  },
  {
    id: "earth",
    label: "Earth",
    palette: ["#204bb4", "#368bee", "#67e49a", "#e3faff"],
    rows: [
      "................",
      "................",
      "......4444......",
      "....23344222....",
      "...3333222332...",
      "...3433223333...",
      "..333322233321..",
      "..233222333331..",
      "..442322233111..",
      "..122333223441..",
      "...1233322111...",
      "...1123211111...",
      "....11311111....",
      "......4444......",
      "................",
      "................",
    ],
  },
  {
    id: "mars",
    label: "Mars",
    palette: ["#973d42", "#d2583d", "#f48a5a", "#ffdec1"],
    rows: [
      "................",
      "................",
      "......4444......",
      "....34444332....",
      "...3333333322...",
      "...3433223332...",
      "..333322223322..",
      "..333332222211..",
      "..322333221111..",
      "..222222111121..",
      "...2211122221...",
      "...2222222111...",
      "....22211111....",
      "......1111......",
      "................",
      "................",
    ],
  },
  {
    id: "jupiter",
    label: "Jupiter",
    palette: ["#b24631", "#d88e5d", "#efbe8a", "#fff0c9"],
    rows: [
      "................",
      "................",
      "......3332......",
      "....44444333....",
      "...3333333322...",
      "...2222222221...",
      "..444433333332..",
      "..334444444433..",
      "..222333444322..",
      "..112222411132..",
      "...3333411132...",
      "...4444433322...",
      "....22222211....",
      "......3332......",
      "................",
      "................",
    ],
  },
  {
    id: "saturn",
    label: "Saturn",
    palette: ["#ac6e48", "#e7a953", "#ffdb86", "#fff3c1"],
    rows: [
      "................",
      "................",
      "................",
      "......4443.122..",
      "....444433321.3.",
      "....33333332.34.",
      "...43333332243..",
      "...3333222441...",
      "..13322444112...",
      ".3.2244112221...",
      ".43441122211....",
      "..3212221111....",
      "......1111......",
      "................",
      "................",
      "................",
    ],
  },
  {
    id: "uranus",
    label: "Uranus",
    palette: ["#4797ba", "#77d5df", "#a4f3f0", "#ebffff"],
    rows: [
      "................",
      "....12..........",
      "..12..1.........",
      "..1...3333......",
      "..1.34433332....",
      "..2.43333332....",
      "...4233333322...",
      "...3423333222...",
      "...3342222221...",
      "...3224422211...",
      "....22224111.1..",
      "....22211411.2..",
      "......11114..2..",
      "..........342...",
      "................",
      "................",
    ],
  },
  {
    id: "neptune",
    label: "Neptune",
    palette: ["#323698", "#4257df", "#4c96ff", "#a1e5ff"],
    rows: [
      "................",
      "................",
      "......4333......",
      "....33333332....",
      "...3333333322...",
      "...2222333332...",
      "..333222222222..",
      "..443333222221..",
      "..334444333321..",
      "..222223333211..",
      "...2211122211...",
      "...2222222111...",
      "....11222111....",
      "......1111......",
      "................",
      "................",
    ],
  },
] as const satisfies readonly Sprite[];

const otherObjects = [
  {
    id: "black-hole",
    label: "Black Hole",
    palette: ["#03030a", "#c44d2a", "#ff9d38", "#fff0ac"],
    rows: [
      "................",
      "................",
      "......2222......",
      ".....234432.....",
      "....24111142....",
      "...2311111132...",
      "...341111114323.",
      "..2311113444432.",
      ".344444443322...",
      ".223332111112...",
      "...2311111132...",
      "....23111132....",
      ".....233332.....",
      ".......22.......",
      "................",
      "................",
    ],
  },
  {
    id: "spiral-galaxy",
    label: "Spiral Galaxy",
    palette: ["#6653cb", "#a58aff", "#efb4ff", "#fff4d5"],
    rows: [
      "................",
      "................",
      "...4...11221....",
      ".....12333321...",
      "....121...1221..",
      "....1...11.131..",
      "......1233322...",
      ".....12344321...",
      "...12344321.....",
      "...2233321......",
      "..131.11...1....",
      "..1221...121....",
      "...12333321.....",
      "....12211...4...",
      "................",
      "................",
    ],
  },
  {
    id: "nebula",
    label: "Nebula",
    palette: ["#6451c1", "#bd77ef", "#ff9ec6", "#94f5ff"],
    rows: [
      "................",
      "..........1.....",
      ".....4...112.3..",
      "...1....12321...",
      "..121..12233.1..",
      "..11211233321...",
      "...12122343211..",
      "..111233443122..",
      ".1212344311223..",
      "..12343211233...",
      "..133211.1221...",
      ".2.3211...11.4..",
      "...211..4..1....",
      "..1.1...........",
      "................",
      "................",
    ],
  },
  {
    id: "sun",
    label: "Sun",
    palette: ["#ef6730", "#ff9f1c", "#ffcf3a", "#fff29a"],
    rows: [
      "................",
      ".......2........",
      "...1...2....1...",
      "....21333212....",
      "...1344433321...",
      "...2443333332...",
      "..134333333321..",
      ".22343333333221.",
      "..233333333221..",
      "..123333332221..",
      "...2333322221...",
      "...1222222111...",
      "....11222112....",
      "...2....2...2...",
      "........2.......",
      "................",
    ],
  },
  {
    id: "moon",
    label: "Crescent Moon",
    palette: ["#8a99c8", "#c9d4ec", "#ffedbb", "#fff9e1"],
    rows: [
      "................",
      "................",
      "......34........",
      "....344.........",
      "...344....3.....",
      "...44....343....",
      "..344.....3.....",
      "..444...........",
      "..3442.......2..",
      "..34442.........",
      "...244422...3...",
      "...1244444444...",
      "....12244432....",
      "......1222......",
      "................",
      "................",
    ],
  },
  {
    id: "comet",
    label: "Comet",
    palette: ["#3559b8", "#469de8", "#7de4fa", "#f1ffff"],
    rows: [
      "................",
      ".............2..",
      "...........12...",
      ".........122..1.",
      "....3...122.12..",
      ".......123122...",
      "......123322..2.",
      "....1223322.12..",
      "...2333322122...",
      "..2344332221....",
      "..34443221......",
      "..234332....3...",
      "...2332.........",
      "....11..........",
      "................",
      "................",
    ],
  },
  {
    id: "pulsar",
    label: "Pulsar",
    palette: ["#594ada", "#8186ff", "#6ae4ff", "#f6ffff"],
    rows: [
      "................",
      ".....2..........",
      ".....3..........",
      ".....23.........",
      "......3....112..",
      "......32.12..1..",
      "....123333.12...",
      "...2.1344321....",
      "....1234431.2...",
      "...21.333321....",
      "..1..21.23......",
      "..211....3......",
      ".........32.....",
      "..........3.....",
      "..........2.....",
      "................",
    ],
  },
  {
    id: "supernova",
    label: "Supernova",
    palette: ["#843869", "#ff8198", "#ffca99", "#fff9e4"],
    rows: [
      "................",
      ".......3........",
      ".......4........",
      "...2.11411.2....",
      "....1.242.1.....",
      "...1.12321.1....",
      "...123444321....",
      ".3444444444443..",
      "...123444321....",
      "...1.12321.1....",
      "....1.242.1.....",
      "...2.11411.2....",
      ".......4........",
      ".......3........",
      "................",
      "................",
    ],
  },
] as const satisfies readonly Sprite[];

/** Merge horizontal runs once, in viewBox coordinates shared by every tile size. */
export function pixelFaceRects({ rows, palette }: Pick<Sprite, "rows" | "palette">) {
  return rows.flatMap((row, y) =>
    Array.from(row.matchAll(/([1-4])\1*/g), (run) => ({
      x: run.index,
      y,
      width: run[0].length,
      fill: palette[Number(run[1]) - 1]!,
    })),
  );
}

function compileSprite(sprite: Sprite) {
  return { ...sprite, rects: pixelFaceRects(sprite) };
}

export type PixelFace = ReturnType<typeof compileSprite>;

export const PIXEL_FACE_GROUPS = [
  { label: "Planets", faces: planets.map(compileSprite) },
  { label: "Other celestial objects", faces: otherObjects.map(compileSprite) },
];

export const PIXEL_FACES: readonly PixelFace[] = PIXEL_FACE_GROUPS.flatMap((group) => group.faces);
export const PIXEL_FACE_IDS: readonly string[] = PIXEL_FACES.map((f) => f.id);

const FACE_BY_ID = new Map(PIXEL_FACES.map((f) => [f.id, f] as const));

/**
 * Robot faces from before the celestial redesign. They used to map onto one fixed curated
 * body each, so every captain that stored "sleepy" looked the same (TON-337). They are now
 * unknown on purpose: `CaptainAvatar` draws a seeded body from the captain's own ID instead.
 */
export const LEGACY_ROBOT_FACE_IDS: readonly string[] = [
  "visor", "twin-lens", "antenna", "cyclops", "grille", "monocle", "boxy", "crt", "headset",
  "sleepy", "grin", "glitch", "mask", "periscope", "bolt", "dial", "smile", "cat", "bot",
];

// Saved seeds keep the generator they were made with: `celestial:` is the frozen first
// catalog, `celestial2:` the wider second one that new drafts and shuffles use.
const GENERATORS = {
  celestial: generateCelestialSprite,
  celestial2: generateCelestialSpriteV2,
} as const;

/**
 * Compiled generated faces, shared by the sidebar, fleet, chat and previews. Sized for
 * the longest lists (every captain, crew thread and workstream row renders a tile) with
 * room for transient seeds from typing a name. Least recently used goes first, and a hit
 * moves the face to the back, so the rows on screen stay cached however long the list.
 * One face is a few hundred bytes of rectangles.
 */
export const GENERATED_FACE_CACHE_SIZE = 2048;
const generatedFaces = new Map<string, PixelFace>();

/** Entries currently held (tests assert the cap). */
export function generatedFaceCacheSize(): number {
  return generatedFaces.size;
}

function cachedFace(id: string): PixelFace | undefined {
  const face = generatedFaces.get(id);
  if (face) {
    generatedFaces.delete(id);
    generatedFaces.set(id, face);
  }
  return face;
}

export function getPixelFace(id: string | undefined | null): PixelFace | undefined {
  if (!id) return undefined;
  const known = FACE_BY_ID.get(id) ?? cachedFace(id);
  if (known) return known;
  const match = /^(celestial2?):([0-9a-f]{8})$/.exec(id);
  if (!match) return undefined;

  const generate = GENERATORS[match[1] as keyof typeof GENERATORS];
  const face = compileSprite({ id, ...generate(Number.parseInt(match[2]!, 16)) });
  if (generatedFaces.size >= GENERATED_FACE_CACHE_SIZE) {
    generatedFaces.delete(generatedFaces.keys().next().value!);
  }
  generatedFaces.set(id, face);
  return face;
}

/** Dark skies keep the sprites' highlights bright in both themes. */
export const PIXEL_BACKGROUNDS: readonly { id: string; label: string; value: string }[] = [
  { id: "midnight", label: "Midnight", value: "oklch(23% 0.047 268)" },
  { id: "graphite", label: "Graphite", value: "oklch(30% 0.004 286)" },
  { id: "lagoon", label: "Lagoon", value: "oklch(32% 0.055 204)" },
  { id: "dusk", label: "Dusk", value: "oklch(32% 0.085 261)" },
  { id: "iris", label: "Iris", value: "oklch(32% 0.092 298)" },
  { id: "plum", label: "Plum", value: "oklch(32% 0.081 337)" },
  { id: "garnet", label: "Garnet", value: "oklch(32% 0.077 15)" },
  { id: "umber", label: "Umber", value: "oklch(32% 0.057 55)" },
];

/** Tint legacy tiles toward midnight without changing the saved color. */
export function pixelBackground(color?: string): string {
  const midnight = PIXEL_BACKGROUNDS[0].value;
  if (!color) return midnight;
  return PIXEL_BACKGROUNDS.some((bg) => bg.value === color)
    ? color
    : `color-mix(in oklab, ${midnight} 78%, ${color})`;
}
