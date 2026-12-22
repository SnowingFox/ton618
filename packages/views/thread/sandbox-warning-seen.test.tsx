import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { CoreProvider, createDefaultQueryClient, queryKeys, type CloudSandbox, type PlatformAdapter } from "@ton618/core";
import { useFakeDom } from "../workspace-panel/fake-dom-fixtures";
import { SandboxIdleLine } from "./cloud-transcript-lines";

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
  keepUntil: "2100-01-01T00:00:00Z",
} as CloudSandbox;

const mount = useFakeDom();
const g = globalThis as unknown as Record<string, unknown>;
const real = { fetch: globalThis.fetch, observer: undefined as unknown };
let reports: string[];
let status: number;
let look: ((onScreen: boolean) => void) | undefined;

beforeEach(() => {
  reports = [];
  status = 204;
  look = undefined;
  real.observer = g.IntersectionObserver;
  g.IntersectionObserver = class {
    constructor(cb: (entries: { isIntersecting: boolean }[]) => void) {
      look = (isIntersecting) => cb([{ isIntersecting }]);
    }
    observe() {}
    disconnect() {}
  };
  (document as unknown as { visibilityState: string }).visibilityState = "visible";
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    reports.push(`${init?.method} ${new URL(String(input)).pathname}`);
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
      <SandboxIdleLine sandbox={sandbox} />
    </CoreProvider>,
  );
  await settle();
};
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

describe("the warning that work is not saved", () => {
  test("is reported once, when its owner has it on the screen", async () => {
    await show(KEPT);
    expect(reports).toEqual([]);
    look!(false);
    await settle();
    expect(reports).toEqual([]);
    look!(true);
    look!(true);
    await settle();
    expect(reports).toEqual(["POST /api/cloud/sandboxes/sbx_1/warned"]);
  });
  test("a hidden tab has shown nothing", async () => {
    await show(KEPT);
    (document as unknown as { visibilityState: string }).visibilityState = "hidden";
    look!(true);
    await settle();
    expect(reports).toEqual([]);
  });
  test("a report that did not arrive is made again", async () => {
    status = 400;
    await show(KEPT);
    look!(true);
    await settle();
    look!(true);
    await settle();
    expect(reports).toHaveLength(2);
  });
  test("nobody else reports it, and nobody does it twice", async () => {
    await show(KEPT, "bob");
    expect(look).toBeUndefined();
    await show({ ...KEPT, warned: true });
    expect(look).toBeUndefined();
    await show({ ...KEPT, stateReason: undefined });
    expect(look).toBeUndefined();
  });
});
