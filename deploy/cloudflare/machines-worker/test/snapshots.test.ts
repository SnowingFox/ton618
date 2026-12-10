import { describe, expect, it, vi } from "vitest";
import { ApiError } from "../src/http";
import { handle } from "../src/router";
import { deleteSnapshot } from "../src/snapshots";
import type { Env } from "../src/types";
import { FakeWorld, req } from "./fakes";

const env = (extra: Partial<Env> = {}) => ({ CF_API_TOKEN: "cf-api", CF_ACCOUNT_ID: "acct123", ...extra }) as Env;

function fakeFetch(status: number, body: unknown) {
  return vi.fn(async (_url: string | URL | Request, _init?: RequestInit) => new Response(JSON.stringify(body), { status }));
}

async function rejection(p: Promise<unknown>): Promise<string> {
  try {
    await p;
  } catch (err) {
    if (err instanceof ApiError) return `${err.status}:${err.code}`;
    throw err;
  }
  return "resolved";
}

describe("deleteSnapshot", () => {
  it("returns 501 when the API token or account is missing", async () => {
    expect(await rejection(deleteSnapshot({} as Env, "s1"))).toBe("501:snapshot_deletion_unavailable");
    expect(await rejection(deleteSnapshot({ CF_API_TOKEN: "x" } as Env, "s1"))).toBe("501:snapshot_deletion_unavailable");
  });

  it("calls the Containers snapshots API with the token and jurisdiction", async () => {
    const f = fakeFetch(200, { success: true, errors: [], result: { id: "s1", bytes_reclaimed: 4728 } });
    const out = await deleteSnapshot(env({ CF_SNAPSHOT_JURISDICTION: "eu" }), "s1", f as unknown as typeof fetch);
    expect(out).toEqual({ snapshotId: "s1", deleted: true, pending: false, bytesReclaimed: 4728 });
    const [url, init] = f.mock.calls[0]!;
    expect(String(url)).toBe("https://api.cloudflare.com/client/v4/accounts/acct123/containers/snapshots/s1?jurisdiction=eu");
    expect(init?.method).toBe("DELETE");
    expect(new Headers(init?.headers).get("authorization")).toBe("Bearer cf-api");
  });

  it("reports 202 as pending and 404 as already deleted", async () => {
    expect(await deleteSnapshot(env(), "s1", fakeFetch(202, { result: { id: "s1" } }) as unknown as typeof fetch)).toEqual({ snapshotId: "s1", deleted: false, pending: true });
    expect(await deleteSnapshot(env(), "s1", fakeFetch(404, { errors: [{ code: "SNAPSHOT_NOT_FOUND" }] }) as unknown as typeof fetch)).toEqual({
      snapshotId: "s1",
      deleted: true,
      pending: false,
    });
  });

  it("maps conflicts, auth failures and rate limits", async () => {
    const conflict = fakeFetch(409, { errors: [{ code: "SNAPSHOT_IN_USE", message: "in use" }] });
    expect(await rejection(deleteSnapshot(env(), "s1", conflict as unknown as typeof fetch))).toBe("409:snapshot_in_use");
    expect(await rejection(deleteSnapshot(env(), "s1", fakeFetch(403, { errors: [{ message: "no" }] }) as unknown as typeof fetch))).toBe("502:cloudflare_auth");
    expect(await rejection(deleteSnapshot(env(), "s1", fakeFetch(429, {}) as unknown as typeof fetch))).toBe("429:rate_limited");
    expect(await rejection(deleteSnapshot(env(), "s1", fakeFetch(500, {}) as unknown as typeof fetch))).toBe("502:cloudflare_error");
  });
});

describe("DELETE /v1/snapshots/:id", () => {
  it("returns a clear 501 when deletion is not configured", async () => {
    const world = new FakeWorld();
    const res = await handle(req("DELETE", "/v1/snapshots/s1"), world.env);
    expect(res.status).toBe(501);
    const body = (await res.json()) as { code: string; message: string };
    expect(body.code).toBe("snapshot_deletion_unavailable");
    expect(body.message).toContain("CF_API_TOKEN");
  });

  it("validates the snapshot id", async () => {
    const world = new FakeWorld();
    const res = await handle(req("DELETE", "/v1/snapshots/bad%20id"), world.env);
    expect(res.status).toBe(400);
  });
});
