import type { QueryClient, QueryFilters } from "@tanstack/react-query";
import type { ProjectLocalWork } from "../protocol/cloud";
import type { ExecutionTarget, NodeStatus } from "../protocol/targets";
import { queryKeys } from "./query-key-factory";

// A computer that goes away or comes back (TON-533). What the server said counts at once, and no answer from before it does.

/**
 * Gives up the very first read of what matches. Invalidating replaces a read under way only where there already is an answer:
 * the first one would win with what was true before the change. Always followed by an invalidation, which reads again.
 */
function dropFirstRead(client: QueryClient, filters: QueryFilters): void {
  void client.cancelQueries({ ...filters, predicate: (query) => query.state.data === undefined && (filters.predicate?.(query) ?? true) });
}

const LIST: QueryFilters = { queryKey: queryKeys.targets.all, exact: true };
const LOCAL_WORK: QueryFilters = { queryKey: ["projectLocalWork"] };

/** The list of computers; `withDetails` also their folders, branches and so on. */
export function readTargetsAgain(client: QueryClient, withDetails = false): void {
  dropFirstRead(client, LIST);
  void client.invalidateQueries(withDetails ? { queryKey: queryKeys.targets.all } : LIST);
}

/** After a lost connection: what happened to the computers meanwhile was not heard. */
export function readComputersAfterReconnect(client: QueryClient): void {
  readTargetsAgain(client);
  dropFirstRead(client, LOCAL_WORK);
  void client.invalidateQueries(LOCAL_WORK);
}

/** Writes what is known about one computer into the list of computers. */
export function noteTarget(client: QueryClient, id: string, change: (target: ExecutionTarget) => ExecutionTarget): void {
  client.setQueryData<ExecutionTarget[]>(queryKeys.targets.all, (prev) =>
    Array.isArray(prev) ? prev.map((target) => (target.id === id ? change(target) : target)) : prev,
  );
}

/** A paired computer reports through its node. An SSH host and the server's own computer have no such report. */
export function noteNodeStatus(client: QueryClient, nodeId: string, status: NodeStatus): void {
  const id = `tgt-${nodeId}`;
  noteTarget(client, id, (target) => {
    if (target.machineId) return target;
    if (status === "offline") return { ...target, status };
    // Online says nothing about a failed check, as in the server's own list.
    return status === "online" && (target.status === "offline" || target.status === "unknown") ? { ...target, status } : target;
  });
  readTargetsAgain(client);

  // What a new cloud thread could bring from there: gone with it, and asked for again when it is back.
  const localWork: QueryFilters = { ...LOCAL_WORK, predicate: ({ queryKey }) => queryKey[2] === id };
  if (status === "offline") {
    client.setQueriesData<ProjectLocalWork>(localWork, (prev) => (prev ? { ...prev, online: false } : prev));
  }
  dropFirstRead(client, localWork);
  void client.invalidateQueries(localWork);
}
