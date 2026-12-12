import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { Ton618ApiError } from "./client";
import { shouldRetryQuery } from "./retry";

const apiError = (status: number) =>
  new Ton618ApiError(`status ${status}`, { status });

describe("shouldRetryQuery", () => {
  it("retries a transient 5xx once", () => {
    assert.equal(shouldRetryQuery(0, apiError(500)), true);
    assert.equal(shouldRetryQuery(0, apiError(503)), true);
  });

  it("never retries deterministic 4xx responses", () => {
    for (const status of [400, 401, 403, 404, 409, 422]) {
      assert.equal(shouldRetryQuery(0, apiError(status)), false, `status ${status}`);
    }
  });

  it("does not retry 429 so the Retry-After window is honored", () => {
    assert.equal(shouldRetryQuery(0, apiError(429)), false);
  });

  it("retries a network failure once and then stops", () => {
    assert.equal(shouldRetryQuery(0, new TypeError("fetch failed")), true);
    assert.equal(shouldRetryQuery(1, new TypeError("fetch failed")), false);
  });

  it("does not retry aborted queries", () => {
    const aborted = new Error("aborted");
    aborted.name = "AbortError";
    assert.equal(shouldRetryQuery(0, aborted), false);
  });
});
