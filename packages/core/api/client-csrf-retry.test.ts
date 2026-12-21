import assert from "node:assert/strict";
import { afterEach, describe, it } from "node:test";
import { Ton618ApiClient } from "./client";
import { useWorkspaceStore } from "../stores/workspace-store";

type Seen = { method: string; path: string; csrf: string | null };

// TON-118 (A5): after a deploy that changed the CSRF key (or a session rotation), a tab's
// stored CSRF token is stale. The client re-reads /api/auth/me and retries the mutation once.
const scriptedClient = (handlers: {
  me: () => Response;
  mutation: (csrf: string | null, attempt: number) => Response;
}) => {
  const seen: Seen[] = [];
  let attempts = 0;
  const client = new Ton618ApiClient({
    baseUrl: "http://ton.test/",
    fetch: (async (input: string | URL | Request, init?: RequestInit) => {
      const url = new URL(typeof input === "string" ? input : input.toString());
      const headers = new Headers(init?.headers);
      const method = init?.method ?? "GET";
      seen.push({ method, path: url.pathname, csrf: headers.get("X-Ton618-CSRF") });
      if (url.pathname === "/api/auth/me") return handlers.me();
      attempts += 1;
      return handlers.mutation(headers.get("X-Ton618-CSRF"), attempts);
    }) as typeof fetch,
  });
  return { client, seen };
};

const csrfRejected = () =>
  new Response(JSON.stringify({ code: "csrf_rejected", error: "invalid CSRF token" }), { status: 403 });

describe("api client CSRF retry", () => {
  afterEach(() => useWorkspaceStore.getState().clear());

  it("refetches the CSRF token and retries a refused mutation once", async () => {
    useWorkspaceStore.getState().setCsrfToken("stale");
    const { client, seen } = scriptedClient({
      me: () => new Response(JSON.stringify({ csrfToken: "fresh", signedIn: true }), { status: 200 }),
      mutation: (csrf) =>
        csrf === "fresh" ? new Response(JSON.stringify({ revoked: 2 }), { status: 200 }) : csrfRejected(),
    });
    const res = await client.revokeOtherAuthSessions();
    assert.deepEqual(res, { revoked: 2 });
    assert.deepEqual(
      seen.map((s) => [s.method, s.path, s.csrf]),
      [
        ["POST", "/api/auth/sessions/revoke-others", "stale"],
        ["GET", "/api/auth/me", null],
        ["POST", "/api/auth/sessions/revoke-others", "fresh"],
      ],
    );
    assert.equal(useWorkspaceStore.getState().csrfToken, "fresh");
  });

  it("retries at most once and surfaces the error when the token did not change", async () => {
    useWorkspaceStore.getState().setCsrfToken("same");
    const { client, seen } = scriptedClient({
      me: () => new Response(JSON.stringify({ csrfToken: "same" }), { status: 200 }),
      mutation: () => csrfRejected(),
    });
    await assert.rejects(client.revokeAuthSession("s1"), (err: Error & { code?: string }) => err.code === "csrf_rejected");
    assert.equal(seen.filter((s) => s.method === "DELETE").length, 1);
  });

  it("retries only once even if the second attempt is refused again", async () => {
    let n = 0;
    useWorkspaceStore.getState().setCsrfToken("t0");
    const { client, seen } = scriptedClient({
      me: () => new Response(JSON.stringify({ csrfToken: `t${++n}` }), { status: 200 }),
      mutation: () => csrfRejected(),
    });
    await assert.rejects(client.revokeOtherAuthSessions());
    assert.equal(seen.filter((s) => s.method === "POST").length, 2);
  });

  it("does not replay a mutation if the active workspace changes during CSRF refresh", async () => {
    const store = useWorkspaceStore.getState();
    store.setActiveWorkspaceId("a");
    store.setCsrfToken("stale");
    const { client, seen } = scriptedClient({
      me: () => {
        store.setActiveWorkspaceId("b");
        store.setCsrfToken("current");
        return Response.json({ csrfToken: "previous" });
      },
      mutation: () => csrfRejected(),
    });
    await assert.rejects(client.createApiKey({ name: "Test" }));
    assert.deepEqual(seen.map((s) => s.path), ["/api/api-keys", "/api/auth/me"]);
    assert.equal(useWorkspaceStore.getState().csrfToken, "current");
  });

  it("never retries other 403s or reads", async () => {
    useWorkspaceStore.getState().setCsrfToken("t");
    const { client, seen } = scriptedClient({
      me: () => new Response(JSON.stringify({ csrfToken: "other" }), { status: 200 }),
      mutation: () => new Response(JSON.stringify({ code: "forbidden", error: "no" }), { status: 403 }),
    });
    await assert.rejects(client.revokeOtherAuthSessions());
    assert.deepEqual(seen.map((s) => s.path), ["/api/auth/sessions/revoke-others"]);
  });
});
