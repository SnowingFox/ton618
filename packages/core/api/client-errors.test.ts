import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { SERVER_TOO_OLD, Ton618ApiClient, Ton618ApiError, parseRetryAfterSeconds } from "./client";
import { shouldRetryQuery } from "./retry";

const answering = (response: () => Response) =>
  new Ton618ApiClient({ baseUrl: "http://127.0.0.1:8618", fetch: (async () => response()) as unknown as typeof fetch });

const failure = async (promise: Promise<unknown>): Promise<Ton618ApiError> => {
  try {
    await promise;
  } catch (error) {
    assert.ok(error instanceof Ton618ApiError, `expected Ton618ApiError, got ${String(error)}`);
    return error;
  }
  assert.fail("expected the request to fail");
};

describe("Ton618ApiClient errors (TON-38)", () => {
  it("reads Retry-After from the header, else retryAfterSeconds from the body", async () => {
    const fromHeader = await failure(
      answering(
        () =>
          new Response(JSON.stringify({ code: "rate_limited", error: "retry in 42s", retryAfterSeconds: 9 }), {
            status: 429,
            headers: { "Retry-After": "42" },
          }),
      ).health(),
    );
    assert.equal(fromHeader.status, 429);
    assert.equal(fromHeader.code, "rate_limited");
    assert.equal(fromHeader.retryAfterSeconds, 42);
    assert.equal(fromHeader.message, "retry in 42s");

    const fromBody = await failure(answering(() => new Response(JSON.stringify({ retryAfterSeconds: 7 }), { status: 429 })).health());
    assert.equal(fromBody.retryAfterSeconds, 7);
  });

  it("parses Retry-After as seconds or an HTTP date", () => {
    assert.equal(parseRetryAfterSeconds("30"), 30);
    assert.equal(parseRetryAfterSeconds(" 1.2 "), 2);
    assert.equal(parseRetryAfterSeconds(""), undefined);
    assert.equal(parseRetryAfterSeconds("soon"), undefined);
    const inHalfAMinute = parseRetryAfterSeconds(new Date(Date.now() + 30_000).toUTCString());
    assert.ok(inHalfAMinute !== undefined && inHalfAMinute >= 28 && inHalfAMinute <= 30, String(inHalfAMinute));
    assert.equal(parseRetryAfterSeconds(new Date(Date.now() - 60_000).toUTCString()), 0);
  });

  it("keeps a plain-text error body as details", async () => {
    const error = await failure(answering(() => new Response("upstream connect error", { status: 502 })).health());
    assert.equal(error.status, 502);
    assert.equal(error.code, "http_502");
    assert.equal(error.details, "upstream connect error");
  });

  it("turns a non-JSON 2xx into an invalid_json API error", async () => {
    const error = await failure(answering(() => new Response("<!doctype html><html></html>", { status: 200 })).health());
    assert.equal(error.code, "invalid_json");
    assert.equal(error.status, 200);
    assert.match(String(error.details), /doctype html/);
  });

  it("still returns JSON from a 2xx", async () => {
    assert.deepEqual(await answering(() => new Response(JSON.stringify({ ok: true }), { status: 200 })).health(), { ok: true });
  });
});

describe("shouldRetryQuery (TON-38)", () => {
  const apiError = (status: number, code?: string) => new Ton618ApiError(`status ${status}`, { status, code });

  it("retries a 5xx or a network failure once", () => {
    assert.equal(shouldRetryQuery(0, apiError(500)), true);
    assert.equal(shouldRetryQuery(0, apiError(503)), true);
    assert.equal(shouldRetryQuery(0, new TypeError("fetch failed")), true);
    assert.equal(shouldRetryQuery(1, new TypeError("fetch failed")), false);
    assert.equal(shouldRetryQuery(1, apiError(500)), false);
  });

  it("never retries a 4xx, including 401 and 429", () => {
    for (const status of [400, 401, 403, 404, 409, 422, 424, 429]) {
      assert.equal(shouldRetryQuery(0, apiError(status)), false, `status ${status}`);
    }
    assert.equal(shouldRetryQuery(0, { status: 401 }), false);
    assert.equal(shouldRetryQuery(0, { code: "unauthorized" }), false);
  });

  it("never retries an aborted query", () => {
    const aborted = new Error("aborted");
    aborted.name = "AbortError";
    assert.equal(shouldRetryQuery(0, aborted), false);
  });
});

describe("a server from before personal projects (TON-408)", () => {
  const create = async (scope: "personal" | "workspace", answer: () => Response) => {
    const asked: string[] = [];
    const client = new Ton618ApiClient({
      baseUrl: "http://127.0.0.1:8618",
      fetch: (async (url: string) => {
        asked.push(new URL(url).pathname);
        return answer();
      }) as unknown as typeof fetch,
    });
    const error = await failure(client.createProject({ name: "p", targetId: "cloud", cwd: "", scope }));
    return { asked, code: error.code, message: error.message };
  };
  const personal = "This server is older and can't make personal projects yet. Update it first.";

  it("is asked once, on the route it doesn't know, and never on the old one", async () => {
    for (const answer of [
      () => new Response(null, { status: 405 }),
      () => new Response("404 page not found", { status: 404 }),
      () => new Response(JSON.stringify({ code: "not_found", error: "endpoint not found" }), { status: 404 }),
    ]) {
      assert.deepEqual(await create("personal", answer), { asked: ["/api/projects/scoped"], code: SERVER_TOO_OLD, message: personal });
    }
    const workspace = await create("workspace", () => new Response(null, { status: 405 }));
    assert.equal(workspace.message, "This server is older and doesn't know personal and workspace projects yet. Update it first.");
  });

  it("isn't blamed for another refusal", async () => {
    const gone = await create("personal", () => new Response(JSON.stringify({ code: "not_found", error: "target not found" }), { status: 404 }));
    assert.deepEqual([gone.code, gone.message], ["not_found", "target not found"]);
  });
});
