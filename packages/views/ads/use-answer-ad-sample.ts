import * as React from "react";
import { forgetOwnTurn, isOwnTurn, mayShowAnswerAd, useAuthMe, usePlatform, type ThreadDetail, type ThreadStreamState } from "@ton618/core";

/** Whether the sample ad stands under the thread's newest answer. Off unless the host switched it on. */
export function useAnswerAdSample(detail: ThreadDetail | undefined, stream: ThreadStreamState | undefined, busy: boolean): boolean {
  const { answerAdSample = false } = usePlatform();
  const viewer = useAuthMe({ enabled: answerAdSample }).data;
  const turn = stream?.turnsById[stream.turnOrder[stream.turnOrder.length - 1] ?? ""];
  const show = answerAdSample && mayShowAnswerAd({ viewer, detail, turn, busy }, isOwnTurn);

  // An answer that once stood without the ad, or lost it, stays without it: nothing appears while
  // somebody reads. The next answer is judged anew.
  const finishedTurnId = answerAdSample && viewer && detail && !busy && turn?.status === "completed" ? turn.id : undefined;
  React.useEffect(() => {
    if (finishedTurnId && !show) forgetOwnTurn(finishedTurnId);
  }, [finishedTurnId, show]);
  return show;
}
