import * as React from "react";
import type { CloudSandbox } from "@ton618/core";
import { cn } from "@ton618/ui";
import { cloudEndReasonLabel } from "./cloud-model";

/** One restrained line for a failed start or an unreachable service. */
export function CloudProblemLine({ sandbox: sb }: { sandbox: CloudSandbox }): React.JSX.Element {
  const unavailable = Boolean(sb.unavailable) && sb.display !== "failed";
  // Files that are never saved, or a save without a proof: worth a line, but nothing went wrong.
  const quiet = !unavailable && (sb.stateReason === "left_out" || sb.stateReason === "unproven");
  const text = unavailable
    ? `${sb.serviceName ? `${sb.serviceName} is unreachable` : "Its service is unreachable"}${sb.serviceProblem ? `: ${sb.serviceProblem}` : ""}. ${sb.used ? "The work in it is kept, and the thread waits for it." : "The next message starts a fresh sandbox."}`
    : sb.error || cloudEndReasonLabel(sb.endReason) || "Couldn't start";
  return (
    <div data-slot="cloud-problem" className="flex items-start gap-2 text-caption leading-[18px]">
      <span
        aria-hidden
        className={cn("mt-[6px] size-1.5 shrink-0 rounded-full", quiet ? "bg-muted-foreground-3" : unavailable ? "bg-warning-fg/60" : "bg-destructive/60")}
      />
      <span className="min-w-0 text-muted-foreground-1">{text}</span>
    </div>
  );
}
