/** The reserved domain of every developer mock user (server: config.MockEmailDomain). */
export const MOCK_EMAIL_DOMAIN = "mock.galaxia.test";

/**
 * What the server will turn a requested address into (server: api.ForceMockEmail): the local
 * part, lowercased and stripped to [a-z0-9._+-], always in @mock.galaxia.test. The devtool
 * shows it as a preview next to the editable field.
 */
export function forceMockEmail(raw: string, fallback = ""): string {
  const clean = (value: string) =>
    value
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9._+-]+/g, "-")
      .replace(/^[-.+]+|[-.+]+$/g, "");
  let local = raw.trim().toLowerCase();
  const at = local.indexOf("@");
  if (at >= 0) local = local.slice(0, at);
  local = clean(local);
  if (!local) local = clean(fallback);
  if (!local) local = "mock-user";
  if (local.length > 48) local = local.slice(0, 48).replace(/[-.+]+$/g, "");
  return `${local}@${MOCK_EMAIL_DOMAIN}`;
}

/**
 * The devtool renders only in a Vite dev build or when the server reports developer mock
 * sign-in; production builds against real servers never show it.
 */
export function shouldShowDevTool(input: { viteDev: boolean; serverDevAuth: boolean | undefined }): boolean {
  return input.viteDev || input.serverDevAuth === true;
}
