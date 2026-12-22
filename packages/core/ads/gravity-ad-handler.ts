import { Gravity, adForPlacement, type Ad, type GravityContext } from "@gravity-ai/api";
import { adTopicFromMessage } from "./ad-message-redaction";

/**
 * Server side of the ad under an answer (Gravity, docs.trygravity.com). Runs in the web host, not
 * in ton618-server: Gravity ads must be requested through one of its SDKs and there is none for
 * Go. The Next site mounts it as a route handler, the Vite dev server as a middleware.
 *
 * Never import this from browser code: it holds the API key.
 *
 *  - No API key: the feature is off and nothing is sent anywhere.
 *  - Signed-in people only: the session is checked with ton618-server, and the user id sent to
 *    Gravity is a hash made from that session, never a value the browser chose.
 *  - Only the topic of the person's latest message is sent (`adTopicFromMessage`).
 *  - Test ads unless the host asks for live ones (`live`): those are billed and counted.
 */

/** Registered in the Gravity dashboard (type `below_response`). */
export const ANSWER_AD_PLACEMENT_ID = "web-chat-below-answer";

const SESSION_TIMEOUT_MS = 2_000;
const MAX_BODY_CHARS = 64_000;

export interface GravityAdHandlerOptions {
  apiKey: string | undefined;
  /** ton618-server origin that knows the caller's session. */
  serverUrl: string | undefined;
  /** Real ads instead of Gravity's sample. Only on a site Gravity approved. */
  live?: boolean;
  /** Another ad API endpoint (tests, card design); Gravity's own when unset. */
  gravityApi?: string;
}

export interface AnswerAdRequestBody {
  threadId: string;
  message: string;
  gravity_context: GravityContext;
}

export interface AnswerAdResponse {
  ad: Ad | null;
}

const NO_STORE = { "Cache-Control": "no-store" };
const refuse = (status: number) => new Response(null, { status, headers: NO_STORE });

/** `cookies`: what the session check set. It may have renewed the session, so it must arrive. */
function answer(ad: Ad | null, cookies: readonly string[] = []): Response {
  const response = Response.json({ ad } satisfies AnswerAdResponse, { headers: NO_STORE });
  for (const cookie of cookies) response.headers.append("Set-Cookie", cookie);
  return response;
}

export async function handleGravityAdRequest(
  request: Request,
  { apiKey, serverUrl, live = false, gravityApi }: GravityAdHandlerOptions,
): Promise<Response> {
  if (!apiKey || !serverUrl) return answer(null);
  // Another site's page must not spend this account's requests with a visitor's cookie.
  const site = request.headers.get("sec-fetch-site");
  if (site && site !== "same-origin") return refuse(403);

  const session = await readSession(request, serverUrl);
  if (!session) return refuse(401);

  const body = await readBody(request);
  if (!body) return refuse(400);
  const topic = adTopicFromMessage(body.message);
  if (!topic) return answer(null, session.cookies);

  const gravity = new Gravity({
    apiKey,
    gravityApi,
    production: live,
    // Test mode has no campaigns to match, so ask for its sample ad.
    alwaysReturn: !live,
    // The plain card only, in this app's own colours: no advertiser images, layouts or iframes.
    supportsSpec: false,
    enableFrames: false,
  });
  const { device, consent } = body.gravity_context;
  const { ads } = await gravity.getAds(
    {
      headers: clientAddressHeaders(request.headers),
      body: {
        gravity_context: {
          sessionId: await pseudonym(serverUrl, "thread", body.threadId),
          user: { id: await pseudonym(serverUrl, "user", session.userId) },
          device,
          ...(consent ? { consent } : {}),
        },
      },
    },
    [{ role: "user", content: topic }],
    [{ placement: "below_response", placement_id: ANSWER_AD_PLACEMENT_ID }],
  );
  // Gravity's sample test ad names no placement; one slot was asked for, so it is this one's.
  const sample = live ? undefined : ads.find((a) => !a.placement_id);
  return answer(adForPlacement(ads, ANSWER_AD_PLACEMENT_ID) ?? sample ?? null, session.cookies);
}

interface CallerSession {
  userId: string;
  cookies: string[];
}

async function readSession(request: Request, serverUrl: string): Promise<CallerSession | null> {
  const headers = new Headers();
  for (const name of ["cookie", "authorization"]) {
    const value = request.headers.get(name);
    if (value) headers.set(name, value);
  }
  try {
    const res = await fetch(`${serverUrl.replace(/\/+$/, "")}/api/auth/me`, {
      headers,
      signal: AbortSignal.timeout(SESSION_TIMEOUT_MS),
    });
    if (!res.ok) return null;
    const me = (await res.json()) as { userId?: unknown };
    if (typeof me.userId !== "string" || !me.userId) return null;
    return { userId: me.userId, cookies: res.headers.getSetCookie() };
  } catch {
    return null;
  }
}

async function readBody(request: Request): Promise<AnswerAdRequestBody | null> {
  try {
    const raw = await request.text();
    if (raw.length > MAX_BODY_CHARS) return null;
    const body = JSON.parse(raw) as Partial<AnswerAdRequestBody> | null;
    if (typeof body?.threadId !== "string" || !body.threadId) return null;
    if (typeof body.message !== "string") return null;
    if (typeof body.gravity_context !== "object" || !body.gravity_context) return null;
    return body as AnswerAdRequestBody;
  } catch {
    return null;
  }
}

/** The person's address, not this server's: Cloudflare names it, any other proxy forwards it. */
function clientAddressHeaders(headers: Headers): Record<string, string> {
  const address = headers.get("cf-connecting-ip") ?? headers.get("x-forwarded-for");
  return address ? { "x-forwarded-for": address } : {};
}

/** Stable per user and conversation on this server, and meaningless outside it. */
async function pseudonym(server: string, kind: string, id: string): Promise<string> {
  const bytes = new TextEncoder().encode(`ton618:${server}:${kind}:${id}`);
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  return Array.from(digest.subarray(0, 16), (b) => b.toString(16).padStart(2, "0")).join("");
}
