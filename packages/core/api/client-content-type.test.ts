import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { GalaxiaApiClient } from "./client";

type Seen = { method: string; path: string; contentType: string | null; body?: string };

const recordingClient = () => {
  const seen: Seen[] = [];
  const client = new GalaxiaApiClient({
    baseUrl: "http://ton.test/",
    fetch: (async (input: string | URL | Request, init?: RequestInit) => {
      const url = new URL(typeof input === "string" ? input : input.toString());
      const headers = new Headers(init?.headers);
      seen.push({
        method: init?.method ?? "GET",
        path: url.pathname,
        contentType: headers.get("Content-Type"),
        body: typeof init?.body === "string" ? init.body : undefined,
      });
      return new Response(JSON.stringify({}), { status: 200 });
    }) as typeof fetch,
  });
  return { client, seen };
};

describe("api client Content-Type", () => {
  it("sends application/json on every mutation, including bodiless ones", async () => {
    const { client, seen } = recordingClient();
    await client.startCodexDevice();
    await client.cancelCodexDevice("s1");
    await client.connectClaude({ token: "sk-ant-oat01-x" });
    await client.deleteModelConnection("c1");
    assert.deepEqual(
      seen.map((s) => [s.method, s.path, s.contentType]),
      [
        ["POST", "/api/model-connections/codex/device", "application/json"],
        ["DELETE", "/api/model-connections/codex/device/s1", "application/json"],
        ["POST", "/api/model-connections/claude", "application/json"],
        ["DELETE", "/api/model-connections/c1", "application/json"],
      ],
    );
    assert.equal(seen[0]!.body, undefined, "bodiless POST stays bodiless");
  });

  it("does not set Content-Type on reads", async () => {
    const { client, seen } = recordingClient();
    await client.getCodexDevice("s1");
    assert.equal(seen[0]!.contentType, null);
  });
});
