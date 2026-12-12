import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  shouldRecoverWorkspaceState,
  ThreadWSClient,
  WorkspaceWSClient,
  withWsToken,
} from "./ws-client";

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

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

/** A controllable WebSocket stand-in for connection lifecycle tests. */
const controllableSocket = () => {
  const instances: FakeSocket[] = [];
  class FakeSocket {
    readyState = 0;
    onopen: (() => void) | null = null;
    onmessage: ((event: MessageEvent) => void) | null = null;
    onerror: (() => void) | null = null;
    onclose: (() => void) | null = null;
    sent: string[] = [];
    closed = false;
    constructor(public url: string) {
      instances.push(this);
    }
    send(data: string): void {
      this.sent.push(data);
    }
    close(): void {
      this.closed = true;
      this.readyState = 3;
      this.onclose?.();
    }
    open(): void {
      this.readyState = 1;
      this.onopen?.();
    }
    emit(payload: unknown): void {
      this.onmessage?.({ data: JSON.stringify(payload) } as MessageEvent);
    }
  }
  return {
    instances,
    WebSocketImpl: FakeSocket as unknown as typeof WebSocket,
  };
};

describe("WebSocket reconnect recovery", () => {
  it("refetches only on a reconnect, not the initial connect", () => {
    assert.equal(shouldRecoverWorkspaceState("reconnecting", "connected"), true);
    assert.equal(shouldRecoverWorkspaceState("connecting", "connected"), false);
    assert.equal(shouldRecoverWorkspaceState("connected", "reconnecting"), false);
  });

  it("drops a workspace socket that never answers a ping", async () => {
    const { instances, WebSocketImpl } = controllableSocket();
    const client = new WorkspaceWSClient({
      wsBaseUrl: "ws://h",
      WebSocketImpl,
      pingIntervalMs: 20,
      pongTimeoutMs: 10,
      initialReconnectDelayMs: 1_000,
      jitterRatio: 0,
    });
    client.connect();
    instances[0].open();
    assert.equal(client.getStatus(), "connected");

    await sleep(60);
    assert.equal(instances[0].closed, true, "half-open socket should be closed");
    assert.equal(client.getStatus(), "reconnecting");
    client.close();
  });

  it("keeps a workspace socket open while pongs arrive", async () => {
    const { instances, WebSocketImpl } = controllableSocket();
    const client = new WorkspaceWSClient({
      wsBaseUrl: "ws://h",
      WebSocketImpl,
      pingIntervalMs: 20,
      pongTimeoutMs: 15,
      initialReconnectDelayMs: 1_000,
      jitterRatio: 0,
    });
    client.connect();
    instances[0].open();

    for (let i = 0; i < 16; i += 1) {
      await sleep(5);
      instances[0].emit({ type: "pong" });
    }
    assert.equal(client.getStatus(), "connected");
    assert.equal(instances.length, 1);
    assert.equal(instances[0].closed, false);
    client.close();
  });

  it("does not dispatch pong as a workspace event", () => {
    const { instances, WebSocketImpl } = controllableSocket();
    const client = new WorkspaceWSClient({ wsBaseUrl: "ws://h", WebSocketImpl });
    const events: unknown[] = [];
    client.onEvent((event) => events.push(event));
    client.connect();
    instances[0].open();
    instances[0].emit({ type: "pong" });
    assert.deepEqual(events, []);
    client.close();
  });

  it("drops a half-open thread socket when pong is missing", async () => {
    const { instances, WebSocketImpl } = controllableSocket();
    const client = new ThreadWSClient({
      wsBaseUrl: "ws://h",
      threadId: "t1",
      WebSocketImpl,
      pingIntervalMs: 20,
      pongTimeoutMs: 10,
      initialReconnectDelayMs: 1_000,
      jitterRatio: 0,
    });
    client.connect();
    instances[0].open();
    await sleep(60);
    assert.equal(instances[0].closed, true);
    assert.equal(client.getStatus(), "reconnecting");
    client.close();
  });

  it("does not tight-loop when the server closes right after the handshake", async () => {
    const { instances, WebSocketImpl } = controllableSocket();
    const client = new WorkspaceWSClient({
      wsBaseUrl: "ws://h",
      WebSocketImpl,
      pingIntervalMs: 10_000,
      pongTimeoutMs: 10_000,
      initialReconnectDelayMs: 100,
      maxReconnectDelayMs: 100,
      jitterRatio: 0,
    });
    client.connect();
    instances[0].open();
    instances[0].close();
    assert.equal(client.getStatus(), "reconnecting");

    await sleep(150);
    assert.equal(instances.length, 2);
    // The open + immediate close left the attempt counter at 1; a valid frame
    // is what proves the connection and resets it.
    assert.equal(
      (client as unknown as { reconnectAttempt: number }).reconnectAttempt,
      1,
    );
    instances[1].open();
    instances[1].emit({ type: "thread.deleted", threadId: "t1" });
    assert.equal(
      (client as unknown as { reconnectAttempt: number }).reconnectAttempt,
      0,
    );
    client.close();
  });

  it("reconnects instead of getting stuck when the constructor throws", () => {
    class ThrowingSocket {
      constructor() {
        throw new Error("blocked");
      }
    }
    const client = new WorkspaceWSClient({
      wsBaseUrl: "ws://h",
      WebSocketImpl: ThrowingSocket as unknown as typeof WebSocket,
    });
    assert.doesNotThrow(() => client.connect());
    assert.equal(client.getStatus(), "reconnecting");
    client.close();
  });
});
