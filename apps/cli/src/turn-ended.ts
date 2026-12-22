import { Ton618ApiError } from '@ton618/core/api';

/** Same words as the server's (auth.TurnEndedMessage, TON-388). */
export const TURN_ENDED_MESSAGE =
  'This turn is over, so its access has ended. Send the thread a message to continue.';

/**
 * What to print when the server refused a turn's token, or undefined for any other error. A command
 * an agent left running keeps the token of a turn that is over. The server says so (`turn_ended`)
 * for a day; an older server, or a later call, gets a plain 401. That nearly always means the same,
 * but the token could also belong to another server, so the text names the one that refused it.
 * `token` is only asked for such a plain 401: after any other error the flags may not even be valid.
 */
export const turnEndedText = (
  error: unknown,
  token: () => string | undefined,
  apiUrl: string
): string | undefined => {
  const api = error instanceof Ton618ApiError ? error : error instanceof Error ? error.cause : undefined;
  if (!(api instanceof Ton618ApiError)) return undefined;
  if (api.code === 'turn_ended') return TURN_ENDED_MESSAGE;
  if (api.status !== 401 || !token()?.trim().startsWith('ton_tt_')) return undefined;
  return `${TURN_ENDED_MESSAGE} (If the turn is still running, its token is not for ${apiUrl}.)`;
};
