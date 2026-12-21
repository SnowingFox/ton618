import { afterAll, afterEach, beforeAll, describe, expect, test } from "bun:test";
import * as React from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type CaptainAvatar,
  type CaptainCard,
  type PlatformAdapter,
} from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { useCaptainForm } from "./use-captain-form";

/*
 * Mounts the real edit hook with a seeded captain list and captures the PATCH it sends
 * (TON-337 M1): a stored avatar the editor didn't touch must go back exactly as stored.
 */

const g = globalThis as Record<string, unknown>;
const SAVED = new Map<string, unknown>();
const DOM_KEYS = ["window", "document", "Node", "Element", "HTMLElement", "HTMLIFrameElement"] as const;
class FakeNode {
  addEventListener() {}
  removeEventListener() {}
}

const PLATFORM = {
  isDesktop: false,
  os: "mac",
  apiBaseUrl: "http://captain-form.test",
  wsBaseUrl: "ws://captain-form.test",
  openExternal() {},
  notify() {},
} as unknown as PlatformAdapter;

const NAV: NavigationAdapter = {
  pathname: "/",
  searchParams: new URLSearchParams(),
  hash: "",
  push() {},
  replace() {},
  back() {},
  forward() {},
};

const CAPTAIN_ID = "8ae5e3ba-ef25-4fc3-857b-3402ff03a6bd";

function captain(avatar: CaptainAvatar | undefined): CaptainCard {
  return {
    id: CAPTAIN_ID,
    title: "ton618",
    captainDescription: "Ships the fleet",
    status: "idle",
    harness: "claude-code",
    isCaptain: true,
    captainAvatar: avatar,
    archived: false,
    pinned: false,
    lastActivityAt: "2026-12-21T12:00:00Z",
    createdAt: "2026-12-01T12:00:00Z",
    updatedAt: "2026-12-21T12:00:00Z",
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
  } as unknown as CaptainCard;
}

type Form = ReturnType<typeof useCaptainForm>;
let roots: Root[] = [];
let clients: ReturnType<typeof createDefaultQueryClient>[] = [];
let patches: Record<string, unknown>[] = [];
const realFetch = globalThis.fetch;

beforeAll(() => {
  for (const key of DOM_KEYS) SAVED.set(key, g[key]);
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.window = globalThis;
  g.Node = FakeNode;
  g.Element = FakeNode;
  g.HTMLElement = FakeNode;
  g.HTMLIFrameElement = class {};
  g.document = Object.assign(new FakeNode(), { nodeType: 9 });
});

afterEach(async () => {
  for (const root of roots) await act(async () => root.unmount());
  for (const client of clients) client.clear();
  roots = [];
  clients = [];
  patches = [];
  globalThis.fetch = realFetch;
});

afterAll(async () => {
  // TanStack batches notifications on a timer; let them land before `window` goes away.
  await new Promise((resolve) => setTimeout(resolve, 50));
  for (const key of DOM_KEYS) {
    const value = SAVED.get(key);
    if (value === undefined) delete g[key];
    else g[key] = value;
  }
});

const json = (body: unknown) =>
  new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });

/**
 * Mount the edit form. `deferred` opens it before the captain list arrives: the list
 * request stays pending until the test releases it, like a slow network.
 */
async function mountEditForm(avatar: CaptainAvatar | undefined, deferred: boolean) {
  let releaseList = () => {};
  const listArrived = new Promise<void>((resolve) => {
    releaseList = resolve;
  });
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input instanceof Request ? input.url : input);
    if (init?.method === "PATCH" && url.includes(`/api/captains/${CAPTAIN_ID}`)) {
      patches.push(JSON.parse(String(init.body)) as Record<string, unknown>);
      return json(captain(avatar));
    }
    if (/\/api\/captains(\?|$)/.test(url)) {
      await listArrived;
      return json([captain(avatar)]);
    }
    return json([]);
  }) as typeof fetch;

  const client = createDefaultQueryClient();
  clients.push(client);
  client.setDefaultOptions({ queries: { retry: false, staleTime: Infinity, refetchInterval: false } });
  for (const key of [queryKeys.projects.all, queryKeys.targets.all, queryKeys.machines.all, queryKeys.models.all]) {
    client.setQueryData(key, []);
  }
  if (!deferred) client.setQueryData(queryKeys.captains.all, [captain(avatar)]);

  const box: { form?: Form } = {};
  function Probe() {
    box.form = useCaptainForm(CAPTAIN_ID);
    return null;
  }
  const container = Object.assign(new FakeNode(), {
    nodeType: 1,
    nodeName: "DIV",
    tagName: "DIV",
    namespaceURI: "http://www.w3.org/1999/xhtml",
    ownerDocument: g.document,
    childNodes: [],
  });
  const root = createRoot(container as unknown as Element);
  roots.push(root);
  await act(async () => {
    root.render(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <NavigationProvider adapter={NAV}>
          <Probe />
        </NavigationProvider>
      </CoreProvider>,
    );
  });
  if (deferred) {
    expect(box.form?.existing).toBeUndefined();
    await act(async () => {
      releaseList();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    expect(box.form?.existing?.id).toBe(CAPTAIN_ID);
  }
  return box as { form: Form };
}

async function submit(box: { form: Form }) {
  await act(async () => {
    box.form.submit();
  });
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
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
