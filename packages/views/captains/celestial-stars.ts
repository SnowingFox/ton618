import { CORONA_PALETTES, COSMIC_PALETTES, STAR_PALETTES } from "./celestial-palettes";
import {
  TAU,
  rotate,
  type CelestialSprite,
  type SkyCanvas,
} from "./celestial-sky-canvas";

/** Limb-darkened disc: white-hot core, warm middle, darker rim. */
function stellarDisc(sky: SkyCanvas, cx: number, cy: number, radius: number, rim = 2) {
  sky.paint((x, y) => {
    const d = Math.hypot(x - cx, y - cy);
    if (d > radius) return 0;
    return d < radius * 0.5 ? 4 : d < radius * 0.82 ? 3 : rim;
  });
}

/** A straight spike traced in sub-cell steps, fading from `near` to `far`. */
function spike(sky: SkyCanvas, angle: number, from: number, to: number, near: number, far: number) {
  for (let r = from; r <= to; r += 0.2) {
    sky.plot(r * Math.cos(angle), r * Math.sin(angle), r < from + (to - from) * 0.5 ? near : far);
  }
}

export function star(sky: SkyCanvas): CelestialSprite {
  const radius = sky.range(2.6, 3.8);
  const style = sky.pick(["spikes", "corona", "flare"] as const);
  const twist = sky.range(0, TAU);
  stellarDisc(sky, 0, 0, radius);
  if (style === "spikes") {
    const count = sky.pick([4, 4, 6, 8]);
    for (let i = 0; i < count; i++) {
      const long = count === 8 ? i % 2 === 0 : true;
      spike(sky, twist + (TAU * i) / count, radius, long ? 6.6 : radius + 1.6, 3, 2);
    }
  } else if (style === "corona") {
    const lobes = sky.pick([3, 4, 5, 6]);
    const reach = sky.range(1.4, 2.6);
    sky.paint((x, y, r) => {
      if (r <= radius) return 0;
      const wave = Math.max(0, Math.cos(lobes * Math.atan2(y, x) + twist));
      return r < radius + 0.4 + reach * wave ** 1.5 ? (r < radius + 0.9 ? 2 : 1) : 0;
    });
  } else {
    // A prominence loop arching off the limb.
    const base = twist;
    const span = sky.range(0.5, 0.9);
    const height = sky.range(1.6, 2.6);
    for (let t = 0; t <= 1; t += 0.03) {
      const angle = base - span / 2 + span * t;
      const r = radius + 0.3 + height * Math.sin(Math.PI * t);
      sky.plot(r * Math.cos(angle), r * Math.sin(angle), t > 0.25 && t < 0.75 ? 3 : 2);
    }
    sky.paint((x, y, r) => (r > radius && r < radius + 0.7 ? 1 : 0));
  }
  sky.stardust(sky.pick([2, 3, 4]), [2, 3, 4], radius + 2);
  return sky.finish("Star", sky.pick(STAR_PALETTES));
}

export function binaryStar(sky: SkyCanvas): CelestialSprite {
  const angle = sky.range(0, TAU);
  const big = sky.range(2.2, 2.9);
  const small = sky.range(1.2, 1.8);
  const gap = sky.range(1.6, 2.6);
  const span = big + small + gap;
  const [bx, by] = rotate(-span * 0.42, 0, angle);
  const [sx, sy] = rotate(span * 0.58, 0, angle);
  const stream = sky.chance(0.5);
  stellarDisc(sky, bx, by, big);
  stellarDisc(sky, sx, sy, small, 3);
  if (stream) {
    // Mass transfer: a thin curved stream from the giant falls onto a disc around the companion.
    const bend = sky.sign() * sky.range(0.5, 1);
    for (let t = 0.1; t <= 0.9; t += 0.02) {
      const along = -span * 0.42 + big + gap * t;
      const [x, y] = rotate(along, bend * Math.sin(Math.PI * t), angle);
      sky.plot(x, y, 1);
    }
    for (let i = 0; i < 48; i++) {
      const a = (TAU * i) / 48;
      const [x, y] = rotate((small + 0.9) * Math.cos(a), (small + 0.9) * Math.sin(a) * 0.4, angle + Math.PI / 2);
      sky.plot(sx + x, sy + y, 2);
    }
  } else {
    // A shared orbit traced as a dotted ellipse.
    for (let i = 0; i < 40; i += 2) {
      const a = (TAU * i) / 40;
      const [x, y] = rotate(span * 0.62 * Math.cos(a), span * 0.62 * Math.sin(a) * 0.38, angle);
      sky.plot(x, y, 1);
    }
  }
  sky.stardust(sky.pick([2, 3]), [2, 3, 4], 5.4);
  return sky.finish("Binary star", sky.pick(STAR_PALETTES));
}

/** Gaussian-ish offset from the sum of three uniforms. */
const spread = (sky: SkyCanvas, width: number) => (sky.random() + sky.random() + sky.random() - 1.5) * width;

export function starCluster(sky: SkyCanvas): CelestialSprite {
  const globular = sky.chance(0.5);
  if (globular) {
    const radius = sky.range(4.6, 6.2);
    const [cx, cy] = [sky.range(-0.6, 0.6), sky.range(-0.6, 0.6)];
    sky.paint((x, y) => {
      const d = Math.hypot(x - cx, y - cy) / radius;
      if (d > 1) return 0;
      const roll = sky.random();
      if (d < 0.22) return 4;
      if (d < 0.45) return roll < 0.75 ? 3 : 4;
      if (d < 0.7) return roll < 0.55 ? 2 : roll < 0.75 ? 3 : 0;
      return roll < 0.3 ? 1 : roll < 0.4 ? 2 : 0;
    });
    sky.stardust(sky.pick([2, 3]), [2, 3], radius + 0.6);
    return sky.finish("Globular cluster", sky.pick([...STAR_PALETTES, ...COSMIC_PALETTES]));
  }
  const count = 5 + Math.floor(sky.random() * 4);
  const width = sky.range(3.2, 4.4);
  const stars: { x: number; y: number }[] = [];
  for (let tries = 0; stars.length < count && tries < 80; tries++) {
    const x = Math.max(-5.5, Math.min(5.5, Math.round(spread(sky, width) + 7.5) - 7.5));
    const y = Math.max(-5.5, Math.min(5.5, Math.round(spread(sky, width) + 7.5) - 7.5));
    if (stars.every((s) => Math.abs(s.x - x) + Math.abs(s.y - y) > 2)) stars.push({ x, y });
  }
  stars.forEach(({ x, y }, i) => {
    const bright = i < 3;
    sky.put(x, y, 4);
    if (!bright) return;
    for (const [dx, dy] of [[1, 0], [-1, 0], [0, 1], [0, -1]] as const) sky.put(x + dx, y + dy, i === 0 ? 3 : 2);
  });
  // Faint reflection haze around the brightest members.
  sky.paint((x, y) => {
    const near = stars.slice(0, 3).some((s) => Math.hypot(s.x - x, s.y - y) < 2.4);
    return near && !sky.at(x, y) && sky.random() < 0.35 ? 1 : 0;
  });
  sky.stardust(sky.pick([3, 4, 5]), [2, 3], 0);
  return sky.finish("Open cluster", sky.pick([...STAR_PALETTES, ...COSMIC_PALETTES]));
}

export function eclipse(sky: SkyCanvas): CelestialSprite {
  const radius = sky.range(2.9, 3.7);
  const streamers = sky.pick([2, 3, 4]);
  const twist = sky.range(0, TAU);
  const reach = sky.range(1.4, 2.6);
  const bead = sky.chance(0.6) ? sky.range(0, TAU) : undefined;
  sky.paint((x, y, r) => {
    if (r < radius) return 1;
    if (r < radius + 0.75) return 4;
    const wave = Math.max(0, Math.cos(streamers * Math.atan2(y, x) + twist));
    const edge = radius + 1.1 + reach * wave ** 2;
    return r < edge ? (r < radius + 1.5 ? 3 : 2) : 0;
  });
  if (bead !== undefined) {
    // Diamond ring: one bright bead where sunlight still slips past the limb.
    const x = (radius + 0.5) * Math.cos(bead);
    const y = (radius + 0.5) * Math.sin(bead);
    for (const [dx, dy] of [[0, 0], [1, 0], [-1, 0], [0, 1], [0, -1]] as const) sky.put(x + dx, y + dy, 4);
  }
  sky.stardust(sky.pick([2, 3]), [2, 3], 5.6);
  return sky.finish(bead === undefined ? "Eclipse" : "Diamond ring", sky.pick(CORONA_PALETTES));
}

export function pulsar(sky: SkyCanvas): CelestialSprite {
  const axis = sky.range(0, Math.PI);
  const cone = sky.range(0.1, 0.22);
  const ringRadius = sky.range(3.2, 4.6);
  const ringOpen = sky.range(0.25, 0.5);
  const double = sky.chance(0.4);
  sky.paint((x, y, r) => {
    if (r < 1.2) return 4;
    if (r < 1.9) return 3;
    const [u, v] = rotate(x, y, -axis);
    const off = Math.abs(Math.atan2(Math.abs(v), Math.abs(u)));
    if (off < cone && r < 6.8) return r < 4.2 ? 3 : 2;
    return 0;
  });
  const rings = double ? [ringRadius, ringRadius * 0.62] : [ringRadius];
  rings.forEach((radius, i) => {
    for (let k = 0; k < 120; k++) {
      const a = (TAU * k) / 120;
      const [x, y] = rotate(radius * ringOpen * Math.cos(a), radius * Math.sin(a), axis);
      sky.plot(x, y, i === 0 ? (Math.sin(a) > 0 ? 2 : 1) : 2);
    }
  });
  sky.stardust(sky.pick([2, 3]), [2, 3, 4], 5);
  return sky.finish("Pulsar", sky.pick(COSMIC_PALETTES));
}

export function comet(sky: SkyCanvas): CelestialSprite {
  // The head sits in one corner and the tail streams across the tile toward the other.
  const heading = sky.pick([0.25, 0.75, 1.25, 1.75].map((q) => q * Math.PI)) + sky.range(-0.3, 0.3);
  const head = sky.range(3, 3.8);
  const [hx, hy] = [head * Math.cos(heading), head * Math.sin(heading)];
  const tailAngle = heading + Math.PI;
  const curve = sky.sign() * sky.range(0.01, 0.06);
  const ionTail = sky.chance(0.55);
  const coma = sky.range(1.4, 2.1);
  sky.paint((x, y) => {
    const [u, v0] = rotate(x - hx, y - hy, -tailAngle);
    const d = Math.hypot(x - hx, y - hy);
    if (d < coma * 0.6) return 4;
    if (d < coma) return 3;
    if (u < 0 || u > 13) return 0;
    const v = v0 - curve * u * u;
    const width = coma * 0.85 + u * 0.16;
    if (Math.abs(v) < width * 0.45) return u < 4.5 ? 3 : 2;
    if (Math.abs(v) < width) return u < 7 ? 2 : 1;
    return 0;
  });
  if (ionTail) {
    // The ion tail runs straight back from the sun, slightly off the curved dust tail.
    const offset = -Math.sign(curve) * sky.range(0.1, 0.2);
    for (let r = coma; r < 13; r += 0.2) {
      sky.plot(hx + r * Math.cos(tailAngle + offset), hy + r * Math.sin(tailAngle + offset), r < 6 ? 3 : 1);
    }
  }
  sky.stardust(sky.pick([2, 3, 4]), [2, 3, 4], 0);
  return sky.finish("Comet", sky.pick(COSMIC_PALETTES));
}
