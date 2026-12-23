import * as React from "react";
import type { CloudSandbox, TurnRecord } from "@ton618/core";
import { Pressable, DotGridLoader, TextShimmer, cn } from "@ton618/ui";
import { FundingSheet } from "../billing/funding-sheet";
import { CopyableId } from "../cloud/cloud-state";
import { formatRetention, shortRequestId } from "../cloud/cloud-model";
import { openModelPicker } from "../model-picker/model-picker";
import { useOptionalNavigation } from "../navigation";
import { SandboxNotPushedLine, SandboxWorkLostLine, isPastDate, keptUntil, unsavedWork } from "./sandbox-not-pushed-line";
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
  out_of_credits: "", // the message says until when
  limit_reached: "too many sandboxes running",
  kept_limit_reached: "",
  cloud_full: "",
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
  const nav = useOptionalNavigation();
  const harness = code === "harness_missing";
  const reason = harness ? undefined : (code && FAILED_REASON[code]) || shortReason(message);
  const credits = code === "out_of_credits";
  const fix = credits ? (
    <QuietAction onClick={() => setFundingOpen(true)}>Add credits</QuietAction>
  ) : harness ? (
    // TON-209: the harness CLI isn't in the sandbox and couldn't be installed.
    <QuietAction onClick={() => openModelPicker()}>Switch harness</QuietAction>
  ) : code === "kept_limit_reached" && nav ? (
    <QuietAction onClick={() => nav.push("/devices/cloud")}>Show sandboxes</QuietAction>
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
 * "◐ Sandbox paused · resumes on next message · kept at least until Dec 29, 14:02", or after it ended
 * "○ Sandbox ended after 7 days idle · next message starts a fresh one".
 */
export function SandboxIdleLine({
  sandbox,
  retentionSeconds,
  className,
}: {
  sandbox: CloudSandbox | null;
  /** The ended-by-retention wording uses the configured retention ("7 days"). */
  retentionSeconds?: number;
  className?: string;
}): React.JSX.Element | null {
  if (!sandbox) return null;
  const unsaved = unsavedWork(sandbox);
  if (unsaved === "warn") return <SandboxNotPushedLine sandbox={sandbox} className={className} />;
  if (sandbox.workLost) return <SandboxWorkLostLine savedAt={sandbox.savedAt} className={className} />;
  // The date is a promise, no plan: nobody has to do anything about it.
  const until = isPastDate(sandbox.keepUntil) ? "" : keptUntil(sandbox.keepUntil);
  let mark: "paused" | "ended" | null = null;
  let text = "";
  let hint = "";
  if (sandbox.unavailable && sandbox.display !== "ended" && sandbox.display !== "failed") {
    mark = "paused";
    text = "Sandbox unavailable";
    hint = sandbox.used
      ? `its service doesn't answer, the work in it is kept${until && ` at least until ${until}`}`
      : "next message starts a fresh one";
  } else if (unsaved === "quiet" && sandbox.display === "paused") {
    mark = "paused";
    text = sandbox.error || "Some files aren't saved";
    hint = `it stays in this sandbox at least until ${until}`;
  } else if (sandbox.display === "paused") {
    mark = "paused";
    text = "Sandbox paused";
    hint =
      unsaved === "unproven"
        ? "resumes on next message · it stays until you end it, because maybe not everything in it is saved"
        : `resumes on next message${until && ` · kept at least until ${until}`}`;
  } else if (sandbox.state === "running" && sandbox.pauseError && sandbox.used) {
    mark = "paused";
    text = "Sandbox can't be paused now";
    hint = `it runs on${until && ` and is kept at least until ${until}`}`;
  } else if (sandbox.state === "killed") {
    // Sandboxes are disposable (E2B default: kill at the idle timeout); the next message starts
    // a fresh one from the snapshot and gets the work back through injection.
    mark = "ended";
    const retention = formatRetention(retentionSeconds);
    text =
      sandbox.endReason === "retention"
        ? `Sandbox ended after ${retention || "its retention"} paused`
        : "Sandbox ended";
    hint = "the next message starts a fresh one from the snapshot";
  }
  if (!mark) return null;
  return (
    <div
      data-slot="sandbox-idle-line"
      data-mark={mark}
      className={cn(
        "glass-rise-in flex min-w-0 items-start gap-2 py-[3px] text-[13px] leading-[18px] text-muted-foreground-2",
        className,
      )}
    >
      <span className="flex h-[18px] shrink-0 items-center">
        <IdleMark kind={mark} />
      </span>
      {/* It wraps: the date has to be readable on a phone too. */}
      <span className="min-w-0 break-words">
        <span className="text-muted-foreground-1">{text}</span>
        <span aria-hidden className="mx-2 text-muted-foreground-3">
          ·
        </span>
        <span>{hint}</span>
      </span>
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
