import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  ThreadWSClient,
  WorkspaceWSClient,
  buildCloudSandboxWsUrl,
  withWsToken,
  workspaceEventEnvelopeSchema,
} from "./ws-client";
import { WORKSPACE_EVENT_TYPES } from "./ws-event-types";
import { buildThreadShellWsUrl } from "./shell-ws-url";

/** A WebSocket stand-in that records the URLs it was opened with. */
const recordingSocket = () => {
  const urls: string[] = [];
  class FakeWebSocket {
    readyState = 0;
    onopen: (() => void) | null = null;
    onmessage: ((event: MessageEvent) => void) | null = null;
    onerror: (() => void) | null = null;
    onclose: (() => void) | null = null;
    constructor(url: string) {
      urls.push(url);
    }
    send(): void {}
    close(): void {}
  }
  return { urls, WebSocketImpl: FakeWebSocket as unknown as typeof WebSocket };
};

describe("WebSocket auth token", () => {
  it("withWsToken appends ?token= only when there is a token", () => {
    assert.equal(withWsToken("ws://h/ws/events"), "ws://h/ws/events");
    assert.equal(withWsToken("ws://h/ws/events", () => "  "), "ws://h/ws/events");
    assert.equal(withWsToken("ws://h/ws/events", () => null), "ws://h/ws/events");
    assert.equal(
      withWsToken("ws://h/ws/events", () => "ton_sk_a+b/c"),
      "ws://h/ws/events?token=ton_sk_a%2Bb%2Fc",
    );
    assert.equal(
      withWsToken("ws://h/ws/threads/t1?after_seq=3", () => "ton_tt_x"),
      "ws://h/ws/threads/t1?after_seq=3&token=ton_tt_x",
    );
  });

  it("buildCloudSandboxWsUrl builds authenticated shell and desktop WS URLs", () => {
    assert.equal(
      buildCloudSandboxWsUrl(
        "https://app.example.com/",
        "sbx_abc",
        "shell",
        { cols: 100, rows: 30, cwd: "/workspace", pid: undefined },
        () => "ton_sk_tok",
        () => "ws_1",
      ),
      "wss://app.example.com/ws/cloud/sandboxes/sbx_abc/shell?cols=100&rows=30&cwd=%2Fworkspace&token=ton_sk_tok&workspaceId=ws_1",
    );
    assert.equal(
      buildCloudSandboxWsUrl("http://127.0.0.1:8618", "sbx_1", "desktop", undefined, () => null, () => null),
      "ws://127.0.0.1:8618/ws/cloud/sandboxes/sbx_1/desktop",
    );
  });

  it("buildThreadShellWsUrl builds authenticated device shell WS URLs (TON-246)", () => {
    assert.equal(
      buildThreadShellWsUrl(
        "https://app.example.com/",
        "th_123",
        { cols: 90, rows: 28, pid: 42 },
        () => "ton_sk_tok",
        () => "ws_1",
      ),
      "wss://app.example.com/ws/threads/th_123/shell?cols=90&rows=28&pid=42&token=ton_sk_tok&workspaceId=ws_1",
    );
    assert.equal(
      buildThreadShellWsUrl("http://127.0.0.1:8618", "th_local", { cols: 80, rows: 24 }, () => null, () => null),
      "ws://127.0.0.1:8618/ws/threads/th_local/shell?cols=80&rows=24",
    );
  });

  it("thread and workspace clients send the token on every (re)connect", () => {
    const { urls, WebSocketImpl } = recordingSocket();
    let token: string | undefined = "ton_sk_one";
    const thread = new ThreadWSClient({
      wsBaseUrl: "http://127.0.0.1:8618/",
      threadId: "th 1",
      initialAfterSeq: 4,
      WebSocketImpl,
      getAuthToken: () => token,
    });
    thread.connect();
    token = "ton_sk_two";
    thread.connect();
    thread.close();
    const events = new WorkspaceWSClient({ wsBaseUrl: "https://ton.example.com", WebSocketImpl, getAuthToken: () => token });
    events.connect();
    events.close();
    const plain = new WorkspaceWSClient({ wsBaseUrl: "ws://127.0.0.1:8618", WebSocketImpl });
    plain.connect();
    plain.close();
    assert.deepEqual(urls, [
      "ws://127.0.0.1:8618/ws/threads/th%201?after_seq=4&token=ton_sk_one",
      "ws://127.0.0.1:8618/ws/threads/th%201?after_seq=4&token=ton_sk_two",
      "wss://ton.example.com/ws/events?token=ton_sk_two",
      "ws://127.0.0.1:8618/ws/events",
    ]);
  });
});

/** A socket the test drives by hand: open it, feed it frames, see what was sent and closed. */
const controllableSocket = () => {
  const sockets: FakeSocket[] = [];
  let throwNext = false;
  class FakeSocket {
    readyState = 0;
    onopen: (() => void) | null = null;
    onmessage: ((event: MessageEvent) => void) | null = null;
    onerror: (() => void) | null = null;
    onclose: (() => void) | null = null;
    sent: string[] = [];
    closed = false;
    constructor(public url: string) {
      if (throwNext) {
        throwNext = false;
        throw new SyntaxError("blocked");
      }
      sockets.push(this);
    }
    send(data: string): void {
      this.sent.push(data);
    }
    close(): void {
      this.closed = true;
      this.readyState = 3;
    }
    open(): void {
      this.readyState = 1;
      this.onopen?.();
    }
    frame(payload: unknown): void {
      this.onmessage?.({ data: JSON.stringify(payload) } as MessageEvent);
    }
    drop(): void {
      this.readyState = 3;
      this.onclose?.();
    }
  }
  return { sockets, throwOnNextConnect: () => (throwNext = true), WebSocketImpl: FakeSocket as unknown as typeof WebSocket };
};

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
// Reconnect delays have a 100ms floor (computeBackoffDelayMs).
const fast = { pingIntervalMs: 10, pongTimeoutMs: 25, initialReconnectDelayMs: 100, maxReconnectDelayMs: 100, jitterRatio: 0 };

describe("WebSocket half-open sockets (TON-42)", () => {
  it("a workspace socket whose ping goes unanswered is replaced", async () => {
    const { sockets, WebSocketImpl } = controllableSocket();
    const client = new WorkspaceWSClient({ wsBaseUrl: "ws://h", WebSocketImpl, ...fast });
    client.connect();
    sockets[0]!.open();
    await sleep(60);
    assert.ok(sockets[0]!.sent.some((s) => s.includes('"ping"')), "pinged");
    assert.equal(sockets[0]!.closed, true, "silent socket closed");
    assert.equal(client.getStatus(), "reconnecting");
    await sleep(120);
    assert.equal(sockets.length, 2, "reconnected");
    client.close();
  });

  it("a socket that answers its pings is kept, and pong is not a workspace event", async () => {
    const { sockets, WebSocketImpl } = controllableSocket();
    const events: unknown[] = [];
    const client = new WorkspaceWSClient({ wsBaseUrl: "ws://h", WebSocketImpl, ...fast });
    client.onEvent((e) => events.push(e));
    client.connect();
    const ws = sockets[0]!;
    ws.open();
    const answer = setInterval(() => ws.frame({ type: "pong", ts: "now" }), 5);
    await sleep(80);
    clearInterval(answer);
    assert.equal(ws.closed, false);
    assert.equal(sockets.length, 1);
    assert.equal(client.getStatus(), "connected");
    assert.deepEqual(events, []);
    client.close();
  });

  it("a thread socket whose ping goes unanswered is replaced", async () => {
    const { sockets, WebSocketImpl } = controllableSocket();
    const client = new ThreadWSClient({ wsBaseUrl: "ws://h", threadId: "t1", WebSocketImpl, ...fast });
    client.connect();
    sockets[0]!.open();
    sockets[0]!.frame({ type: "hello" });
    await sleep(60);
    assert.equal(sockets[0]!.closed, true);
    await sleep(120);
    assert.equal(sockets.length, 2);
    client.close();
  });

  it("a constructor throw schedules a reconnect instead of getting stuck", async () => {
    const { sockets, throwOnNextConnect, WebSocketImpl } = controllableSocket();
    const client = new WorkspaceWSClient({ wsBaseUrl: "ws://h", WebSocketImpl, ...fast });
    throwOnNextConnect();
    client.connect();
    assert.equal(client.getStatus(), "reconnecting");
    assert.equal(sockets.length, 0);
    await sleep(140);
    assert.equal(sockets.length, 1, "second attempt opened a socket");
    client.close();
  });

  it("backoff resets on the first valid frame, not on open", async () => {
    const { sockets, WebSocketImpl } = controllableSocket();
    const client = new ThreadWSClient({
      wsBaseUrl: "ws://h",
      threadId: "t1",
      WebSocketImpl,
      pingIntervalMs: 60_000,
      initialReconnectDelayMs: 100,
      maxReconnectDelayMs: 10_000,
      jitterRatio: 0,
    });
    client.connect();
    // A server that accepts and closes at once: 100ms, then 200ms, then 400ms.
    sockets[0]!.open();
    sockets[0]!.drop();
    await sleep(130);
    assert.equal(sockets.length, 2);
    sockets[1]!.open();
    sockets[1]!.drop();
    await sleep(130);
    assert.equal(sockets.length, 2, "second retry waits longer than the first");
    await sleep(110);
    assert.equal(sockets.length, 3);
    // One valid frame proves the connection, so the next drop starts again from 100ms.
    sockets[2]!.open();
    sockets[2]!.frame({ type: "hello" });
    sockets[2]!.drop();
    await sleep(130);
    assert.equal(sockets.length, 4);
    client.close();
  });
});

describe("WorkspaceWSClient event envelope & workspace isolation (TON-264, TON-292)", () => {
  it("accepts and delivers all 5 realtime events previously dropped by workspaceEventEnvelopeSchema (TON-264)", () => {
    const { sockets, WebSocketImpl } = controllableSocket();
    const received: Array<{ type: string }> = [];
    const client = new WorkspaceWSClient({
      wsBaseUrl: "ws://h",
      WebSocketImpl,
      getWorkspaceId: () => "ws-1",
    });
    client.onEvent((ev) => received.push(ev));
    client.connect();
    const ws = sockets[0]!;
    ws.open();

    const payloads = [
      {
        type: "cloud_sandbox.updated",
        threadId: "th-1",
        sandbox: { id: "sb-1", threadId: "th-1", state: "paused" },
      },
      {
        type: "cloud_snapshot.updated",
        projectIds: ["proj-1"],
        cloudSnapshot: { id: "snap-1", branch: "main", state: "ready" },
      },
      {
        type: "cloud_service.updated",
      },
      {
        type: "thread.queue",
        threadId: "th-ws-1",
        queue: [{ id: "q-1", threadId: "th-ws-1", senderUserId: "u-2", message: "next" }],
      },
      {
        type: "turn.reaction",
        threadId: "th-ws-1",
        turnId: "turn-1",
        reaction: { userId: "u-2", messageKey: "assistant", emoji: "👍" },
      },
    ];

    for (const payload of payloads) {
      assert.equal(
        workspaceEventEnvelopeSchema.safeParse(payload).success,
        true,
        `${payload.type} accepted by envelope schema`,
      );
      ws.frame(payload);
    }

    // Unknown event types are still discarded before notifying listeners.
    assert.equal(workspaceEventEnvelopeSchema.safeParse({ type: "not.a.real.event" }).success, false);
    ws.frame({ type: "not.a.real.event" });

    assert.deepEqual(
      received.map((e) => e.type),
      [
        "cloud_sandbox.updated",
        "cloud_snapshot.updated",
        "cloud_service.updated",
        "thread.queue",
        "turn.reaction",
      ],
    );
    assert.ok(WORKSPACE_EVENT_TYPES.includes("cloud_sandbox.updated"));
    assert.ok(WORKSPACE_EVENT_TYPES.includes("cloud_snapshot.updated"));
    assert.ok(WORKSPACE_EVENT_TYPES.includes("cloud_service.updated"));
    assert.ok(WORKSPACE_EVENT_TYPES.includes("thread.queue"));
    assert.ok(WORKSPACE_EVENT_TYPES.includes("turn.reaction"));
    client.close();
  });

  it("drops WS frames when active workspace changes or event payload workspaceId mismatches (TON-292)", () => {
    const { sockets, WebSocketImpl } = controllableSocket();
    let activeWorkspace: string | null = "ws-a";
    const received: Array<{ type: string }> = [];
    const client = new WorkspaceWSClient({
      wsBaseUrl: "ws://h",
      WebSocketImpl,
      getWorkspaceId: () => activeWorkspace,
    });
    client.onEvent((ev) => received.push(ev));
    client.connect();
    const wsA = sockets[0]!;
    wsA.open();

    // Matching workspace & operator-global events pass through.
    wsA.frame({ type: "thread.created", thread: { id: "t-a", workspaceId: "ws-a" } });
    wsA.frame({ type: "cloud_service.updated" });
    // Mismatched top-level or nested workspaceId is dropped even on the current socket.
    wsA.frame({ type: "projects.updated", workspaceId: "ws-b" });
    wsA.frame({ type: "thread.updated", threadId: "t-b", thread: { id: "t-b", workspaceId: "ws-b" } });
    wsA.frame({
      type: "cloud_sandbox.updated",
      threadId: "t-b",
      sandbox: { id: "sb-b", workspaceId: "ws-b", state: "running" },
    });

    assert.deepEqual(
      received.map((e) => e.type),
      ["thread.created", "cloud_service.updated"],
    );

    // Switch active workspace before reconnect: late frames on old wsA socket are dropped
    // even when the frame carries no workspaceId field (e.g. billing.updated, thread.queue).
    activeWorkspace = "ws-b";
    wsA.frame({ type: "billing.updated" });
    wsA.frame({ type: "thread.queue", threadId: "t-a", queue: [] });
    assert.equal(received.length, 2);

    // After reconnect, wsB receives ws-b frames and drops ws-a frames.
    client.reconnect();
    const wsB = sockets[1]!;
    wsB.open();
    wsB.frame({ type: "thread.created", thread: { id: "t-b", workspaceId: "ws-b" } });
    wsB.frame({ type: "thread.created", thread: { id: "t-a", workspaceId: "ws-a" } });
    assert.equal(received.length, 3);
    assert.equal((received[2] as { thread?: { id: string } }).thread?.id, "t-b");

    // Logging out (activeWorkspace -> null) also drops frames and close() clears connectedWorkspaceId.
    activeWorkspace = null;
    wsB.frame({ type: "projects.updated" });
    assert.equal(received.length, 3);
    client.close();
    assert.equal(client.getConnectedWorkspaceId(), null);
  });
});
