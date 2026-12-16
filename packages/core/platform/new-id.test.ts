import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { newId, newIdWith, type IdCrypto } from "./new-id";

const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

function fill(byte: number): IdCrypto["getRandomValues"] {
  return <T extends ArrayBufferView | null>(array: T): T => {
    (array as unknown as Uint8Array).fill(byte);
    return array;
  };
}

describe("newIdWith", () => {
  it("uses randomUUID when it is a function, called as a method", () => {
    const source = {
      calls: 0,
      randomUUID(this: { calls: number }) {
        // A detached call would have `this` undefined and throw here.
        this.calls += 1;
        return "11111111-2222-4333-8444-555555555555";
      },
    };
    assert.equal(newIdWith(source as IdCrypto), "11111111-2222-4333-8444-555555555555");
    assert.equal(source.calls, 1);
  });

  it("insecure context: no randomUUID, builds a v4 from getRandomValues", () => {
    let seen: ArrayBufferView | null = null;
    const source: IdCrypto = {
      getRandomValues<T extends ArrayBufferView | null>(array: T): T {
        seen = array;
        (array as unknown as Uint8Array).fill(0xff);
        return array;
      },
    };
    const id = newIdWith(source);
    assert.ok(seen && (seen as ArrayBufferView) instanceof Uint8Array);
    assert.equal((seen as unknown as Uint8Array).length, 16);
    assert.match(id, UUID_V4);
    // 0xff bytes with the version and variant bits forced.
    assert.equal(id, "ffffffff-ffff-4fff-bfff-ffffffffffff");
  });

  it("getRandomValues fallback sets version and variant from zero bytes", () => {
    assert.equal(newIdWith({ getRandomValues: fill(0) }), "00000000-0000-4000-8000-000000000000");
  });

  it("a throwing randomUUID falls back to getRandomValues", () => {
    const source: IdCrypto = {
      randomUUID: () => {
        throw new TypeError("not allowed");
      },
      getRandomValues: fill(0xab),
    };
    assert.equal(newIdWith(source), "abababab-abab-4bab-abab-abababababab");
  });

  it("no Web Crypto at all: builds a v4 from Math.random", () => {
    const original = Math.random;
    let calls = 0;
    Math.random = () => {
      calls += 1;
      return 0.5;
    };
    try {
      assert.equal(newIdWith(undefined), "80808080-8080-4080-8080-808080808080");
      assert.equal(calls, 16);
      assert.match(newIdWith({}), UUID_V4);
    } finally {
      Math.random = original;
    }
  });

  it("Math.random fallback yields distinct v4 ids", () => {
    const ids = new Set(Array.from({ length: 200 }, () => newIdWith(undefined)));
    assert.equal(ids.size, 200);
    for (const id of ids) assert.match(id, UUID_V4);
  });
});

describe("newId", () => {
  it("returns distinct v4 ids from the runtime crypto", () => {
    const a = newId();
    const b = newId();
    assert.match(a, UUID_V4);
    assert.match(b, UUID_V4);
    assert.notEqual(a, b);
  });

  it("works when the runtime crypto has no randomUUID (plain HTTP origin)", () => {
    const original = Object.getOwnPropertyDescriptor(globalThis, "crypto");
    const real = globalThis.crypto;
    Object.defineProperty(globalThis, "crypto", {
      configurable: true,
      value: { getRandomValues: real.getRandomValues.bind(real) },
    });
    try {
      assert.match(newId(), UUID_V4);
    } finally {
      if (original) Object.defineProperty(globalThis, "crypto", original);
    }
    assert.equal(typeof globalThis.crypto.randomUUID, "function");
  });
});
