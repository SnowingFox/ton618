import type { TonCommandRuntime } from '../runtime';

/**
 * How this turn pushes (TON-348). The server sets TON618_GIT_IDENTITY in an agent turn whose
 * workspace pushes as its GitHub App:
 *   - "app": every push and PR goes through the App; the host's gh login is never used;
 *   - "app+host": the App first; the host gh fallback is allowed (the owner's own personal
 *     runtime, driven by the owner) when the App doesn't cover the repository;
 *   - unset: device git as before (the gh fallback applies when the App doesn't cover the repo).
 */
export type GitIdentityMode = 'app' | 'app+host' | 'device';

export const gitIdentityMode = (runtime: TonCommandRuntime): GitIdentityMode => {
  const v = runtime.env.TON618_GIT_IDENTITY?.trim();
  return v === 'app' || v === 'app+host' ? v : 'device';
};

/**
 * Whether `ton prs create` may fall back to the host's `gh pr create` after the server answered
 * github_app_missing (or similar): never in "app" mode, and never when the server says the
 * workspace requires the App (`hostFallback: false`, so an older CLI env can't sneak around it).
 */
export const hostFallbackAllowed = (runtime: TonCommandRuntime, err: unknown): boolean => {
  if (gitIdentityMode(runtime) === 'app') return false;
  const details = (err as { details?: { hostFallback?: unknown } } | undefined)?.details;
  return details?.hostFallback !== false;
};

/** The message when the App path can't serve the repository and no host fallback is allowed. */
export const appOnlyMessage = (err: unknown): string => {
  const msg = (err as { message?: unknown } | undefined)?.message;
  const base = typeof msg === 'string' && msg.trim() ? msg.trim() : "The workspace GitHub App doesn't cover this repository.";
  return `${base}\nThis workspace pushes and opens pull requests as its GitHub App, so gh on this computer isn't used. Ask a workspace admin to add the repository to the App in Settings → Integrations → GitHub.`;
};
