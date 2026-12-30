import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { CoreProvider, createDefaultQueryClient, queryKeys, type CloudSandbox, type PlatformAdapter } from "@ton618/core";
import { useFakeDom } from "../workspace-panel/fake-dom-fixtures";
import { SandboxWorkLine } from "./sandbox-work-line";

// TON-362: unsaved work may end at its date only when its person has seen the warning. So the app says that only when it is true.

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const KEPT = {
  id: "sbx_1",
  ownerUserId: "ada",
  state: "paused",
  display: "paused",
  used: true,
  stateReason: "not_pushed",
  error: "Not saved: no network",
  useCount: 4,
  failure: 2,
  keepUntil: "2100-01-01T00:00:00Z",
} as CloudSandbox;

const mount = useFakeDom();
const g = globalThis as unknown as Record<string, unknown>;
const real = { fetch: globalThis.fetch, observer: undefined as unknown };
let reports: string[];
let status: number;
let look: ((share: number) => void) | undefined;

beforeEach(() => {
  reports = [];
  status = 204;
  look = undefined;
  real.observer = g.IntersectionObserver;
  g.IntersectionObserver = class {
    constructor(cb: (entries: { isIntersecting: boolean; intersectionRatio: number }[]) => void) {
      look = (intersectionRatio) => cb([{ isIntersecting: intersectionRatio > 0, intersectionRatio }]);
    }
    observe() {}
    disconnect() {}
  };
  (document as unknown as { visibilityState: string }).visibilityState = "visible";
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    reports.push(`${init?.method} ${new URL(String(input)).pathname} ${init?.body}`);
    return status === 204 ? new Response(null, { status }) : new Response("{}", { status });
  }) as typeof fetch;
});
afterEach(() => {
  globalThis.fetch = real.fetch;
  g.IntersectionObserver = real.observer;
});

const show = async (sandbox: CloudSandbox, me = "ada") => {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.auth.whoami(), { userId: me });
  mount(
    <CoreProvider platform={PLATFORM} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <SandboxWorkLine sandbox={sandbox} />
    </CoreProvider>,
  );
  await settle();
};
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

describe("the warning that work is not saved", () => {
  test("is reported once, when its owner has it on the screen", async () => {
    await show(KEPT);
    expect(reports).toEqual([]);
    for (const share of [0, 0.01, 0.4]) look!(share); // some of it is on the screen, but nobody can read it
    await settle();
    expect(reports).toEqual([]);
    look!(1);
    look!(1);
    await settle();
    expect(reports).toEqual(['POST /api/cloud/sandboxes/sbx_1/warned {"id":"sbx_1","use":4,"failure":2}']);
  });
  test("the line about work that waits for its person counts too, and Save saves it", async () => {
    await show({ ...KEPT, stateReason: "waits_for_person", pushed: "not" });
    look!(1);
    await settle();
    expect(reports).toEqual(['POST /api/cloud/sandboxes/sbx_1/warned {"id":"sbx_1","use":4,"failure":2}']);
    const save = document.querySelector('[data-slot="notice-action"]') as unknown as Record<string, { onClick(e: object): void }>;
    save[Object.keys(save).find((k) => k.startsWith("__reactProps"))!]!.onClick({ preventDefault() {}, stopPropagation() {} });
    await settle();
    expect(reports[1]).toStartWith("POST /api/cloud/sandboxes/sbx_1/save");
  });
  test("a hidden tab has shown nothing", async () => {
    await show(KEPT);
    (document as unknown as { visibilityState: string }).visibilityState = "hidden";
    look!(1);
    await settle();
    expect(reports).toEqual([]);
  });
  test("a report that did not arrive is made again", async () => {
    status = 400;
    await show(KEPT);
    look!(1);
    await settle();
    look!(1);
    await settle();
    expect(reports).toHaveLength(2);
  });
  test("nobody else reports it, and nobody does it twice", async () => {
    await show(KEPT, "bob");
    expect(look).toBeUndefined();
    await show({ ...KEPT, warned: true });
    expect(look).toBeUndefined();
  });
  test("what is not on the page is never reported: everything pushed, or files long before the date", async () => {
    for (const more of [{ stateReason: undefined }, { stateReason: "unproven" }, { stateReason: "left_out", files: [".env"] }, { stateReason: "waits_for_person", pushed: "all" }, { stateReason: "waits_for_person", pushed: "all", files: [".env"] }] as Partial<CloudSandbox>[]) {
      await show({ ...KEPT, ...more });
      expect(look).toBeUndefined();
      expect(document.querySelector('[data-slot="sandbox-work-line"]')).toBeNull();
    }
  });
});
