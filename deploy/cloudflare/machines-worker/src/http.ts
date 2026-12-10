import type { ErrorBody, Reply } from "./types";

/** An error with an HTTP status and a stable machine-readable code. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

export function errorBody(code: string, message: string): ErrorBody {
  return { code, error: message, message };
}

export function json(status: number, body: unknown, headers?: HeadersInit): Response {
  const h = new Headers(headers);
  h.set("content-type", "application/json; charset=utf-8");
  return new Response(JSON.stringify(body), { status, headers: h });
}

export function errorResponse(status: number, code: string, message: string, headers?: HeadersInit): Response {
  return json(status, errorBody(code, message), headers);
}

/** Runs fn and turns its value or ApiError into a Reply. Other errors become 500 internal. */
export async function reply<T>(fn: () => Promise<T>, status = 200): Promise<Reply> {
  try {
    return { status, body: await fn() };
  } catch (err) {
    if (err instanceof ApiError) {
      return { status: err.status, body: errorBody(err.code, err.message) };
    }
    console.error("machines-worker: unexpected error", err);
    return { status: 500, body: errorBody("internal", errorMessage(err)) };
  }
}

export function errorMessage(err: unknown): string {
  if (err instanceof Error) return err.message;
  return String(err);
}

/**
 * Constant-time bearer check. Both sides are hashed first so the comparison does not leak the
 * token length. Fails closed when the worker has no token configured.
 */
export async function authorize(request: Request, expected: string | undefined): Promise<Response | null> {
  if (!expected) {
    return errorResponse(500, "not_configured", "worker secret TON618_CF_TOKEN is not set");
  }
  const header = request.headers.get("authorization") ?? "";
  const match = /^Bearer\s+(.+)$/i.exec(header.trim());
  if (!match?.[1] || !(await timingSafeEqual(match[1], expected))) {
    return errorResponse(401, "unauthorized", "missing or invalid bearer token", {
      "www-authenticate": 'Bearer realm="ton618-machines"',
    });
  }
  return null;
}

async function timingSafeEqual(a: string, b: string): Promise<boolean> {
  const enc = new TextEncoder();
  const [ha, hb] = await Promise.all([
    crypto.subtle.digest("SHA-256", enc.encode(a)),
    crypto.subtle.digest("SHA-256", enc.encode(b)),
  ]);
  const va = new Uint8Array(ha);
  const vb = new Uint8Array(hb);
  let diff = 0;
  for (let i = 0; i < va.length; i++) diff |= (va[i] ?? 0) ^ (vb[i] ?? 0);
  return diff === 0;
}

/** Reads a JSON object body. An empty body is `{}`; anything but an object is a 400. */
export async function readJSONObject(request: Request): Promise<Record<string, unknown>> {
  const text = await request.text();
  if (text.trim() === "") return {};
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    throw new ApiError(400, "invalid_json", "request body is not valid JSON");
  }
  if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new ApiError(400, "invalid_json", "request body must be a JSON object");
  }
  return parsed as Record<string, unknown>;
}

export function iso(ms: number | undefined): string | undefined {
  return ms === undefined ? undefined : new Date(ms).toISOString();
}
