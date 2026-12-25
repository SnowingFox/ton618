import assert from "node:assert/strict";
import { afterEach, it as test } from "node:test";
import { serverKeepsCopies } from "./copies-notice";

const real = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = real;
});
const answer = (make: () => Response | Promise<Response>) => {
  const asked: string[] = [];
  globalThis.fetch = (async (url: string) => (asked.push(url), make())) as unknown as typeof fetch;
  return asked;
};

test("the site says it only where the server keeps copies, and a lost answer changes nothing", async () => {
  const asked = answer(() => Response.json({ ok: true, cloudCopies: false }));
  assert.equal(await serverKeepsCopies("http://server.test/"), false);
  assert.deepEqual(asked, ["http://server.test/api/health"]);
  answer(() => Response.json({ ok: true, cloudCopies: true }));
  assert.equal(await serverKeepsCopies("http://server.test"), true);
  answer(() => Promise.reject(new Error("away")));
  assert.equal(await serverKeepsCopies("http://server.test"), true);
  answer(() => new Response("<html>", { status: 502 }));
  assert.equal(await serverKeepsCopies("http://server.test"), true);
  answer(() => Response.json({ ok: true })); // an older server
  assert.equal(await serverKeepsCopies("http://server.test"), false);
  assert.equal(await serverKeepsCopies(undefined), false);
});
