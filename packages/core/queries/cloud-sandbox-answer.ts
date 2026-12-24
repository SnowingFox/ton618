import { useMutation, useQueryClient, type Query, type QueryClient, type QueryKey } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { CloudSandbox, CloudSandboxDetail, CloudSandboxPage, CloudThreadUsage } from "../protocol/cloud";
import { useWorkspaceStore } from "../stores/workspace-store";
import { nextThreadSandbox, queryKeys } from "./keys";

/**
 * What the answer of an action (Pause, Resume, End, "+1h", Wake) does to the page: it brings the new state, and every place
 * that shows the sandbox reads it again. Everything else on the page comes from reads alone.
 */

/** What the sandbox does now, as every reader of it gets it. */
const STATE = [
  "state", "display", "busy", "unavailable", "startedAt", "pausedAt", "expiresAt", "endedAt", "endReason",
  "used", "useCount", "failure", "savesFirst", "keepUntil",
] as const satisfies readonly (keyof CloudSandbox)[];

/** How long it ran. Written only where the page shows it already. */
const RUN = ["lastRunningAt", "runSeconds", "meteredAt"] as const satisfies readonly (keyof CloudSandbox)[];

const pick = <K extends keyof CloudSandbox>(sb: CloudSandbox, keys: readonly K[]) => Object.fromEntries(keys.map((key) => [key, sb[key]])) as Pick<CloudSandbox, K>;

/** The other threads of the answer: those that `shown` has stay, the rest are counted until the next read. */
function otherThreads(shown: CloudSandbox | undefined, sb: CloudSandbox): Partial<CloudSandbox> {
  const count = (list: "sharedWith" | "leftUnsaved", hidden: "sharedHidden" | "leftUnsavedHidden") => {
    const known = shown?.[list]?.filter((t) => sb[list]?.some((now) => now.id === t.id)) ?? [];
    const rest = (sb[list]?.length ?? 0) + (sb[hidden] ?? 0) - known.length;
    return { [list]: known.length > 0 ? known : undefined, [hidden]: rest || undefined };
  };
  return { ...count("sharedWith", "sharedHidden"), ...count("leftUnsaved", "leftUnsavedHidden"), sharedClosed: sb.sharedClosed, noThread: sb.noThread, wasShared: sb.wasShared };
}

/** `shown` in the state of the answer. */
export function withAnsweredState(shown: CloudSandbox, sb: CloudSandbox): CloudSandbox {
  const sameThread = shown.threadId === sb.threadId;
  return {
    ...shown,
    ...pick(sb, STATE),
    ...(shown.lastRunningAt ? pick(sb, RUN) : {}),
    threadId: sameThread ? shown.threadId : undefined,
    thread: sameThread && sb.thread ? shown.thread : undefined,
    ...otherThreads(shown, sb),
  };
}

/** A sandbox that the page has not shown yet, for the thread that it was started for. */
function newSandbox(sb: CloudSandbox): CloudSandbox {
  return {
    ...pick(sb, ["id", "kind", "workspaceId", "ownerUserId", "provider", "providerLabel", "serviceName", "requestId", "size", "vcpu", "memoryMb", "diskMb", "startedFrom", "requestedAt", "costMicros", "runs", "threadId"]),
    ...pick(sb, STATE),
    ...pick(sb, RUN),
    ...otherThreads(undefined, sb),
  };
}

/** Writes the state of the answer into every place that shows the sandbox. rereadCloudSandbox does the rest. */
export function writeCloudSandbox(queryClient: QueryClient, sb: CloudSandbox) {
  const answered = (shown: CloudSandbox) => (shown.id === sb.id ? withAnsweredState(shown, sb) : shown);
  queryClient.setQueriesData<CloudSandboxPage>({ queryKey: queryKeys.cloud.lists() }, (prev) =>
    prev && Array.isArray(prev.sandboxes) ? { ...prev, sandboxes: prev.sandboxes.map(answered) } : prev,
  );
  queryClient.setQueryData<CloudSandboxDetail>(queryKeys.cloud.detail(sb.id), (prev) => (prev ? { ...prev, sandbox: answered(prev.sandbox) } : prev));
  // Every thread that shows it (TON-430), until no thread uses it any more.
  queryClient.setQueriesData<CloudSandbox | null>({ queryKey: ["cloud", "thread"] }, (prev) => {
    if (prev?.id !== sb.id) return prev;
    return sb.noThread || !nextThreadSandbox(prev, sb) ? null : answered(prev);
  });
  if (sb.threadId) {
    // A thread that was read and has none, or an older one, goes on with this. One that was not read yet is not known here.
    queryClient.setQueryData<CloudSandbox | null>(queryKeys.cloud.thread(sb.threadId), (prev) =>
      prev === undefined || prev?.id === sb.id || nextThreadSandbox(prev, sb) !== sb ? prev : newSandbox(sb),
    );
  }
  queryClient.setQueriesData<CloudThreadUsage>({ queryKey: ["cloud", "thread-usage"] }, (prev) => (prev?.latest ? { ...prev, latest: answered(prev.latest) } : prev));
}

/**
 * Every place that shows the sandbox reads it again, once. `threadId`: the thread that the person acted for. A refused wake
 * knows only that one, and no `id`.
 */
export function rereadCloudSandbox(queryClient: QueryClient, id: string | undefined, threadId?: string) {
  const reread = (queryKey: QueryKey, shows: (query: Query) => boolean = () => true) => {
    // A first read that is still on its way can be from before the action, and invalidateQueries would settle for it.
    void queryClient.cancelQueries({ queryKey, predicate: (query) => query.state.data === undefined && shows(query) });
    void queryClient.invalidateQueries({ queryKey, predicate: shows });
  };
  const shown = (sb: CloudSandbox | null | undefined) => Boolean(id) && sb?.id === id;
  if (id) {
    reread(queryKeys.cloud.detail(id));
    reread(queryKeys.cloud.adminSandbox(id));
  }
  reread(queryKeys.cloud.memory());
  reread(queryKeys.cloud.lists());
  reread(["cloud", "admin-sandboxes"]);
  reread(["cloud", "thread"], ({ queryKey: [, , thread], state }) => thread === threadId || shown(state.data as CloudSandbox | null | undefined));
  reread(["cloud", "thread-usage"], ({ queryKey: [, , thread], state }) => thread === threadId || shown((state.data as CloudThreadUsage | undefined)?.latest));
}

interface Asked<TContext> {
  revision: number;
  own: TContext | undefined;
}

/**
 * An action on a sandbox whose answer is the sandbox. All of them go through here. Its answer counts for the person and the
 * workspace that it was started in; in any other the page only reads again.
 *
 * The scope is the one of the moment the action starts, not of the last render (useWorkspaceMutation): a page that has just
 * loaded wakes a sandbox before it knows who is signed in.
 */
export function useCloudSandboxAnswer<TVars, TContext = unknown>({ run, onMutate, onAnswer, onRefused, about }: {
  run: (api: ReturnType<typeof useApi>, vars: TVars) => Promise<CloudSandbox>;
  onMutate?: (vars: TVars) => TContext;
  onAnswer?: (sb: CloudSandbox, vars: TVars) => void;
  onRefused?: (context: TContext | undefined) => void;
  /** The sandbox and the thread that the person acted on, as far as the page knows them. */
  about: (vars: TVars, context: TContext | undefined) => { id?: string; threadId?: string };
}) {
  const api = useApi();
  const queryClient = useQueryClient();
  const revision = useWorkspaceStore((s) => s.scopeRevision);
  const counts = (asked: Asked<TContext> | undefined) => asked?.revision === useWorkspaceStore.getState().scopeRevision;
  return useMutation<CloudSandbox, Error, TVars, Asked<TContext>>({
    // Another key lets go of an action that is still running, with the callbacks of the place that started it.
    mutationKey: ["cloud-sandbox-answer", revision],
    mutationFn: (vars) => run(api, vars),
    onMutate: (vars) => ({ revision: useWorkspaceStore.getState().scopeRevision, own: onMutate?.(vars) }),
    onSuccess: (sb, vars, asked) => {
      if (counts(asked)) {
        onAnswer?.(sb, vars);
        writeCloudSandbox(queryClient, sb);
      }
      rereadCloudSandbox(queryClient, sb.id, about(vars, asked?.own).threadId ?? sb.threadId);
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.config() });
    },
    onError: (_error, vars, asked) => {
      if (counts(asked)) onRefused?.(asked?.own);
      const { id, threadId } = about(vars, asked?.own);
      rereadCloudSandbox(queryClient, id, threadId);
    },
  });
}
