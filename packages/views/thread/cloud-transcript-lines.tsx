import * as React from "react";
import { keptInPulls, type CloudSandbox, type TurnRecord } from "@ton618/core";
import { DotGridLoader, Notice, TextShimmer, cn } from "@ton618/ui";
import { formatRetention } from "../cloud/cloud-model";
import { sentence } from "./cloud-problem";
import { SandboxNotPushedLine, SandboxWaitsLine, SandboxWorkLostLine, endsSoon, isPastDate, keptUntil, unsavedWork } from "./sandbox-not-pushed-line";

/**
 * Where a turn's sandbox is (TON-204): starting, soon to be deleted, or ended. A turn that Cloud
 * stopped or never started has its own line (cloud-turn-notice.tsx).
 */

const STAGE_COPY: Record<string, string> = {
  requesting: "Requesting sandbox",
  starting: "Starting sandbox",
  resuming: "Resuming sandbox",
  connecting: "Connecting to sandbox",
  unavailable: "Sandbox unavailable, starting a fresh one",
};

/** While the turn waits for its sandbox (sandbox_status until ready). */
export function SandboxStatusLine({
  status,
}: {
  status: NonNullable<TurnRecord["sandboxStatus"]>;
}): React.JSX.Element | null {
  if (status.stage === "failed" || status.stage === "ready") return null;
  const copy = STAGE_COPY[status.stage] ?? "Starting sandbox";
  const detail =
    status.message?.trim() ||
    (status.stage === "starting" && status.startedFrom === "snapshot"
      ? "from project snapshot"
      : status.stage === "starting" && status.startedFrom === "template"
        ? "setting up from scratch"
        : undefined);
  return (
    <div
      data-slot="sandbox-status-line"
      data-stage={status.stage}
      aria-live="polite"
      className="glass-rise-in flex min-h-6 min-w-0 items-center gap-2 text-[13px] leading-[18px] text-muted-foreground-1"
    >
      <DotGridLoader size={11} label={copy} className="shrink-0 text-muted-foreground-1" />
      <TextShimmer tone="secondary" className="shrink-0 font-medium">
        {copy}
      </TextShimmer>
      {detail && <span className="min-w-0 truncate text-muted-foreground-2">{detail}</span>}
    </div>
  );
}

/** The quiet line under the last turn once the thread's sandbox is idle. */
export function SandboxIdleLine({
  sandbox,
  retentionSeconds,
  startFailed = false,
  className,
}: {
  sandbox: CloudSandbox | null;
  /** The ended-by-retention wording uses the configured retention ("7 days"). */
  retentionSeconds?: number;
  /** The last turn never started: its line speaks about the sandbox. Only a warning about work still shows. */
  startFailed?: boolean;
  className?: string;
}): React.JSX.Element | null {
  if (!sandbox) return null;
  const unsaved = unsavedWork(sandbox);
  if (unsaved === "warn") return <SandboxNotPushedLine sandbox={sandbox} className={className} />;
  if (unsaved === "waits") return <SandboxWaitsLine sandbox={sandbox} className={className} />;
  if (sandbox.workLost) return <SandboxWorkLostLine savedAt={sandbox.savedAt} className={className} />;
  const line = startFailed ? null : idleLine(sandbox, unsaved, retentionSeconds);
  return line ? (
    <Notice data-slot="sandbox-idle-line" tone="neutral" hint={line.hint} className={cn("glass-rise-in py-[3px] text-muted-foreground-1", className)}>
      {line.text}
    </Notice>
  ) : null;
}

/** A sandbox that sleeps with everything saved has no line: the chip under the composer shows it, with its date (TON-535). */
function idleLine(sandbox: CloudSandbox, unsaved: ReturnType<typeof unsavedWork>, retentionSeconds?: number): { text: string; hint?: string } | null {
  const past = isPastDate(sandbox.keepUntil);
  const until = past ? "" : keptUntil(sandbox.keepUntil);
  const kept = until && `at least until ${until}`;
  if (sandbox.unavailable && sandbox.display !== "ended" && sandbox.display !== "failed") {
    return sandbox.used
      ? { text: "The sandbox's service doesn't answer", hint: `The work in it is kept${kept && ` ${kept}`}.` }
      : { text: "The sandbox isn't available", hint: "Your next message starts a fresh one." };
  }
  if (sandbox.display === "paused") {
    if (unsaved === "quiet") return { text: `${sentence(sandbox.error || "Some files aren't saved")} It stays in this sandbox${kept && ` ${kept}`}.` };
    if (unsaved === "unproven") return { text: "Maybe not everything in this sandbox is saved. It stays until you end it." };
  }
  // Also while it is awake: opening the thread wakes it, but only using it moves the date.
  const soon = past ? "This sandbox can be deleted soon." : `This sandbox can be deleted from ${until}.`;
  if (sandbox.state === "running" && sandbox.pauseError && sandbox.used) {
    const text = "The sandbox can't be paused now, so it runs on";
    return !unsaved && endsSoon(sandbox.keepUntil) ? { text: `${text}. ${soon} A message keeps it longer.` } : { text, hint: kept ? `It is kept ${kept}.` : undefined };
  }
  if (!unsaved && sandbox.used && !sandbox.busy && sandbox.display !== "ended" && sandbox.display !== "failed" && endsSoon(sandbox.keepUntil)) {
    return { text: `${soon} A message keeps it longer.` };
  }
  if (sandbox.state === "killed") {
    const pulls = keptInPulls(sandbox.savedPulls);
    const copied = sandbox.copyUntil && !isPastDate(sandbox.copyUntil) ? keptUntil(sandbox.copyUntil) : "";
    return {
      text: "The sandbox ended",
      hint: [
        sandbox.endReason === "retention" && `It was paused for ${formatRetention(retentionSeconds) || "as long as sandboxes are kept"}.`,
        pulls && `Its commits are ${pulls}.`,
        copied && `A copy of its files is kept until ${copied}.`,
        "Your next message starts a fresh one.",
      ].filter(Boolean).join(" "),
    };
  }
  return null;
}
