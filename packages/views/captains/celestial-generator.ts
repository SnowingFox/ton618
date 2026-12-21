/** Version one of the seeded pixel catalog. Keep the draw order stable for saved IDs. */
type Palette = readonly [string, string, string, string];

const gas: Palette[] = [
  ["#a9544a", "#e68851", "#ffca80", "#fff4cd"],
  ["#5846ad", "#9570e6", "#e6a3ec", "#ffeddc"],
  ["#236696", "#429fc6", "#78e0de", "#dcfff0"],
  ["#943f66", "#e97085", "#ffac91", "#ffefba"],
  ["#344bab", "#567beb", "#79caff", "#dcfaff"],
];

const cosmic: Palette[] = [
  ["#5948b2", "#ad72ff", "#fface0", "#fff4cb"],
  ["#2857a9", "#5090ed", "#65e3f3", "#defeff"],
  ["#853568", "#e26497", "#ffa991", "#fff4c3"],
  ["#325590", "#3db9bc", "#9eefcd", "#fff7cc"],
  ["#6541ad", "#a469d5", "#f396cd", "#aeffee"],
];

const crusts = [
  { label: "Ocean world", palette: ["#2348a6", "#338ef1", "#63dfaa", "#e3fffa"] },
  { label: "Ice world", palette: ["#3f65c5", "#5cb4e7", "#98e4f0", "#efffff"] },
  { label: "Volcanic world", palette: ["#913f55", "#cb5041", "#ff924e", "#ffdd9c"] },
  { label: "Desert world", palette: ["#aa4c46", "#e68355", "#ffc176", "#ffecb1"] },
  { label: "Cratered world", palette: ["#576182", "#8596b7", "#bfcfe1", "#f7f5ed"] },
] as const;

const lenses: Palette[] = [
  ["#04040b", "#ce542c", "#ffab41", "#fff1ad"],
  ["#030310", "#7741bf", "#cf83ff", "#ffdefb"],
  ["#030613", "#385ad8", "#5fcaff", "#e8ffff"],
];

const stars: Palette[] = [
  ["#eb6328", "#ff9d25", "#ffd647", "#fff6bf"],
  ["#bf4369", "#f97973", "#ffbd86", "#fff9d8"],
  ["#4a64cd", "#62adff", "#92ebff", "#fcffff"],
];

const tau = Math.PI * 2;
const center = 7.5;
const distance = Math.hypot;

export function generateCelestialSprite(seed: number) {
  // Local PRNG so rendering order, SSR and multiple previews never affect one another.
  function random() {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    return seed / 4294967296;
  }
  const pick = <T>(options: readonly T[]): T => options[Math.floor(random() * options.length)]!;
  const grid = Array.from({ length: 16 }, () => Array<number>(16).fill(0));
  const put = (x: number, y: number, tone: number) => {
    const col = Math.round(x + center);
    const row = Math.round(y + center);
    if (col >= 1 && col <= 14 && row >= 1 && row <= 14) grid[row]![col] = tone;
  };
  const paint = (shade: (x: number, y: number, r: number) => number) => {
    for (let y = -6.5; y <= 6.5; y++) {
      for (let x = -6.5; x <= 6.5; x++) {
        const tone = shade(x, y, distance(x, y));
        if (tone) put(x, y, tone);
      }
    }
  };
  const result = (label: string, palette: Palette) => ({
    label,
    palette,
    rows: grid.map((row) => row.map((tone) => tone || ".").join("")),
  });
  function stardust(count: number) {
    for (let i = 0; i < count; i++) {
      const x = pick([-1, 1]) * (3.5 + Math.floor(random() * 3));
      const y = pick([-1, 1]) * (3.5 + Math.floor(random() * 3));
      if (!grid[y + center]![x + center]) put(x, y, pick([2, 3, 4]));
    }
  }

  function giant() {
    const tilt = pick([-0.72, -0.45, -0.29, 0.35, 0.58, 0.91]);
    const depth = 1.65 + random() * 0.85;
    const double = random() < 0.35;
    const bands = Array.from({ length: 11 }, () => pick([0, 0, 0, 1, -1]));
    const phase = random() * tau;
    const slope = random() * 0.42 - 0.21;
    paint((x, y, r) => {
      const v = y * Math.cos(tilt) - x * Math.sin(tilt);
      if (r > 4.95) return 0;
      if (v > depth - 0.3 && v < depth + 1.15) return 1;
      const band = Math.round(y + x * slope + 0.5 * Math.sin(x * 0.53 + phase)) + 5;
      const light = 2.85 - (x + y) * 0.17 - r * r * 0.021;
      return Math.min(4, Math.max(1, Math.round(light + (bands[band] ?? 0))));
    });
    // Trace both arcs with subpixel steps so even near-vertical rings stay connected.
    function ring(radius: number, height: number, inner: boolean) {
      for (let i = 0; i <= 100; i++) {
        const angle = tau * i / 100;
        const u = radius * Math.cos(angle);
        const v = height * Math.sin(angle);
        if (v < 0 && distance(u, v) < 5) continue;
        const x = u * Math.cos(tilt) - v * Math.sin(tilt);
        const y = u * Math.sin(tilt) + v * Math.cos(tilt);
        put(x, y, v < 0 ? 2 : inner ? 3 : 4);
      }
    }
    if (double) ring(5.7, 1.1, true);
    ring(6.95, double ? 2.9 : depth, false);
    return result("Ringed giant", pick(gas));
  }

  function world() {
    const terrain = pick(crusts);
    const [a, b, c] = [random() * tau, random() * tau, random() * tau];
    const size = 0.65 + random() * 0.45;
    const cap = pick([4.65, 5.1, 5.35]);
    const ocean = terrain.label === "Ocean world";
    const volcanic = terrain.label === "Volcanic world";
    paint((x, y, r) => {
      if (r > 6) return 0;
      const height = Math.sin(x * size + a) + Math.cos(y * 1.1 + b)
        + Math.sin((x - y) * 0.68 + c) + 0.55 * Math.sin(x * 1.8 + y * 1.6 + a);
      const shade = x + y + r * 0.45;
      if (!volcanic && Math.abs(y) > cap + 0.2 * height) return 4;
      if (ocean) return height > 0.62 ? 3 : shade > 3 ? 1 : 2;
      if (volcanic) return Math.abs(height) < 0.38 ? 3 : shade > 2 ? 1 : 2;
      return Math.max(1, Math.min(4, Math.round(2.8 - shade * 0.2 + height * 0.45)));
    });
    if (ocean) {
      put(-3.5, -1.5, 4);
      put(-2.5, -1.5, 4);
      put(3.5, 1.5, 4);
    }
    if (volcanic) put(-1.5, -2.5, 4);
    if (terrain.label === "Cratered world") {
      for (const offset of [0, tau / 3, 2 * tau / 3]) {
        const x = 3.3 * Math.cos(a + offset);
        const y = 3.3 * Math.sin(a + offset);
        const radius = 1 + random() * 0.78;
        paint((u, v) => distance(x - u, y - v) < radius ? (v < y + 0.3 ? 1 : 3) : 0);
      }
    }
    if (random() < 0.52) {
      const side = pick([-1, 1]);
      put(side * 5.5, -6.5, 4);
      put(side * 6.5, -5.5, 2);
      put(side * 5.5, -5.5, 3);
    }
    return result(terrain.label, terrain.palette);
  }

  function galaxy() {
    const angle = random() * Math.PI;
    const arms = pick([2, 2, 3]);
    const bar = arms === 2 && random() < 0.4 ? 2.1 : 0.8;
    const spin = pick([-1, 1]) * (0.49 + random() * 0.28);
    const squash = 0.68 + random() * 0.3;
    stardust(5);
    for (let i = 0; i < arms; i++) {
      for (let r = 6.6; r > 0; r -= 0.075) {
        const turn = i * tau / arms + Math.max(0, r - bar) * spin;
        const u = Math.cos(turn) * r;
        const v = Math.sin(turn) * r * squash;
        const x = u * Math.cos(angle) - v * Math.sin(angle);
        const y = u * Math.sin(angle) + v * Math.cos(angle);
        if (r < 5.3) put(x * 1.19, y * 1.19, 1);
        put(x, y, r > 5.9 ? 1 : r > 4.4 ? 2 : 3);
      }
    }
    paint((_x, _y, r) => r < 1 ? 4 : r < 2 ? 3 : 0);
    return result(bar > 2 ? "Barred galaxy" : "Spiral galaxy", pick(cosmic));
  }

  function nebula() {
    const angle = random() * Math.PI;
    const phase = random() * tau;
    const bend = 1 + random() * 1.6;
    paint((x, y, r) => {
      const u = x * Math.cos(angle) + y * Math.sin(angle);
      const v = y * Math.cos(angle) - x * Math.sin(angle);
      const filament = Math.abs(v - bend * Math.sin(u * 0.65 + phase));
      const noise = 0.45 * Math.sin(1.4 * x - y + phase) + random() * 1.1;
      const density = 3.8 - filament * 0.65 - r * r * 0.058 + noise;
      return Math.max(0, Math.min(4, Math.floor(density)));
    });
    stardust(8);
    put(-1.5, 0.5, 4);
    put(2.5, -2.5, 4);
    const palette = pick(cosmic);
    return result(palette === cosmic[1] ? "Reflection nebula" : "Emission nebula", palette);
  }

  function blackHole() {
    const slope = pick([-0.42, -0.24, -0.1, 0.14, 0.31, 0.46]);
    const jets = random() < 0.42;
    const radius = 3.6 + random() * 0.8;
    paint((x, y, r) => {
      const v = y - slope * x - 0.57 * (1 - x * x / 42);
      if (jets && Math.abs(x + slope * y) < 0.65 && r > radius) return r > 6 ? 2 : 3;
      if (Math.abs(v) < 0.51) return x < 4 ? 4 : 3;
      if (v > 0 && v < 1.5 && r < 6.9) return 3;
      if (r < radius - 0.36) return 1;
      if (r < radius + 0.32) return v < -2 ? 4 : 3;
      if (r < radius + 1.12 || (Math.abs(v) < 1.55 && r < 7)) return 2;
      return 0;
    });
    return result(jets ? "Quasar" : "Black hole", pick(lenses));
  }

  function star(binary: boolean) {
    const angle = random() * Math.PI;
    const rays = pick([6, 8, 10]);
    const x = binary ? 3.2 * Math.cos(angle) : 0;
    const y = binary ? 3.2 * Math.sin(angle) : 0;
    paint((u, v) => {
      const side = u * x + v * y >= 0 ? 1 : -1;
      const dx = u - side * x;
      const dy = v - side * y;
      const r = distance(dx, dy) / (binary ? 0.55 : 1);
      const flare = Math.cos(rays * Math.atan2(dy, dx) + angle);
      if (r > 5.4 + flare * 1.25) return 0;
      return r < 2.6 ? 4 : r < 4 ? 3 : r < 4.8 ? 2 : 1;
    });
    stardust(3);
    return result(binary ? "Binary star" : "Star", pick(stars));
  }

  function comet() {
    const side = pick([-1, 1]);
    const angle = 0.45 + random() * 0.55;
    const curve = random() * 0.04 - 0.02;
    stardust(4);
    paint((x, y) => {
      const a = x * side + 3;
      const b = y - 3;
      const u = a * Math.cos(angle) - b * Math.sin(angle);
      const v = b * Math.cos(angle) + a * Math.sin(angle) - curve * u * u;
      const r = distance(a, b);
      if (r < 1.65) return 4;
      if (r < 2.75) return r < 2 ? 3 : 2;
      if (u < 0 || u > 12) return 0;
      const d = Math.abs(v);
      if (d < 1.5 - 0.078 * u) return u > 7 ? 2 : 3;
      if (Math.abs(d - 2 - u * 0.07) < 0.55 && u < 10) return 1;
      return 0;
    });
    return result("Comet", pick(cosmic));
  }

  function pulsar() {
    const angle = random() * Math.PI;
    const width = 1.2 + random() * 0.6;
    paint((x, y, r) => {
      const u = x * Math.cos(angle) + y * Math.sin(angle);
      const v = y * Math.cos(angle) - x * Math.sin(angle);
      if (r < 1.5) return 4;
      if (Math.abs(u) < 0.66) return r > 5.5 ? 2 : 3;
      if (r < 2.5) return 3;
      const ring = distance(u / 5.4, v / width);
      return Math.abs(ring - 1) < 0.32 ? (v > 0 ? 2 : 1) : 0;
    });
    stardust(3);
    return result("Pulsar", pick(cosmic));
  }

  switch (Math.floor(random() * 16)) {
    case 0: case 1: case 2: return giant();
    case 3: case 4: case 5: case 6: return world();
    case 7: case 8: return galaxy();
    case 9: case 10: return nebula();
    case 11: case 12: return blackHole();
    case 13: return star(random() < 0.5);
    case 14: return comet();
    default: return pulsar();
  }
}
