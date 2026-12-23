import * as React from "react";
import { forgetOwnTurn, isOwnTurn, mayShowAnswerAd, useAnswerAd, useAuthMe, usePlatform, usePreferences, type AnswerAd, type ThreadDetail, type ThreadStreamState } from "@ton618/core";

/** What stands under the thread's newest answer: a real ad, the built-in sample, or nothing. */
export function useAnswerAdSlot(detail: ThreadDetail | undefined, stream: ThreadStreamState | undefined, busy: boolean): AnswerAd | "sample" | null {
  const { answerAds } = usePlatform();
  const on = Boolean(answerAds?.sample || answerAds?.live);
  const viewer = useAuthMe({ enabled: on }).data;
  // Their switch in Settings. It may be turned off in another window, so it is read again when they
  // come back to this tab and when a turn starts, in time for its answer.
  const reads = on && Boolean(viewer);
  const { data: prefs, refetch } = usePreferences({ enabled: reads, refetchOnWindowFocus: reads ? "always" : false });
  React.useEffect(() => {
    if (reads && busy) void refetch({ cancelRefetch: false });
  }, [reads, busy, refetch]);
  const turn = stream?.turnsById[stream.turnOrder[stream.turnOrder.length - 1] ?? ""];
  const allowed = on && prefs?.answerAds === true && mayShowAnswerAd({ viewer, detail, turn, busy }, isOwnTurn);
  const ad = useAnswerAd(detail?.thread.id, turn?.id, allowed && Boolean(answerAds?.live));

  // An answer that once stood without an ad's place, or lost it, stays without: nothing comes back
  // while somebody reads. The next answer is judged anew.
  const finishedTurnId = on && viewer && prefs && detail && !busy && turn?.status === "completed" ? turn.id : undefined;
  React.useEffect(() => {
    if (finishedTurnId && !allowed) forgetOwnTurn(finishedTurnId);
  }, [finishedTurnId, allowed]);

  if (!allowed) return null;
  if (ad) return ad;
  // Still asking: nothing yet, so a sample never turns into an ad under the reader's eyes.
  if (answerAds?.live && ad === undefined) return null;
  return answerAds?.sample ? "sample" : null;
}
