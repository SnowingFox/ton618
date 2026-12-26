import * as React from "react";
import { useQuery, useQueryClient, type InfiniteData, type QueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { CloudSandbox, CloudSandboxDetail, CloudSandboxPage } from "../protocol/cloud";
import type { CloudMemory, CloudMemorySandbox } from "../protocol/cloud-memory";
import { rereadCloudSandbox } from "./cloud-sandbox-answer";
import { queryKeys } from "./query-key-factory";

type Shown = CloudSandbox | CloudMemorySandbox;

const ids = (threads: CloudSandbox["sharedWith"]) => (threads ?? []).map((t) => t.id).sort();

/** The thread it belongs to, when the reader may open it: the memory list names it in other fields. */
const mainThread = (sb: Shown) => ("thread" in sb && sb.thread ? sb.thread.id : "threadCode" in sb && sb.threadCode ? sb.threadId : undefined);

/** What the answer to "End?" depends on: the disk, its use, what happens to the work, and whose work it is. */
export function endDecisionKey(sb: Shown): string {
  return JSON.stringify([
    sb.id, sb.useCount ?? 0, sb.failure ?? 0, Boolean(sb.savesFirst), Boolean(sb.used), sb.state === "running",
    mainThread(sb) ?? "", Boolean(sb.noThread), ids(sb.sharedWith), sb.sharedHidden ?? 0, ids(sb.leftUnsaved), sb.leftUnsavedHidden ?? 0,
  ]);
}

/**
 * The sandboxes in each Cloud answer that a page can show, as far as that answer says all that endDecisionKey needs. Not
 * here: "thread-usage" leaves the use out for some readers, and the popover has no End while it shows that one; "kept" has
 * its own question, for a disk that no thread uses.
 */
const SANDBOXES_IN: Readonly<Record<string, (data: never) => readonly (Shown | null | undefined)[] | undefined>> = {
  memory: (data: CloudMemory) => data.sandboxes,
  sandbox: (data: CloudSandboxDetail) => [data.sandbox],
  "admin-sandbox": (data: CloudSandboxDetail) => [data.sandbox],
  thread: (data: CloudSandbox) => [data],
  sandboxes: (data: CloudSandboxPage | InfiniteData<CloudSandboxPage>) => ("pages" in data ? data.pages.flatMap((page) => page.sandboxes) : data.sandboxes),
  "admin-sandboxes": (data: CloudSandboxPage) => data.sandboxes,
};

/** Sandbox `id` as an answer on screen shows it. */
export function sandboxInAnswer(queryKey: readonly unknown[], data: unknown, id: string): Shown | undefined {
  const [root, kind] = queryKey;
  if (root !== "cloud" || !data || typeof kind !== "string") return undefined;
  return SANDBOXES_IN[kind]?.(data as never)?.find((sb) => sb?.id === id) ?? undefined;
}

const threadsIn = (sb: Shown) => [mainThread(sb), ...ids(sb.sharedWith), ...ids(sb.leftUnsaved)].filter(Boolean);

/**
 * When a notice was missed, the page still names a thread or a person that this answer leaves out: they are no longer this
 * reader's to see. Then the page goes on from this answer, and all that shows the sandbox is read again (TON-530). An answer
 * that only names more changes nothing: an operator's page says less than this one, and would take the question back.
 */
function dropWhatIsHidden(client: QueryClient, detail: CloudSandboxDetail): void {
  const { sandbox, events } = detail;
  const queryKey = queryKeys.cloud.detail(sandbox.id);
  const named = new Set(threadsIn(sandbox));
  const lostEvents = events.length === 0 && Boolean(client.getQueryData<CloudSandboxDetail>(queryKey)?.events.length);
  const showsMore = client.getQueryCache().getAll().some((query) => {
    const shown = sandboxInAnswer(query.queryKey, query.state.data, sandbox.id);
    return shown && threadsIn(shown).some((id) => !named.has(id));
  });
  if (!lostEvents && !showsMore) return;
  client.setQueryData<CloudSandboxDetail>(queryKey, (prev) => prev && detail);
  rereadCloudSandbox(client, sandbox.id);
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
export function useCloudEndQuestion(shown: Pick<Shown, "id"> | null | undefined, onError: (error: Error) => void): {
  /** What the person is asked about, and decides about. */
  asked: CloudSandbox | null;
  reading: boolean;
  /** False when there is nothing to ask: it couldn't be read, or it is no longer the sandbox on screen. */
  ask: () => Promise<boolean>;
  clear: () => void;
} {
  const api = useApi();
  const client = useQueryClient();
  const cache = client.getQueryCache();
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
    queryFn: async ({ signal }) => {
      for (let reads = 0; reads < MAX_READS; reads++) {
        since.current = null;
        const detail = await api.getCloudSandbox(id, signal);
        const { sandbox } = detail;
        signal.throwIfAborted();
        if (sandbox.id !== id) break;
        // It changed meanwhile, and this answer can be from before that.
        if (since.current !== null && since.current !== endDecisionKey(sandbox)) continue;
        dropWhatIsHidden(client, detail);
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
