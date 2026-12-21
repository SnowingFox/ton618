import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type PlatformAdapter,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import {
  captainMode,
  conversationView,
  useThreadLayoutShape,
  type ChatRouteKind,
} from "./thread-layout-shape";

/**
 * TON-345 review v2 (M1): a warm stale `/captains/:id` link. The snapshot paints first (captain),
 * a fresh thread list then says the thread is ordinary, and the detail lands last. The view must
 * leave the chat as soon as the list lands (no unrelated render needed), never paint cached turns
 * as chat after that, and settle on the plain transcript once the detail decides.
 */

// A minimal DOM, enough for react-dom/client to mount and update a probe (same approach as
// chat-reactions-storm.test.tsx; no DOM library in this repo).
class Node0 {
  childNodes: Node0[] = [];
  parentNode: Node0 | null = null;
  attributes = new Map<string, string>();
  style: Record<string, unknown> = {};
  nodeValue = "";
  namespaceURI = "http://www.w3.org/1999/xhtml";
  constructor(
    public nodeType: number,
    public nodeName: string,
    public ownerDocument: Doc0,
  ) {}
  get tagName() {
    return this.nodeName;
  }
  get firstChild() {
    return this.childNodes[0] ?? null;
  }
  get nextSibling(): Node0 | null {
    const sibs = this.parentNode?.childNodes ?? [];
    return sibs[sibs.indexOf(this) + 1] ?? null;
  }
  get textContent(): string {
    return this.nodeType === 3 ? this.nodeValue : this.childNodes.map((c) => c.textContent).join("");
  }
  set textContent(v: string) {
    this.childNodes = [];
    if (v) this.appendChild(this.ownerDocument.createTextNode(v));
  }
  appendChild<T extends Node0>(c: T): T {
    c.parentNode?.removeChild(c);
    c.parentNode = this;
    this.childNodes.push(c);
    return c;
  }
  insertBefore<T extends Node0>(c: T, before: Node0 | null): T {
    if (!before) return this.appendChild(c);
    c.parentNode?.removeChild(c);
    c.parentNode = this;
    this.childNodes.splice(this.childNodes.indexOf(before), 0, c);
    return c;
  }
  removeChild<T extends Node0>(c: T): T {
    this.childNodes.splice(this.childNodes.indexOf(c), 1);
    c.parentNode = null;
    return c;
  }
  setAttribute(n: string, v: string) {
    this.attributes.set(n, String(v));
  }
  getAttribute(n: string) {
    return this.attributes.get(n) ?? null;
  }
  removeAttribute(n: string) {
    this.attributes.delete(n);
  }
  addEventListener() {}
  removeEventListener() {}
}
class Doc0 {
  nodeType = 9;
  defaultView = globalThis;
  body = new Node0(1, "BODY", this);
  documentElement = new Node0(1, "HTML", this);
  createElement(tag: string) {
    return new Node0(1, tag.toUpperCase(), this);
  }
  createElementNS(_ns: string, tag: string) {
    return new Node0(1, tag.toUpperCase(), this);
  }
  createTextNode(text: string) {
    const n = new Node0(3, "#text", this);
    n.nodeValue = text;
    return n;
  }
  createComment(text: string) {
    const n = new Node0(8, "#comment", this);
    n.nodeValue = text;
    return n;
  }
  addEventListener() {}
  removeEventListener() {}
}

const g = globalThis as Record<string, unknown>;
const KEYS = ["window", "document", "Element", "HTMLElement", "Node", "HTMLIFrameElement"] as const;
const saved = new Map<string, unknown>();
let doc: Doc0;
beforeAll(() => {
  for (const k of KEYS) saved.set(k, g[k]);
  doc = new Doc0();
  g.window = globalThis;
  g.document = doc;
  g.Element = Node0;
  g.HTMLElement = Node0;
  g.Node = Node0;
  g.HTMLIFrameElement = class {};
});
afterAll(async () => {
  // Let React's scheduled passive effects run while `window` still exists.
  await new Promise((r) => setTimeout(r, 50));
  for (const k of KEYS) {
    const v = saved.get(k);
    if (v === undefined) delete g[k];
    else g[k] = v;
  }
});

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const T: Thread = {
  id: "thr-dem",
  workspaceId: "ws-1",
  targetId: "local",
  cwd: "/tmp",
  title: "Demoted helper",
  harness: "claude-code",
  modelKey: "m",
  routeId: "r",
  effort: "high",
  status: "idle",
  createdAt: "2026-12-21T09:00:00Z",
  updatedAt: "2026-12-21T10:00:00Z",
  lastActivityAt: "2026-12-21T10:00:00Z",
};

function snapshotStream(thread: Thread): ThreadStreamState {
  return { threadId: thread.id, hydratedFromSnapshot: true, hydratedThread: thread } as ThreadStreamState;
}

function Probe(props: {
  thread?: Thread;
  stream?: ThreadStreamState;
  routeKind: ChatRouteKind | null;
}) {
  const shape = useThreadLayoutShape(T.id, props.thread, props.stream, props.routeKind);
  const view = conversationView(shape, props.routeKind, Boolean(props.stream));
  return (
    <div
      data-view={view}
      data-captain-mode={String(captainMode(shape, props.routeKind))}
      data-confirmed={String(shape.confirmed)}
      data-pending={String(shape.pending)}
    />
  );
}

describe("TON-345 v2 M1: stale captain link flips on the first fresh answer", () => {
  test("snapshot (captain) → ordinary list → detail: chat turns, then placeholder at once, then plain", () => {
    const qc = createDefaultQueryClient();
    const container = doc.createElement("div");
    doc.body.appendChild(container);
    const root = createRoot(container as unknown as HTMLElement);
    const snapshot = snapshotStream({ ...T, isCaptain: true });
    const render = (thread?: Thread) =>
      flushSync(() =>
        root.render(
          <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
            <Probe routeKind="captain" stream={snapshot} thread={thread} />
          </CoreProvider>,
        ),
      );
    const view = () => (container.firstChild as Node0 | null)?.getAttribute("data-view");
    const attr = (n: string) => (container.firstChild as Node0 | null)?.getAttribute(n);

    // 1. Snapshot only (unconfirmed): the route-shaped chat skeleton, no cached turns, nothing
    //    captain-only started.
    render();
    expect(view()).toBe("chat-skeleton");
    expect(attr("data-confirmed")).toBe("false");

    // 2. A fresh thread list lands saying "ordinary": the page reacts without any re-render from
    //    props (the cache subscription drives it) and holds the placeholder (contradiction), still
    //    painting no turns, until the detail redirects.
    flushSync(() => {
      qc.setQueryData(queryKeys.threads.list({ archived: false, limit: 60 }), [{ ...T, isCaptain: false }]);
    });
    expect(view()).toBe("chat-skeleton");
    expect(attr("data-captain-mode")).toBe("true"); // route-shaped shell held until redirect
    expect(attr("data-confirmed")).toBe("true");
    expect(attr("data-pending")).toBe("true");

    // 3. The detail lands (ordinary): plain transcript.
    render({ ...T, isCaptain: false });
    expect(view()).toBe("plain-turns");
    expect(attr("data-captain-mode")).toBe("false");

    flushSync(() => root.unmount());
  });

  test("a valid warm captain link: skeleton over the snapshot, chat turns once a fresh list confirms", () => {
    const qc = createDefaultQueryClient();
    const container = doc.createElement("div");
    doc.body.appendChild(container);
    const root = createRoot(container as unknown as HTMLElement);
    flushSync(() =>
      root.render(
        <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
          <Probe routeKind="captain" stream={snapshotStream({ ...T, isCaptain: true })} />
        </CoreProvider>,
      ),
    );
    const view = () => (container.firstChild as Node0).getAttribute("data-view");
    expect(view()).toBe("chat-skeleton");
    flushSync(() => {
      qc.setQueryData(queryKeys.captains.all, [{ ...T, isCaptain: true, crewCount: 0, openCrewCount: 0, needsYou: false }]);
    });
    expect(view()).toBe("chat-turns");
    flushSync(() => root.unmount());
  });

  test("an older captain card loses to a fresher ordinary thread list (freshest record wins)", () => {
    const qc = createDefaultQueryClient();
    const container = doc.createElement("div");
    doc.body.appendChild(container);
    const root = createRoot(container as unknown as HTMLElement);
    qc.setQueryData(queryKeys.captains.all, [{ ...T, isCaptain: true, crewCount: 0, openCrewCount: 0, needsYou: false }], {
      updatedAt: 1_000,
    });
    flushSync(() =>
      root.render(
        <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
          <Probe routeKind="captain" stream={snapshotStream({ ...T, isCaptain: true })} />
        </CoreProvider>,
      ),
    );
    expect((container.firstChild as Node0).getAttribute("data-view")).toBe("chat-turns");
    flushSync(() => {
      qc.setQueryData(queryKeys.threads.list({ archived: false }), [{ ...T, isCaptain: false }], { updatedAt: 2_000 });
    });
    expect((container.firstChild as Node0).getAttribute("data-view")).toBe("chat-skeleton");
    flushSync(() => root.unmount());
  });
});
