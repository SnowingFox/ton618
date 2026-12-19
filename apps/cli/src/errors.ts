import { GalaxiaApiError } from '@galaxia/core/api';

/**
 * An error whose message should be printed without the generic
 * "Run galaxia --help for usage." hint. Used for expected CLI failures
 * (missing required arguments, invalid flags, ambiguous short IDs,
 * user cancellation) where focused command help is more helpful.
 */
export class SilentError extends Error {
  constructor(message: string, options?: { cause?: unknown }) {
    super(message);
    this.name = 'SilentError';
    this.cause = options?.cause;
  }
}

/**
 * Extract a human-readable, actionable error message from any thrown value.
 * Special-cases Galaxia API errors and local server connection failures.
 */
export const formatError = (error: unknown, apiUrl?: string): string => {
  if (error instanceof GalaxiaApiError) {
    const codePart = error.code ? ` (${error.code})` : '';
    return `API error ${error.status}${codePart}: ${error.message}`;
  }

  if (error instanceof Error) {
    const msg = error.message || error.name;
    if (isConnectionRefused(error)) {
      const target = apiUrl ?? 'http://127.0.0.1:8618';
      return `Cannot reach galaxia-server at ${target}: ${msg}. Check that galaxia-server is running or set --api-url / GALAXIA_API_URL.`;
    }
    return msg;
  }

  return String(error);
};

const isConnectionRefused = (error: Error): boolean => {
  const text = [
    error.message,
    error.cause instanceof Error ? error.cause.message : String(error.cause ?? ''),
  ]
    .join(' ')
    .toLowerCase();

  return (
    text.includes('econnrefused') ||
    text.includes('unable to connect') ||
    text.includes('fetch failed') ||
    text.includes('failed to connect') ||
    text.includes('connection refused')
  );
};
