import { Ton618ApiError } from "./client";

/**
 * React Query retry policy for API reads: retry a transient failure once, but
 * never a deterministic one.
 *
 * Retrying 4xx responses is wasted work — 401/403/404 will not change on a
 * second attempt and the server duplicates `auth.denied` audit entries — and
 * retrying 429 immediately consumes another rate-limit token instead of
 * waiting for the server's `Retry-After` window. Only 5xx and network errors
 * (no `status`) are retried.
 */
export function shouldRetryQuery(failureCount: number, error: unknown): boolean {
  if (failureCount >= 1) return false;
  // A cancelled query was aborted on purpose; never retry it.
  if (error instanceof Error && error.name === "AbortError") return false;
  if (error instanceof Ton618ApiError) {
    return error.status >= 500;
  }
  // Unknown (typically network) failures are worth one retry.
  return true;
}
