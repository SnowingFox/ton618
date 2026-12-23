import { Gravity, adForPlacement, type Ad } from "@gravity-ai/api";
import { realAdsAllowedIn } from "./ad-countries";
import { openImpression, sealImpression } from "./ad-link-token";
import { newId } from "../platform/new-id";
import { AD_TOPICS } from "./ad-topics";
import type { AnswerAd, AnswerAdReply, NoAdReason } from "./answer-ad";

/**
 * Server side of a real ad under an answer. Runs in the web host: Gravity ads must be requested
 * through one of its SDKs and there is none for Go. Never import this from browser code.
 *
 * Gravity is told one phrase out of AD_TOPICS, a random number, the slot's name and the SDK's version
 * (`askGravity` is the whole request). ton618-server picks the phrase, decides whether this turn may
 * have an ad, and keeps the limits. The message, the reader's id, address, browser and country stay here.
 */

/** Registered in the Gravity dashboard (type `below_response`). */
export const ANSWER_AD_PLACEMENT_ID = "web-chat-below-answer";

const GRAVITY_API_HOST = "api.trygravity.ai";
const SERVER_TIMEOUT_MS = 3_000;
const GRAVITY_TIMEOUT_MS = 5_000;
const MAX_BODY_BYTES = 4_096;
const MAX_FIELD_CHARS = { brand: 60, title: 120, text: 300, cta: 40 };
const NO_STORE = { "Cache-Control": "no-store" };

export interface GravityAdHandlerOptions {
  /** GRAVITY_ADS_LIVE=1 and GRAVITY_API_KEY, both or nothing. */
  apiKey: string | undefined;
  /** ton618-server origin that knows the caller's session. */
  serverUrl: string | undefined;
  /** Another ad API endpoint (tests); Gravity's own when unset. */
  gravityApi?: string;
}

export function gravityKeyFromEnv(env: Record<string, string | undefined>): string | undefined {
  return env.GRAVITY_ADS_LIVE === "1" ? env.GRAVITY_API_KEY?.trim() || undefined : undefined;
}

/** POST {threadId, turnId}: the ad for that answer, or why there is none. */
export async function handleAnswerAdRequest(request: Request, options: GravityAdHandlerOptions): Promise<Response> {
  const { apiKey, serverUrl, gravityApi } = options;
  if (!apiKey || !serverUrl) return none("off");
  if (!fromOurPage(request)) return refuse(403);
  if (!realAdsAllowedIn(request.headers.get("cf-ipcountry"))) return none("country");
  const ids = await readJson<{ threadId?: unknown; turnId?: unknown }>(request);
  if (!isId(ids?.threadId) || !isId(ids?.turnId)) return refuse(400);

  const claim = await claimTopic(request, serverUrl, ids.threadId, ids.turnId);
  if (!claim.topic) return none(claim.reason, claim.cookies);
  const found = await askGravity(claim.topic, apiKey, gravityApi);
  const ad = found && (await plainAd(found, apiKey));
  return ad ? reply({ ad }, claim.cookies) : none("no_ad", claim.cookies);
}

/** POST {view}: the card was on screen. We tell Gravity, so the reader's browser does not. */
export async function handleAnswerAdView(request: Request, { apiKey }: Pick<GravityAdHandlerOptions, "apiKey">): Promise<Response> {
  if (!apiKey) return refuse(204);
  if (!fromOurPage(request)) return refuse(403);
  const body = await readJson<{ view?: unknown }>(request);
  const address = typeof body?.view === "string" ? gravityUrl(await openImpression(body.view, apiKey)) : null;
  if (address && firstReport(address)) await fetch(address, { redirect: "error", signal: AbortSignal.timeout(SERVER_TIMEOUT_MS) }).catch(() => undefined);
  return refuse(204);
}

/** Views reported by this process, so one card counts once however often its token comes back. */
const reported = new Set<string>();

function firstReport(address: string): boolean {
  if (reported.has(address)) return false;
  reported.add(address);
  // More than a day of ads; a token is dead after an hour.
  if (reported.size > 1_000) reported.delete(reported.values().next().value!);
  return true;
}

async function askGravity(topic: string, apiKey: string, gravityApi: string | undefined): Promise<Ad | null> {
  const gravity = new Gravity({ apiKey, gravityApi, production: true, supportsSpec: false, enableFrames: false, timeoutMs: GRAVITY_TIMEOUT_MS });
  const { ads } = await gravity.getAds(
    { headers: {}, body: { gravity_context: { sessionId: newId(), user: { id: "anonymous" }, device: {} } } },
    [{ role: "user", content: topic }],
    [{ placement: "below_response", placement_id: ANSWER_AD_PLACEMENT_ID }],
  );
  return adForPlacement(ads, ANSWER_AD_PLACEMENT_ID);
}

/** Only the fields a card needs, as plain text of a sane length, with a link to Gravity over https. */
async function plainAd(ad: Ad, apiKey: string): Promise<AnswerAd | null> {
  const href = gravityUrl(ad.clickUrl);
  const text = (value: unknown, max: number) => (typeof value === "string" ? value.replace(/\s+/g, " ").trim().slice(0, max) : "");
  const card = {
    brand: text(ad.brandName, MAX_FIELD_CHARS.brand),
    title: text(ad.title, MAX_FIELD_CHARS.title),
    text: text(ad.adText, MAX_FIELD_CHARS.text),
    cta: text(ad.cta, MAX_FIELD_CHARS.cta) || "Learn more",
  };
  if (!href || !card.brand || !card.text) return null;
  const seen = gravityUrl(ad.impUrl);
  return { ...card, href, ...(seen ? { view: await sealImpression(seen, apiKey) } : {}) };
}

function gravityUrl(value: unknown): string | null {
  if (typeof value !== "string" || !URL.canParse(value)) return null;
  const url = new URL(value);
  return url.protocol === "https:" && url.host === GRAVITY_API_HOST && !url.username ? url.href : null;
}

interface Claim {
  topic?: string;
  reason: NoAdReason;
  /** What the session check set. It may have renewed the session, so it must reach the browser. */
  cookies: string[];
}

/** Asks ton618-server, as the reader, whether this turn may have an ad and what its topic is. */
async function claimTopic(request: Request, serverUrl: string, threadId: string, turnId: string): Promise<Claim> {
  const headers = new Headers({ "Content-Type": "application/json", "Sec-Fetch-Site": "same-origin" });
  for (const name of ["cookie", "authorization", "x-workspace-id", "x-ton618-csrf"]) {
    const value = request.headers.get(name);
    if (value) headers.set(name, value);
  }
  try {
    const url = `${serverUrl.replace(/\/+$/, "")}/api/threads/${encodeURIComponent(threadId)}/turns/${encodeURIComponent(turnId)}/ad-claim`;
    const res = await fetch(url, { method: "POST", headers, body: "{}", redirect: "error", signal: AbortSignal.timeout(SERVER_TIMEOUT_MS) });
    const cookies = res.headers.getSetCookie();
    if (!res.ok) return { reason: "not_here", cookies };
    const { topic, reason } = (await res.json()) as { topic?: string; reason?: string };
    if (topic && AD_TOPICS.includes(topic)) return { topic, reason: "no_ad", cookies };
    return { reason: reason === "no_topic" || reason === "limit" ? reason : "not_here", cookies };
  } catch {
    return { reason: "not_here", cookies: [] };
  }
}

/** Our own page, by the browser's word. Missing counts as no: another site must not spend requests. */
function fromOurPage(request: Request): boolean {
  return request.headers.get("sec-fetch-site") === "same-origin" && (request.headers.get("content-type") ?? "").startsWith("application/json");
}

const isId = (value: unknown): value is string => typeof value === "string" && /^[A-Za-z0-9_-]{1,64}$/.test(value);

async function readJson<T>(request: Request): Promise<T | null> {
  if (Number(request.headers.get("content-length") ?? 0) > MAX_BODY_BYTES || !request.body) return null;
  const chunks: Uint8Array[] = [];
  let size = 0;
  try {
    for await (const chunk of request.body as unknown as AsyncIterable<Uint8Array>) {
      size += chunk.byteLength;
      if (size > MAX_BODY_BYTES) return null;
      chunks.push(chunk);
    }
    const body: unknown = JSON.parse(Buffer.concat(chunks).toString("utf8"));
    return typeof body === "object" ? (body as T) : null;
  } catch {
    return null;
  }
}

const refuse = (status: number) => new Response(null, { status, headers: NO_STORE });
const none = (reason: NoAdReason, cookies?: readonly string[]) => reply({ ad: null, reason }, cookies);

function reply(body: AnswerAdReply, cookies: readonly string[] = []): Response {
  const response = Response.json(body, { headers: NO_STORE });
  for (const cookie of cookies) response.headers.append("Set-Cookie", cookie);
  return response;
}
