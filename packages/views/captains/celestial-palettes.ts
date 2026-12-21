import type { Palette } from "./celestial-sky-canvas";

/**
 * Version-two palettes. Each ramp walks one hue family in OKLCH from a mid-tone shadow
 * (L≈0.5, still visible on the darkest sky) to a near-white highlight (L≥0.92), with a
 * gentle hue shift so shadows cool and highlights warm.
 *
 * FROZEN with the `celestial2:` catalog: a palette is picked by scaling a random draw by
 * the list's length, so adding, removing or reordering a ramp (or editing a color)
 * changes saved avatars. New colors belong to a new catalog version; see
 * `celestial-archetypes.ts`.
 */
export const GAS_PALETTES: readonly Palette[] = [
  ["#a03e43", "#d6673f", "#f7a55f", "#ffe8c3"], // amber bands
  ["#99533b", "#cb8143", "#e9bc78", "#f9efc9"], // cream bands
  ["#973754", "#d55756", "#f99771", "#ffe2cb"], // rust bands
  ["#8f4280", "#d36086", "#fe9c8f", "#fee6d6"], // rose bands
  ["#584ea8", "#9c6fd3", "#dca3e5", "#ffe1f4"], // violet bands
  ["#066d90", "#0aa2b1", "#5ed5c5", "#cdfce1"], // teal bands
  ["#746a2f", "#a6923a", "#d6bc66", "#feeec1"], // olive bands
];

export const ICE_PALETTES: readonly Palette[] = [
  ["#286cab", "#36a5d5", "#7ed7ea", "#d4fbfa"], // cyan
  ["#027493", "#22abba", "#81ded6", "#d2fded"], // teal
  ["#4f5aac", "#6393db", "#96cbf4", "#d9f4ff"], // periwinkle
  ["#0a7e83", "#37b4a5", "#8ae3c0", "#dfffe4"], // mint
  ["#3357b1", "#4087de", "#78bff9", "#d8effe"], // azure
];

export const ROCK_PALETTES: readonly Palette[] = [
  ["#5c6375", "#848c9f", "#b2bbcb", "#e2e8f2"], // grey
  ["#785c52", "#a28572", "#ccb79f", "#f4ead5"], // beige
  ["#7c5149", "#aa7963", "#d1ac8e", "#f5e1c8"], // ochre
  ["#4d5f77", "#6f8aa0", "#9fb9c7", "#daebf1"], // slate
  ["#7b5865", "#a88085", "#d0aeab", "#f8e3dc"], // rose
];

export const STAR_PALETTES: readonly Palette[] = [
  ["#e56636", "#fd9320", "#ffcb70", "#fffad8"], // gold
  ["#d64938", "#f97c3d", "#ffba81", "#fff3e4"], // orange
  ["#c33d53", "#ef6856", "#fea982", "#ffeee2"], // red
  ["#6796c7", "#80c5c9", "#c4e5ca", "#fffdec"], // white
  ["#537bd9", "#5daaf2", "#8fd9ff", "#effbfe"], // blue
  ["#c25485", "#ef7e80", "#febc9f", "#fff7ef"], // rose
];

export const COSMIC_PALETTES: readonly Palette[] = [
  ["#5d4dbe", "#cd65be", "#ffa09d", "#ffebd5"], // violet dusk
  ["#385db8", "#1d9cdd", "#51d9f1", "#c8fff7"], // ocean glow
  ["#a5397e", "#eb616c", "#feaa77", "#ffedc8"], // coral bloom
  ["#2266a4", "#06a3c2", "#1de1d3", "#cafdda"], // aurora
  ["#7444b4", "#b96dd8", "#e9a1e3", "#ffe2f1"], // orchid
  ["#a6344f", "#e36040", "#ffa659", "#ffedc8"], // ember haze
  ["#066494", "#079db6", "#47d6cf", "#cafce5"], // lagoon
  ["#4158bd", "#8a7ceb", "#ccacf8", "#fae7ff"], // iris
];

/** Near-black first tone: the hole itself reads darker than the sky. */
export const LENS_PALETTES: readonly Palette[] = [
  ["#100605", "#e06d02", "#feb343", "#fff2c2"], // amber
  ["#0a0712", "#9c5cd3", "#da96ed", "#ffe0fb"], // violet
  ["#050913", "#048dd8", "#54cff5", "#ccfdff"], // blue
  ["#100607", "#e55745", "#ffa571", "#ffebd5"], // rose
];

/** Near-black first tone for the eclipsing disc. */
export const CORONA_PALETTES: readonly Palette[] = [
  ["#22110b", "#e58212", "#ffc762", "#fffad8"], // gold
  ["#101526", "#59b3c6", "#afe3c2", "#fdf9e3"], // pearl
  ["#1f101e", "#e15e8e", "#ffb1a3", "#fff3e9"], // rose
];

/** Surface ramps keyed by terrain: tone 3 is land or glow, tone 4 caps, clouds or sparks. */
export const TERRAIN_PALETTES: Record<"ocean" | "ice" | "lava" | "desert" | "jungle", readonly Palette[]> = {
  ocean: [
    ["#2552aa", "#0486d3", "#5dc879", "#d9f5fa"],
    ["#175d9b", "#0a96af", "#b2cb5c", "#dcf9f6"],
  ],
  ice: [
    ["#4167ad", "#54a2cd", "#95d7e7", "#e7f9ff"],
    ["#635a93", "#7498c6", "#a1d4e8", "#e6fafa"],
  ],
  lava: [
    ["#633f5f", "#b14e49", "#fd7933", "#ffe294"],
    ["#544272", "#bc3f53", "#fc6b33", "#ffd896"],
  ],
  desert: [
    ["#9c4438", "#d5753a", "#ebb25f", "#fbeabe"],
    ["#923945", "#c9593d", "#ed9658", "#fae1b8"],
  ],
  jungle: [
    ["#026266", "#25984d", "#9cc63a", "#daf6ef"],
    ["#1f637f", "#249c74", "#b5c242", "#f6f0ca"],
  ],
};

/** Every version-two ramp, for contrast tests. */
export const ALL_CELESTIAL_PALETTES: readonly Palette[] = [
  ...GAS_PALETTES,
  ...ICE_PALETTES,
  ...ROCK_PALETTES,
  ...STAR_PALETTES,
  ...COSMIC_PALETTES,
  ...LENS_PALETTES,
  ...CORONA_PALETTES,
  ...Object.values(TERRAIN_PALETTES).flat(),
];
