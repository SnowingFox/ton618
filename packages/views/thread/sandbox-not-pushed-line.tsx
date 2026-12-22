import * as React from "react";
import type { CloudSandbox } from "@ton618/core";
import { SetupErrorLine } from "./setup-environment-block";

/** ton618 refused to push the thread's branch, so this live sandbox has the only copy of the work. */
export function isSandboxNotPushed(sandbox: Pick<CloudSandbox, "state" | "stateReason"> | null | undefined): boolean {
  return sandbox?.stateReason === "not_pushed" && ["running", "pausing", "paused", "resuming"].includes(sandbox.state);
}

/** Says which files stopped the push, and until when the sandbox is kept (TON-377). */
export function SandboxNotPushedLine({
  sandbox,
  className,
}: {
  sandbox: Pick<CloudSandbox, "state" | "error" | "expiresAt">;
  className?: string;
}): React.JSX.Element {
  const why = (sandbox.error ?? "").replace(/^not pushed: /i, "");
  const until = sandbox.state === "paused" ? keptUntil(sandbox.expiresAt) : "";
  return (
    <div data-slot="sandbox-not-pushed" className={className}>
      <SetupErrorLine title="Work in the sandbox isn't pushed" />
      <p className="pl-3 text-[13px] leading-[18px] break-words text-muted-foreground-2">
        {why && `${why.charAt(0).toUpperCase()}${why.slice(1)}. `}
        {until
          ? `The sandbox is paused and keeps the work until ${until}. The next message in Cloud wakes it.`
          : "Take the file out of the commits, or push the branch yourself if the file may be public."}
      </p>
    </div>
  );
}

/** "Dec 29, 14:02" in the reader's time zone. */
function keptUntil(iso: string | undefined): string {
  const at = new Date(iso ?? "");
  if (Number.isNaN(at.getTime())) return "";
  const day = at.toLocaleDateString("en-US", { month: "short", day: "numeric" });
  return `${day}, ${at.toLocaleTimeString("en-US", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })}`;
}
