import type { Query, QueryClient } from "@tanstack/react-query";
import { CLOUD_NAMES, forgetAnswers, isThreadRefusal } from "./thread-access-loss";

/** The reads that show a sandbox or its events: a refusal is about the whole of it. "end-question" is the detail once more. */
const REFUSABLE: ReadonlySet<unknown> = new Set(["sandbox", "admin-sandbox", "events", "end-question"]);
/** Somebody who sees only the state never gets these, and they are asked for again and again. */
const FOR_FULL_READERS: ReadonlySet<unknown> = new Set(["logs", "metrics"]);

/**
 * The server refused this person a sandbox or its events, for example because the notice was missed while the computer slept.
 * A query keeps its old answer beside the error, so all that names the sandbox is dropped here, for every page at once, and
 * read again once: somebody who can't open its threads any more may still see its state (TON-530).
 */
export function dropRefusedSandbox(client: QueryClient, error: unknown, query: Query<unknown, unknown>): void {
  const [root, kind, id] = query.queryKey;
  if (root !== "cloud" || typeof id !== "string" || !isThreadRefusal(error)) return;
  if (!REFUSABLE.has(kind) && !(FOR_FULL_READERS.has(kind) && query.state.data !== undefined)) return;
  query.setState({ data: undefined, dataUpdatedAt: 0 });
  forgetAnswers(client, id, query, ({ queryKey: [area, part, of] }) => {
    if (area !== "cloud") return false;
    // Another sandbox has its own reads; a list, a thread or a sum can hold this one without saying so yet.
    return REFUSABLE.has(part) || FOR_FULL_READERS.has(part) ? of === id : CLOUD_NAMES.has(part);
  });
}
