import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { Ton618ApiClient, Ton618ApiError } from "./client";

/** A client whose fetch returns a fixed HTTP response. */
const clientResponding = (
  response: () => Response,
): Ton618ApiClient =>
  new Ton618ApiClient({
    baseUrl: "http://ton.test",
    fetch: (async () => response()) as typeof fetch,
  });

const expectApiError = async (
  promise: Promise<unknown>,
): Promise<Ton618ApiError> => {
  try {
    await promise;
  } catch (error) {
    assert.ok(
      error instanceof Ton618ApiError,
      `expected Ton618ApiError, got ${String(error)}`,
    );
    return error;
  }
  assert.fail("expected the request to reject");
};

describe("Ton618ApiClient error mapping", () => {
  it("reads Retry-After and retryAfterSeconds from a 429 body", async () => {
    const client = clientResponding(
      () =>
        new Response(
          JSON.stringify({
            code: "rate_limited",
            error: "Rate limit exceeded for this API key; retry in 42s",
            retryAfterSeconds: 42,
          }),
          {
            status: 429,
            headers: { "Retry-After": "42", "Content-Type": "application/json" },
          },
        ),
    );
    const error = await expectApiError(client.health());
    assert.equal(error.status, 429);
    assert.equal(error.code, "rate_limited");
    assert.equal(error.retryAfterSeconds, 42);
    assert.match(error.message, /retry in 42s/);
  });

  it("falls back to the JSON retryAfterSeconds when the header is absent", async () => {
    const client = clientResponding(
      () =>
        new Response(JSON.stringify({ retryAfterSeconds: 7 }), {
          status: 429,
        }),
    );
    const error = await expectApiError(client.health());
    assert.equal(error.retryAfterSeconds, 7);
  });

  it("parses a Retry-After HTTP date", async () => {
    const retryAt = new Date(Date.now() + 30_000).toUTCString();
    const client = clientResponding(
      () => new Response("slow down", { status: 429, headers: { "Retry-After": retryAt } }),
    );
    const error = await expectApiError(client.health());
    assert.ok(error.retryAfterSeconds !== undefined);
    assert.ok(error.retryAfterSeconds >= 25 && error.retryAfterSeconds <= 30);
  });

  it("keeps a plain-text non-JSON error body in details", async () => {
    const client = clientResponding(
      () =>
        new Response("upstream connect error or disconnect/reset before headers", {
          status: 502,
        }),
    );
    const error = await expectApiError(client.health());
    assert.equal(error.status, 502);
    assert.equal(error.code, "http_502");
    assert.equal(typeof error.details, "string");
    assert.match(error.details as string, /upstream connect error/);
  });

  it("wraps a non-JSON 2xx response in Ton618ApiError instead of SyntaxError", async () => {
    const client = clientResponding(
      () => new Response("<!doctype html><html></html>", { status: 200 }),
    );
    const error = await expectApiError(client.health());
    assert.equal(error.code, "invalid_json");
    assert.equal(error.status, 200);
    assert.match(error.message, /non-JSON response/);
    assert.match(error.details as string, /doctype html/);
  });

  it("still returns parsed JSON on a 2xx response", async () => {
    const client = clientResponding(
      () => new Response(JSON.stringify({ ok: true }), { status: 200 }),
    );
    assert.deepEqual(await client.health(), { ok: true });
  });
});
