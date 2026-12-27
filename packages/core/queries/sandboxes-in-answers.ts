import type { InfiniteData } from "@tanstack/react-query";
import type { CloudSandbox, CloudSandboxDetail, CloudSandboxPage } from "../protocol/cloud";
import type { CloudMemory, CloudMemorySandbox } from "../protocol/cloud-memory";

/** A sandbox as its record or as the memory list shows it. */
export type ShownSandbox = CloudSandbox | CloudMemorySandbox;

/**
 * The sandboxes in each Cloud answer that a page can show, as far as that answer says all that endDecisionKey needs. Not
 * here: "thread-usage" leaves the use out for some readers, and the popover has no End while it shows that one; "kept" has
 * its own question, for a disk that no thread uses.
 */
const SANDBOXES_IN: Readonly<Record<string, (data: never) => readonly (ShownSandbox | null | undefined)[] | undefined>> = {
  memory: (data: CloudMemory) => data.sandboxes,
  sandbox: (data: CloudSandboxDetail) => [data.sandbox],
  "admin-sandbox": (data: CloudSandboxDetail) => [data.sandbox],
  thread: (data: CloudSandbox) => [data],
  sandboxes: (data: CloudSandboxPage | InfiniteData<CloudSandboxPage>) => ("pages" in data ? data.pages.flatMap((page) => page.sandboxes) : data.sandboxes),
  "admin-sandboxes": (data: CloudSandboxPage) => data.sandboxes,
};

/** The sandboxes that an answer on screen shows. */
export function sandboxesInAnswer(queryKey: readonly unknown[], data: unknown): ShownSandbox[] {
  const [root, kind] = queryKey;
  if (root !== "cloud" || !data || typeof kind !== "string") return [];
  return (SANDBOXES_IN[kind]?.(data as never) ?? []).filter((sb) => sb != null);
}

/** Sandbox `id` as an answer on screen shows it. */
export const sandboxInAnswer = (queryKey: readonly unknown[], data: unknown, id: string) => sandboxesInAnswer(queryKey, data).find((sb) => sb.id === id);

/** The thread it belongs to, when the reader may open it: the memory list names it in other fields. */
export const mainThread = (sb: ShownSandbox) => ("thread" in sb && sb.thread ? sb.thread.id : "threadCode" in sb && sb.threadCode ? sb.threadId : undefined);

/** The threads that an answer names for a sandbox. */
export const threadsNamed = (sb: ShownSandbox): string[] => [mainThread(sb), ...[...(sb.sharedWith ?? []), ...(sb.leftUnsaved ?? [])].map((t) => t.id)].filter((id) => id !== undefined);
