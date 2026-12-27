import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { CloudSandbox } from "../protocol/cloud";
import { queryKeys } from "./query-key-factory";
import { readAboutSandboxes } from "./sandbox-access-loss";
import { mainThread, sandboxInAnswer, type ShownSandbox } from "./sandboxes-in-answers";

const ids = (threads: CloudSandbox["sharedWith"]) => (threads ?? []).map((t) => t.id).sort();

/** What the answer to "End?" depends on: the disk, its use, what happens to the work, and whose work it is. */
export function endDecisionKey(sb: ShownSandbox): string {
  return JSON.stringify([
    sb.id, sb.useCount ?? 0, sb.failure ?? 0, Boolean(sb.savesFirst), Boolean(sb.used), sb.state === "running",
    mainThread(sb) ?? "", Boolean(sb.noThread), ids(sb.sharedWith), sb.sharedHidden ?? 0, ids(sb.leftUnsaved), sb.leftUnsavedHidden ?? 0,
  ]);
}

const MAX_READS = 3;

/**
 * Asks before a sandbox ends (TON-430). Other threads can work in it, and a live event brings its new use without their
 * names. So what the person is told and what they decide about is one fresh answer of the server.
 *
 * That answer lives in the query cache, under the id of the sandbox on screen. So it goes, also while it is still being
 * read, when the page shows another sandbox, and when the person loses a thread (forgetThread). Any later answer on
 * screen that says something else takes the question back.
 */
export function useCloudEndQuestion(shown: Pick<ShownSandbox, "id"> | null | undefined, onError: (error: Error) => void): {
  /** What the person is asked about, and decides about. */
  asked: CloudSandbox | null;
  reading: boolean;
  /** False when there is nothing to ask: it couldn't be read, or it is no longer the sandbox on screen. */
  ask: () => Promise<boolean>;
  clear: () => void;
} {
  const api = useApi();
  const cache = useQueryClient().getQueryCache();
  const instance = React.useId();
  const id = shown?.id ?? "";
  const queryKey = queryKeys.cloud.endQuestion(id, instance);
  /** What the screen said last, since the read that is running began. */
  const since = React.useRef<string | null>(null);
  const question = useQuery({
    queryKey,
    enabled: false,
    retry: false,
    gcTime: 0,
    networkMode: "always",
    queryFn: async ({ client, signal }) => {
      for (let reads = 0; reads < MAX_READS; reads++) {
        since.current = null;
        const detail = await readAboutSandboxes(client, queryKey, signal, () => api.getCloudSandbox(id, signal));
        const { sandbox } = detail;
        signal.throwIfAborted();
        if (sandbox.id !== id) break;
        // It changed meanwhile, and this answer can be from before that.
        if (since.current !== null && since.current !== endDecisionKey(sandbox)) continue;
        return sandbox;
      }
      throw new Error("The sandbox is changing right now. Try again in a moment.");
    },
  });
  const current = React.useRef(id);
  current.current = id;

  const clear = React.useCallback(() => cache.find({ queryKey: queryKeys.cloud.endQuestion(id, instance), exact: true })?.reset(), [cache, id, instance]);
  React.useEffect(() => {
    if (!id) return;
    return cache.subscribe((event) => {
      if (event.type !== "updated" || event.action.type !== "success" || event.query.getObserversCount() === 0) return;
      const now = sandboxInAnswer(event.query.queryKey, event.query.state.data, id);
      if (!now) return;
      since.current = endDecisionKey(now);
      const asked = cache.find<CloudSandbox>({ queryKey: queryKeys.cloud.endQuestion(id, instance), exact: true })?.state.data;
      if (asked && endDecisionKey(asked) !== since.current) clear();
    });
  }, [cache, clear, id, instance]);

  const ask = async (): Promise<boolean> => {
    if (!id) return false;
    clear();
    const { data, error } = await question.refetch();
    if (current.current !== id) return false;
    if (error) onError(error);
    return Boolean(data);
  };
  return { asked: question.data ?? null, reading: question.isFetching, ask, clear };
}
