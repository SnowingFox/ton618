import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";
import {
  CoreProvider,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  queryKeys,
  seedThreadDetailReactions,
  useThread,
  useWorkspaceStore,
  type PlatformAdapter,
  type ThreadDetail,
  type TurnReaction,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { ChatRoomContext, type ChatRoom } from "../workstreams/chat-presentation";
import { WorkstreamHumanTurnRow } from "../workstreams/workstream-message-row";
import { MaybeAnswerBubble } from "./chat-answer-bubble";
import { ChatMessageActions } from "./chat-message-actions";
import { ChatReactionChips } from "./chat-reaction-chips";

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

  contains(other: MockNode | null): boolean {
    let cur = other;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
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
}

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const ROOM: ChatRoom = {
  members: [
    { userId: "u-ana", name: "Ana Ruiz", owner: true },
    { userId: "u-ben", name: "Ben Okafor" },
  ],
  viewerId: "u-ana",
  captain: { id: "bot-ws-1", name: "Billing v2" },
};

const g = globalThis as Record<string, unknown>;
const DOM_KEYS = [
  "window",
  "document",
  "Element",
  "HTMLElement",
  "SVGElement",
  "HTMLIFrameElement",
  "Node",
  "requestAnimationFrame",
  "cancelAnimationFrame",
  "addEventListener",
  "removeEventListener",
  "matchMedia",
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
  g.requestAnimationFrame = (cb: (t: number) => void) => setTimeout(() => cb(Date.now()), 16);
  g.cancelAnimationFrame = (id: ReturnType<typeof setTimeout>) => clearTimeout(id);
  g.addEventListener = () => {};
  g.removeEventListener = () => {};
  g.matchMedia = () => ({
    matches: false,
    addEventListener: () => {},
    removeEventListener: () => {},
  });
});

beforeEach(() => {
  useWorkspaceStore.getState().clear();
});

afterEach(() => {
  for (const root of activeRoots) {
    flushSync(() => root.unmount());
  }
  activeRoots = [];
  globalThis.fetch = origFetch;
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

async function flushMicrotasks(ticks = 6) {
  for (let i = 0; i < ticks; i++) {
    await new Promise((r) => setTimeout(r, 0));
  }
}

describe("TON-296 Workstream chat reaction N+1 & optimistic-404 elimination", () => {
  test("mounting 30 Workstream turns + an optimistic turn fires ZERO GET .../reactions requests, renders seeded chips, and updates one turn on WS turn.reaction", async () => {
    const reactionRequests: string[] = [];
    const liveUpdatedReaction: TurnReaction = {
      turnId: "turn-5",
      threadId: "bot-ws-1",
      messageKey: "assistant",
      userId: "u-ben",
      userName: "Ben Okafor",
      emoji: "🎉",
      createdAt: "2026-12-20T10:05:00Z",
      updatedAt: "2026-12-20T10:05:00Z",
    };

    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      if (url.includes("/reactions")) {
        reactionRequests.push(url);
        if (url.includes("/turns/turn-5/reactions")) {
          return new Response(JSON.stringify({ reactions: [liveUpdatedReaction] }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
      }
      return new Response(JSON.stringify({}), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.auth.me(), {
      userId: "u-ana",
      name: "Ana Ruiz",
      workspaceId: "ws-1",
      activeWorkspaceId: "ws-1",
      authMode: "local",
    });

    const turns = Array.from({ length: 30 }, (_, idx) => ({
      id: `turn-${idx + 1}`,
      threadId: "bot-ws-1",
      turnIndex: idx + 1,
      userMessage: `Prompt ${idx + 1}`,
      harness: "claude-code" as const,
      modelKey: "claude-sonnet-4-5",
      routeId: "official",
      status: "completed" as const,
      startedAt: "2026-12-20T10:00:00Z",
    }));

    const seededReactions: TurnReaction[] = [
      {
        turnId: "turn-1",
        threadId: "bot-ws-1",
        messageKey: "user",
        userId: "u-ana",
        userName: "Ana Ruiz",
        emoji: "👍",
        createdAt: "2026-12-20T10:00:01Z",
        updatedAt: "2026-12-20T10:00:01Z",
      },
      {
        turnId: "turn-1",
        threadId: "bot-ws-1",
        messageKey: "assistant",
        userId: "u-ben",
        userName: "Ben Okafor",
        emoji: "❤️",
        createdAt: "2026-12-20T10:00:02Z",
        updatedAt: "2026-12-20T10:00:02Z",
      },
    ];

    const detail: Pick<ThreadDetail, "thread" | "turns" | "reactions"> = {
      thread: {
        id: "bot-ws-1",
        workspaceId: "ws-1",
        targetId: "tgt-cloud",
        cwd: "/workspace",
        title: "Billing v2",
        harness: "claude-code",
        modelKey: "claude-sonnet-4-5",
        routeId: "official",
        effort: "medium",
        status: "idle",
        isCaptain: true,
        captainKind: "workstream",
        createdAt: "2026-12-20T10:00:00Z",
        updatedAt: "2026-12-20T10:00:00Z",
        lastActivityAt: "2026-12-20T10:00:00Z",
      },
      turns,
      reactions: seededReactions,
    };
    seedThreadDetailReactions(qc, "bot-ws-1", detail);

    const container = mockDoc.createElement("div");
    mockDoc.body.appendChild(container);
    const root = createRoot(container as unknown as HTMLElement);
    activeRoots.push(root);

    flushSync(() => {
      root.render(
        <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <ChatRoomContext.Provider value={ROOM}>
              <div>
                {turns.map((t) => (
                  <React.Fragment key={t.id}>
                    <WorkstreamHumanTurnRow
                      person={{ userId: "u-ana", name: "Ana Ruiz", isYou: true }}
                      meta={{ captainWorking: false, showThinkingLine: false, showInlineThinking: false }}
                      threadId="bot-ws-1"
                      turnId={t.id}
                      turnStatus="completed"
                      text={t.userMessage}
                      readOnly={false}
                      onEdit={() => undefined}
                      blocks={[]}
                      captainName="Billing v2"
                      outcomeCommand={false}
                    >
                      {t.userMessage}
                    </WorkstreamHumanTurnRow>
                    <MaybeAnswerBubble
                      bubble
                      showActions
                      threadId="bot-ws-1"
                      turnId={t.id}
                      messageKey="assistant"
                      text={`Answer ${t.id}`}
                    >
                      {`Answer ${t.id}`}
                    </MaybeAnswerBubble>
                  </React.Fragment>
                ))}
                {/* In-flight optimistic send must never hit GET .../turns/optimistic-.../reactions */}
                <WorkstreamHumanTurnRow
                  person={{ userId: "u-ana", name: "Ana Ruiz", isYou: true }}
                  meta={{ captainWorking: true, showThinkingLine: false, showInlineThinking: false }}
                  threadId="bot-ws-1"
                  turnId="optimistic-send-42"
                  turnStatus="running"
                  text="Sending now"
                  readOnly={false}
                  onEdit={() => undefined}
                  blocks={[]}
                  captainName="Billing v2"
                  outcomeCommand={false}
                >
                  Sending now
                </WorkstreamHumanTurnRow>
              </div>
            </ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>,
      );
    });

    await flushMicrotasks();

    // Zero N+1 reaction requests and zero 404s for optimistic-*!
    expect(reactionRequests).toEqual([]);

    // Seeded reactions on turn-1 render on separate user vs assistant bubbles without collision.
    const chipsBefore = container.querySelectorAll('[data-slot="chat-reaction-chip"]');
    expect(chipsBefore).toHaveLength(2);
    expect(chipsBefore.map((n) => n.textContent)).toEqual(["👍1", "❤️1"]);

    // Live WS turn.reaction event for turn-5 triggers ONE single targeted GET for turn-5 only.
    applyWorkspaceEventToQueryClient(qc, {
      type: "turn.reaction",
      threadId: "bot-ws-1",
      turnId: "turn-5",
    });
    await flushMicrotasks(10);

    expect(reactionRequests).toEqual([
      "http://127.0.0.1:1/api/threads/bot-ws-1/turns/turn-5/reactions",
    ]);
    const chipsAfter = container.querySelectorAll('[data-slot="chat-reaction-chip"]');
    expect(chipsAfter).toHaveLength(3);
    expect(chipsAfter.map((n) => n.textContent)).toContain("🎉1");
  });

  test("direct ChatMessageActions & ChatReactionChips mount on optimistic-* turn ID hides React button and issues zero requests", async () => {
    const fetchedUrls: string[] = [];
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      if (url.includes("/reactions")) fetchedUrls.push(url);
      return new Response(JSON.stringify({}), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.auth.me(), {
      userId: "u-ana",
      name: "Ana Ruiz",
      workspaceId: "ws-1",
      activeWorkspaceId: "ws-1",
      authMode: "local",
    });

    const container = mockDoc.createElement("div");
    mockDoc.body.appendChild(container);
    const root = createRoot(container as unknown as HTMLElement);
    activeRoots.push(root);

    flushSync(() => {
      root.render(
        <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <ChatRoomContext.Provider value={ROOM}>
              <div>
                <ChatMessageActions
                  threadId="bot-ws-1"
                  turnId="optimistic-999"
                  messageKey="user"
                  text="hello"
                />
                <ChatReactionChips
                  threadId="bot-ws-1"
                  turnId="optimistic-999"
                  messageKey="user"
                />
              </div>
            </ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>,
      );
    });

    await flushMicrotasks();

    // Even if invalidated, optimistic-* turn IDs must never hit the network.
    applyWorkspaceEventToQueryClient(qc, {
      type: "turn.reaction",
      threadId: "bot-ws-1",
      turnId: "optimistic-999",
    });
    await flushMicrotasks();

    expect(fetchedUrls).toEqual([]);
    // React button is not rendered for an optimistic turn.
    expect(container.querySelectorAll('[aria-label="React to message"]')).toHaveLength(0);
    expect(container.querySelectorAll('[data-slot="chat-reaction-chips"]')).toHaveLength(0);
  });

  test("useThread fetches ThreadDetail once, seeds reactions for all returned turns, and fires zero per-turn reaction requests", async () => {
    const requestedUrls: string[] = [];
    const detail: ThreadDetail = {
      thread: {
        id: "bot-ws-2",
        workspaceId: "ws-1",
        targetId: "tgt-cloud",
        cwd: "/workspace",
        title: "Workstream E2E",
        harness: "claude-code",
        modelKey: "claude-sonnet-4-5",
        routeId: "official",
        effort: "medium",
        status: "idle",
        isCaptain: true,
        captainKind: "workstream",
        createdAt: "2026-12-20T10:00:00Z",
        updatedAt: "2026-12-20T10:00:00Z",
        lastActivityAt: "2026-12-20T10:00:00Z",
      },
      turns: [
        {
          id: "t-a",
          threadId: "bot-ws-2",
          turnIndex: 1,
          userMessage: "First",
          harness: "claude-code",
          modelKey: "claude-sonnet-4-5",
          routeId: "official",
          status: "completed",
          startedAt: "2026-12-20T10:00:00Z",
        },
        {
          id: "t-b",
          threadId: "bot-ws-2",
          turnIndex: 2,
          userMessage: "Second",
          harness: "claude-code",
          modelKey: "claude-sonnet-4-5",
          routeId: "official",
          status: "completed",
          startedAt: "2026-12-20T10:01:00Z",
        },
      ],
      blocks: [],
      reactions: [
        {
          turnId: "t-a",
          threadId: "bot-ws-2",
          messageKey: "assistant",
          userId: "u-ben",
          userName: "Ben Okafor",
          emoji: "✅",
          createdAt: "2026-12-20T10:00:05Z",
          updatedAt: "2026-12-20T10:00:05Z",
        },
      ],
      latestSeq: 2,
    };

    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      requestedUrls.push(url);
      if (url.includes("/api/threads/bot-ws-2")) {
        return new Response(JSON.stringify(detail), {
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
      userId: "u-ana",
      name: "Ana Ruiz",
      workspaceId: "ws-1",
      activeWorkspaceId: "ws-1",
      authMode: "local",
    });

    function WorkstreamView() {
      const q = useThread("bot-ws-2");
      return (
        <div>
          {(q.data?.turns ?? []).map((t) => (
            <ChatReactionChips key={t.id} threadId="bot-ws-2" turnId={t.id} messageKey="assistant" />
          ))}
        </div>
      );
    }

    const container = mockDoc.createElement("div");
    mockDoc.body.appendChild(container);
    const root = createRoot(container as unknown as HTMLElement);
    activeRoots.push(root);

    flushSync(() => {
      root.render(
        <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <ChatRoomContext.Provider value={ROOM}>
              <WorkstreamView />
            </ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>,
      );
    });

    await flushMicrotasks(10);

    // Only GET /api/threads/bot-ws-2 was fetched; ZERO /reactions requests!
    expect(requestedUrls.filter((u) => u.includes("/reactions"))).toEqual([]);
    expect(requestedUrls.filter((u) => u.includes("/api/threads/bot-ws-2"))).toHaveLength(1);

    const chips = container.querySelectorAll('[data-slot="chat-reaction-chip"]');
    expect(chips).toHaveLength(1);
    expect(chips[0]?.textContent).toBe("✅1");
  });
});
