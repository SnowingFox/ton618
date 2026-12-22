import type { TonCommandRuntime } from '../runtime';

/**
 * Whether `ton prs create` may open the pull request with this computer's own `gh` login when the
 * person's GitHub access through ton618 can't (TON-371). Only on that person's own computer:
 *   - TON618_GIT_IDENTITY=app marks a turn on any other computer, where gh is someone else's;
 *   - the server says the same with `hostFallback: false`, whatever the environment claims.
 */
export const hostFallbackAllowed = (runtime: TonCommandRuntime, err?: unknown): boolean => {
  if (runtime.env.TON618_GIT_IDENTITY?.trim() === 'app') return false;
  const details = (err as { details?: { hostFallback?: unknown } } | undefined)?.details;
  return details?.hostFallback !== false;
};

/** What the server said is missing, for a computer where gh can't step in. */
export const noAccessMessage = (err: unknown): string => {
  const msg = (err as { message?: unknown } | undefined)?.message;
  const said = typeof msg === 'string' && msg.trim() ? msg.trim() : "Your GitHub account can't use this repository: Settings → Account → Integrations → GitHub shows why";
  return `${said}\nPull requests are opened with the connected GitHub account of the person this turn works for. gh on this computer isn't used.`;
};
