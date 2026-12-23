import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import type { AnswerAd, AnswerAdReply } from "../ads/answer-ad";
import { getActiveWorkspaceId, getCsrfToken } from "../stores/workspace-store";

const AD_PATH = "/ads/answer";
const NONE: AnswerAdReply = { ad: null };

async function post(path: string, body: unknown): Promise<Response> {
  const workspaceId = getActiveWorkspaceId();
  const csrf = getCsrfToken();
  return fetch(path, {
    method: "POST",
    credentials: "same-origin",
    keepalive: true,
    headers: { "Content-Type": "application/json", ...(workspaceId ? { "X-Workspace-ID": workspaceId } : {}), ...(csrf ? { "X-Ton618-CSRF": csrf } : {}) },
    body: JSON.stringify(body),
  });
}

/**
 * The real ad for a finished answer: undefined while asking, null for none. `ask` is true only while
 * the card may stand there; the server gives each turn one ad, so the reply is kept for the tab's life.
 */
export function useAnswerAd(threadId: string | undefined, turnId: string | undefined, ask: boolean): AnswerAd | null | undefined {
  const { data } = useQuery({
    queryKey: ["answer-ad", turnId ?? null],
    queryFn: async (): Promise<AnswerAdReply> => {
      try {
        const res = await post(AD_PATH, { threadId, turnId });
        return res.ok ? ((await res.json()) as AnswerAdReply) : NONE;
      } catch {
        return NONE; // an ad must never cost the reader anything
      }
    },
    enabled: ask && Boolean(threadId && turnId),
    staleTime: Infinity,
    gcTime: Infinity,
    retry: false,
  });
  return data?.ad;
}

/** Returns a function to call when the card has been seen; each ad is reported once per tab. */
export function useReportAdSeen(): (view: string) => void {
  const queryClient = useQueryClient();
  return (view) => {
    const key = ["answer-ad-seen", view];
    if (queryClient.getQueryData(key)) return;
    queryClient.setQueryData(key, true);
    queryClient.setQueryDefaults(key, { gcTime: Infinity });
    void post(`${AD_PATH}/seen`, { view }).catch(() => undefined);
  };
}

/** Calls `onSeen` once at least half of `element` has been on screen for a second. */
export function useSeenForASecond(element: { current: Element | null }, onSeen: () => void): void {
  useEffect(() => {
    const el = element.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const observer = new IntersectionObserver(
      ([entry]) => {
        clearTimeout(timer);
        if (entry?.isIntersecting) timer = setTimeout(() => (observer.disconnect(), onSeen()), 1_000);
      },
      { threshold: 0.5 },
    );
    observer.observe(el);
    return () => {
      clearTimeout(timer);
      observer.disconnect();
    };
    // One ad per mounted card: the callback never changes meaning.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
}
