import * as React from "react";
import type { CloudSandbox } from "@ton618/core";
import { cn } from "@ton618/ui";

/** What happens to the work when a person ends this sandbox. */
export function endSandboxWarning(sb: Pick<CloudSandbox, "state" | "stateReason" | "used" | "busy">): string {
  const fresh = "The next message starts a fresh sandbox.";
  if (!sb.used) return `Nothing ran in it yet. ${fresh}`;
  if (sb.state !== "running" || sb.stateReason === "not_pushed") {
    return `It is deleted with all work in it that isn't pushed. ${fresh}`;
  }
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
