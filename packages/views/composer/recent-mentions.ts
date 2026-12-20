import { registerClientStateResetListener } from "@ton618/core";
import type { MentionEntity } from "./mention-model";

const KEY = "ton618.recentMentions.v1";
const MAX = 8;

type Stored = Pick<MentionEntity, "key" | "category" | "label" | "subtitle" | "token" | "keywords" | "attachment" | "meta">;

function safeStorage(): Storage | null {
  try {
    return typeof window !== "undefined" ? window.localStorage : null;
  } catch {
    return null;
  }
}

/** Recently picked @mentions, newest first (local to this browser). */
export function loadRecentMentions(): MentionEntity[] {
  const store = safeStorage();
  if (!store) return [];
  try {
    const raw = JSON.parse(store.getItem(KEY) ?? "[]") as unknown;
    if (!Array.isArray(raw)) return [];
    return raw.filter((e): e is MentionEntity => Boolean(e && typeof e === "object" && "key" in e && "token" in e));
  } catch {
    return [];
  }
}

/** Remembers a picked mention at the front of the recent list. Files and skills aren't kept. */
export function rememberMention(entity: MentionEntity): void {
  if (entity.category === "files" || entity.category === "skills") return;
  const store = safeStorage();
  if (!store) return;
  const slim: Stored = {
    key: entity.key,
    category: entity.category,
    label: entity.label,
    subtitle: entity.subtitle,
    token: entity.token,
    keywords: entity.keywords,
    attachment: entity.attachment,
    meta: entity.meta,
  };
  const next = [slim, ...loadRecentMentions().filter((e) => e.key !== entity.key)].slice(0, MAX);
  try {
    store.setItem(KEY, JSON.stringify(next));
  } catch {
    // Storage full or blocked: recent mentions are a convenience only.
  }
}

export function clearRecentMentions(): void {
  const store = safeStorage();
  if (!store) return;
  try {
    store.removeItem(KEY);
  } catch {
    // Ignore storage failures.
  }
}

registerClientStateResetListener(() => {
  clearRecentMentions();
});
