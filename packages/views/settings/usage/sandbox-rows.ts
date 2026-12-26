import type { CloudMemorySandbox, CloudSandboxUsage } from "@ton618/core";

export interface SandboxUsageRow {
  key: string;
  threadId?: string;
  title: string;
  projectId?: string;
  /** Running time in the range. Undefined: it isn't known for this row. */
  seconds?: number;
  /** The sandbox that is there now. */
  sandbox?: CloudMemorySandbox;
  running: boolean;
}

const FEW = 6;
const paused = (sb: CloudMemorySandbox) => sb.state === "paused";

/** Every sandbox that runs, then the paused ones and the threads that used the most. `first` of them have a place at once. */
export function sandboxRows(now: readonly CloudMemorySandbox[], threads: CloudSandboxUsage["threads"]): { rows: SandboxUsageRow[]; first: number } {
  const used = new Map(threads.map((t) => [t.threadId, t]));
  const rows: SandboxUsageRow[] = [...now].sort((a, b) => Number(paused(a)) - Number(paused(b))).map((sb) => ({
    key: sb.id,
    threadId: sb.threadId,
    title: sb.threadTitle || sb.threadCode || (sb.noThread ? "No thread uses it any more" : "A thread you can't open"),
    projectId: sb.projectId,
    seconds: sb.threadId ? used.get(sb.threadId)?.seconds : undefined,
    sandbox: sb,
    running: !paused(sb),
  }));
  const shown = new Set(rows.map((r) => r.threadId));
  for (const t of threads) if (t.threadId && !shown.has(t.threadId)) rows.push({ key: t.threadId, threadId: t.threadId, title: t.threadTitle || t.threadCode || "Untitled thread", projectId: t.projectId, seconds: t.seconds, running: false });
  const others = used.get(undefined);
  if (others) rows.push({ key: "others", title: "Your other threads", seconds: others.seconds, running: false });
  const first = Math.max(FEW, rows.filter((r) => r.running).length);
  return { rows, first: rows.length <= first + 1 ? rows.length : first }; // a row for one more is no shorter than that one
}
