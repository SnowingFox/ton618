import { askForScreen } from "./screen-asks";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  previewQueryKeys,
  queryKeys,
  useWorkspaceStore,
  type CloudConfig,
  type CloudSandbox,
  type PlatformAdapter,
  type Thread,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { workspacePanelTabBodyKey } from "./panel-tab-ids";
import { WorkspacePanel } from "./workspace-panel";
import { getWorkspacePanelStore } from "./workspace-panel-store";

/* -------------------------------------------------------------------------- */
/* Minimal DOM node implementation so React 19 createRoot mounts real trees    */
/* -------------------------------------------------------------------------- */

class MockNode {
  nodeType: number;
  nodeName: string;
  tagName: string;
  parentNode: MockNode | null = null;
  childNodes: MockNode[] = [];
  ownerDocument: MockDocument;
  attributes = new Map<string, string>();
  style: Record<string, unknown> = {
    setProperty(name: string, value: string) {
      this[name] = value;
    },
    removeProperty(name: string) {
      delete this[name];
    },
  };
  nodeValue = "";
  namespaceURI = "http://www.w3.org/1999/xhtml";
  clientWidth = 1024;
  clientHeight = 768;

  constructor(nodeType: number, tagName: string, ownerDocument: MockDocument) {
    this.nodeType = nodeType;
    this.tagName = tagName;
    this.nodeName = tagName;
    this.ownerDocument = ownerDocument;
  }

  get firstChild(): MockNode | null {
    return this.childNodes[0] ?? null;
  }

  get nextSibling(): MockNode | null {
    if (!this.parentNode) return null;
    const idx = this.parentNode.childNodes.indexOf(this);
    return idx >= 0 ? (this.parentNode.childNodes[idx + 1] ?? null) : null;
  }

  get textContent(): string {
    if (this.nodeType === 3) return this.nodeValue;
    return this.childNodes.map((c) => c.textContent).join("");
  }

  set textContent(val: string) {
    if (this.nodeType === 3) {
      this.nodeValue = String(val ?? "");
      return;
    }
    for (const child of this.childNodes) child.parentNode = null;
    this.childNodes = [];
    if (val) {
      this.appendChild(this.ownerDocument.createTextNode(String(val)));
    }
  }

  get innerHTML(): string {
    return "";
  }

  set innerHTML(_val: string) {
    for (const child of this.childNodes) child.parentNode = null;
    this.childNodes = [];
  }

  get className(): string {
    return this.attributes.get("class") ?? "";
  }

  set className(val: string) {
    this.attributes.set("class", String(val ?? ""));
  }

  appendChild<T extends MockNode>(child: T): T {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.childNodes.push(child);
    return child;
  }

  insertBefore<T extends MockNode>(child: T, before: MockNode | null): T {
    if (!before) return this.appendChild(child);
    if (child.parentNode) child.parentNode.removeChild(child);
    const idx = this.childNodes.indexOf(before);
    child.parentNode = this;
    if (idx === -1) this.childNodes.push(child);
    else this.childNodes.splice(idx, 0, child);
    return child;
  }

  removeChild<T extends MockNode>(child: T): T {
    const idx = this.childNodes.indexOf(child);
    if (idx >= 0) this.childNodes.splice(idx, 1);
    child.parentNode = null;
    return child;
  }

  setAttribute(name: string, value: string): void {
    this.attributes.set(name, String(value));
  }

  getAttribute(name: string): string | null {
    return this.attributes.get(name) ?? null;
  }

  removeAttribute(name: string): void {
    this.attributes.delete(name);
  }

  hasAttribute(name: string): boolean {
    return this.attributes.has(name);
  }

  addEventListener(): void {}
  removeEventListener(): void {}
  focus(): void {}
  blur(): void {}
  scrollIntoView(): void {}
  getBoundingClientRect() {
    return { top: 0, left: 0, right: 1024, bottom: 768, width: 1024, height: 768 };
  }

  contains(other: MockNode | null): boolean {
    let cur = other;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  querySelector(selector: string): MockNode | null {
    return this.querySelectorAll(selector)[0] ?? null;
  }

  querySelectorAll(selector: string): MockNode[] {
    const attrMatch = selector.match(/^\[([^=\]]+)="([^"]*)"\]$/);
    const out: MockNode[] = [];
    const walk = (node: MockNode) => {
      for (const child of node.childNodes) {
        if (child.nodeType === 1) {
          if (attrMatch && child.getAttribute(attrMatch[1]!) === attrMatch[2]) {
            out.push(child);
          }
          walk(child);
        }
      }
    };
    walk(this);
    return out;
  }
}

class MockDocument {
  nodeType = 9;
  activeElement: MockNode | null = null;
  defaultView = globalThis;
  body: MockNode;
  documentElement: MockNode;

  constructor() {
    this.documentElement = new MockNode(1, "HTML", this);
    this.body = new MockNode(1, "BODY", this);
    this.documentElement.appendChild(this.body);
  }

  createElement(tag: string): MockNode {
    return new MockNode(1, tag.toUpperCase(), this);
  }

  createElementNS(ns: string, tag: string): MockNode {
    const el = new MockNode(1, tag.toUpperCase(), this);
    el.namespaceURI = ns;
    return el;
  }

  createTextNode(text: string): MockNode {
    const node = new MockNode(3, "#text", this);
    node.nodeValue = String(text);
    return node;
  }

  createComment(text: string): MockNode {
    const node = new MockNode(8, "#comment", this);
    node.nodeValue = String(text);
    return node;
  }

  addEventListener(): void {}
  removeEventListener(): void {}
  querySelector(sel: string): MockNode | null {
    return this.body.querySelector(sel);
  }
}

/* -------------------------------------------------------------------------- */
/* Test fixtures & helpers                                                    */
/* -------------------------------------------------------------------------- */

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const CLOUD_CONFIG: CloudConfig = {
  enabled: true,
  provider: {
    id: "e2b",
    label: "E2B",
    available: true,
    isolation: "microvm",
    pause: true,
    memoryPause: true,
    snapshots: true,
    memorySnapshot: false,
    metrics: true,
    logs: true,
    pty: true,
    desktop: true,
  },
  sizes: [{ id: "large", label: "Large", vcpu: 4, memoryMb: 8192, diskMb: 40960 }],
  defaultSize: "large",
  limits: {
    maxRunning: 5,
    idleAction: "pause",
    idleAfterSeconds: 300,
    pausedRetentionSeconds: 604_800,
    maxRunSeconds: 86_400,
    snapshotExpireAfterSeconds: 604_800,
  },
  running: 0,
  ratePerHourMicros: 0,
};

function makeCloudThread(id: string): Thread {
  return {
    id,
    workspaceId: "ws-1",
    targetId: "tgt-cloud",
    cwd: "/workspace",
    title: "Cold cloud thread",
    harness: "claude-code",
    modelKey: "claude-sonnet-4-5",
    routeId: "official",
    effort: "medium",
    status: "idle",
    runOn: "cloud",
    createdByUserId: "u-owner",
    createdAt: "2026-12-20T10:00:00Z",
    updatedAt: "2026-12-20T10:00:00Z",
    lastActivityAt: "2026-12-20T10:00:00Z",
  };
}

function makeSandbox(id: string, threadId: string, state: "running" | "paused"): CloudSandbox {
  return {
    id,
    kind: "thread",
    threadId,
    ownerUserId: "u-owner",
    provider: "e2b",
    size: "large",
    vcpu: 4,
    memoryMb: 8192,
    diskMb: 40960,
    requestId: `req_${id}`,
    state,
    display: state,
    requestedAt: "2026-12-20T10:00:00Z",
    runSeconds: 1,
    costMicros: 0,
    runs: 1,
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function flushMicrotasks(ticks = 6) {
  for (let i = 0; i < ticks; i++) {
    await new Promise((r) => setTimeout(r, 0));
  }
}

const g = globalThis as Record<string, unknown>;
const DOM_KEYS = [
  "window",
  "document",
  "Element",
  "HTMLElement",
  "SVGElement",
  "HTMLIFrameElement",
  "Node",
  "CSS",
  "requestAnimationFrame",
  "cancelAnimationFrame",
  "addEventListener",
  "removeEventListener",
  "matchMedia",
  "history",
  "location",
] as const;
const savedGlobals = new Map<string, unknown>();
const origFetch = globalThis.fetch;
let activeRoots: Root[] = [];
let mockDoc: MockDocument;

beforeAll(() => {
  for (const key of DOM_KEYS) savedGlobals.set(key, g[key]);
  mockDoc = new MockDocument();
  g.window = globalThis;
  g.document = mockDoc;
  g.Element = MockNode;
  g.HTMLElement = MockNode;
  g.SVGElement = MockNode;
  g.HTMLIFrameElement = class {};
  g.Node = MockNode;
  g.CSS = { escape: (s: string) => s };
  g.requestAnimationFrame = (cb: (t: number) => void) => setTimeout(() => cb(Date.now()), 16);
  g.cancelAnimationFrame = (id: ReturnType<typeof setTimeout>) => clearTimeout(id);
  g.addEventListener = () => {};
  g.removeEventListener = () => {};
  g.matchMedia = () => ({
    matches: false,
    addEventListener: () => {},
    removeEventListener: () => {},
  });
  g.history = { length: 1 };
  g.location = { href: "http://127.0.0.1/", pathname: "/", search: "", hash: "" };
});

beforeEach(() => {
  getWorkspacePanelStore().resetAll();
  useWorkspaceStore.getState().clear();
});

afterEach(() => {
  for (const root of activeRoots) {
    flushSync(() => root.unmount());
  }
  activeRoots = [];
  globalThis.fetch = origFetch;
  getWorkspacePanelStore().resetAll();
  useWorkspaceStore.getState().clear();
});

afterAll(async () => {
  await new Promise((r) => setTimeout(r, 50));
  for (const key of DOM_KEYS) {
    const val = savedGlobals.get(key);
    if (val === undefined) delete g[key];
    else g[key] = val;
  }
});

describe("TON-294 cold Cloud Desktop tab mount stability", () => {
  test("workspacePanelTabBodyKey collapses all desktop tab IDs to 'desktop' and leaves other tabs distinct", () => {
    expect(workspacePanelTabBodyKey("desktop:new")).toBe("desktop");
    expect(workspacePanelTabBodyKey("desktop:sbx_123")).toBe("desktop");
    expect(workspacePanelTabBodyKey("desktop:sbx_456")).toBe("desktop");
    expect(workspacePanelTabBodyKey("overview")).toBe("overview");
    expect(workspacePanelTabBodyKey("files")).toBe("files");
    expect(workspacePanelTabBodyKey("issue:TON-294")).toBe("issue:TON-294");
    expect(workspacePanelTabBodyKey("preview:prev_1")).toBe("preview:prev_1");
    expect(workspacePanelTabBodyKey("side:s_1")).toBe("side:s_1");
  });

  test("DesktopTab stays mounted across desktop:new -> desktop:<id>, fires POST /wake once, and reaches POST /desktop/start", async () => {
    const threadId = "th-cold-desktop-1";
    const wakeGate = deferred<CloudSandbox>();
    const startGate = deferred<{ sandboxId: string; width: number; height: number }>();
    const wakeCalls: string[] = [];
    const startCalls: string[] = [];

    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      const method = init?.method ?? "GET";
      if (method === "POST" && url.endsWith(`/api/threads/${threadId}/sandbox/wake`)) {
        wakeCalls.push(url);
        const sb = await wakeGate.promise;
        return new Response(JSON.stringify(sb), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (method === "POST" && url.includes("/desktop/start")) {
        startCalls.push(url);
        const session = await startGate.promise;
        return new Response(JSON.stringify(session), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url.includes("/git")) {
        return new Response(JSON.stringify({ isRepo: false, files: [] }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response(JSON.stringify({}), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.auth.me(), {
      userId: "u-owner",
      name: "Owner",
      workspaceId: "ws-1",
      activeWorkspaceId: "ws-1",
      authMode: "local",
    });
    qc.setQueryData(queryKeys.cloud.config(), CLOUD_CONFIG);
    qc.setQueryData(queryKeys.cloud.thread(threadId), null);
    qc.setQueryData([...queryKeys.issues.counts({ threadId, status: "open" }), "plain"], { total: 0, groups: [] });
    qc.setQueryData(queryKeys.threads.prs(threadId), { pullRequests: [] });
    qc.setQueryData(previewQueryKeys.byThread(threadId), { previews: [] });

    // Open Desktop on a cold cloud thread -> activeTab is desktop:new.
    getWorkspacePanelStore().openDesktopTab(threadId, null, { isBot: false, hasProject: false });
    expect(getWorkspacePanelStore().byThread[threadId]?.activeTab).toBe("desktop:new");

    const container = mockDoc.createElement("div");
    mockDoc.body.appendChild(container);
    const root = createRoot(container as unknown as HTMLElement);
    activeRoots.push(root);

    flushSync(() => {
      root.render(
        <MemoryRouter>
          <WebNavigationProvider>
            <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
              <TooltipProvider>
                <WorkspacePanel
                  threadId={threadId}
                  thread={makeCloudThread(threadId)}
                  isBot={false}
                  isCloud
                  open
                  onClose={() => undefined}
                />
              </TooltipProvider>
            </CoreProvider>
          </WebNavigationProvider>
        </MemoryRouter>,
      );
    });

    await flushMicrotasks();

    // DesktopTab is mounted and waking while activeTab === "desktop:new".
    const desktopNodeBefore = container.querySelector('[data-slot="desktop-tab"]');
    expect(desktopNodeBefore).not.toBeNull();
    expect(desktopNodeBefore?.getAttribute("data-desktop-phase")).toBe("waking");
    expect(wakeCalls).toHaveLength(1);

    // Resolve wake -> DesktopTab calls onSandboxResolved("sbx_woken") -> activeTab transitions
    // from "desktop:new" to "desktop:sbx_woken".
    wakeGate.resolve(makeSandbox("sbx_woken", threadId, "running"));
    await flushMicrotasks(10);

    expect(getWorkspacePanelStore().byThread[threadId]?.activeTab).toBe("desktop:sbx_woken");

    // Critical TON-294 assertion: DesktopTab MUST NOT unmount or remount!
    const desktopNodeAfter = container.querySelector('[data-slot="desktop-tab"]');
    expect(desktopNodeAfter).toBe(desktopNodeBefore);
    expect(desktopNodeAfter?.getAttribute("data-desktop-phase")).toBe("starting");

    // Critical TON-294 assertion: no duplicate POST /wake, and run() progressed directly into /desktop/start!
    expect(wakeCalls).toHaveLength(1);
    expect(startCalls).toEqual(["http://127.0.0.1:1/api/cloud/sandboxes/sbx_woken/desktop/start"]);

    // Switching away to Overview still unmounts DesktopTab cleanly.
    flushSync(() => {
      getWorkspacePanelStore().setActiveTab(threadId, "overview", { isBot: false, hasProject: false });
    });
    expect(container.querySelector('[data-slot="desktop-tab"]')).toBeNull();
  });

  test("DesktopTab also stays mounted across desktop:<oldId> -> desktop:<newId> replacement wake", async () => {
    const threadId = "th-sleeping-desktop-2";
    const wakeGate = deferred<CloudSandbox>();
    const startGate = deferred<{ sandboxId: string; width: number; height: number }>();
    const wakeCalls: string[] = [];
    const startCalls: string[] = [];

    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      const method = init?.method ?? "GET";
      if (method === "POST" && url.endsWith(`/api/threads/${threadId}/sandbox/wake`)) {
        wakeCalls.push(url);
        const sb = await wakeGate.promise;
        return new Response(JSON.stringify(sb), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (method === "POST" && url.includes("/desktop/start")) {
        startCalls.push(url);
        const session = await startGate.promise;
        return new Response(JSON.stringify(session), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url.includes("/git")) {
        return new Response(JSON.stringify({ isRepo: false, files: [] }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response(JSON.stringify({}), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.auth.me(), {
      userId: "u-owner",
      name: "Owner",
      workspaceId: "ws-1",
      activeWorkspaceId: "ws-1",
      authMode: "local",
    });
    qc.setQueryData(queryKeys.cloud.config(), CLOUD_CONFIG);
    qc.setQueryData(
      queryKeys.cloud.thread(threadId),
      makeSandbox("sbx_old_paused", threadId, "paused"),
    );
    qc.setQueryData([...queryKeys.issues.counts({ threadId, status: "open" }), "plain"], { total: 0, groups: [] });
    qc.setQueryData(queryKeys.threads.prs(threadId), { pullRequests: [] });
    qc.setQueryData(previewQueryKeys.byThread(threadId), { previews: [] });

    askForScreen(threadId, "desktop", "sbx_old_paused"); // as the click in the menu does
    getWorkspacePanelStore().openDesktopTab(threadId, "sbx_old_paused", {
      isBot: false,
      hasProject: false,
    });
    expect(getWorkspacePanelStore().byThread[threadId]?.activeTab).toBe(
      "desktop:sbx_old_paused",
    );

    const container = mockDoc.createElement("div");
    mockDoc.body.appendChild(container);
    const root = createRoot(container as unknown as HTMLElement);
    activeRoots.push(root);

    flushSync(() => {
      root.render(
        <MemoryRouter>
          <WebNavigationProvider>
            <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
              <TooltipProvider>
                <WorkspacePanel
                  threadId={threadId}
                  thread={makeCloudThread(threadId)}
                  isBot={false}
                  isCloud
                  open
                  onClose={() => undefined}
                />
              </TooltipProvider>
            </CoreProvider>
          </WebNavigationProvider>
        </MemoryRouter>,
      );
    });

    await flushMicrotasks();
    const desktopNodeBefore = container.querySelector('[data-slot="desktop-tab"]');
    expect(desktopNodeBefore).not.toBeNull();
    expect(wakeCalls).toHaveLength(1);

    // Waking a sleeping thread can return a replacement sandbox ID.
    wakeGate.resolve(makeSandbox("sbx_fresh_2", threadId, "running"));
    await flushMicrotasks(10);

    expect(getWorkspacePanelStore().byThread[threadId]?.activeTab).toBe(
      "desktop:sbx_fresh_2",
    );
    expect(container.querySelector('[data-slot="desktop-tab"]')).toBe(desktopNodeBefore);
    expect(wakeCalls).toHaveLength(1);
    expect(startCalls).toEqual(["http://127.0.0.1:1/api/cloud/sandboxes/sbx_fresh_2/desktop/start"]);
  });

  test("switching threadId while both threads are on desktop tabs still mounts a fresh DesktopTab", async () => {
    const threadA = "th-desktop-a";
    const threadB = "th-desktop-b";
    const wakeGateA = deferred<CloudSandbox>();
    const wakeGateB = deferred<CloudSandbox>();

    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      const method = init?.method ?? "GET";
      if (method === "POST" && url.endsWith(`/api/threads/${threadA}/sandbox/wake`)) {
        const sb = await wakeGateA.promise;
        return new Response(JSON.stringify(sb), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (method === "POST" && url.endsWith(`/api/threads/${threadB}/sandbox/wake`)) {
        const sb = await wakeGateB.promise;
        return new Response(JSON.stringify(sb), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url.includes("/git")) {
        return new Response(JSON.stringify({ isRepo: false, files: [] }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response(JSON.stringify({}), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.auth.me(), {
      userId: "u-owner",
      name: "Owner",
      workspaceId: "ws-1",
      activeWorkspaceId: "ws-1",
      authMode: "local",
    });
    qc.setQueryData(queryKeys.cloud.config(), CLOUD_CONFIG);
    for (const id of [threadA, threadB]) {
      qc.setQueryData(queryKeys.cloud.thread(id), null);
      qc.setQueryData([...queryKeys.issues.counts({ threadId: id, status: "open" }), "plain"], { total: 0, groups: [] });
      qc.setQueryData(queryKeys.threads.prs(id), { pullRequests: [] });
      qc.setQueryData(previewQueryKeys.byThread(id), { previews: [] });
      getWorkspacePanelStore().openDesktopTab(id, null, { isBot: false, hasProject: false });
    }

    const container = mockDoc.createElement("div");
    mockDoc.body.appendChild(container);
    const root = createRoot(container as unknown as HTMLElement);
    activeRoots.push(root);

    const renderFor = (id: string) =>
      flushSync(() => {
        root.render(
          <MemoryRouter>
            <WebNavigationProvider>
              <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
                <TooltipProvider>
                  <WorkspacePanel
                    threadId={id}
                    thread={makeCloudThread(id)}
                    isBot={false}
                    isCloud
                    open
                    onClose={() => undefined}
                  />
                </TooltipProvider>
              </CoreProvider>
            </WebNavigationProvider>
          </MemoryRouter>,
        );
      });

    renderFor(threadA);
    await flushMicrotasks();
    const nodeA = container.querySelector('[data-slot="desktop-tab"]');
    expect(nodeA).not.toBeNull();

    renderFor(threadB);
    await flushMicrotasks();
    const nodeB = container.querySelector('[data-slot="desktop-tab"]');
    expect(nodeB).not.toBeNull();
    expect(nodeB).not.toBe(nodeA);
  });
});
