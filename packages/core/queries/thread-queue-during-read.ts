import type { QueryClient } from "@tanstack/react-query";
import type { ThreadDetail } from "../protocol/targets";
import type { QueuedMessage } from "../protocol/workstreams";

/** A read of a thread that is on its way, and the last queue the events socket brought meanwhile. */
interface OpenRead {
  threadId: string;
  queue?: QueuedMessage[];
}

const openReads = new WeakMap<QueryClient, Set<OpenRead>>();

/** The events socket brought a thread's whole queue: newer than what a read that is on its way has seen. */
export function noteThreadQueue(client: QueryClient, threadId: string, queue: QueuedMessage[]): void {
  for (const read of openReads.get(client) ?? []) if (read.threadId === threadId) read.queue = queue;
}

/**
 * Reads a thread. Its waiting messages change without a new event number, so an answer can't tell that it
 * is older than a queue that came while it was on its way: that queue is kept (TON-433). If the socket's
 * list was the older one after all, the next one follows at once.
 */
export async function readWithNewestQueue(client: QueryClient, threadId: string, fetch: () => Promise<ThreadDetail>): Promise<ThreadDetail> {
  const reads = openReads.get(client) ?? new Set();
  openReads.set(client, reads);
  const read: OpenRead = { threadId };
  reads.add(read);
  try {
    const detail = await fetch();
    return read.queue ? { ...detail, queuedMessages: read.queue } : detail;
  } finally {
    reads.delete(read);
  }
}
