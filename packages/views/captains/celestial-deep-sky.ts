import { COSMIC_PALETTES, LENS_PALETTES, STAR_PALETTES } from "./celestial-palettes";
import {
  TAU,
  rotate,
  type CelestialSprite,
  type SkyCanvas,
} from "./celestial-sky-canvas";

export function galaxy(sky: SkyCanvas): CelestialSprite {
  const angle = sky.range(0, Math.PI);
  const edgeOn = sky.chance(0.2);
  if (edgeOn) {
    // A thin disc seen side-on: bright bulge, tapering wings and a dark dust lane. The
    // midline is traced in sub-cell steps so the wings never break up at steep angles.
    const length = sky.range(5.8, 6.7);
    const thick = sky.range(1.4, 2);
    const lane = sky.chance(0.7);
    sky.paint((x, y) => {
      const [u, v] = rotate(x, y, -angle);
      const bulge = Math.hypot(u / 2.2, v / 2);
      if (bulge < 1) return lane && Math.abs(v + 0.25) < 0.4 ? 2 : bulge < 0.55 ? 4 : 3;
      const wing = Math.abs(v) / (thick * (1 - (u / length) ** 2));
      if (Math.abs(u) > length || wing > 1) return 0;
      if (lane && Math.abs(v + 0.25) < 0.4) return 1;
      return Math.abs(u) < length * 0.55 ? 3 : 2;
    });
    for (let u = 2.2; u < length; u += 0.2) {
      for (const side of [-1, 1]) {
        const [x, y] = rotate(side * u, 0, angle);
        sky.plot(x, y, u < length * 0.55 ? 3 : 2);
      }
    }
    sky.stardust(sky.pick([3, 4, 5]), [2, 3, 4], 0);
    return sky.finish("Edge-on galaxy", sky.pick(COSMIC_PALETTES));
  }
  const arms = sky.pick([2, 2, 3, 4]);
  const barred = arms === 2 && sky.chance(0.45);
  const bar = barred ? sky.range(1.8, 2.4) : 0.7;
  const spin = sky.sign() * sky.range(0.45, 0.8);
  const squash = sky.range(0.55, 1);
  const reach = sky.range(5.6, 6.7);
  for (let i = 0; i < arms; i++) {
    for (let r = reach; r > 0; r -= 0.07) {
      const turn = (i * TAU) / arms + Math.max(0, r - bar) * spin;
      const [x, y] = rotate(Math.cos(turn) * r, Math.sin(turn) * r * squash, angle);
      if (r > bar && r < reach * 0.8 && arms < 4) sky.plot(x * 1.17, y * 1.17, 1);
      sky.put(x, y, r > reach * 0.88 ? 1 : r > reach * 0.62 ? 2 : 3);
    }
  }
  const core = barred ? 1.3 : sky.range(1.2, 2);
  sky.paint((_x, _y, r) => (r < core * 0.55 ? 4 : r < core ? 3 : 0));
  sky.stardust(sky.pick([3, 4, 5]), [2, 3, 4], 0);
  return sky.finish(barred ? "Barred galaxy" : "Spiral galaxy", sky.pick(COSMIC_PALETTES));
}

export function nebula(sky: SkyCanvas): CelestialSprite {
  const angle = sky.range(0, Math.PI);
  const phase = sky.range(0, TAU);
  const bend = sky.range(0.8, 2.4);
  const second = sky.chance(0.45);
  const freq = sky.range(0.5, 0.85);
  const grain = sky.range(0.7, 1.2);
  sky.paint((x, y, r) => {
    const [u, v] = rotate(x, y, -angle);
    let filament = Math.abs(v - bend * Math.sin(u * freq + phase));
    if (second) filament = Math.min(filament, Math.abs(v + 2.2 - bend * 0.7 * Math.cos(u * freq * 1.3 + phase)) + 0.4);
    const noise = 0.45 * Math.sin(1.4 * x - y + phase) + sky.random() * grain;
    const density = 3.8 - filament * 0.7 - r * r * 0.06 + noise;
    return Math.max(0, Math.min(4, Math.floor(density)));
  });
  const embedded = sky.pick([1, 2, 3]);
  for (let i = 0; i < embedded; i++) sky.put(sky.range(-3.5, 3.5), sky.range(-3.5, 3.5), 4);
  sky.stardust(sky.pick([3, 4, 6]), [2, 3, 4], 0);
  return sky.finish("Emission nebula", sky.pick(COSMIC_PALETTES));
}

export function planetaryNebula(sky: SkyCanvas): CelestialSprite {
  const angle = sky.range(0, Math.PI);
  const shape = sky.pick(["ring", "ring", "hourglass", "double"] as const);
  const a = shape === "hourglass" ? sky.range(4.8, 5.8) : sky.range(3.6, 5);
  const b = a * sky.range(0.7, 1);
  sky.paint((x, y) => {
    const [u, v] = rotate(x, y, -angle);
    if (shape === "hourglass") {
      // Two lobes pinched at a bright waist.
      const lobe = Math.hypot((Math.abs(u) - a * 0.55) / (a * 0.58), v / (b * 0.62));
      if (lobe < 0.55) return 1;
      if (lobe < 1) return Math.abs(u) < 1.2 ? 3 : 2;
      return 0;
    }
    const e = Math.hypot(u / a, v / b);
    const shell = shape === "double" ? 0.15 : 0.22;
    if (Math.abs(e - 1) < shell) return u * 0.3 + v * 0.3 < 0 ? 3 : 2;
    if (shape === "double" && Math.abs(e - 0.55) < 0.17) return 3;
    if (e < 1 - shell) return 1;
    if (e < 1.32 && Math.abs(Math.atan2(v, u)) % (Math.PI / 3) < 0.25) return 1;
    return 0;
  });
  // The white dwarf at the centre.
  sky.put(0.5, 0.5, 4);
  if (sky.chance(0.5)) for (const [dx, dy] of [[1, 0], [-1, 0], [0, 1], [0, -1]] as const) sky.put(0.5 + dx, 0.5 + dy, 3);
  sky.stardust(sky.pick([2, 3, 4]), [2, 3, 4], 5.6);
  return sky.finish(shape === "hourglass" ? "Bipolar nebula" : "Planetary nebula", sky.pick(COSMIC_PALETTES));
}

export function blackHole(sky: SkyCanvas): CelestialSprite {
  const horizon = sky.range(2.1, 2.9);
  const tilt = sky.range(-0.5, 0.5);
  const openness = sky.range(0.14, 0.32);
  const outer = sky.range(5.8, 6.9);
  const jets = sky.chance(0.4);
  const bright = sky.sign();
  sky.paint((x, y, r) => {
    const [u, v] = rotate(x, y, -tilt);
    const disc = Math.hypot(u, v / openness);
    const inDisc = disc > horizon + 0.3 && disc < outer && Math.abs(v) < openness * outer + 0.5;
    if (inDisc && v > -0.1) return u * bright > 1.5 ? 4 : disc > outer - 1.2 ? 2 : 3;
    if (r < horizon) return 1;
    if (r < horizon + 0.7) return 4;
    // Light from behind the hole bent into a halo above and below it.
    if (r < horizon + 1.6 && Math.abs(v) > 0.6) return Math.abs(u) < horizon ? 3 : 2;
    if (inDisc) return 2;
    if (jets && Math.abs(u) < 0.55 && r > horizon + 1.6) return r < 5.2 ? 3 : 2;
    return 0;
  });
  sky.stardust(sky.pick([1, 2, 3]), [2, 3, 4], 5.8);
  return sky.finish(jets ? "Quasar" : "Black hole", sky.pick(LENS_PALETTES));
}

export function protoplanetaryDisk(sky: SkyCanvas): CelestialSprite {
  const tilt = sky.range(0, Math.PI);
  const openness = sky.range(0.55, 1);
  const outer = sky.range(5.8, 6.8);
  const gapCount = sky.pick([1, 2, 2, 3]);
  const gaps = Array.from({ length: gapCount }, (_, i) =>
    2.3 + ((outer - 2.8) * (i + sky.range(0.6, 1))) / (gapCount + 0.5));
  const planet = sky.chance(0.6) ? sky.range(0, TAU) : undefined;
  sky.paint((x, y) => {
    const [u, v] = rotate(x, y, -tilt);
    const d = Math.hypot(u, v / openness);
    if (d < 0.8) return 4;
    if (d < 1.6) return 3;
    if (d > outer) return 0;
    if (gaps.some((g) => Math.abs(d - g) < 0.35)) return 0;
    return d < outer * 0.55 ? 3 : d < outer * 0.82 ? 2 : 1;
  });
  if (planet !== undefined && gaps[0] !== undefined) {
    const [x, y] = rotate(gaps[0] * Math.cos(planet), gaps[0] * Math.sin(planet) * openness, tilt);
    sky.put(x, y, 4);
  }
  sky.stardust(sky.pick([1, 2]), [2, 3, 4], 6);
  return sky.finish("Protoplanetary disk", sky.pick([...STAR_PALETTES, ...COSMIC_PALETTES]));
}

export function asteroidBelt(sky: SkyCanvas): CelestialSprite {
  const tilt = sky.range(-0.5, 0.5);
  const openness = sky.range(0.55, 0.9);
  const belt = sky.range(4.8, 5.9);
  const width = sky.range(0.5, 0.9);
  const sunRadius = sky.range(1.8, 2.5);
  sky.paint((_x, _y, r) => (r < sunRadius * 0.5 ? 4 : r < sunRadius ? 3 : 0));
  // Rocks in small clumps along the belt; the near side is lit, the far side dim.
  for (let i = 0; i < 34; i++) {
    const a = sky.range(0, TAU);
    const radius = belt + (sky.random() - 0.5) * 2 * width;
    const [x, y] = rotate(radius * Math.cos(a), radius * Math.sin(a) * openness, tilt);
    const tone = Math.sin(a) > 0.2 ? 2 : 1;
    sky.plot(x, y, tone);
    if (sky.random() < 0.3) sky.plot(x + sky.sign(), y, 1);
  }
  const inner = sky.range(2.9, 3.5);
  const at = sky.range(0, TAU);
  const [px, py] = rotate(inner * Math.cos(at), inner * Math.sin(at) * openness, tilt);
  sky.put(px, py, 4);
  sky.stardust(sky.pick([1, 2]), [3, 4], 6.2);
  return sky.finish("Asteroid belt", sky.pick([...STAR_PALETTES, ...COSMIC_PALETTES]));
}

export function supernovaRemnant(sky: SkyCanvas): CelestialSprite {
  const radius = sky.range(4.4, 5.6);
  const [p1, p2, p3] = [sky.range(0, TAU), sky.range(0, TAU), sky.range(0, TAU)];
  const lumps = sky.pick([3, 4, 5, 7]);
  const blast = sky.range(0, TAU);
  sky.paint((x, y, r) => {
    const a = Math.atan2(y, x);
    const edge = radius * (1 + 0.1 * Math.sin(lumps * a + p1) + 0.06 * Math.sin(2 * lumps * a + p2));
    const shell = Math.abs(r - edge);
    const filament = Math.sin(a * 9 + r * 1.3 + p3) > 0.35;
    const lit = Math.cos(a - blast) > 0.2;
    if (shell < 0.5) return lit ? 4 : 3;
    if (shell < 1.2 && r < edge) return filament ? (lit ? 3 : 2) : 1;
    if (r < edge - 1.2 && filament && sky.random() < 0.45) return 1;
    return 0;
  });
  sky.put(0.5, -0.5, 4);
  sky.stardust(sky.pick([2, 3]), [2, 3, 4], 6.2);
  return sky.finish("Supernova remnant", sky.pick(COSMIC_PALETTES));
}
