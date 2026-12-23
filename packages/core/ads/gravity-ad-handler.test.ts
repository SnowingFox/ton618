import assert from "node:assert/strict";
import { afterEach, describe, it as test } from "node:test";
import { realAdsAllowedIn } from "./ad-countries";
import { openImpression, sealImpression } from "./ad-link-token";
import type { AnswerAdReply } from "./answer-ad";
import { ANSWER_AD_PLACEMENT_ID, gravityKeyFromEnv, handleAnswerAdRequest, handleAnswerAdView } from "./gravity-ad-handler";

const realFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = realFetch;
});

const KEY = "test-key";
const TOPIC = "Databases for a web app";
const AD = {
  brandName: "Brand", title: "Title", adText: "Text", cta: "Go", url: "https://brand.test/", favicon: "https://icons.test/i", brandImage: "https://img.test/i",
  clickUrl: "https://api.trygravity.ai/track/click?p=1", impUrl: "https://api.trygravity.ai/ack?p=1", placement_id: ANSWER_AD_PLACEMENT_ID,
};

/** The two servers behind the route; any other address fails the test. */
function network({ claim = { topic: TOPIC } as object, claimStatus = 200, ads = (() => Response.json([AD])) as () => Response } = {}) {
  const seen = { claims: [] as Array<{ url: string; headers: Headers }>, gravity: [] as Array<Record<string, any>>, views: [] as string[] };
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    if (url.startsWith("http://server.test/")) {
      seen.claims.push({ url, headers: new Headers(init?.headers) });
      return Response.json(claim, { status: claimStatus, headers: { "Set-Cookie": "s=2; Path=/; HttpOnly" } });
    }
    if (url === "http://gravity.test/ad") {
      seen.gravity.push(JSON.parse(String(init?.body)));
      return ads();
    }
    if (url.startsWith("https://api.trygravity.ai/")) {
      seen.views.push(url);
      return new Response(null, { status: 200 });
    }
    throw new Error(`unexpected request to ${url}`);
  }) as typeof fetch;
  return seen;
}

const OPTIONS = { apiKey: KEY, serverUrl: "http://server.test", gravityApi: "http://gravity.test/ad" };
const post = (body: unknown, headers: Record<string, string | null> = {}) => {
  const all: Record<string, string | null> = {
    "content-type": "application/json", "sec-fetch-site": "same-origin", "cf-ipcountry": "SG", cookie: "s=1", "x-workspace-id": "ws", "x-ton618-csrf": "c",
    "user-agent": "Browser/1", "cf-connecting-ip": "203.0.113.7", "x-forwarded-for": "203.0.113.7", "accept-language": "de", ...headers,
  };
  const kept = Object.entries(all).filter((e): e is [string, string] => e[1] !== null);
  return new Request("https://app.test/ads/answer", { method: "POST", headers: kept, body: typeof body === "string" ? body : JSON.stringify(body) });
};
const IDS = { threadId: "thread-1", turnId: "turn-1" };
const ask = async (request = post(IDS), options = OPTIONS) => {
  const res = await handleAnswerAdRequest(request, options);
  return { status: res.status, cookies: res.headers.getSetCookie(), body: (res.status === 200 ? await res.json() : null) as AnswerAdReply | null };
};

describe("the ad route", () => {
  test("Gravity is told exactly this and nothing more", async () => {
    const seen = network();
    await ask();
    await ask();
    const [first, second] = seen.gravity;
    const { sessionId, sdk, ...rest } = first!;
    assert.equal(sdk.name, "@gravity-ai/api");
    assert.match(sessionId, /^[0-9a-f-]{36}$/);
    assert.notEqual(sessionId, second!.sessionId);
    assert.deepEqual(rest, {
      messages: [{ role: "user", content: TOPIC }],
      placements: [{ placement: "below_response", placement_id: ANSWER_AD_PLACEMENT_ID }],
      user: { id: "anonymous" }, device: {}, relevancy: 0.2, testAd: false, supportsSpec: false,
    });
  });

  test("the page gets plain text, one https link to Gravity and a sealed view token", async () => {
    network();
    const { body, cookies } = await ask();
    const { view, ...card } = body!.ad!;
    assert.deepEqual(card, { brand: "Brand", title: "Title", text: "Text", cta: "Go", href: AD.clickUrl });
    assert.equal(await openImpression(view!, KEY), AD.impUrl);
    assert.ok(!JSON.stringify(body).includes("/ack"));
    assert.deepEqual(cookies, ["s=2; Path=/; HttpOnly"]);
  });

  test("the reader's session, and only what it needs, goes to our own server", async () => {
    const seen = network();
    await ask();
    assert.equal(seen.claims[0]!.url, "http://server.test/api/threads/thread-1/turns/turn-1/ad-claim");
    const sent = [...seen.claims[0]!.headers.keys()].sort();
    assert.deepEqual(sent, ["content-type", "cookie", "sec-fetch-site", "x-ton618-csrf", "x-workspace-id"]);
  });

  test("off, or the wrong country: nobody is asked", async () => {
    const seen = network();
    assert.deepEqual((await ask(undefined, { ...OPTIONS, apiKey: undefined as unknown as string })).body, { ad: null, reason: "off" });
    for (const country of ["DE", "GB", "US", "XX", "T1", "", null]) {
      assert.deepEqual((await ask(post(IDS, { "cf-ipcountry": country }))).body, { ad: null, reason: "country" }, String(country));
    }
    assert.deepEqual([seen.claims.length, seen.gravity.length], [0, 0]);
  });

  test("another site, or a browser that does not say, is refused before anything else", async () => {
    const seen = network();
    for (const site of ["cross-site", "same-site", "none", null]) assert.equal((await ask(post(IDS, { "sec-fetch-site": site }))).status, 403);
    assert.equal((await ask(post(IDS, { "content-type": "text/plain" }))).status, 403);
    assert.equal(seen.claims.length, 0);
  });

  test("odd ids and large bodies are refused", async () => {
    const seen = network();
    for (const body of [{}, { ...IDS, turnId: "../x" }, { ...IDS, threadId: 7 }, "null", "{", JSON.stringify({ ...IDS, pad: "x".repeat(5000) })]) {
      assert.equal((await ask(post(body))).status, 400);
    }
    assert.equal(seen.claims.length, 0);
  });

  test("no topic, or one that is not on the public list: Gravity is not asked", async () => {
    for (const [claim, reason] of [[{ reason: "no_topic" }, "no_topic"], [{ reason: "limit" }, "limit"], [{ reason: "not_here" }, "not_here"], [{ topic: "My secret project" }, "not_here"]] as const) {
      const seen = network({ claim });
      assert.deepEqual((await ask()).body, { ad: null, reason });
      assert.equal(seen.gravity.length, 0);
    }
    const signedOut = network({ claimStatus: 401 });
    assert.deepEqual((await ask()).body, { ad: null, reason: "not_here" });
    assert.equal(signedOut.gravity.length, 0);
  });

  test("no fill, an error, or an ad we would not show is no ad", async () => {
    const bad = [
      ...[204, 403, 429, 500].map((status) => () => new Response(null, { status })),
      ...[{ clickUrl: "http://api.trygravity.ai/c" }, { clickUrl: "https://elsewhere.test/c" }, { clickUrl: "javascript:alert(1)" }, { adText: "" }, { placement_id: "other" }].map((o) => () => Response.json([{ ...AD, ...o }])),
    ];
    for (const ads of bad) {
      network({ ads });
      assert.deepEqual((await ask()).body, { ad: null, reason: "no_ad" });
    }
  });
});

describe("the view report", () => {
  const see = (view: unknown, headers = {}) => handleAnswerAdView(post({ view }, headers), { apiKey: KEY });
  test("our server calls Gravity once per card", async () => {
    const seen = network();
    const token = await sealImpression("https://api.trygravity.ai/ack?p=once", KEY);
    assert.equal((await see(token)).status, 204);
    await see(token);
    assert.deepEqual(seen.views, ["https://api.trygravity.ai/ack?p=once"]);
  });
  test("a made-up, foreign, changed or old token calls nobody", async () => {
    const seen = network();
    const good = await sealImpression("https://api.trygravity.ai/ack?p=x", KEY);
    const old = await sealImpression("https://api.trygravity.ai/ack?p=y", KEY, Date.now() - 2 * 3600_000);
    for (const token of ["https://api.trygravity.ai/ack?p=1", await sealImpression("https://api.trygravity.ai/ack", "other"), `${good.slice(0, -3)}AAA`, old, await sealImpression("http://10.0.0.1/", KEY), 7]) await see(token);
    assert.equal((await see(good, { "sec-fetch-site": "cross-site" })).status, 403);
    assert.deepEqual(seen.views, []);
  });
});

test("the key counts only together with the switch", () => {
  assert.equal(gravityKeyFromEnv({ GRAVITY_API_KEY: "k" }), undefined);
  assert.equal(gravityKeyFromEnv({ GRAVITY_ADS_LIVE: "1" }), undefined);
  assert.equal(gravityKeyFromEnv({ GRAVITY_ADS_LIVE: "true", GRAVITY_API_KEY: "k" }), undefined);
  assert.equal(gravityKeyFromEnv({ GRAVITY_ADS_LIVE: "1", GRAVITY_API_KEY: " k " }), "k");
});

test("countries", () => {
  for (const c of ["SG", "cn", "JP", "BR", "CA", "AU"]) assert.equal(realAdsAllowedIn(c), true, c);
  for (const c of ["FR", "NO", "CH", "GB", "JE", "US", "PR", "RE", "XX", "T1", "USA", "", undefined, null]) assert.equal(realAdsAllowedIn(c), false, String(c));
});
