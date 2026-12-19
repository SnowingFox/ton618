import { GalaxiaApiError } from "./client";

/**
 * React Query retry policy for API reads: one retry for a transient failure (5xx, network),
 * none for a deterministic one (TON-38). A 4xx answer won't change on a second try: 401/403/404
 * repeat themselves (and add `auth.denied` audit rows), and an immediate retry of a 429 spends
 * another rate-limit slot instead of waiting for Retry-After.
 */
export function shouldRetryQuery(failureCount: number, error: unknown): boolean {
  if (failureCount >= 1) return false;
  if (error instanceof Error && error.name === "AbortError") return false;
  if (error instanceof GalaxiaApiError) return error.status >= 500;
  // Duck-typed errors that carry an HTTP status (tests, wrapped errors) follow the same rule.
  if (error && typeof error === "object") {
    const e = error as { status?: unknown; code?: unknown };
    if (e.code === "unauthorized") return false;
    if (typeof e.status === "number") return e.status >= 500;
  }
  return true;
}
