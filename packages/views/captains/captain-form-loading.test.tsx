import { afterEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider, createDefaultQueryClient, createMemoryStorage, queryKeys, type CaptainCard, type Thread,
} from "@ton618/core";
import { Dialog } from "@ton618/ui";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { SetupTab } from "../workspace-panel/setup-tab";
import { CaptainForm } from "./captain-dialog";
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

const stored = {
  id: "cap_1", title: "CI Watch", captainDescription: "Keep CI green", isCaptain: true,
  targetId: "tgt_1", cwd: "/repo", harness: "claude-code", modelKey: "claude-opus-5-5", routeId: "r1",
  effort: "high", status: "idle", crewCount: 0, openCrewCount: 0, needsYou: false,
  createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:00Z",
} as unknown as CaptainCard;

/** Edit Captain opened before GET /api/captains answers (Setup › Edit while the list loads). */
function openEditWhileLoading() {
  const client = createDefaultQueryClient();
  client.setQueryData(queryKeys.targets.all, []);
  client.setQueryData(queryKeys.machines.all, []);
  client.setQueryData(queryKeys.models.all, []);
  client.setQueryData(queryKeys.projects.all, []);
  const patches: unknown[] = [];
  globalThis.fetch = (async (url, init) => {
    if ((init?.method ?? "GET") !== "GET") patches.push(JSON.parse(String(init?.body ?? "null")));
    return new Promise<Response>(() => {}); // the list never answers on its own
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
    patches,
    act: (fn: () => void) => flushSync(fn),
    /** Answer the list, then let query observers and passive effects settle. */
    resolve: async () => {
      client.setQueryData(queryKeys.captains.all, [stored]);
      await new Promise((r) => setTimeout(r, 30));
    },
    /** GET /api/captains fails (retries off in this client). */
    fail: async () => {
      const query = client.getQueryCache().find({ queryKey: queryKeys.captains.all });
      flushSync(() => query?.setState({ status: "error", error: new Error("offline"), fetchStatus: "idle" }));
      await new Promise((r) => setTimeout(r, 30));
    },
    close: () => { root.unmount(); client.clear(); },
  };
}

describe("Edit Captain before the record loads (TON-333 M1)", () => {
  test("cannot submit until the stored Captain has loaded", async () => {
    const env = openEditWhileLoading();
    try {
      env.act(() => env.form().setName("Draft name"));
      expect(env.form().canSubmit).toBe(false);
      env.act(() => env.form().submit());
      expect(env.patches).toEqual([]);
      await env.resolve();
      expect(env.form().canSubmit).toBe(true);
    } finally { env.close(); }
  });

  test("a late record never overwrites the name and description the user already typed", async () => {
    const env = openEditWhileLoading();
    try {
      env.act(() => {
        env.form().setName("Draft name");
        env.form().setDescription("Draft description");
      });
      await env.resolve();
      expect(env.form().name).toBe("Draft name");
      expect(env.form().description).toBe("Draft description");
      // Untouched settings still hydrate from the stored record.
      expect(env.form().harness).toBe("claude-code");
      expect(env.form().modelKey).toBe("claude-opus-5-5");
    } finally { env.close(); }
  });

  test("untouched fields take the stored values once the record arrives", async () => {
    const env = openEditWhileLoading();
    try {
      await env.resolve();
      expect(env.form().name).toBe("CI Watch");
      expect(env.form().description).toBe("Keep CI green");
    } finally { env.close(); }
  });
});

describe("Setup › Edit and the dialog while the Captain list loads (TON-333 M1)", () => {
  function render(node: React.ReactNode, captains?: CaptainCard[]): string {
    const client = createDefaultQueryClient();
    // Leave the list query enabled but unanswered, as while GET /api/captains is in flight.
    globalThis.fetch = (() => new Promise<Response>(() => {})) as unknown as typeof fetch;
    for (const key of [queryKeys.targets.all, queryKeys.machines.all, queryKeys.models.all, queryKeys.projects.all]) {
      client.setQueryData(key, []);
    }
    if (captains) client.setQueryData(queryKeys.captains.all, captains);
    return renderToStaticMarkup(
      <CoreProvider platform={platform} storage={createMemoryStorage()} queryClient={client} autoConnectWorkspaceEvents={false}>
        <NavigationProvider adapter={nav}>{node}</NavigationProvider>
      </CoreProvider>,
    );
  }
  const editButton = (html: string) => /<button[^>]*>(?:(?!<\/button>).)*Edit<\/span><\/button>/s.exec(html)?.[0] ?? "";

  test("Setup offers Edit only once the stored Captain is known", () => {
    const thread = { ...stored, title: "CI Watch" } as unknown as Thread;
    expect(editButton(render(<SetupTab botId="cap_1" thread={thread} />))).toContain(' disabled=""');
    expect(editButton(render(<SetupTab botId="cap_1" thread={thread} />, [stored]))).not.toContain(' disabled=""');
  });

  test("the edit dialog shows a quiet loading line and a disabled primary until the record loads", () => {
    const loading = render(<Dialog open><CaptainForm captainId="cap_1" /></Dialog>);
    const footer = loading.slice(loading.indexOf('data-slot="captain-dialog-footer"'));
    expect(footer).toContain('data-slot="captain-dialog-loading"');
    expect(footer).toMatch(/<button(?=[^>]*data-variant="primary")(?=[^>]* disabled="")[^>]*>/);
    const ready = render(<Dialog open><CaptainForm captainId="cap_1" /></Dialog>, [stored]);
    expect(ready).not.toContain('data-slot="captain-dialog-loading"');
  });
});

describe("Edit Captain when the record fails to load (TON-333 M1)", () => {
  test("offers Retry, keeps submit blocked, and recovers once the list answers", async () => {
    const env = openEditWhileLoading();
    try {
      env.act(() => env.form().setName("Draft name"));
      await env.fail();
      expect(env.form().recordFailed).toBe(true);
      expect(env.form().canSubmit).toBe(false);
      env.act(() => env.form().submit());
      expect(env.patches).toEqual([]);
      await env.resolve();
      expect(env.form().recordFailed).toBe(false);
      expect(env.form().name).toBe("Draft name");
      expect(env.form().canSubmit).toBe(true);
    } finally { env.close(); }
  });
});
