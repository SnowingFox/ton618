import assert from "node:assert/strict";
import { afterEach, describe, it as test } from "node:test";
import { ANSWER_AD_PLACEMENT_ID, handleGravityAdRequest } from "./gravity-ad-handler";

const realFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = realFetch;
});

const SERVER = "http://ton618.test";
const GRAVITY = "http://gravity.test/api/v1/ad";
const AD = { adText: "Text", title: "Title", clickUrl: "https://g.test/c", impUrl: "https://g.test/i", placement_id: ANSWER_AD_PLACEMENT_ID };

/** Records what reaches Gravity; the session belongs to user-1. */
function stubNetwork(opts: { session?: number; gravity?: () => Response } = {}) {
  const sent: Array<Record<string, any>> = [];
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    if (url === `${SERVER}/api/auth/me`) return Response.json({ userId: "user-1" }, { status: opts.session ?? 200, headers: { "Set-Cookie": "s=2; Path=/; HttpOnly" } });
    if (url !== GRAVITY) throw new Error(`unexpected request to ${url}`);
    sent.push(JSON.parse(String(init?.body)));
    return opts.gravity?.() ?? Response.json([AD]);
  }) as typeof fetch;
  return sent;
}

const post = (body: unknown, headers: Record<string, string> = {}) =>
  new Request("https://app.test/gravity/ad", {
    method: "POST",
    headers: { cookie: "s=1", "x-forwarded-for": "203.0.113.7", ...headers },
    body: JSON.stringify(body),
  });
const BODY = {
  threadId: "thread-1",
  message: "How do I set up a PostgreSQL database at postgres://admin:hunter2@db/app?",
  gravity_context: { sessionId: "x", user: { id: "spoofed", email: "jane@example.com" }, device: { ua: "UA", os: "macos" } },
};
const call = (request: Request, apiKey: string | undefined = "key") =>
  handleGravityAdRequest(request, { apiKey, serverUrl: SERVER, gravityApi: GRAVITY });

describe("handleGravityAdRequest", () => {
  test("sends the topic, a hashed user, the device and a test request", async () => {
    const sent = stubNetwork();
    const res = await call(post(BODY));
    assert.deepEqual(await res.json(), { ad: AD });
    const [req] = sent;
    assert.equal(req!.testAd, true);
    assert.equal(req!.placements.length, 1);
    assert.equal(req!.placements[0].placement, "below_response");
    assert.equal(req!.placements[0].placement_id, ANSWER_AD_PLACEMENT_ID);
    assert.deepEqual(req!.device, { ua: "UA", os: "macos", ip: "203.0.113.7" });
    const raw = JSON.stringify(req);
    for (const secret of ["hunter2", "user-1", "spoofed", "jane", "thread-1"]) assert.ok(!raw.includes(secret), secret);
  });

  test("live asks for real ads, and never takes an ad that names no placement", async () => {
    const live = { apiKey: "key", serverUrl: SERVER, gravityApi: GRAVITY, live: true };
    const sent = stubNetwork();
    assert.deepEqual(await (await handleGravityAdRequest(post(BODY), live)).json(), { ad: AD });
    assert.equal(sent[0]!.testAd, false);
    assert.equal(sent[0]!.alwaysReturn, undefined);
    stubNetwork({ gravity: () => Response.json([{ ...AD, placement_id: undefined }]) });
    assert.deepEqual(await (await handleGravityAdRequest(post(BODY), live)).json(), { ad: null });
  });

  test("a session renewed by the check reaches the browser", async () => {
    stubNetwork();
    assert.deepEqual((await call(post(BODY))).headers.getSetCookie(), ["s=2; Path=/; HttpOnly"]);
    assert.deepEqual((await call(post({ ...BODY, message: "ok" }))).headers.getSetCookie(), ["s=2; Path=/; HttpOnly"]);
  });

  test("without a key nothing is requested", async () => {
    const sent = stubNetwork();
    assert.deepEqual(await (await handleGravityAdRequest(post(BODY), { apiKey: undefined, serverUrl: SERVER })).json(), { ad: null });
    assert.equal(sent.length, 0);
  });

  test("signed-out callers and other sites are refused before Gravity is asked", async () => {
    const sent = stubNetwork({ session: 401 });
    assert.equal((await call(post(BODY))).status, 401);
    assert.equal((await call(post(BODY, { "sec-fetch-site": "cross-site" }))).status, 403);
    assert.equal(sent.length, 0);
  });

  test("a bad body is 400, and no fill or a Gravity error is simply no ad", async () => {
    stubNetwork();
    assert.equal((await call(post({ message: "hi" }))).status, 400);
    for (const status of [204, 403, 500]) {
      stubNetwork({ gravity: () => new Response(null, { status }) });
      assert.deepEqual(await (await call(post(BODY))).json(), { ad: null });
    }
  });
});
