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

/** Every row of an answer that is about a sandbox, also in those that no End question is compared with. */
function rowsIn(queryKey: QueryKey, data: unknown): ShownSandbox[] {
  const [root, kind] = queryKey;
  if (root !== "cloud" || !data) return [];
  const { cantPause = [], cantSave = [], leftovers = [] } = kind === "kept" ? (data as Partial<CloudKept>) : {};
  const latest = kind === "thread-usage" ? (data as CloudThreadUsage).latest : undefined;
  return [...sandboxesInAnswer(queryKey, data), ...cantPause, ...cantSave, ...leftovers, ...(latest ? [latest] : [])];
}

/** The threads that `query` names for a sandbox. */
const namedBy = ({ queryKey, state: { data } }: Query, sb: ShownSandbox) => rowsIn(queryKey, data).flatMap((row) => (row.id === sb.id ? threadsNamed(row) : []));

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
        return { ...memory, sandboxes: memory.sandboxes.map((sb) => (sb.id === sandbox.id ? { ...sb, threadId, threadCode: thread?.code, threadTitle: thread?.title, projectId: thread && sb.projectId, ...shared } : sb)) };
      }
    }
  };
  const kept = next();
  return lost.some((id) => id === of || names(kept, id)) ? undefined : kept;
}

/** What the server last hid of a sandbox, from the answers in SAYS_WHAT_IS_HIDDEN. */
interface SandboxHidden {
  /** Since which moment (see `moment`). An answer that says the same again doesn't move it. */
  at: number;
  /** The threads that it still named. */
  named: readonly string[];
  /** Some thread is hidden, and whether that is the one it belongs to. */
  threads: boolean;
  main: boolean;
  /** The page came without events: logs, metrics and events are not this person's either. */
  events: boolean;
}

/** Counts reads and what they hid, so that both have an order also within one millisecond. */
let moment = 0;

/** These name every thread that the person may open, by one rule. The operator's pages have another, so they say nothing about them. */
const SAYS_WHAT_IS_HIDDEN: ReadonlySet<unknown> = new Set(["sandbox", "end-question", "sandboxes", "thread", "memory"]);

/** Notes what an answer hides. True when the thread that the sandbox belongs to wasn't known to be hidden. */
function noteHidden(client: QueryClient, sb: ShownSandbox, detail: CloudSandboxDetail | undefined): boolean {
  const queryKey = queryKeys.cloud.hidden(sb.id);
  const before = client.getQueryData<SandboxHidden>(queryKey);
  const now = { named: threadsNamed(sb), threads: hidesThreads(sb), main: hidesMainThread(sb), events: detail ? !detail.events?.length : Boolean(before?.events) };
  if (!now.threads && !now.events) {
    client.removeQueries({ queryKey, exact: true });
    return false;
  }
  const more = !before || (now.main && !before.main) || (now.threads && !before.threads) || (now.events && !before.events) || (now.threads && before.named.some((id) => !now.named.includes(id)));
  client.setQueryData<SandboxHidden>(queryKey, { ...now, at: more ? ++moment : before.at });
  return now.main && !before?.main;
}

/** Whether an answer whose read began at `began` shows something that another one has hidden since. */
function isOutdated(client: QueryClient, queryKey: QueryKey, answer: unknown, began: number): boolean {
  const [, kind, of] = queryKey;
  const since = client.getQueryCache().findAll({ queryKey: ["cloud", "hidden"] }).flatMap(({ queryKey: [, , id], state: { data } }) => {
    const hidden = data as SandboxHidden | undefined;
    return hidden && hidden.at > began ? [{ id, ...hidden }] : [];
  });
  if (since.length === 0) return false;
  if (IN_FULL.has(kind) || kind === "events") return since.some((hidden) => hidden.id === of && (hidden.events || hidden.main));
  // A row names a thread and only the last of its sandboxes, so it can be about any that was hidden.
  if (kind === "sandbox-usage") return since.some((hidden) => hidden.main) && Boolean((answer as CloudSandboxUsage | undefined)?.threads?.some((t) => t.threadId));
  return rowsIn(queryKey, answer).some((sb) => since.some((hidden) => hidden.id === sb.id && hidden.threads && threadsNamed(sb).some((id) => !hidden.named.includes(id))));
}

const MAX_READS = 3;

/**
 * Every read about sandboxes goes through here. An answer can be older than one that came before it, and still name what that
 * one has hidden: also the very first of its kind, of which nothing is in the cache yet. It is read again, and never shown.
 */
export async function readAboutSandboxes<T>(client: QueryClient, queryKey: QueryKey, signal: AbortSignal, read: () => Promise<T>): Promise<T> {
  for (let reads = 0; reads < MAX_READS; reads++) {
    const began = ++moment;
    const answer = await read();
    signal.throwIfAborted(); // a newer read has taken its place
    if (!isOutdated(client, queryKey, answer, began)) return takeSandboxAnswer(client, queryKey, answer, signal);
  }
  throw new Error("The sandbox is changing right now. Try again in a moment.");
}

/**
 * What an answer that is not outdated takes with it. One that hides a thread which is still named somewhere, or that has no
 * events while the browser holds logs or events, says that this reader may see less now. A person's own answers are compared
 * with everything, also with the usage by thread: for an ended sandbox that can be the only other place. The operator's are
 * compared only with what they said themselves before.
 */
export function takeSandboxAnswer<T>(client: QueryClient, queryKey: QueryKey, answer: T, signal: AbortSignal): T {
  signal.throwIfAborted();
  const [, kind] = queryKey;
  const cache = client.getQueryCache();
  const own = cache.find({ queryKey, exact: true });
  const detail = kind === "sandbox" || kind === "end-question" ? (answer as CloudSandboxDetail) : undefined;
  const says = SAYS_WHAT_IS_HIDDEN.has(kind);
  const before = says ? cache.findAll({ queryKey: ["cloud"] }) : own ? [own] : [];
  const usage = says ? before.filter(isUsage) : [];
  const less: string[] = [], lost: string[] = [];
  let onlyUsage = true, newlyHidden = false;
  for (const sb of detail ? [detail.sandbox] : sandboxesInAnswer(queryKey, answer)) {
    const now = threadsNamed(sb);
    const inUsage = usage.flatMap((query) => namedInUsage(client, query, sb));
    const elsewhere = hidesThreads(sb) ? before.flatMap((query) => namedBy(query, sb)).filter((id) => !now.includes(id)) : [];
    // Who can't open the thread it belongs to doesn't see it in full either.
    const lostEvents = ((detail && !detail.events?.length) || (says && hidesMainThread(sb))) && readInFull(client, sb.id);
    const hiddenNow = says && noteHidden(client, sb, detail);
    newlyHidden ||= hiddenNow;
    if (hiddenNow || inUsage.length > 0) client.setQueryData(queryKeys.cloud.usageChecked(sb.id), Date.now());
    else if (mainThread(sb)) client.removeQueries({ queryKey: queryKeys.cloud.usageChecked(sb.id), exact: true });
    if (elsewhere.length + inUsage.length === 0 && !lostEvents) continue;
    less.push(sb.id);
    lost.push(...elsewhere, ...inUsage);
    // Only the usage names it: the other answers are right already, so they stay, and no two of them set each other off.
    onlyUsage &&= elsewhere.length === 0 && !lostEvents;
  }
  // Once for all of them: every call starts the reads again that are on their way.
  if (less.length > 0) {
    const shows = less.map(about);
    forgetAnswers(client, [...less, ...lost], own, (query) => {
      const part = query.queryKey[1];
      // An open question looks at each answer itself, and stays when it still says the same. So does the dialog that asked it.
      if (onlyUsage && !isUsage(query) && query.state.fetchStatus === "idle") return false;
      return shows.some((show) => show(query)) && part !== "end-question" && !(part === "shared-work" && kind === "end-question");
    }, (query) => detail && asShownBy(detail, query, lost));
  }
  // The thread can have a row under another of its sandboxes. Nothing here says so, but a new report does.
  if (newlyHidden) void client.invalidateQueries({ predicate: (query) => isUsage(query) && query.state.data !== undefined });
  return answer;
}
