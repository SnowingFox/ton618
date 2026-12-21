import { describe, expect, test } from "bun:test";
import { act } from "react";
import { useCaptains, type CaptainAvatar } from "@ton618/core";
import { CAPTAIN_ID, useCaptainHookFixture } from "./captain-hook-fixtures";
import { useHeaderAvatar } from "./use-header-avatar";

// The Settings header saves every pick at once (TON-337 review v2 M1, auto-save surface).
const fixture = useCaptainHookFixture();
const PLUM = "oklch(32% 0.081 337)";
const IRIS = "oklch(32% 0.092 298)";

// The captain list is seeded before the first render, so the card is always there.
function useHeader() {
  const captain = useCaptains().data!.find((c) => c.id === CAPTAIN_ID)!;
  return useHeaderAvatar(captain);
}

async function mountHeader(stored: CaptainAvatar | undefined) {
  const box = await fixture.mount(useHeader, stored);
  return { get header() { return box.value; } };
}

describe("Settings header avatar", () => {
  for (const value of ["sleepy", "unlisted-id", "saturn"]) {
    const stored: CaptainAvatar = { kind: "pixel", value, background: PLUM };

    test(`${value}: clicking the selected sky saves nothing`, async () => {
      const box = await mountHeader(stored);
      await act(async () => box.header.onBackgroundChange(PLUM));
      expect(await fixture.flush()).toEqual([]);
    });

    test(`${value}: a new sky saves the stored body with that sky`, async () => {
      const box = await mountHeader(stored);
      await act(async () => box.header.onBackgroundChange(IRIS));
      expect(await fixture.flush()).toEqual([{ avatar: { kind: "pixel", value, background: IRIS } }]);
      expect(box.header.shown.background).toBe(IRIS);
    });
  }

  test("a second click on a sky just picked saves nothing (the card refetches later)", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    await act(async () => box.header.onBackgroundChange(IRIS));
    await act(async () => box.header.onBackgroundChange(IRIS));
    expect(await fixture.flush()).toEqual([{ avatar: { kind: "pixel", value: "sleepy", background: IRIS } }]);
  });

  test("a face pick saves that face", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    const neptune: CaptainAvatar = { kind: "pixel", value: "neptune", background: PLUM };
    await act(async () => box.header.onChange(neptune));
    expect(await fixture.flush()).toEqual([{ avatar: neptune }]);
  });

  test("it previews the seeded body for a legacy id", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    expect(box.header.shown.value).toMatch(/^celestial2:[0-9a-f]{8}$/);
    expect(box.header.shown.background).toBe(PLUM);
  });
});
