import {
  asteroidBelt,
  blackHole,
  galaxy,
  nebula,
  planetaryNebula,
  protoplanetaryDisk,
  supernovaRemnant,
} from "./celestial-deep-sky";
import {
  asteroid,
  crateredMoon,
  gasGiant,
  moonSystem,
  ringedGiant,
  ringedIceGiant,
  world,
} from "./celestial-planets";
import { createSkyCanvas, type CelestialSprite, type SkyCanvas } from "./celestial-sky-canvas";
import { binaryStar, comet, eclipse, pulsar, star, starCluster } from "./celestial-stars";

/**
 * Version two of the seeded catalog (`celestial2:` IDs): twenty archetypes, each with its
 * own shape knobs and palette family. Weights keep any single archetype under ~10% of
 * seeds. Saved IDs depend on this table, so append archetypes rather than reorder them.
 */
const ARCHETYPES: readonly (readonly [(sky: SkyCanvas) => CelestialSprite, number])[] = [
  [gasGiant, 5],
  [ringedGiant, 6],
  [ringedIceGiant, 5],
  [world, 8],
  [crateredMoon, 5],
  [asteroid, 4],
  [moonSystem, 5],
  [star, 5],
  [binaryStar, 5],
  [starCluster, 5],
  [eclipse, 4],
  [pulsar, 4],
  [comet, 5],
  [galaxy, 7],
  [nebula, 5],
  [planetaryNebula, 5],
  [blackHole, 5],
  [protoplanetaryDisk, 4],
  [asteroidBelt, 4],
  [supernovaRemnant, 4],
];

const TOTAL_WEIGHT = ARCHETYPES.reduce((sum, [, weight]) => sum + weight, 0);

export const CELESTIAL_ARCHETYPE_COUNT = ARCHETYPES.length;

export function generateCelestialSpriteV2(seed: number): CelestialSprite {
  const sky = createSkyCanvas(seed);
  let roll = sky.random() * TOTAL_WEIGHT;
  for (const [draw, weight] of ARCHETYPES) {
    roll -= weight;
    if (roll < 0) return draw(sky);
  }
  return ARCHETYPES[0]![0](sky);
}
