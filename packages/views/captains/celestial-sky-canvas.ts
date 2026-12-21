/**
 * The 16×16 drawing surface and seeded randomness behind version-two celestial sprites.
 * Coordinates are cell centres relative to the middle of the tile (−6.5 … 6.5), so a body
 * drawn around (0, 0) stays centred and the one-cell margin stays clear for every size.
 */
export type Palette = readonly [string, string, string, string];

export interface CelestialSprite {
  label: string;
  palette: Palette;
  rows: string[];
}

export const TAU = Math.PI * 2;
const CENTER = 7.5;

/** Mulberry32. Unlike a bare LCG, seeds one apart already diverge on the first draw. */
function mulberry32(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export function rotate(x: number, y: number, angle: number): [number, number] {
  const cos = Math.cos(angle);
  const sin = Math.sin(angle);
  return [x * cos - y * sin, x * sin + y * cos];
}

/** Unit vector pointing at the light: `angle` in the screen plane, `elevation` toward the viewer. */
export function lightFrom(angle: number, elevation: number): readonly [number, number, number] {
  const planar = Math.sqrt(1 - elevation * elevation);
  return [Math.cos(angle) * planar, Math.sin(angle) * planar, elevation];
}

/** Lambert term on a sphere, −1 on the far night side to 1 where it faces the light. */
export function sphereLight(
  dx: number,
  dy: number,
  radius: number,
  light: readonly [number, number, number],
): number {
  const nx = dx / radius;
  const ny = dy / radius;
  const nz = Math.sqrt(Math.max(0, 1 - nx * nx - ny * ny));
  return nx * light[0] + ny * light[1] + nz * light[2];
}

/** Four-step cel shading: night, shadow, day, highlight. */
export function litTone(lambert: number): number {
  return lambert < 0.04 ? 1 : lambert < 0.42 ? 2 : lambert < 0.8 ? 3 : 4;
}

export function clampTone(tone: number): number {
  return Math.max(1, Math.min(4, Math.round(tone)));
}

export type SkyCanvas = ReturnType<typeof createSkyCanvas>;

export function createSkyCanvas(seed: number) {
  const random = mulberry32(seed);
  const grid = Array.from({ length: 16 }, () => Array<number>(16).fill(0));
  const cell = (x: number, y: number) => {
    const col = Math.round(x + CENTER);
    const row = Math.round(y + CENTER);
    return col >= 1 && col <= 14 && row >= 1 && row <= 14 ? { col, row } : undefined;
  };
  const isClear = (col: number, row: number) => {
    for (let dy = -1; dy <= 1; dy++) {
      for (let dx = -1; dx <= 1; dx++) if (grid[row + dy]?.[col + dx]) return false;
    }
    return true;
  };

  const canvas = {
    random,
    range: (min: number, max: number) => min + random() * (max - min),
    chance: (p: number) => random() < p,
    sign: () => (random() < 0.5 ? -1 : 1),
    pick: <T>(options: readonly T[]): T => options[Math.floor(random() * options.length)]!,
    at(x: number, y: number): number {
      const at = cell(x, y);
      return at ? grid[at.row]![at.col]! : 0;
    },
    put(x: number, y: number, tone: number) {
      const at = cell(x, y);
      if (at && tone) grid[at.row]![at.col] = tone;
    },
    /** Draw only on empty sky. */
    plot(x: number, y: number, tone: number) {
      if (!canvas.at(x, y)) canvas.put(x, y, tone);
    },
    /** Visit every drawable cell; a non-zero return paints it. */
    paint(shade: (x: number, y: number, r: number) => number) {
      for (let y = -6.5; y <= 6.5; y++) {
        for (let x = -6.5; x <= 6.5; x++) {
          const tone = shade(x, y, Math.hypot(x, y));
          if (tone) canvas.put(x, y, tone);
        }
      }
    },
    /** Lone background stars, kept off the body so silhouettes stay clean at 16px. */
    stardust(count: number, tones: readonly number[] = [2, 3, 4], minRadius = 4.6) {
      for (let tries = 0, placed = 0; placed < count && tries < count * 8; tries++) {
        const col = 1 + Math.floor(random() * 14);
        const row = 1 + Math.floor(random() * 14);
        if (Math.hypot(col - CENTER, row - CENTER) < minRadius || !isClear(col, row)) continue;
        grid[row]![col] = canvas.pick(tones);
        placed++;
      }
    },
    /**
     * Freeze the drawing. Every sprite shows all four tones so its contrast range is the
     * same as the curated set; a tone the body did not reach becomes a quiet star.
     */
    finish(label: string, palette: Palette): CelestialSprite {
      const used = new Set(grid.flat());
      for (const tone of [1, 2, 3, 4]) {
        if (used.has(tone)) continue;
        const spots: { col: number; row: number }[] = [];
        for (let row = 1; row <= 14; row++) {
          for (let col = 1; col <= 14; col++) if (isClear(col, row)) spots.push({ col, row });
        }
        spots.sort((a, b) => Math.hypot(b.col - CENTER, b.row - CENTER) - Math.hypot(a.col - CENTER, a.row - CENTER));
        const spot = spots[Math.floor(random() * Math.min(spots.length, 12))];
        if (spot) grid[spot.row]![spot.col] = tone;
      }
      return { label, palette, rows: grid.map((row) => row.map((tone) => tone || ".").join("")) };
    },
  };
  return canvas;
}
