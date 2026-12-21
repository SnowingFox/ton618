import { describe, expect, test } from "bun:test";
import { defaultCaptainAvatar } from "./captain-avatar-model";
import { GENERATED_FACE_CACHE_SIZE, generatedFaceCacheSize, getPixelFace } from "./pixel-faces";

// TON-337 L1: a long captain, crew or workstream list re-renders every tile. Each pass
// must reuse the same compiled face object instead of regenerating it.
describe("generated face cache", () => {
  test("holds a long list across repeated passes", () => {
    expect(GENERATED_FACE_CACHE_SIZE).toBeGreaterThanOrEqual(1024);
    for (const rows of [128, 129, 500, 1000]) {
      const ids = Array.from({ length: rows }, (_, i) => defaultCaptainAvatar(`list-${rows}-${i}`).value);
      const first = ids.map((id) => getPixelFace(id));
      const second = ids.map((id) => getPixelFace(id));
      second.forEach((face, i) => expect(face).toBe(first[i]));
    }
  });

  test("a hit refreshes recency, so the visible list survives a burst of new seeds", () => {
    const visible = Array.from({ length: 64 }, (_, i) => defaultCaptainAvatar(`visible-${i}`).value);
    const faces = visible.map((id) => getPixelFace(id));
    for (let i = 0; i < GENERATED_FACE_CACHE_SIZE; i++) {
      if (i % 50 === 0) visible.forEach((id) => getPixelFace(id));
      getPixelFace(defaultCaptainAvatar(`typing-${i}`).value);
    }
    visible.forEach((id, i) => expect(getPixelFace(id)).toBe(faces[i]));
  });

  test("caps its size and evicts the least recently used face", () => {
    const first = defaultCaptainAvatar("evict-first").value;
    const second = defaultCaptainAvatar("evict-second").value;
    const firstFace = getPixelFace(first);
    const secondFace = getPixelFace(second);
    // Fill the rest of the cache, touching `first` so `second` is the oldest entry.
    for (let i = 0; i < GENERATED_FACE_CACHE_SIZE; i++) {
      if (i === GENERATED_FACE_CACHE_SIZE - 2) getPixelFace(first);
      getPixelFace(defaultCaptainAvatar(`evict-fill-${i}`).value);
    }
    expect(generatedFaceCacheSize()).toBe(GENERATED_FACE_CACHE_SIZE);
    // `first` was refreshed, so it is the same object; `second` was evicted and regenerates.
    expect(getPixelFace(first)).toBe(firstFace);
    const regenerated = getPixelFace(second);
    expect(regenerated).not.toBe(secondFace);
    expect(regenerated).toEqual(secondFace);
    expect(generatedFaceCacheSize()).toBe(GENERATED_FACE_CACHE_SIZE);
  });
});
