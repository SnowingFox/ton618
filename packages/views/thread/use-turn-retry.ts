import { useEditTurn, useRetryLastTurn, type TurnRecord } from "@ton618/core";
import { toast } from "@ton618/ui";
import { useThreadRunSettings } from "./thread-run-settings";
import { errorCode } from "./use-thread-send";

/**
 * A person's click on Retry: the failed turn runs again in its place, with its files and every message that was added to it
 * (TON-551), and with the composer's current model, so a model or connection fixed meanwhile is used. The server refuses it
 * when something newer is in the thread that this page hasn't heard of. Then the page reads the thread again.
 */
export function useTurnRetry(threadId: string, turn: TurnRecord): { retry: () => void; retrying: boolean } {
  const again = useRetryLastTurn();
  const edit = useEditTurn();
  const runSettings = useThreadRunSettings();
  const failed = (err: Error) => toast.error(`Couldn't retry: ${err.message}`);
  const retry = () => {
    if (again.isPending || edit.isPending) return;
    const now = runSettings.read();
    const settings = {
      harness: now.harness || turn.harness,
      modelKey: now.modelKey || turn.modelKey,
      routeId: now.routeId || turn.routeId,
      effort: now.effort || turn.effort,
      fastMode: now.fastMode,
    };
    again.mutate(
      { threadId, turnId: turn.id, input: { ...settings, dropWork: true } },
      {
        onError: (err) => {
          if (!needsEdit(err)) return failed(err);
          edit.mutate(
            { threadId, turnId: turn.id, input: { ...settings, message: turn.userMessage, planMode: turn.planMode ?? false, permissionMode: now.permissionMode, intent: turn.intent } },
            { onError: failed },
          );
        },
      },
    );
  };
  return { retry, retrying: again.isPending || edit.isPending };
}

/**
 * An older server has no careful retry, and none runs while turns are held: an edit with the same message waits until the hold
 * ends. A server that knows added messages refuses it when it would lose one.
 */
function needsEdit(err: Error): boolean {
  return [404, 405].includes((err as { status?: number }).status ?? 0) || errorCode(err) === "turns_held";
}
