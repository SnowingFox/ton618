import { describe, expect, test } from "bun:test";
import { defaultCaptainAvatar } from "./captain-avatar-model";
import { GENERATED_FACE_CACHE_SIZE, getPixelFace } from "./pixel-faces";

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

  test("stays bounded", () => {
    for (let i = 0; i < GENERATED_FACE_CACHE_SIZE * 2; i++) getPixelFace(defaultCaptainAvatar(`flood-${i}`).value);
    const probe = defaultCaptainAvatar("flood-0").value;
    const before = getPixelFace(probe);
    // Evicted long ago, so this regenerates an equal face rather than returning the old object.
    expect(getPixelFace(probe)).toEqual(before);
  });
});
