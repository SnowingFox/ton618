import { registerClientStateResetListener } from "@ton618/core";

const STORAGE_KEY = "ton618.afterOnboarding";
/** Pages that a new person may have come for: the website's "Contact us" leads to the form in Billing. */
const WORTH_KEEPING: ReadonlySet<string> = new Set(["/settings/billing"]);

/** Notes the page a new person was on the way to when onboarding came first. */
export function rememberForAfterOnboarding(userId: string, pathname: string): void {
  if (!WORTH_KEEPING.has(pathname)) return;
  try {
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify({ userId, pathname }));
  } catch {
    // Without storage they arrive at a new thread, like everybody else.
  }
}

/** Where onboarding ends: the page this person came for, once, else a new thread. */
export function takeAfterOnboarding(userId: string | null): string {
  try {
    const saved = JSON.parse(sessionStorage.getItem(STORAGE_KEY) ?? "null") as { userId?: string; pathname?: string } | null;
    sessionStorage.removeItem(STORAGE_KEY);
    if (userId && saved?.userId === userId && saved.pathname && WORTH_KEEPING.has(saved.pathname)) return saved.pathname;
  } catch {
    // As above.
  }
  return "/new";
}

registerClientStateResetListener((scope) => {
  if (scope !== "auth") return;
  try {
    sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    // Nothing was stored then.
  }
});
