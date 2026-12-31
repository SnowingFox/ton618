import * as React from "react";
import type { CloudSandbox } from "@ton618/core";
import { Notice } from "@ton618/ui";
import { SandboxWorkLine } from "../thread/sandbox-work-line";
import { endedWorkLine } from "../thread/sandbox-work-line-model";
import { cloudEndReasonLabel } from "./cloud-model";

const ABOUT_WORK = new Set(["not_pushed", "waits_for_person", "left_out"]);

/** What everybody but the sandbox's person reads: the server gives them no names and no reason. */
const WITHOUT_NAMES: Record<string, string> = { left_out: "Some files are only here", unproven: "Maybe not everything is saved" };

/** One restrained line for a failed start or an unreachable service. */
export function CloudProblemLine({ sandbox: sb }: { sandbox: CloudSandbox }): React.JSX.Element | null {
  if (sb.display === "ended" && ABOUT_WORK.has(sb.stateReason ?? "")) {
    const line = endedWorkLine(sb);
    return line && <Notice data-slot="cloud-problem" tone="neutral" hint={line.hint || undefined}>{line.text}</Notice>;
  }
  if (!sb.unavailable && (sb.stateReason === "waits_for_person" || sb.stateReason === "not_pushed")) return <SandboxWorkLine sandbox={sb} />;
  const unavailable = Boolean(sb.unavailable) && sb.display !== "failed";
  // Files that are never saved, or a save without a proof: worth a line, but nothing went wrong.
  const quiet = !unavailable && (sb.stateReason === "left_out" || sb.stateReason === "unproven");
  const text = unavailable
    ? `${sb.serviceName ? `${sb.serviceName} is unreachable` : "Its service is unreachable"}${sb.serviceProblem ? `: ${sb.serviceProblem}` : ""}. ${sb.used ? "The work in it is kept, and the thread waits for it." : "The next message starts a fresh sandbox."}`
    : sb.error || WITHOUT_NAMES[sb.stateReason ?? ""] || cloudEndReasonLabel(sb.endReason) || "Couldn't start";
  return (
    <Notice data-slot="cloud-problem" tone={quiet || unavailable ? "neutral" : "error"}>
      {/[.!?…]$/.test(text) ? text : `${text}.`}
    </Notice>
  );
}
