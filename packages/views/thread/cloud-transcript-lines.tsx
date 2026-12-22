import * as React from "react";
import type { CloudSandbox, TurnRecord } from "@ton618/core";
import { Pressable, DotGridLoader, TextShimmer, cn } from "@ton618/ui";
import { FundingSheet } from "../billing/funding-sheet";
import { CopyableId } from "../cloud/cloud-state";
import { formatKeptUntil } from "../cloud/cloud-files-model";
import { formatRetention, shortRequestId } from "../cloud/cloud-model";
import { openModelPicker } from "../model-picker/model-picker";
import { SetupErrorLine } from "./setup-environment-block";

/**
 * Cloud lines in the transcript (TON-204, design §8.4), all in the setup-line style (TON-88):
 * no card, 13px, muted. They say where the turn's sandbox is: starting, paused after the turn,
 * ended, or a failed start with its request id.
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

const FAILED_REASON: Record<string, string> = {
  sandbox_start_failed: "",
  out_of_credits: "out of credits",
  limit_reached: "too many sandboxes running",
  cloud_unavailable: "Cloud is unavailable",
  harness_missing: "",
};

/** The cloud failure codes this line owns (else the turn's generic error renders). */
export function isCloudStartFailure(code: string | undefined): boolean {
  return Boolean(code && code in FAILED_REASON);
}

/**
 * A turn whose sandbox never started: "• Couldn't start a cloud sandbox  <reason> · Request ID
 * req_… · Add credits". The id is what the owner quotes when debugging; at most one fix.
 */
export function CloudStartFailedLine({
  code,
  message,
  requestId,
  onRetry,
}: {
  code?: string;
  message?: string;
  requestId?: string;
  onRetry?: () => void;
}): React.JSX.Element {
  const [fundingOpen, setFundingOpen] = React.useState(false);
  const harness = code === "harness_missing";
  const reason = harness ? undefined : (code && FAILED_REASON[code]) || shortReason(message);
  const credits = code === "out_of_credits";
  const fix = credits ? (
    <QuietAction onClick={() => setFundingOpen(true)}>Add credits</QuietAction>
  ) : harness ? (
    // TON-209: the harness CLI isn't in the sandbox and couldn't be installed.
    <QuietAction onClick={() => openModelPicker()}>Switch harness</QuietAction>
  ) : onRetry ? (
    <QuietAction onClick={onRetry}>Retry</QuietAction>
  ) : null;
  return (
    <div data-slot="cloud-start-failed" data-code={code} className="flex min-w-0 flex-col">
      <SetupErrorLine
        title={harness ? message?.trim() || "The harness isn't available in this cloud sandbox" : "Couldn't start a cloud sandbox"}
        reason={reason}
        fullMessage={message}
        action={
          requestId || fix ? (
            <span className="inline-flex shrink-0 flex-wrap items-center gap-1.5">
              {requestId && (
                <span className="inline-flex shrink-0 items-center gap-1 text-muted-foreground-2">
                  <span className="shrink-0">Request ID</span>
                  <CopyableId value={requestId} display={shortRequestId(requestId)} label="Request ID" iconAlways className="shrink-0 text-[12px]" />
                </span>
              )}
              {requestId && fix && (
                <span aria-hidden="true" className="shrink-0 text-muted-foreground-3">
                  ·
                </span>
              )}
              {fix}
            </span>
          ) : undefined
        }
      />
      {credits && <FundingSheet open={fundingOpen} onOpenChange={setFundingOpen} needs={["machine"]} />}
    </div>
  );
}

function shortReason(message: string | undefined): string | undefined {
  const m = message?.trim();
  if (!m) return undefined;
  return m.length > 90 ? `${m.slice(0, 88)}…` : m;
}

function QuietAction({ onClick, children }: { onClick: () => void; children: React.ReactNode }): React.JSX.Element {
  return (
    <Pressable
      type="button"
      onClick={onClick}
      className="shrink-0 cursor-pointer rounded-sm text-muted-foreground-1 underline decoration-muted-foreground-3/60 underline-offset-[3px] outline-none transition-colors hover:text-foreground hover:decoration-current focus-visible:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
    >
      {children}
    </Pressable>
  );
}

/**
 * The quiet line under the last turn once the thread's sandbox is idle:
 * "◐ Sandbox paused · kept until Dec 29, 14:02 · resumes on next message", or after it ended
 * "○ Sandbox ended · the next message starts a fresh one with your saved files".
 *
 * Files that could not be saved, or not be restored, are an error line instead (TON-362): what
 * happened, why, and how to get them back.
 */
export function SandboxIdleLine({
  sandbox,
  retentionSeconds,
  className,
  action,
}: {
  sandbox: Pick<
    CloudSandbox,
    | "display"
    | "state"
    | "endReason"
    | "unavailable"
    | "unsaved"
    | "saveState"
    | "saveError"
    | "keptUntil"
    | "expiresAt"
    | "filesState"
    | "filesError"
  > | null;
  /** The ended-by-retention wording uses the configured retention ("7 days"). */
  retentionSeconds?: number;
  className?: string;
  /** Wake (files not saved) or Try again (files not restored). */
  action?: { onRun: () => void; pending?: boolean };
}): React.JSX.Element | null {
  if (!sandbox) return null;
  const until = sandbox.display === "paused" ? formatKeptUntil(sandbox.expiresAt) : "";
  const run = action && (
    <QuietAction onClick={action.onRun}>
      {action.pending ? "Waking…" : sandbox.filesState === "failed" ? "Try again" : "Wake it to get them"}
    </QuietAction>
  );
  // Opening the thread wakes a paused sandbox: the notice stays until its files are saved.
  const awake = sandbox.display === "running" && sandbox.saveState === "failed";
  if (awake || (sandbox.unsaved && sandbox.display !== "failed")) {
    const kept = awake || sandbox.display === "paused";
    const keptUntil = formatKeptUntil(sandbox.keptUntil) || until;
    return (
      <div data-slot="sandbox-not-saved" data-kept={kept ? "true" : "false"} className={className}>
        <SetupErrorLine
          title={
            kept
              ? "Files in the sandbox aren't saved"
              : sandbox.saveState === "failed"
                ? "Files in the ended sandbox were not saved"
                : "The sandbox ended before its last changes were saved"
          }
          reason={shortReason(sandbox.saveError)}
          fullMessage={sandbox.saveError}
          action={kept && !awake ? run : undefined}
        />
        {kept && keptUntil && (
          <p className="pl-3 text-[13px] leading-[18px] text-muted-foreground-2">
            {awake
              ? `They are in the running sandbox, which keeps them until ${keptUntil}. Copy them out in its shell, or ask for them in a message.`
              : `The sandbox is paused and keeps them until ${keptUntil}. The next message, or opening its shell, brings them back.`}
          </p>
        )}
      </div>
    );
  }
  if (sandbox.display === "running" && sandbox.filesState === "failed") {
    return (
      <div data-slot="sandbox-not-restored" className={className}>
        <SetupErrorLine
          title="Couldn't restore files in the sandbox"
          reason={/^couldn't restore files$/i.test(sandbox.filesError ?? "") ? undefined : shortReason(sandbox.filesError)}
          fullMessage={sandbox.filesError}
          action={run}
        />
      </div>
    );
  }
  let mark: "paused" | "ended" | null = null;
  let text = "";
  let hint = "";
  if (sandbox.unavailable && sandbox.display !== "ended" && sandbox.display !== "failed") {
    mark = "paused";
    text = "Sandbox unavailable";
    hint = "next message starts a fresh one";
  } else if (sandbox.display === "paused") {
    mark = "paused";
    text = "Sandbox paused";
    hint = until ? `kept until ${until} · resumes on next message` : "resumes on next message";
  } else if (sandbox.state === "killed") {
    // Sandboxes are disposable; the next message starts a fresh one and gets the work back through
    // injection.
    mark = "ended";
    const retention = formatRetention(retentionSeconds);
    text =
      sandbox.endReason === "retention"
        ? `Sandbox ended after ${retention || "its retention"} paused`
        : "Sandbox ended";
    hint = "the next message starts a fresh one with your saved files";
  }
  if (!mark) return null;
  return (
    <div
      data-slot="sandbox-idle-line"
      data-mark={mark}
      className={cn(
        "glass-rise-in flex min-h-6 min-w-0 items-center gap-2 text-[13px] leading-[18px] text-muted-foreground-2",
        className,
      )}
    >
      <IdleMark kind={mark} />
      <span className="shrink-0 text-muted-foreground-1">{text}</span>
      <span aria-hidden className="text-muted-foreground-3">
        ·
      </span>
      <span className="min-w-0 truncate">{hint}</span>
    </div>
  );
}

/** ◐ half-filled for paused, ○ hollow for ended: muted, 8px. */
function IdleMark({ kind }: { kind: "paused" | "ended" }): React.JSX.Element {
  return (
    <svg aria-hidden viewBox="0 0 8 8" className="size-2 shrink-0 text-muted-foreground-2">
      <circle cx="4" cy="4" r="3.25" fill="none" stroke="currentColor" strokeWidth="1" />
      {kind === "paused" && <path d="M4 0.75 A3.25 3.25 0 0 1 4 7.25 Z" fill="currentColor" />}
    </svg>
  );
}
