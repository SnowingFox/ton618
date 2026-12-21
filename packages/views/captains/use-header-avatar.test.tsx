import { describe, expect, test } from "bun:test";
import { act } from "react";
import { useCaptains, type CaptainAvatar } from "@ton618/core";
import { CAPTAIN_ID, useCaptainHookFixture } from "./captain-hook-fixtures";
import { headerAvatarPending, useHeaderAvatar } from "./use-header-avatar";

// The Settings header saves every pick at once (TON-337 review v2 M1, auto-save surface).
const fixture = useCaptainHookFixture();
const PLUM = "oklch(32% 0.081 337)";
const IRIS = "oklch(32% 0.092 298)";

// The captain list is seeded before the first render, so the card is always there.
function useHeader() {
  const captain = useCaptains().data!.find((c) => c.id === CAPTAIN_ID)!;
  return useHeaderAvatar(captain);
}

async function mountHeader(stored: CaptainAvatar | undefined, productionCache = false) {
  const box = await fixture.mount(useHeader, stored, { productionCache });
  return {
    get header() { return box.value; },
    remount: box.remount,
    close: box.unmountProbe,
  };
}

/** The most PATCHes ever waiting at once, sampled whenever the test checks. */
let peakInFlight = 0;
function sampleInFlight() {
  peakInFlight = Math.max(peakInFlight, fixture.state.held.length);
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

describe("Settings header writes in quick succession (TON-337 review v3 M3)", () => {
  const SATURN: CaptainAvatar = { kind: "pixel", value: "saturn", background: PLUM };
  const NEPTUNE: CaptainAvatar = { kind: "pixel", value: "neptune", background: PLUM };

  test("an earlier save's refresh never replaces a newer pick", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    fixture.state.holdPatches = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await act(async () => box.header.onChange(SATURN));
    expect(box.header.shown.value).toBe("saturn");
    // Neptune lands and the captain list refetches while Saturn is still pending.
    await fixture.settleHeld();
    expect(box.header.shown.value).toBe("saturn");
    await act(async () => box.header.onBackgroundChange(IRIS));
    expect(box.header.shown).toEqual({ ...SATURN, background: IRIS });
    while (fixture.state.held.length) await fixture.settleHeld();
    await fixture.flush();
    while (fixture.state.held.length) await fixture.settleHeld();
    // Every write that left carried the latest body; the server ends on Saturn with Iris.
    const sent = fixture.state.patches.map((p) => p.avatar as CaptainAvatar);
    expect(sent.at(-1)).toEqual({ ...SATURN, background: IRIS });
    expect(sent.some((a) => a.value === "neptune" && a.background === IRIS)).toBe(false);
    expect(fixture.state.serverAvatar).toEqual({ ...SATURN, background: IRIS });
    expect(box.header.shown).toEqual({ ...SATURN, background: IRIS });
  });

  test("only one write is in flight; the latest pending pick wins", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    fixture.state.holdPatches = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await act(async () => box.header.onChange(SATURN));
    await act(async () => box.header.onBackgroundChange(IRIS));
    await fixture.flush();
    expect(fixture.state.held).toHaveLength(1);
    await fixture.settleHeld();
    await fixture.flush();
    expect(fixture.state.held).toHaveLength(1);
    expect(fixture.state.held[0]!.body).toEqual({ avatar: { ...SATURN, background: IRIS } });
    await fixture.settleHeld();
    expect(fixture.state.patches.map((p) => (p.avatar as CaptainAvatar).value)).toEqual(["neptune", "saturn"]);
    expect(fixture.state.serverAvatar).toEqual({ ...SATURN, background: IRIS });
  });

  test("the pick stays on screen until the refreshed card catches up (no flash back)", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    fixture.state.holdPatches = true;
    fixture.state.holdLists = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await fixture.flush();
    await fixture.settleHeld();
    // The write landed but the list refetch is still out: keep showing Neptune.
    expect(box.header.shown).toEqual(NEPTUNE);
    fixture.state.holdPatches = false;
    await act(async () => box.header.onBackgroundChange(IRIS));
    await fixture.flush();
    expect(fixture.state.patches.at(-1)).toEqual({ avatar: { ...NEPTUNE, background: IRIS } });
    await fixture.releaseLists();
    await fixture.releaseLists();
    expect(box.header.shown).toEqual({ ...NEPTUNE, background: IRIS });
    expect(box.header.saved).toEqual({ ...NEPTUNE, background: IRIS });
  });

  test("closing Settings while a write is in flight still saves the queued pick", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    fixture.state.holdPatches = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await act(async () => box.header.onChange(SATURN));
    await fixture.flush();
    await act(async () => fixture.state.roots.at(-1)!.unmount());
    fixture.state.roots.pop();
    fixture.state.holdPatches = false;
    await fixture.settleHeld();
    await fixture.flush();
    expect(fixture.state.patches.map((p) => (p.avatar as CaptainAvatar).value)).toEqual(["neptune", "saturn"]);
    expect(fixture.state.serverAvatar).toEqual(SATURN);
  });

  test("a failed save falls back to what the server has, then later picks still work", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    fixture.state.holdPatches = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await fixture.flush();
    await fixture.settleHeld("fail");
    expect(box.header.shown.background).toBe(PLUM);
    expect(box.header.shown.value).toMatch(/^celestial2:/);
    fixture.state.holdPatches = false;
    await act(async () => box.header.onBackgroundChange(IRIS));
    await fixture.flush();
    expect(fixture.state.patches.at(-1)).toEqual({ avatar: { kind: "pixel", value: "sleepy", background: IRIS } });
  });
});

describe("one writer per captain across header mounts (TON-337 review v4 M4)", () => {
  const NEPTUNE: CaptainAvatar = { kind: "pixel", value: "neptune", background: PLUM };
  const SATURN: CaptainAvatar = { kind: "pixel", value: "saturn", background: PLUM };
  const MARS: CaptainAvatar = { kind: "pixel", value: "mars", background: PLUM };

  async function drainAll() {
    for (let i = 0; i < 8; i++) {
      await fixture.flush();
      sampleInFlight();
      if (!fixture.state.held.length) break;
      await fixture.settleHeld();
    }
  }

  for (const how of ["pane switch", "close and reopen"] as const) {
    test(`${how}: a pick after remounting wins over the older queue`, async () => {
      peakInFlight = 0;
      const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
      fixture.state.holdPatches = true;
      await act(async () => box.header.onChange(NEPTUNE));
      await act(async () => box.header.onChange(SATURN));
      await fixture.flush();
      sampleInFlight();
      if (how === "close and reopen") await box.close();
      await box.remount();
      // The new header shows the pending choice, not the last fetched card.
      expect(box.header.shown).toEqual(SATURN);
      await act(async () => box.header.onChange(MARS));
      expect(box.header.shown).toEqual(MARS);
      await drainAll();
      expect(peakInFlight).toBe(1);
      const sent = fixture.state.patches.map((p) => (p.avatar as CaptainAvatar).value);
      expect(sent).toEqual(["neptune", "mars"]);
      expect(fixture.state.serverAvatar).toEqual(MARS);
      expect(box.header.shown).toEqual(MARS);
    });

    test(`${how}: a sky after remounting builds on the pending body`, async () => {
      peakInFlight = 0;
      const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
      fixture.state.holdPatches = true;
      await act(async () => box.header.onChange(NEPTUNE));
      await act(async () => box.header.onChange(SATURN));
      await fixture.flush();
      if (how === "close and reopen") await box.close();
      await box.remount();
      await act(async () => box.header.onBackgroundChange(IRIS));
      await drainAll();
      expect(peakInFlight).toBe(1);
      expect(fixture.state.patches.at(-1)).toEqual({ avatar: { ...SATURN, background: IRIS } });
      expect(fixture.state.serverAvatar).toEqual({ ...SATURN, background: IRIS });
      expect(box.header.shown).toEqual({ ...SATURN, background: IRIS });
    });
  }

  test("closing with a pick queued and never reopening still saves the latest pick", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    fixture.state.holdPatches = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await act(async () => box.header.onChange(SATURN));
    await act(async () => box.header.onChange(MARS));
    await fixture.flush();
    await box.close();
    await drainAll();
    expect(fixture.state.patches.map((p) => (p.avatar as CaptainAvatar).value)).toEqual(["neptune", "mars"]);
    expect(fixture.state.serverAvatar).toEqual(MARS);
  });

  test("a failed write after reopening falls back and keeps working", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    fixture.state.holdPatches = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await fixture.flush();
    await box.remount();
    expect(box.header.shown).toEqual(NEPTUNE);
    await fixture.settleHeld("fail");
    expect(box.header.shown.value).toMatch(/^celestial2:/);
    expect(headerAvatarPending(CAPTAIN_ID)).toBe(false);
    fixture.state.holdPatches = false;
    await act(async () => box.header.onChange(SATURN));
    await fixture.flush();
    expect(fixture.state.patches.at(-1)).toEqual({ avatar: SATURN });
  });

  test("once the card catches up the shared state is released", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    await act(async () => box.header.onChange(NEPTUNE));
    await fixture.flush();
    await fixture.releaseLists();
    expect(headerAvatarPending(CAPTAIN_ID)).toBe(false);
    expect(box.header.shown).toEqual(NEPTUNE);
  });
});

describe("an acknowledged write hands control back to the card (TON-337 review v5 M5)", () => {
  const NEPTUNE: CaptainAvatar = { kind: "pixel", value: "neptune", background: PLUM };
  const MARS: CaptainAvatar = { kind: "pixel", value: "mars", background: PLUM };

  test("close during a write, change the avatar elsewhere, reopen: the card wins", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    fixture.state.holdPatches = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await fixture.flush();
    await box.close();
    // Neptune is acknowledged while Settings is closed; nothing newer was picked.
    await fixture.settleHeld();
    expect(headerAvatarPending(CAPTAIN_ID)).toBe(false);
    // Another editor saves Mars; the next list load returns it.
    fixture.state.holdPatches = false;
    fixture.state.serverAvatar = MARS;
    await fixture.refetchCaptains();
    await box.remount();
    expect(box.header.shown).toEqual(MARS);
    await act(async () => box.header.onBackgroundChange(IRIS));
    await fixture.flush();
    expect(fixture.state.patches.at(-1)).toEqual({ avatar: { ...MARS, background: IRIS } });
  });

  test("the acknowledged pick shows at once, without waiting for the list refresh", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM });
    fixture.state.holdLists = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await fixture.flush();
    await fixture.flush();
    expect(headerAvatarPending(CAPTAIN_ID)).toBe(false);
    expect(box.header.shown).toEqual(NEPTUNE);
    await fixture.releaseLists();
    expect(box.header.shown).toEqual(NEPTUNE);
  });
});

describe("a quick reopen still fetches a change made elsewhere (TON-337 review v6 M5)", () => {
  const NEPTUNE: CaptainAvatar = { kind: "pixel", value: "neptune", background: PLUM };
  const MARS: CaptainAvatar = { kind: "pixel", value: "mars", background: PLUM };

  test("production cache timing, no observers while closed, no forced refetch", async () => {
    const box = await mountHeader({ kind: "pixel", value: "sleepy", background: PLUM }, true);
    fixture.state.holdPatches = true;
    await act(async () => box.header.onChange(NEPTUNE));
    await fixture.flush();
    await box.close();
    await fixture.settleHeld();
    expect(headerAvatarPending(CAPTAIN_ID)).toBe(false);
    // Another editor saves Mars while Settings is closed; nobody refetches by hand.
    fixture.state.holdPatches = false;
    fixture.state.serverAvatar = MARS;
    const getsBefore = fixture.state.listGets;
    await box.remount();
    await fixture.settleCaptains();
    // The save left the list stale, so reopening fetches it on its own and shows Mars.
    expect(fixture.state.listGets).toBeGreaterThan(getsBefore);
    expect(box.header.shown).toEqual(MARS);
    await act(async () => box.header.onBackgroundChange(IRIS));
    await fixture.flush();
    expect(fixture.state.patches.at(-1)).toEqual({ avatar: { ...MARS, background: IRIS } });
  });
});
