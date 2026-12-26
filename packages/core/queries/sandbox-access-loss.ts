import type { Query, QueryClient } from "@tanstack/react-query";
import { CLOUD_NAMES, forgetAnswers, isThreadRefusal } from "./thread-access-loss";

const REFUSABLE: ReadonlySet<unknown> = new Set(["sandbox", "admin-sandbox", "events"]);

/**
 * The server refused this person a sandbox or its events, for example because the notice was missed while the computer slept.
 * A query keeps its old answer beside the error, so all that names the sandbox is dropped here, for every page at once, and
 * read again once: somebody who can't open its threads any more may still see its state (TON-530).
 */
export function dropRefusedSandbox(client: QueryClient, error: unknown, query: Query<unknown, unknown>): void {
  const [root, kind, id] = query.queryKey;
  if (root !== "cloud" || !REFUSABLE.has(kind) || typeof id !== "string" || !isThreadRefusal(error)) return;
  query.setState({ data: undefined, dataUpdatedAt: 0 });
  forgetAnswers(client, id, query, ({ queryKey: [area, part, of] }) => area === "cloud" && (CLOUD_NAMES.has(part) || of === id));
}
