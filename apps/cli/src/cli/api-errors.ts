import { Ton618ApiError } from '@ton618/core/api';
import { SilentError } from '../errors';

/** What the failing command was about, for actionable messages. */
export type ApiErrorContext = {
  /** Feature name for "server has no X API" messages, e.g. "cloud machines". */
  feature: string;
  /** Singular noun of the addressed resource, e.g. "machine". */
  noun?: string;
  /** The id as the user typed it, when the command addresses one resource. */
  ref?: string;
  /** Command that lists valid ids, e.g. "ton machines list". */
  listCommand?: string;
};

/** The SPA fallback answers unknown `/api/*` routes with this exact message. */
const isMissingEndpoint = (error: Ton618ApiError): boolean =>
  error.status === 404 &&
  (error.message === 'endpoint not found' || /failed with status 404$/.test(error.message));

/**
 * Turn the API failures a user can act on into a {@link SilentError} with the next step
 * (wake the machine, top up credits, pass a token, upgrade the server). Anything else is
 * returned unchanged so the generic `API error <status>` formatting still applies.
 */
/**
 * True when the server has no such route (an older ton618-server), as opposed to a 404 for a
 * missing resource. Commands use it to fall back to older endpoints.
 */
export const isMissingEndpointError = (error: unknown): boolean =>
  error instanceof Ton618ApiError && isMissingEndpoint(error);

export const explainApiError = (error: unknown, ctx: ApiErrorContext): unknown => {
  if (!(error instanceof Ton618ApiError)) return error;
  const what = ctx.noun && ctx.ref ? `${ctx.noun} "${ctx.ref}"` : ctx.noun ?? 'resource';

  if (isMissingEndpoint(error)) {
    return new SilentError(
      `This ton618-server has no ${ctx.feature} API (404 endpoint not found). Update ton618-server to a build with cloud machines, or check --api-url.`,
      { cause: error }
    );
  }
  if (error.status === 404) {
    const list = ctx.listCommand ? ` Run \`${ctx.listCommand}\` to see valid ids.` : '';
    return new SilentError(`${capitalize(what)} not found: ${error.message}.${list}`, {
      cause: error,
    });
  }
  if (error.code === 'machine_asleep') {
    const ref = ctx.ref ?? '<id>';
    return new SilentError(
      `${capitalize(what)} is asleep: ${error.message}. Wake it first: \`ton machines wake ${ref} --wait\`.`,
      { cause: error }
    );
  }
  if (error.code === 'out_of_credits') {
    return new SilentError(
      `Out of credits: ${error.message}. Check \`ton billing account\`; an admin can add credits with \`ton billing topup <usd>\` or change plan with \`ton billing plan <planId>\`.`,
      { cause: error }
    );
  }
  if (error.status === 402) {
    return new SilentError(
      `Not allowed on the current plan (${error.code}): ${error.message}. Compare plans with \`ton billing plans\` and sizes with \`ton machines sizes\`.`,
      { cause: error }
    );
  }
  if (error.status === 401) {
    return new SilentError(
      `Unauthorized: ${error.message}. Pass an API key with --token <ton_sk_…> or $TON618_TOKEN.`,
      { cause: error }
    );
  }
  if (error.status === 403) {
    return new SilentError(
      `Permission denied: ${error.message}. Check your role and scopes with \`ton whoami\`; this needs an owner/admin key.`,
      { cause: error }
    );
  }
  if (error.status === 409) {
    const check =
      ctx.noun === 'machine'
        ? `Check its state with \`ton machines show ${ctx.ref ?? '<id>'}\` and retry.`
        : 'Re-read the current state and retry.';
    return new SilentError(`Conflict (${error.code}): ${error.message}. ${check}`, {
      cause: error,
    });
  }
  return error;
};

/** Run a command body and translate API errors through {@link explainApiError}. */
export const withApiHints = async <T>(
  ctx: ApiErrorContext,
  body: () => Promise<T>
): Promise<T> => {
  try {
    return await body();
  } catch (error) {
    throw explainApiError(error, ctx);
  }
};

const capitalize = (s: string): string => (s ? s[0]!.toUpperCase() + s.slice(1) : s);
