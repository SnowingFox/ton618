import type { Query, QueryClient, QueryKey } from "@tanstack/react-query";
import type { CloudKept, CloudSandbox, CloudSandboxDetail, CloudSandboxPage, CloudSandboxUsage, CloudThreadUsage } from "../protocol/cloud";
import type { CloudMemory } from "../protocol/cloud-memory";
import { SHARED_THREAD_FIELDS, wasSharedSandbox } from "../protocol/cloud-shared-threads";
import { queryKeys } from "./query-key-factory";
import { mainThread, sandboxesInAnswer, threadsNamed, type ShownSandbox } from "./sandboxes-in-answers";
import { CLOUD_NAMES, forgetAnswers, isThreadRefusal, names } from "./thread-access-loss";

// What a reader may see of a sandbox can get less without a notice, for example while the computer slept (TON-530). The next
// answer or refusal of the server says so. Then every copy in the query cache goes at once, before anything is read again.

/** A refusal of one of these is about the whole sandbox. "end-question" is the detail once more. */
const REFUSABLE: ReadonlySet<unknown> = new Set(["sandbox", "admin-sandbox", "events", "end-question"]);
/** Only for who sees all of it. Everybody else is refused these again and again. */
const IN_FULL: ReadonlySet<unknown> = new Set(["logs", "metrics"]);

/** The reads that can show sandbox `id`. Another sandbox has its own; a list, a thread or a sum can hold this one, too. */
const about = (id: string) => ({ queryKey: [root, kind, of] }: Query) =>
  root === "cloud" && (REFUSABLE.has(kind) || IN_FULL.has(kind) ? of === id : CLOUD_NAMES.has(kind));

/** Whether something is here that only a reader of the whole sandbox gets: its logs at any level, metrics of any range, events. */
function readInFull(client: QueryClient, id: string): boolean {
  return client.getQueryCache().getAll().some(({ queryKey: [root, kind, of], state: { data } }) => {
    if (root !== "cloud" || of !== id || data === undefined) return false;
    return IN_FULL.has(kind) || kind === "events" || (kind === "sandbox" && Boolean((data as CloudSandboxDetail).events?.length));
  });
}

/** The server refused this person a sandbox, or a part of it that they had before. Somebody who can't open its threads any more may still see its state. */
export function dropRefusedSandbox(client: QueryClient, error: unknown, query: Query<unknown, unknown>): void {
  const [root, kind, id] = query.queryKey;
  if (root !== "cloud" || typeof id !== "string" || !isThreadRefusal(error)) return;
  if (!REFUSABLE.has(kind) && !(IN_FULL.has(kind) && readInFull(client, id))) return;
  query.setState({ data: undefined, dataUpdatedAt: 0 });
  forgetAnswers(client, [id], query, about(id));
}

/** The thread it belongs to is not this reader's to open. */
const hidesMainThread = (sb: ShownSandbox) => !mainThread(sb) && !sb.noThread && !("kind" in sb && sb.kind === "prebuild");
/** Some thread of the sandbox is not this reader's to open. */
const hidesThreads = (sb: ShownSandbox) => Boolean(sb.sharedHidden || sb.leftUnsavedHidden || hidesMainThread(sb));

const isUsage = ({ queryKey: [root, kind] }: Query) => root === "cloud" && kind === "sandbox-usage";

/** The threads that a report names for the time of a sandbox whose own thread is hidden now. */
function namedInUsage(client: QueryClient, { state: { data, dataUpdatedAt } }: Query, sb: ShownSandbox): string[] {
  if (!hidesMainThread(sb)) return [];
  // The time of a sandbox that was never shared is that of its thread. A shared one can have passed on, and then the row is of
  // a thread before, which this person may still open. Only the server knows, so the report is read again for it, once.
  const checked = client.getQueryData<number>(queryKeys.cloud.usageChecked(sb.id));
  if (wasSharedSandbox(sb) && checked !== undefined && dataUpdatedAt > checked) return [];
  return ((data as CloudSandboxUsage | undefined)?.threads ?? []).flatMap((t) => (t.lastSandboxId === sb.id && t.threadId ? [t.threadId] : []));
}

/** The threads that `query` names for a sandbox. */
function namedBy({ queryKey, state: { data } }: Query, sb: ShownSandbox): string[] {
  const [root, kind] = queryKey;
  if (root !== "cloud" || !data) return [];
  const { cantPause = [], cantSave = [], leftovers = [] } = kind === "kept" ? (data as Partial<CloudKept>) : {};
  const latest = kind === "thread-usage" ? (data as CloudThreadUsage).latest : undefined;
  const rows = [...sandboxesInAnswer(queryKey, data), ...cantPause, ...cantSave, ...leftovers, ...(latest ? [latest] : [])];
  return rows.flatMap((row) => (row.id === sb.id ? threadsNamed(row) : []));
}

/** What stays of an answer until it is read again: the sandbox as `detail` shows it. Undefined when all of it goes. */
function asShownBy(detail: CloudSandboxDetail, { queryKey: [, kind, of], state: { data } }: Query, lost: readonly string[]): unknown {
  const { sandbox } = detail;
  const here = (rows: readonly CloudSandbox[]) => rows.map((sb) => (sb.id === sandbox.id ? sandbox : sb));
  const page = (p: CloudSandboxPage) => ({ ...p, sandboxes: here(p.sandboxes) });
  const next = () => {
    switch (kind) {
      case "sandbox":
        return detail;
      case "admin-sandbox":
        return { ...(data as CloudSandboxDetail), sandbox, events: [], older: undefined, copies: undefined };
      case "thread":
        return here([data as CloudSandbox])[0];
      case "sandboxes":
      case "admin-sandboxes": {
        const all = data as CloudSandboxPage | { pages: CloudSandboxPage[] };
        return "pages" in all ? { ...all, pages: all.pages.map(page) } : page(all);
      }
      case "memory": {
        const { thread, threadId } = sandbox;
        const shared = Object.fromEntries(SHARED_THREAD_FIELDS.map((field) => [field, sandbox[field]]));
        const memory = data as CloudMemory;
        return { ...memory, sandboxes: memory.sandboxes.map((sb) => (sb.id === sandbox.id ? { ...sb, threadId, threadCode: thread?.code, threadTitle: thread?.title, ...shared } : sb)) };
      }
    }
  };
  const kept = next();
  return lost.some((id) => id === of || names(kept, id)) ? undefined : kept;
}

/**
 * Every answer about sandboxes passes here before a page gets it. One that hides a thread which is still named somewhere, or
 * that has no events while the browser holds logs or events, says that this reader may see less now.
 *
 * The detail and the read before End say all that a reader may see, so they are compared with everything. The other answers
 * are compared only with what they said themselves before. A person's own lists name a thread by the same rule as the detail,
 * so they are compared with the usage by thread, too: for an ended sandbox that can be the only other place.
 */
export function takeSandboxAnswer<T>(client: QueryClient, queryKey: QueryKey, answer: T, signal: AbortSignal): T {
  signal.throwIfAborted(); // a newer read has taken its place
  const [, kind] = queryKey;
  const cache = client.getQueryCache();
  const own = cache.find({ queryKey, exact: true });
  const detail = kind === "sandbox" || kind === "end-question" ? (answer as CloudSandboxDetail) : undefined;
  for (const sb of detail ? [detail.sandbox] : sandboxesInAnswer(queryKey, answer)) {
    const now = threadsNamed(sb);
    const before = detail ? cache.getAll() : own ? [own] : [];
    const inUsage = detail || kind === "sandboxes" || kind === "thread" ? cache.findAll({ predicate: isUsage }).flatMap((query) => namedInUsage(client, query, sb)) : [];
    const elsewhere = hidesThreads(sb) ? before.flatMap((query) => namedBy(query, sb)).filter((id) => !now.includes(id)) : [];
    const lost = [...new Set([...elsewhere, ...inUsage])];
    if (inUsage.length > 0) client.setQueryData(queryKeys.cloud.usageChecked(sb.id), Date.now());
    else if (mainThread(sb)) client.removeQueries({ queryKey: queryKeys.cloud.usageChecked(sb.id), exact: true });
    const lostEvents = Boolean(detail && !detail.events?.length && readInFull(client, sb.id));
    if (lost.length === 0 && !lostEvents) continue;
    // Only the usage names it: the other answers are right already, so they stay, and no two of them set each other off.
    const onlyUsage = elsewhere.length === 0 && !lostEvents;
    const shows = about(sb.id);
    forgetAnswers(client, [sb.id, ...lost], own, (query) => {
      const part = query.queryKey[1];
      // An open question looks at each answer itself, and stays when it still says the same. So does the dialog that asked it.
      if (onlyUsage && !isUsage(query) && query.state.fetchStatus === "idle") return false;
      return shows(query) && part !== "end-question" && !(part === "shared-work" && kind === "end-question");
    }, (query) => detail && asShownBy(detail, query, lost));
  }
  return answer;
}
