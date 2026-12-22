import { useQuery } from "@tanstack/react-query";
import { answerAdTurn } from "../ads/answer-ad-turn";
import type { AnswerAdRequestBody, AnswerAdResponse } from "../ads/gravity-ad-handler";
import { usePlatform } from "../platform/context";
import type { ThreadStreamState } from "../stores/thread-stream-state";
import { useAuthMe } from "./github";

export type AnswerAd = NonNullable<AnswerAdResponse["ad"]>;

interface AnswerAdInput {
  threadId: string | undefined;
  stream: ThreadStreamState | undefined;
  /** Some turn in the thread is running. */
  busy: boolean;
  /** False where ads never show (captain and workstream chats, read-only threads). */
  allowed: boolean;
}

/**
 * The ad for the newest answer, once that answer is finished. It is asked for when the turn
 * starts, in parallel with the model, so it is normally there by the time the answer ends and
 * never holds the answer up. One request per turn, kept for the tab's lifetime; no ad is null.
 */
export function useAnswerAd({ threadId, stream, busy, allowed }: AnswerAdInput): AnswerAd | null {
  const { adEndpoint } = usePlatform();
  const viewerId = useAuthMe({ staleTime: 60_000, enabled: Boolean(adEndpoint) }).data?.userId;
  const newest = stream?.turnsById[stream.turnOrder[stream.turnOrder.length - 1] ?? ""];
  const turn = adEndpoint && allowed && threadId ? answerAdTurn(newest, viewerId, busy) : null;
  const { data } = useQuery({
    queryKey: ["answer-ad", turn?.turnId ?? null],
    queryFn: () => fetchAnswerAd(adEndpoint!, threadId!, turn!.message),
    enabled: Boolean(turn?.ask),
    staleTime: Infinity,
    gcTime: Infinity,
    retry: false,
  });
  return turn?.show ? (data ?? null) : null;
}

async function fetchAnswerAd(endpoint: string, threadId: string, message: string): Promise<AnswerAd | null> {
  try {
    const { gravityContext } = await import("@gravity-ai/api");
    const body: AnswerAdRequestBody = {
      threadId,
      message,
      // Device and consent signals. The server replaces the user and session ids with its own.
      gravity_context: gravityContext({ sessionId: threadId, user: { userId: "session" } }),
    };
    const res = await fetch(endpoint, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    return res.ok ? ((await res.json()) as AnswerAdResponse).ad : null;
  } catch {
    return null; // an ad must never cost the reader anything
  }
}
