import * as React from "react";
import type { CloudEndSeen, CloudSandbox } from "@ton618/core";
import { cn } from "@ton618/ui";

type Seen = Pick<CloudSandbox, "providerRef" | "useCount" | "state" | "stateReason" | "used" | "busy">;

/** A running sandbox saves its work before it ends, unless a save has failed before. */
function savesFirst(sb: Pick<CloudSandbox, "state" | "stateReason">): boolean {
  return sb.state === "running" && sb.stateReason !== "not_pushed";
}

/** What a person decides about when they end this sandbox: the disk and use they see, and what they are told about its work. */
export function endSeen(sb: Seen): CloudEndSeen {
  return { ref: sb.providerRef ?? "", use: sb.useCount ?? 0, noSave: !savesFirst(sb) };
}

/** What happens to the work when a person ends this sandbox. */
export function endSandboxWarning(sb: Seen): string {
  const fresh = "The next message starts a fresh sandbox.";
  if (!sb.used) return `Nothing ran in it yet. ${fresh}`;
  if (!savesFirst(sb)) return `It is deleted with all work in it that isn't pushed. ${fresh}`;
  return `${sb.busy ? "The running turn stops. " : ""}The thread's branch is pushed first; anything else in the sandbox is deleted. If the push fails, the sandbox is paused instead.`;
}

export function EndSandboxWarning({
  sandbox,
  className,
}: {
  sandbox: CloudSandbox | null | undefined;
  className?: string;
}): React.JSX.Element | null {
  return sandbox ? <span className={cn("text-muted-foreground-2", className)}>{endSandboxWarning(sandbox)}</span> : null;
}
