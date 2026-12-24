import * as React from "react";
import { isSharedSandbox, otherThreadsWork, type CloudEndSeen, type CloudSandbox, type CloudSandboxThreads } from "@ton618/core";
import { cn } from "@ton618/ui";

type Seen = Pick<CloudSandbox, "id" | "useCount" | "failure" | "savesFirst" | "used" | "busy" | "state"> & CloudSandboxThreads;

/** What a person decides about when they end this sandbox: the disk and use they see, and what they are told about its work. */
export function endSeen(sb: Seen): CloudEndSeen {
  return { id: sb.id, use: sb.useCount ?? 0, failure: sb.failure ?? 0, noSave: !sb.savesFirst };
}

/** What happens to the work when a person ends this sandbox. */
export function endSandboxWarning(sb: Seen): string {
  const fresh = "The next message starts a fresh sandbox.";
  if (!sb.used) return `Nothing ran in it yet. ${fresh}`;
  const all = sb.busy && isSharedSandbox(sb) ? "Every turn that runs in it stops. " : "";
  if (!sb.savesFirst) return `${all}It is deleted with all work in it that isn't pushed. ${fresh}`;
  if (sb.state !== "running") return "Its work is saved first, and it may have to wake up for that. If something can't be saved, it stays paused, and you can decide again.";
  return `${all || (sb.busy ? "The running turn stops. " : "")}Its work is saved first. If something can't be saved, the sandbox is paused instead, and you can decide again.`;
}

export function EndSandboxWarning({
  sandbox,
  from,
  className,
}: {
  sandbox: Seen | null | undefined;
  /** The thread the person looks from, when the sandbox may belong to another one. */
  from?: string;
  className?: string;
}): React.JSX.Element | null {
  if (!sandbox) return null;
  return <span className={cn("text-muted-foreground-2", className)}>{[otherThreadsWork(sandbox, from), endSandboxWarning(sandbox)].filter(Boolean).join(" ")}</span>;
}
