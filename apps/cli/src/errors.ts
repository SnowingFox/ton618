import { Ton618ApiError } from '@ton618/core/api';

/**
 * An error whose message should be printed without the generic
 * "Run ton --help for usage." hint. Used for expected CLI failures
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
 * Special-cases Ton618 API errors and local server connection failures.
 */
export const formatError = (error: unknown, apiUrl?: string): string => {
  if (error instanceof Ton618ApiError) {
    if (error.code === 'people_only') return `${error.message[0]?.toUpperCase() ?? ''}${error.message.slice(1)}`; // ends with the address of the page
    const codePart = error.code ? ` (${error.code})` : '';
    return `API error ${error.status}${codePart}: ${error.message}`;
  }

  if (error instanceof Error) {
    const msg = error.message || error.name;
    if (isConnectionRefused(error)) {
      const target = apiUrl ?? 'http://127.0.0.1:8618';
      return `Cannot reach ton618-server at ${target}: ${msg}. Check that ton618-server is running or set --api-url / TON618_API_URL.`;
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
