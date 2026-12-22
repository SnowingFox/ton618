import { isOwnTurn, mayShowAnswerAd, useAuthMe, usePlatform, type ThreadDetail, type ThreadStreamState } from "@ton618/core";

/** Whether the sample ad stands under the thread's newest answer. Off unless the host switched it on. */
export function useAnswerAdSample(detail: ThreadDetail | undefined, stream: ThreadStreamState | undefined, busy: boolean): boolean {
  const { answerAdSample = false } = usePlatform();
  const viewer = useAuthMe({ enabled: answerAdSample }).data;
  const turn = stream?.turnsById[stream.turnOrder[stream.turnOrder.length - 1] ?? ""];
  return answerAdSample && mayShowAnswerAd({ viewer, detail, turn, busy }, isOwnTurn);
}
