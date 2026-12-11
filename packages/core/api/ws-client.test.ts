import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { ThreadWSClient, WorkspaceWSClient, withWsToken } from "./ws-client";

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
