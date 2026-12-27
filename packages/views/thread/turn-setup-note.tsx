import * as React from "react";
import type { ChatBlock, Thread } from "@ton618/core";
import { SetupEnvironmentLine, SetupErrorLine } from "./setup-environment-block";
import type { SetupEnvironmentView } from "./setup-environment-model";
import { ThreadCodeLine } from "./thread-code-line";

/** Why the agent has no current `ton` CLI on this computer (TON-370), or null. */
export function runtimeCliReason(blocks: readonly ChatBlock[]): string | null {
  for (const block of blocks) {
    if (block.kind !== "tool_call" || block.toolName !== "ton618_runtime_cli") continue;
    const input = (block.input ?? {}) as { reason?: unknown; ownCli?: unknown };
    const reason = typeof input.reason === "string" ? input.reason.trim() : "";
    // Two sentences, so the line shows them whole on a phone too (SetupErrorLine).
    if (reason) return `${reason}. ${input.ownCli === true ? "The agent uses the one installed there, if any" : "The agent can't use it for now"}`;
  }
  return null;
}

/**
 * What went wrong while setting up a turn that ran anyway: its project's checkout (a captain in its
 * home, TON-140), its missing code (TON-545) or the agent's `ton` CLI. One line each, above the work and never folded into it.
 */
export function turnSetupNote(
  view: SetupEnvironmentView | null | undefined,
  thread: Pick<Thread, "id" | "projectId" | "targetId" | "title"> | undefined,
  blocks: readonly ChatBlock[],
): React.ReactNode {
  const checkout = view?.phase === "error" && view.continued ? <SetupEnvironmentLine view={view} thread={thread} /> : null;
  const reason = runtimeCliReason(blocks);
  const code = view?.phase === "ready" && (view.earlierFiles || (view.code && thread));
  if (!checkout && !reason && !code) return null;
  return (
    <>
      {checkout}
      {code && <ThreadCodeLine view={view} threadId={thread?.id} />}
      {reason && <SetupErrorLine title="Couldn't set up the ton CLI" reason={reason} />}
    </>
  );
}
