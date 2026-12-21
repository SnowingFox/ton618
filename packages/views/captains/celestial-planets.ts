import {
  GAS_PALETTES,
  ICE_PALETTES,
  ROCK_PALETTES,
  TERRAIN_PALETTES,
} from "./celestial-palettes";
import {
  TAU,
  clampTone,
  lightFrom,
  rotate,
  sphereLight,
  type CelestialSprite,
  type SkyCanvas,
} from "./celestial-sky-canvas";

type Light = ReturnType<typeof lightFrom>;

/** Sunlight from somewhere in the upper left, so terminators differ between seeds. */
function upperLight(sky: SkyCanvas, elevation: number): Light {
  return lightFrom(sky.range(-2.9, -1.7), elevation);
}

/** Lambert shading on a disc; `shade` decides the tone of every covered cell. */
function sphere(
  sky: SkyCanvas,
  cx: number,
  cy: number,
  radius: number,
  light: Light,
  shade: (dx: number, dy: number, lambert: number) => number,
) {
  sky.paint((x, y) => {
    const dx = x - cx;
    const dy = y - cy;
    if (Math.hypot(dx, dy) > radius) return 0;
    return shade(dx, dy, sphereLight(dx, dy, radius, light));
  });
}

/** A small round body snapped to a cell centre: 1, 5 (plus) or 9 cells. */
function smallBody(sky: SkyCanvas, x: number, y: number, size: number, lit: number, shade: number) {
  const cx = Math.round(x + 7.5) - 7.5;
  const cy = Math.round(y + 7.5) - 7.5;
  for (let dy = -1; dy <= 1; dy++) {
    for (let dx = -1; dx <= 1; dx++) {
      if (Math.hypot(dx, dy) > size) continue;
      sky.put(cx + dx, cy + dy, dx + dy < 0 || (dx === 0 && dy === 0) ? lit : shade);
    }
  }
}

/** Repeating latitude bands: −1 darker, 0 plain, +1 lighter. */
function bandPattern(sky: SkyCanvas, contrast: number) {
  const pattern = Array.from({ length: 16 }, () =>
    sky.random() < contrast ? sky.sign() : 0,
  );
  return (latitude: number) => pattern[((Math.floor(latitude) % 16) + 16) % 16]!;
}

interface RingSpec {
  tilt: number;
  openness: number;
  inner: number;
  outer: number;
  planet: number;
  gap?: readonly [number, number];
}

/**
 * Trace an inclined ring with sub-cell steps so even steep, thin rings stay connected.
 * The far half hides behind the planet. Where the near half crosses the disc it casts
 * a dark shadow line, so a bright ring never melts into same-tone bands.
 */
function ring(sky: SkyCanvas, spec: RingSpec) {
  const key = (x: number, y: number) => `${Math.round(x + 7.5)},${Math.round(y + 7.5)}`;
  const front = new Map<string, readonly [number, number]>();
  for (let radius = spec.inner; radius <= spec.outer + 1e-9; radius += 0.22) {
    if (spec.gap && radius > spec.gap[0] && radius < spec.gap[1]) continue;
    const outerBand = spec.gap ? radius >= spec.gap[1] : false;
    for (let i = 0; i < 180; i++) {
      const angle = (TAU * i) / 180;
      const u = radius * Math.cos(angle);
      const v = radius * Math.sin(angle) * spec.openness;
      const behind = v < 0;
      if (behind && Math.hypot(u, v) < spec.planet + 0.45) continue;
      const [x, y] = rotate(u, v, spec.tilt);
      sky.put(x, y, behind ? 2 : outerBand ? 3 : 4);
      if (!behind) front.set(key(x, y), [x, y]);
    }
  }
  // The ring's shadow falls just below it on the disc.
  for (const [x, y] of front.values()) {
    if (front.has(key(x, y + 1)) || Math.hypot(x, y + 1) >= spec.planet) continue;
    sky.put(x, y + 1, 1);
  }
}

function bandedSurface(
  sky: SkyCanvas,
  radius: number,
  tilt: number,
  contrast: number,
  light: Light,
  brightest = 4,
) {
  const band = bandPattern(sky, contrast);
  const width = sky.pick([0.9, 1.1, 1.4]);
  const phase = sky.range(0, TAU);
  const wobble = sky.range(0, 0.45);
  sphere(sky, 0, 0, radius, light, (dx, dy, lambert) => {
    if (lambert < 0.05) return 1;
    const latitude = dy * Math.cos(tilt) - dx * Math.sin(tilt);
    const along = dx * Math.cos(tilt) + dy * Math.sin(tilt);
    const offset = band((latitude + wobble * Math.sin(along * 0.9 + phase)) / width + 8);
    return Math.min(brightest, clampTone(2 + lambert * 1.9 + offset));
  });
}

export function gasGiant(sky: SkyCanvas): CelestialSprite {
  const radius = sky.range(5.1, 6.1);
  const tilt = sky.range(-0.35, 0.35);
  const light = upperLight(sky, sky.range(0.45, 0.8));
  bandedSurface(sky, radius, tilt, 0.55, light);
  // A great storm sits in the lit hemisphere, dark or pale against its band.
  const [sx, sy] = rotate(sky.range(-2.2, 1.6), sky.range(0.8, 2.6) * sky.sign(), tilt);
  const stormTone = sky.pick([1, 4]);
  const width = sky.pick([1.1, 1.5]);
  sky.paint((x, y) => {
    const [u, v] = rotate(x - sx, y - sy, -tilt);
    return Math.hypot(u / width, v / 0.7) < 1 ? stormTone : 0;
  });
  const moons = sky.pick([0, 1, 1, 2]);
  for (let i = 0; i < moons; i++) {
    const corner = sky.pick([[-5.5, -5.5], [5.5, -5.5], [5.5, 5.5], [-5.5, 5.5]] as const);
    if (!sky.at(corner[0], corner[1])) smallBody(sky, corner[0], corner[1], 0.5, 4, 3);
  }
  sky.stardust(sky.pick([1, 2, 3]));
  return sky.finish("Gas giant", sky.pick(GAS_PALETTES));
}

function ringedPlanet(sky: SkyCanvas, ice: boolean): CelestialSprite {
  // Gas giants wear a flat, edge-leaning ring; ice giants a steep, open loop.
  const planet = ice ? sky.range(2.9, 3.5) : sky.range(3.3, 3.9);
  const tilt = ice
    ? sky.sign() * sky.range(0.55, 1.2)
    : sky.sign() * sky.range(0.08, 0.55);
  const openness = ice ? sky.range(0.42, 0.62) : sky.range(0.26, 0.4);
  const light = upperLight(sky, sky.range(0.7, 0.92));
  bandedSurface(sky, planet, tilt, ice ? 0.25 : 0.55, light, 3);
  const inner = ice ? sky.range(4.9, 5.7) : sky.range(5, 5.5);
  const outer = Math.min(6.8, inner + (ice ? 0 : sky.pick([0, 0.45, 0.9])));
  const gap = outer - inner > 0.8 && sky.chance(0.6)
    ? [inner + 0.25, inner + 0.6] as const
    : undefined;
  ring(sky, { tilt, openness, inner, outer, planet, gap });
  sky.stardust(sky.pick([2, 3, 4]));
  return ice
    ? sky.finish("Ringed ice giant", sky.pick(ICE_PALETTES))
    : sky.finish("Ringed giant", sky.pick(GAS_PALETTES));
}

export const ringedGiant = (sky: SkyCanvas) => ringedPlanet(sky, false);
export const ringedIceGiant = (sky: SkyCanvas) => ringedPlanet(sky, true);

const TERRAINS = [
  ["ocean", "Ocean world"],
  ["ice", "Ice world"],
  ["lava", "Lava world"],
  ["desert", "Desert world"],
  ["jungle", "Jungle world"],
] as const;

export function world(sky: SkyCanvas): CelestialSprite {
  const [terrain, label] = sky.pick(TERRAINS);
  const radius = sky.range(5, 6.05);
  const light = upperLight(sky, sky.range(0.35, 0.75));
  const [a, b, c] = [sky.range(0, TAU), sky.range(0, TAU), sky.range(0, TAU)];
  const [fx, fy] = [sky.range(0.55, 1.05), sky.range(0.7, 1.2)];
  const land = sky.range(0.35, 0.95);
  const cap = radius * sky.range(0.72, 0.9);
  const height = (x: number, y: number) =>
    Math.sin(x * fx + a) + Math.cos(y * fy + b) + Math.sin((x - y) * 0.68 + c)
    + 0.55 * Math.sin(x * 1.8 + y * 1.6 + a);
  const clouds = (x: number, y: number) => Math.sin(x * 0.9 + y * 2.3 + b) + Math.sin(x * 2.1 - y * 0.6 + c);

  sphere(sky, 0, 0, radius, light, (x, y, lambert) => {
    const h = height(x, y);
    const day = lambert >= 0.05;
    switch (terrain) {
      case "ocean":
        if (!day) return 1;
        if (Math.abs(y) > cap + 0.3 * h) return 4;
        if (clouds(x, y) > 1.55) return 4;
        return h > land ? 3 : 2;
      case "ice":
        if (!day) return 1;
        if (Math.abs(h) < 0.22) return 2;
        return lambert > 0.62 ? 4 : 3;
      case "lava":
        // Molten seams glow through the night side.
        if (Math.abs(h) < 0.3) return 3;
        return day && lambert > 0.45 ? 2 : 1;
      case "desert":
        // Dune belts plus a dark canyon system where the height field crosses a level.
        if (!day) return 1;
        if (Math.abs(h - land) < 0.16) return 1;
        return clampTone(1.7 + lambert * 1.6 + (Math.sin((y + 0.35 * h) * 1.3 + a) > 0.3 ? 0.6 : -0.2));
      case "jungle":
        if (!day) return 1;
        if (clouds(x, y) > 1.45) return 4;
        if (h <= land - 0.4) return 1;
        return lambert > 0.55 ? 3 : 2;
    }
  });
  if (terrain === "lava") {
    for (let i = 0; i < 3; i++) {
      const angle = sky.range(0, TAU);
      const r = sky.range(0, radius - 1.5);
      sky.put(r * Math.cos(angle), r * Math.sin(angle), 4);
    }
  }
  if (sky.chance(0.45)) {
    const corner = sky.pick([[-5.5, 5.5], [5.5, -5.5], [5.5, 5.5]] as const);
    if (!sky.at(corner[0], corner[1])) smallBody(sky, corner[0], corner[1], 0.5, 4, 2);
  }
  sky.stardust(sky.pick([1, 2, 3]));
  return sky.finish(label, sky.pick(TERRAIN_PALETTES[terrain]));
}

interface Crater { x: number; y: number; r: number }

function craters(sky: SkyCanvas, radius: number, count: number, size: readonly [number, number]) {
  const placed: Crater[] = [];
  for (let tries = 0; placed.length < count && tries < 40; tries++) {
    const angle = sky.range(0, TAU);
    const distance = Math.sqrt(sky.random()) * (radius - 1.4);
    const crater = { x: distance * Math.cos(angle), y: distance * Math.sin(angle), r: sky.range(size[0], size[1]) };
    if (placed.every((o) => Math.hypot(o.x - crater.x, o.y - crater.y) > o.r + crater.r + 0.4)) placed.push(crater);
  }
  return placed;
}

/** Inner crater walls: the side facing away from the light catches it, the near side falls in shadow. */
function craterShade(list: readonly Crater[], light: Light, x: number, y: number, base: number) {
  for (const crater of list) {
    const ex = x - crater.x;
    const ey = y - crater.y;
    const d = Math.hypot(ex, ey);
    if (d > crater.r) continue;
    const facing = d < 0.3 ? 0 : (ex * light[0] + ey * light[1]) / d;
    return facing > 0.25 ? 1 : facing < -0.25 ? Math.min(4, base + 1) : Math.max(1, base - 1);
  }
  return base;
}

export function crateredMoon(sky: SkyCanvas): CelestialSprite {
  const radius = sky.range(4.6, 6.05);
  const elevation = sky.range(-0.3, 0.85);
  const light = lightFrom(sky.range(0, TAU), elevation);
  const earthshine = sky.chance(0.5);
  const list = craters(sky, radius, 2 + Math.floor(sky.random() * 4), [0.8, 1.8]);
  const [ma, mb] = [sky.range(0, TAU), sky.range(0, TAU)];
  sphere(sky, 0, 0, radius, light, (x, y, lambert) => {
    if (lambert < 0.03) return earthshine ? 1 : 0;
    const maria = Math.sin(x * 0.7 + ma) + Math.cos(y * 0.8 + mb) > 1.1 ? 1 : 0;
    return craterShade(list, light, x, y, clampTone(2 + lambert * 2 - maria));
  });
  sky.stardust(sky.pick([2, 3, 4]));
  const crescent = elevation < 0.1 && !earthshine;
  return sky.finish(crescent ? "Crescent moon" : "Cratered moon", sky.pick(ROCK_PALETTES));
}

export function asteroid(sky: SkyCanvas): CelestialSprite {
  const base = sky.range(3.8, 5);
  const [a2, a3, a5] = [sky.range(0.14, 0.32), sky.range(0, 0.14), sky.range(0, 0.08)];
  const [p2, p3, p5] = [sky.range(0, TAU), sky.range(0, TAU), sky.range(0, TAU)];
  const edge = (angle: number) =>
    base * (1 + a2 * Math.cos(2 * angle + p2) + a3 * Math.cos(3 * angle + p3) + a5 * Math.cos(5 * angle + p5));
  const light = upperLight(sky, sky.range(0.3, 0.75));
  const list = craters(sky, base * 0.8, 1 + Math.floor(sky.random() * 3), [0.6, 1.2]);
  sky.paint((x, y) => {
    const r = edge(Math.atan2(y, x));
    const d = Math.hypot(x, y);
    if (d > r) return 0;
    const lambert = sphereLight(x * base / r, y * base / r, base, light);
    if (lambert < 0.05) return 1;
    return craterShade(list, light, x, y, clampTone(2 + lambert * 1.9));
  });
  const fragments = sky.pick([0, 1, 2, 3]);
  for (let i = 0; i < fragments; i++) {
    const angle = sky.range(0, TAU);
    const x = 5.9 * Math.cos(angle);
    const y = 5.9 * Math.sin(angle);
    if (!sky.at(x, y)) smallBody(sky, x, y, sky.pick([0.5, 1.05]), 3, 1);
  }
  sky.stardust(sky.pick([2, 3]));
  return sky.finish("Asteroid", sky.pick(ROCK_PALETTES));
}

export function moonSystem(sky: SkyCanvas): CelestialSprite {
  const radius = sky.range(2.9, 3.7);
  const tilt = sky.range(-0.6, 0.6);
  const openness = sky.range(0.3, 0.6);
  const orbit = Math.min(6.4, radius + sky.range(2.1, 2.9));
  const light = upperLight(sky, sky.range(0.5, 0.85));
  bandedSurface(sky, radius, tilt, 0.35, light);
  // A faint dotted orbit, then the moons on it; far-side moons can hide behind the planet.
  for (let i = 0; i < 48; i += 2) {
    const angle = (TAU * i) / 48;
    const [x, y] = rotate(orbit * Math.cos(angle), orbit * Math.sin(angle) * openness, tilt);
    sky.plot(x, y, 1);
  }
  const count = sky.pick([1, 2, 2, 3]);
  const start = sky.range(0, TAU);
  for (let i = 0; i < count; i++) {
    const angle = start + (TAU * i) / count + sky.range(-0.3, 0.3);
    const v = orbit * Math.sin(angle) * openness;
    const [x, y] = rotate(orbit * Math.cos(angle), v, tilt);
    if (v < 0 && Math.hypot(x, y) < radius + 0.8) continue;
    smallBody(sky, x, y, i === 0 ? 1.45 : sky.pick([0.5, 1.05]), 4, 3);
  }
  sky.stardust(sky.pick([1, 2]));
  return sky.finish("Moon system", sky.pick([...GAS_PALETTES, ...ICE_PALETTES]));
}
