import { afterEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider, createDefaultQueryClient, createMemoryStorage, queryKeys, type CaptainCard, type Thread,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { SetupTab } from "../workspace-panel/setup-tab";
import { useCaptainForm } from "./use-captain-form";

useHeadlessReactRoot();

const platform = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
} as const;
const nav: NavigationAdapter = {
  pathname: "/captains/cap_1", searchParams: new URLSearchParams(), hash: "",
  push: () => {}, replace: () => {}, back: () => {}, forward: () => {},
};
const originalFetch = globalThis.fetch;
afterEach(() => { globalThis.fetch = originalFetch; });

const card = (id: string, title: string): CaptainCard => ({
  id, title, captainDescription: `${title} notes`, isCaptain: true, targetId: "tgt_1", cwd: "/repo",
  harness: "claude-code", modelKey: "claude-opus-5-5", routeId: "r1", effort: "high", status: "idle",
  crewCount: 0, openCrewCount: 0, needsYou: false,
  createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:00Z",
}) as unknown as CaptainCard;
const other = card("cap_other", "Release Bot");
const mine = card("cap_1", "CI Watch");
const settle = () => new Promise((r) => setTimeout(r, 40));

/**
 * The Captains list answers 200 without this Captain (it covers only the busiest threads,
 * server handlers_captains.go), and GET /api/bots/cap_1 answers with `detail`.
 */
function editWithListMiss(detail: () => Response) {
  const client = createDefaultQueryClient();
  for (const key of [queryKeys.targets.all, queryKeys.machines.all, queryKeys.models.all, queryKeys.projects.all]) {
    client.setQueryData(key, []);
  }
  const requests: string[] = [];
  let detailResponse = detail;
  globalThis.fetch = (async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    requests.push(`${method} ${url.pathname}`);
    if (method === "GET" && url.pathname === "/api/captains") return Response.json([other]);
    if (method === "GET" && url.pathname === "/api/bots/cap_1") return detailResponse();
    return new Promise<Response>(() => {});
  }) as typeof fetch;
  let form!: ReturnType<typeof useCaptainForm>;
  function Probe() {
    form = useCaptainForm("cap_1");
    return null;
  }
  const root = mountHeadless(
    <CoreProvider platform={platform} storage={createMemoryStorage()} queryClient={client} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={nav}><Probe /></NavigationProvider>
    </CoreProvider>,
  );
  return {
    form: () => form,
    requests,
    act: (fn: () => void) => flushSync(fn),
    answerDetail: (next: () => Response) => { detailResponse = next; },
    close: () => { root.unmount(); client.clear(); },
  };
}

describe("Edit Captain missing from the Captains list (TON-333 M2)", () => {
  test("loads the Captain by id and becomes editable, keeping typed drafts", async () => {
    const env = editWithListMiss(() => Response.json(mine));
    try {
      env.act(() => env.form().setName("Draft name"));
      await settle();
      await settle();
      expect(env.requests).toContain("GET /api/bots/cap_1");
      expect(env.form().recordLoading).toBe(false);
      expect(env.form().name).toBe("Draft name");
      expect(env.form().description).toBe("CI Watch notes");
      expect(env.form().canSubmit).toBe(true);
    } finally { env.close(); }
  });

  test("an inaccessible or deleted Captain shows the recoverable failure, and Retry loads it", async () => {
    const env = editWithListMiss(() => Response.json({ error: "not found" }, { status: 404 }));
    try {
      await settle();
      await settle();
      expect(env.form().recordFailed).toBe(true);
      expect(env.form().canSubmit).toBe(false);
      env.answerDetail(() => Response.json(mine));
      env.act(() => env.form().retryRecord());
      await settle();
      await settle();
      expect(env.form().recordFailed).toBe(false);
      expect(env.form().canSubmit).toBe(true);
      expect(env.requests.filter((r) => r === "GET /api/bots/cap_1")).toHaveLength(2);
    } finally { env.close(); }
  });

  test("Setup keeps Edit available when the list misses but the thread is known", () => {
    const client = createDefaultQueryClient();
    client.setQueryData(queryKeys.captains.all, [other]);
    const html = renderToStaticMarkup(
      <CoreProvider platform={platform} storage={createMemoryStorage()} queryClient={client} autoConnectWorkspaceEvents={false}>
        <NavigationProvider adapter={nav}>
          <SetupTab botId="cap_1" thread={mine as unknown as Thread} />
        </NavigationProvider>
      </CoreProvider>,
    );
    const edit = /<button[^>]*>(?:(?!<\/button>).)*Edit<\/span><\/button>/s.exec(html)?.[0] ?? "";
    expect(edit).not.toBe("");
    expect(edit).not.toContain(' disabled=""');
  });
});

/** One query client across save → close → reopen; the list never includes this Captain. */
function session() {
  const client = createDefaultQueryClient();
  for (const key of [queryKeys.targets.all, queryKeys.machines.all, queryKeys.models.all, queryKeys.projects.all]) {
    client.setQueryData(key, []);
  }
  let server: CaptainCard = mine;
  let holdDetail: ((r: Response) => void) | null = null;
  let holdNext = false;
  let failNext = 0;
  const patches: Record<string, unknown>[] = [];
  globalThis.fetch = (async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    if (method === "GET" && url.pathname === "/api/captains") return Response.json([other]);
    if (method === "GET" && url.pathname === "/api/bots/cap_1") {
      if (failNext) { const status = failNext; failNext = 0; return Response.json({ error: "unavailable" }, { status }); }
      if (holdNext) { holdNext = false; return new Promise<Response>((r) => { holdDetail = r; }); }
      return Response.json(server);
    }
    if (method === "PATCH" && url.pathname === "/api/captains/cap_1") {
      const patch = JSON.parse(String(init?.body)) as Record<string, unknown>;
      patches.push(patch);
      server = {
        ...server,
        ...(patch.name !== undefined ? { title: patch.name as string } : {}),
        ...(patch.description !== undefined ? { captainDescription: patch.description as string } : {}),
      };
      return Response.json(server);
    }
    return new Promise<Response>(() => {});
  }) as typeof fetch;
  let form!: ReturnType<typeof useCaptainForm>;
  function Probe() {
    form = useCaptainForm("cap_1");
    return null;
  }
  let root: ReturnType<typeof mountHeadless> | null = null;
  return {
    form: () => form,
    patches,
    act: (fn: () => void) => flushSync(fn),
    open: () => {
      root = mountHeadless(
        <CoreProvider platform={platform} storage={createMemoryStorage()} queryClient={client} autoConnectWorkspaceEvents={false}>
          <NavigationProvider adapter={nav}><Probe /></NavigationProvider>
        </CoreProvider>,
      );
    },
    close: () => { root?.unmount(); root = null; },
    holdNextDetail: () => { holdNext = true; },
    failNextDetail: (status: number) => { failNext = status; },
    stored: () => server,
    releaseDetail: () => holdDetail?.(Response.json(server)),
    dispose: () => { root?.unmount(); client.clear(); },
  };
}

describe("Reopening Edit after a save (TON-333 M3)", () => {
  for (const delayed of [false, true]) {
    test(`a description-only edit after a rename keeps the new name${delayed ? " (slow refetch)" : ""}`, async () => {
      const s = session();
      try {
        s.open();
        await settle(); await settle();
        s.act(() => s.form().setName("Fresh name"));
        s.act(() => s.form().submit());
        await settle(); await settle();
        expect(s.patches[0]).toMatchObject({ name: "Fresh name" });
        s.close();

        if (delayed) s.holdNextDetail();
        s.open();
        await settle();
        if (delayed) {
          // The cached copy must not seed the form or allow a save while the refetch is out.
          expect(s.form().canSubmit).toBe(false);
          s.releaseDetail();
          await settle(); await settle();
        } else {
          await settle();
        }
        expect(s.form().name).toBe("Fresh name");
        s.act(() => s.form().setDescription("Only the description changed"));
        s.act(() => s.form().submit());
        await settle(); await settle();
        expect(s.patches).toHaveLength(2);
        expect(s.patches[1]).toEqual({ description: "Only the description changed" });
      } finally { s.dispose(); }
    });
  }
});

describe("Edit Captain review v4 (TON-333 M4, L2)", () => {
  test("text typed before the record loads is saved, not mistaken for the stored value", async () => {
    const s = session();
    try {
      s.holdNextDetail();
      s.open();
      await settle();
      s.act(() => {
        s.form().setName("Draft name");
        s.form().setDescription("Draft notes");
      });
      expect(s.form().canSubmit).toBe(false);
      s.releaseDetail();
      await settle(); await settle();
      expect(s.form().name).toBe("Draft name");
      s.act(() => s.form().submit());
      await settle(); await settle();
      expect(s.patches).toEqual([{ name: "Draft name", description: "Draft notes" }]);
      expect(s.stored().title).toBe("Draft name");
      expect(s.stored().captainDescription).toBe("Draft notes");
    } finally { s.dispose(); }
  });

  test("a name typed early plus a description edited after load are both sent", async () => {
    const s = session();
    try {
      s.holdNextDetail();
      s.open();
      await settle();
      s.act(() => s.form().setName("Draft name"));
      s.releaseDetail();
      await settle(); await settle();
      s.act(() => s.form().setDescription("Edited after load"));
      s.act(() => s.form().submit());
      await settle(); await settle();
      expect(s.patches).toEqual([{ name: "Draft name", description: "Edited after load" }]);
    } finally { s.dispose(); }
  });

  for (const status of [404, 503]) {
    test(`a failed fresh read (${status}) with a warm cache keeps Save blocked and offers Retry`, async () => {
      const s = session();
      try {
        s.open();
        await settle(); await settle();
        s.act(() => s.form().setName("Fresh name"));
        s.act(() => s.form().submit());
        await settle(); await settle();
        s.close();

        s.failNextDetail(status);
        s.open();
        await settle(); await settle();
        expect(s.form().recordFailed).toBe(true);
        expect(s.form().canSubmit).toBe(false);
        s.act(() => s.form().retryRecord());
        await settle(); await settle();
        expect(s.form().recordFailed).toBe(false);
        expect(s.form().name).toBe("Fresh name");
        expect(s.form().canSubmit).toBe(true);
      } finally { s.dispose(); }
    });
  }
});
