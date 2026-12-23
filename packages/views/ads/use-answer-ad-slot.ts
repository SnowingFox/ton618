import * as React from "react";
import { forgetOwnTurn, isOwnTurn, mayShowAnswerAd, useAnswerAd, useAuthMe, usePlatform, usePreferences, type AnswerAd, type ThreadDetail, type ThreadStreamState } from "@ton618/core";

/** What appears above the composer after the newest answer: a real ad, the built-in sample, or nothing. */
export function useAnswerAdSlot(detail: ThreadDetail | undefined, stream: ThreadStreamState | undefined, busy: boolean): AnswerAd | "sample" | null {
  const { answerAds } = usePlatform();
  const on = Boolean(answerAds?.sample || answerAds?.live);
  const viewer = useAuthMe({ enabled: on }).data;
  const turn = stream?.turnsById[stream.turnOrder[stream.turnOrder.length - 1] ?? ""];
  const finishedTurnId = on && viewer && detail && !busy && turn?.status === "completed" ? turn.id : undefined;
  const mayStandHere = on && mayShowAnswerAd({ viewer, detail, turn, busy }, isOwnTurn);

  // Their switch in Settings may have been turned off in another window. So each answer waits for a
  // reading of its own, and a card on screen is checked again when they come back to this tab.
  const reads = on && Boolean(viewer);
  const { data: prefs, isError, refetch } = usePreferences({ enabled: reads, refetchOnWindowFocus: reads ? "always" : false });
  const [readFor, setReadFor] = React.useState<string>();
  React.useEffect(() => {
    if (!finishedTurnId || !mayStandHere) return;
    let left = false;
    void refetch().then(() => {
      if (!left) setReadFor(finishedTurnId);
    });
    return () => {
      left = true;
    };
  }, [finishedTurnId, mayStandHere, refetch]);
  const hasRead = finishedTurnId !== undefined && readFor === finishedTurnId;
  const allowed = mayStandHere && hasRead && !isError && prefs?.answerAds === true;
  const ad = useAnswerAd(detail?.thread.id, turn?.id, allowed && Boolean(answerAds?.live));

  // An answer that once stood without an ad's place, or lost it, stays without: nothing comes back
  // while somebody reads. The next answer is judged anew.
  React.useEffect(() => {
    if (finishedTurnId && !allowed && (hasRead || !mayStandHere)) forgetOwnTurn(finishedTurnId);
  }, [finishedTurnId, allowed, hasRead, mayStandHere]);

  if (!allowed) return null;
  if (ad) return ad;
  // Still asking: nothing yet, so a sample never turns into an ad under the reader's eyes.
  if (answerAds?.live && ad === undefined) return null;
  return answerAds?.sample ? "sample" : null;
}
