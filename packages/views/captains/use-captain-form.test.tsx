import { describe, expect, test } from "bun:test";
import * as React from "react";
import { act } from "react";
import { useComposerStore, type CaptainAvatar } from "@ton618/core";
import { CAPTAIN_ID, DOM_KEYS, useCaptainHookFixture } from "./captain-hook-fixtures";
import { useCaptainForm } from "./use-captain-form";

/*
 * Mounts the real edit hook with a seeded captain list and captures the PATCH it sends
 * (TON-337): a stored avatar the editor didn't touch must go back exactly as stored.
 */

type Form = ReturnType<typeof useCaptainForm>;
const fixture = useCaptainHookFixture();

async function mountEditForm(
  avatar: CaptainAvatar | undefined,
  deferred: boolean,
  beforeLoad?: (form: Form) => void,
) {
  const box = await fixture.mount(() => useCaptainForm(CAPTAIN_ID), avatar, { deferred, beforeLoad });
  expect(box.value.existing?.id).toBe(CAPTAIN_ID);
  return { get form() { return box.value; } };
}

async function submit(box: { form: Form }) {
  await act(async () => {
    box.form.submit();
  });
  const patches = await fixture.flush();
  expect(patches).toHaveLength(1);
  return patches[0]!;
}

const STORED: [string, CaptainAvatar | undefined][] = [
  ["legacy robot id", { kind: "pixel", value: "sleepy", background: "oklch(18% 0.003 286)" }],
  ["unlisted pixel id", { kind: "pixel", value: "unlisted-id", background: "oklch(32% 0.085 261)" }],
  ["first-catalog seed", { kind: "pixel", value: "celestial:734f216c", background: "oklch(23% 0.047 268)" }],
  ["curated preset", { kind: "pixel", value: "saturn", background: "oklch(32% 0.081 337)" }],
  ["no saved avatar", undefined],
];

describe("useCaptainForm keeps the stored avatar on unrelated edits (TON-337 M1)", () => {
  for (const deferred of [false, true]) {
    const when = deferred ? "after the captain loads late" : "when the captain is already loaded";
    for (const [kind, stored] of STORED) {
      test(`${kind}: a description-only save leaves the avatar out of the PATCH ${when}`, async () => {
        const box = await mountEditForm(stored, deferred);
        await act(async () => box.form.setDescription("Ships the fleet, now with moons"));
        const patch = await submit(box);
        expect(patch.description).toBe("Ships the fleet, now with moons");
        // The server only assigns `avatar` when present, so the stored value survives as is.
        expect("avatar" in patch).toBe(false);
        expect("captainAvatar" in patch).toBe(false);
      });
    }

    test(`a deliberate avatar pick still saves ${when}`, async () => {
      const box = await mountEditForm(STORED[0]![1], deferred);
      const picked: CaptainAvatar = { kind: "pixel", value: "neptune", background: "oklch(32% 0.092 298)" };
      await act(async () => box.form.avatarDraft.onChange(picked));
      const patch = await submit(box);
      expect(patch.avatar).toEqual(picked);
    });

    test(`Match name on an edited captain still saves ${when}`, async () => {
      const box = await mountEditForm(STORED[3]![1], deferred);
      await act(async () => box.form.avatarDraft.onMatchName());
      const patch = await submit(box);
      expect((patch.avatar as CaptainAvatar).value).toMatch(/^celestial2:[0-9a-f]{8}$/);
      expect((patch.avatar as CaptainAvatar).background).toBe("oklch(32% 0.081 337)");
    });
  }

  test("the editor previews the captain's seeded body without touching the stored value", async () => {
    const box = await mountEditForm(STORED[0]![1], false);
    expect(box.form.avatarDraft.avatar.value).toMatch(/^celestial2:[0-9a-f]{8}$/);
    expect(box.form.avatarDraft.avatar.background).toBe("oklch(18% 0.003 286)");
    expect(box.form.existing?.captainAvatar?.value).toBe("sleepy");
  });
});

const PLUM = "oklch(32% 0.081 337)";
const IRIS = "oklch(32% 0.092 298)";
const NEPTUNE: CaptainAvatar = { kind: "pixel", value: "neptune", background: IRIS };

// The composer's last project and device are for new work. Filled into a captain that has none, they
// would show as its own, and decide where it may run (TON-369).
describe("editing starts from the captain, not from what the composer remembers", () => {
  for (const deferred of [false, true]) {
    test(deferred ? "after a late load" : "when loaded", async () => {
      const composer = useComposerStore.getState();
      composer.setSelectedProjectId("other-project");
      composer.setSelectedTargetId("other-device");
      try {
        const box = await mountEditForm(undefined, deferred);
        expect(box.form.projectId).toBe("__none__");
        expect(box.form.runtimeValue).not.toContain("other-device");
        await act(async () => box.form.setName("Renamed"));
        expect(await submit(box)).toEqual({ name: "Renamed" });
      } finally {
        composer.setSelectedProjectId(null);
        composer.setSelectedTargetId(null);
      }
    });
  }
});

describe("sky-only edits keep the stored body (TON-337 review v2 M1)", () => {
  const stored = (value: string): CaptainAvatar => ({ kind: "pixel", value, background: PLUM });
  for (const deferred of [false, true]) {
    const when = deferred ? "after a late load" : "when loaded";
    for (const value of ["sleepy", "unlisted-id", "saturn", "celestial:734f216c"]) {
      test(`${value}: re-clicking the selected sky sends nothing ${when}`, async () => {
        const box = await mountEditForm(stored(value), deferred);
        await act(async () => box.form.avatarDraft.onBackgroundChange?.(PLUM));
        const patch = await submit(box);
        expect("avatar" in patch).toBe(false);
      });

      test(`${value}: a new sky changes only the background ${when}`, async () => {
        const box = await mountEditForm(stored(value), deferred);
        await act(async () => box.form.avatarDraft.onBackgroundChange?.(IRIS));
        const patch = await submit(box);
        expect(patch.avatar).toEqual({ kind: "pixel", value, background: IRIS });
      });
    }

    test(`a sky change after a deliberate body pick keeps the picked body ${when}`, async () => {
      const box = await mountEditForm(stored("sleepy"), deferred);
      await act(async () => box.form.avatarDraft.onChange({ kind: "pixel", value: "neptune", background: PLUM }));
      await act(async () => box.form.avatarDraft.onBackgroundChange?.(IRIS));
      const patch = await submit(box);
      expect(patch.avatar).toEqual(NEPTUNE);
    });
  }

  test("a sky change on a captain with no saved avatar keeps the default drawing", async () => {
    const box = await mountEditForm(undefined, false);
    const shown = box.form.avatarDraft.avatar.value;
    await act(async () => box.form.avatarDraft.onBackgroundChange?.(IRIS));
    const patch = await submit(box);
    expect(patch.avatar).toEqual({ kind: "pixel", value: shown, background: IRIS });
  });
});

describe("a pick made before the captain loads survives hydration (TON-337 review v2 M2)", () => {
  test("Neptune chosen while the list is in flight is saved", async () => {
    const box = await mountEditForm(stored0(), true, (form) => form.avatarDraft.onChange(NEPTUNE));
    expect(box.form.avatarDraft.avatar).toEqual(NEPTUNE);
    const patch = await submit(box);
    expect(patch.avatar).toEqual(NEPTUNE);
  });

  test("a sky chosen while the list is in flight applies to the stored body", async () => {
    const box = await mountEditForm(stored0(), true, (form) => form.avatarDraft.onBackgroundChange?.(IRIS));
    const patch = await submit(box);
    expect(patch.avatar).toEqual({ kind: "pixel", value: "sleepy", background: IRIS });
  });

  test("untouched, hydration still shows the stored captain", async () => {
    const box = await mountEditForm(stored0(), true);
    expect(box.form.avatarDraft.avatar.background).toBe("oklch(18% 0.003 286)");
    expect(box.form.avatarDraft.avatar.value).toMatch(/^celestial2:/);
  });
});

function stored0(): CaptainAvatar {
  return { ...STORED[0]![1]! };
}

test("the act environment flag is restored for later suites (TON-337 review v2 L3)", () => {
  expect(DOM_KEYS).toContain("IS_REACT_ACT_ENVIRONMENT");
});

describe("new drafts keep following the name (no stored base)", () => {
  test("the preview follows the name until a face is picked; a sky keeps it linked", async () => {
    const { useAvatarDraft } = await import("./use-avatar-draft");
    const box = await fixture.mount(() => {
      const [name, setName] = React.useState("Atlas");
      return { draft: useAvatarDraft(name), setName };
    }, undefined);
    const atlas = box.value.draft.avatar.value;
    expect(box.value.draft.matchingName).toBe(true);
    await act(async () => box.value.draft.onBackgroundChange("oklch(32% 0.092 298)"));
    await act(async () => box.value.setName("Orbit"));
    expect(box.value.draft.avatar.value).not.toBe(atlas);
    expect(box.value.draft.avatar.background).toBe("oklch(32% 0.092 298)");
    expect(box.value.draft.matchingName).toBe(true);
    await act(async () => box.value.draft.onChange({ kind: "pixel", value: "saturn", background: "oklch(32% 0.092 298)" }));
    await act(async () => box.value.setName("Vega"));
    expect(box.value.draft.avatar.value).toBe("saturn");
    expect(box.value.draft.matchingName).toBe(false);
    await act(async () => box.value.draft.onMatchName());
    expect(box.value.draft.avatar.value).toMatch(/^celestial2:/);
    expect(box.value.draft.avatar.background).toBe("oklch(32% 0.092 298)");
    expect(box.value.draft.changes).toBeUndefined();
  });
});
