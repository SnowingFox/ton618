import * as React from "react";
import type { CloudSandbox } from "@ton618/core";
import { Notice } from "@ton618/ui";
import { SandboxWorkLine } from "../thread/sandbox-work-line";
import { cloudEndReasonLabel } from "./cloud-model";

/** One restrained line for a failed start or an unreachable service. */
export function CloudProblemLine({ sandbox: sb }: { sandbox: CloudSandbox }): React.JSX.Element {
  if (!sb.unavailable && (sb.stateReason === "waits_for_person" || sb.stateReason === "not_pushed")) return <SandboxWorkLine sandbox={sb} />;
  const unavailable = Boolean(sb.unavailable) && sb.display !== "failed";
  // Files that are never saved, or a save without a proof: worth a line, but nothing went wrong.
  const quiet = !unavailable && (sb.stateReason === "left_out" || sb.stateReason === "unproven");
  const text = unavailable
    ? `${sb.serviceName ? `${sb.serviceName} is unreachable` : "Its service is unreachable"}${sb.serviceProblem ? `: ${sb.serviceProblem}` : ""}. ${sb.used ? "The work in it is kept, and the thread waits for it." : "The next message starts a fresh sandbox."}`
    : sb.error || cloudEndReasonLabel(sb.endReason) || "Couldn't start";
  return (
    <Notice data-slot="cloud-problem" tone={quiet || unavailable ? "neutral" : "error"}>
      {/[.!?…]$/.test(text) ? text : `${text}.`}
    </Notice>
  );
}
