import * as React from "react";
import {
  useConnectGitHubIntegration,
  useGitHubIntegration,
  usePlatform,
  useProjectCloudSnapshots,
  useRetryCheckout,
  useUpdateThread,
  type Thread,
} from "@ton618/core";
import { Pressable, CollapsibleStep, NumberRoll, ShellToolView, cn, formatDuration, toast } from "@ton618/ui";
import { useOptionalNavigation } from "../navigation";
import { CopyableId } from "../cloud/cloud-state";
import { runtimeSwitchError, shortRequestId } from "../cloud/cloud-model";
import {
  formatSettledSetupDuration,
  liveRunningSteps,
  setupStepPhrase,
  splitSetupError,
  type SetupEnvironmentStep,
  type SetupEnvironmentView,
} from "./setup-environment-model";
import { AddMachineFix } from "./add-machine-fix";
import { useThreadReadOnly } from "./thread-read-only";
import { openModelPicker } from "../model-picker/model-picker";

type SetupThread = Pick<Thread, "id" | "projectId" | "targetId" | "title">;

export interface SetupEnvironmentLineProps {
  view: SetupEnvironmentView;
  /** Thread for the real inline fix action (optional in tests). */
  thread?: SetupThread;
  /** Start with the steps listed (tests, screenshots). */
  defaultOpen?: boolean;
  /** Presentational override for the inline fix action (tests). */
  onFix?: () => void;
  fixPending?: boolean;
  className?: string;
}

/**
 * The thread's environment setup as one more line of the turn, in the same style as
 * "Working for 16s", "Ran 1 command" and "Thinking" (TON-88). It has no card, border or icon.
 *
 * - Running: `Starting environment · Cloning acme/web 46%`. "Starting environment" shimmers
 *   like "Working", and the current step and its percentage each appear once. Opening it (the
 *   chevron appears on hover and focus, like every step line) lists the steps as transcript
 *   rows under a hairline. Command steps are our command rows.
 * - Ready: `Set up environment 3.4s`, a settled row that folds into the turn's "Worked for"
 *   activity and opens to what ran.
 * - Error: `Couldn't clone acme/web  permission denied · Connect GitHub`. One line in the
 *   error tone with one inline fix.
 */
export function SetupEnvironmentLine(props: SetupEnvironmentLineProps): React.JSX.Element {
  switch (props.view.phase) {
    case "running":
      return <SetupRunningLine {...props} />;
    case "error":
      return <SetupErrorLineForView {...props} />;
    case "ready":
      return <SetupReadyRow {...props} />;
  }
}

function useLiveSetupElapsed(startedAt: string | undefined, active: boolean): string | undefined {
  const startMs = startedAt ? Date.parse(startedAt) : NaN;
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    if (!active || !Number.isFinite(startMs)) return;
    setNow(Date.now());
    const id = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [active, startMs]);
  if (!active || !Number.isFinite(startMs)) return undefined;
  const ms = Math.max(0, now - startMs);
  return ms >= 1000 ? formatDuration(ms) : undefined;
}

function SetupRunningLine({
  view,
  defaultOpen = false,
  className,
}: SetupEnvironmentLineProps): React.JSX.Element {
  const [open, setOpen] = React.useState(defaultOpen);
  const elapsed = useLiveSetupElapsed(view.startedAt, true);
  const displaySteps = React.useMemo(() => liveRunningSteps(view), [view]);
  const announcement = view.activeLabel ? `${view.title}: ${view.activeLabel}` : view.title;

  return (
    <div
      data-slot="setup-environment"
      data-phase="running"
      data-raw-phase={view.rawPhase}
      className={cn("flex min-w-0 flex-col", className)}
    >
      {/* Step changes are announced; the rolling percentage is not. */}
      <span role="status" aria-live="polite" className="sr-only">
        {announcement}
      </span>
      <CollapsibleStep
        action={view.title}
        details={
          open ? (
            elapsed ? (
              <span
                data-slot="setup-environment-elapsed"
                className="shrink-0 text-muted-foreground-3 tabular-nums"
              >
                {elapsed}
              </span>
            ) : undefined
          ) : (
            <RunningDetails view={view} elapsed={elapsed} />
          )
        }
        loading
        tone="secondary"
        open={open}
        onOpenChange={setOpen}
      >
        <SetupStepRows steps={displaySteps} />
      </CollapsibleStep>
      <SnapshotBuildLine view={view} />
    </div>
  );
}

/**
 * One quiet line when this start queued a snapshot build (TON-209): "Building a snapshot for main
 * in the background · View", linking to the project's Cloud snapshots row.
 */
function SnapshotBuildLine({ view }: { view: SetupEnvironmentView }): React.JSX.Element | null {
  return view.snapshotBuild ? <SnapshotBuildStatus build={view.snapshotBuild} /> : null;
}

function SnapshotBuildStatus({
  build,
}: {
  build: NonNullable<SetupEnvironmentView["snapshotBuild"]>;
}): React.JSX.Element {
  const nav = useOptionalNavigation();
  // The build's state now (shared per-project cache, live via cloud_snapshot.updated).
  const snapshots = useProjectCloudSnapshots(build.projectId, { enabled: Boolean(build.projectId), staleTime: 30_000 });
  const snap = snapshots.data?.snapshots.find((x) => x.id === build.id);
  const href = build.projectId
    ? `/projects/${encodeURIComponent(build.projectId)}?tab=environment&snapshot=${encodeURIComponent(build.id)}`
    : undefined;
  const branch = <span className="font-mono text-[12px]">{build.branch}</span>;
  const text =
    snap?.status === "ready" ? (
      <>Snapshot for {branch} saved · the next sandbox starts from it</>
    ) : snap?.status === "failed" ? (
      <>Snapshot build for {branch} failed</>
    ) : (
      <>Building a snapshot for {branch} in the background</>
    );
  return (
    <div
      data-slot="setup-snapshot-build"
      data-status={snap?.status ?? "building"}
      className="flex min-h-6 min-w-0 items-center gap-1.5 text-[13px] leading-[18px] text-muted-foreground-3"
    >
      <span className="min-w-0 truncate">{text}</span>
      {href && nav && (
        <>
          <span aria-hidden="true">·</span>
          <SetupFixAction label="View" onClick={() => nav.push(href)} />
        </>
      )}
    </div>
  );
}

function RunningDetails({
  view,
  elapsed,
}: {
  view: SetupEnvironmentView;
  elapsed?: string;
}): React.JSX.Element | null {
  if (!view.activeLabel && !elapsed) return null;
  return (
    <span data-slot="setup-environment-current" aria-hidden="true" className="inline-flex min-w-0 items-center gap-1.5">
      {view.activeLabel && (
        <>
          <span className="text-muted-foreground-3">·</span>
          <span className="min-w-0 truncate">{view.activeLabel}</span>
        </>
      )}
      {view.percent !== undefined && (
        <span className="inline-flex shrink-0 items-center gap-1.5">
          <span
            data-slot="setup-progress-bar"
            className="inline-block h-1 w-14 overflow-hidden rounded-full bg-border-1"
          >
            <span
              className="block h-full rounded-full bg-muted-foreground-2 transition-[width] duration-200"
              style={{ width: `${view.percent}%` }}
            />
          </span>
          <span className="inline-block min-w-[4ch] shrink-0 text-muted-foreground-3 tabular-nums">
            <NumberRoll value={view.percent} suffix="%" className="font-sans" />
          </span>
        </span>
      )}
      {elapsed && (
        <span
          data-slot="setup-environment-elapsed"
          className="shrink-0 text-muted-foreground-3 tabular-nums"
        >
          {elapsed}
        </span>
      )}
    </span>
  );
}

function SetupReadyRow({
  view,
  defaultOpen = false,
  className,
}: SetupEnvironmentLineProps): React.JSX.Element {
  const duration = formatSettledSetupDuration(view.elapsedMs);
  return (
    <div
      data-slot="setup-environment"
      data-phase="ready"
      title={view.path}
      className={cn("flex min-w-0 flex-col", className)}
    >
      <CollapsibleStep
        action={view.title}
        details={
          view.sandboxNote || duration || view.noCodeReason ? (
            <span className="inline-flex min-w-0 items-baseline gap-1.5">
              {view.noCodeReason ? (
                <>
                  <span className="text-muted-foreground-3">·</span>
                  <span data-slot="setup-no-code" className="min-w-0 truncate" title={view.noCodeReason}>
                    no code: {view.noCodeReason}
                  </span>
                </>
              ) : (
                view.sandboxNote && (
                  <>
                    <span className="text-muted-foreground-3">·</span>
                    <span data-slot="setup-sandbox-note" className="min-w-0 truncate">
                      {view.sandboxNote}
                    </span>
                  </>
                )
              )}
              {duration && <span className="shrink-0 text-muted-foreground-3 tabular-nums">{duration}</span>}
            </span>
          ) : undefined
        }
        tone="tertiary"
        defaultOpen={defaultOpen}
        collapsible={
          view.steps.length > 0 && !(view.steps.length === 1 && view.steps[0]?.id === "cloud_changes_applied")
        }
      >
        <SetupStepRows steps={view.steps} />
      </CollapsibleStep>
      <SnapshotBuildLine view={view} />
    </div>
  );
}

function SetupErrorLineForView({
  view,
  thread,
  onFix,
  fixPending,
  className,
}: SetupEnvironmentLineProps): React.JSX.Element {
  // A failing step that ran a command keeps its command row (output + `exit N`) below the line.
  const failedCommand = view.steps.find((s) => s.status === "error" && s.command);
  const readOnly = useThreadReadOnly();
  // The harness CLI couldn't run in the sandbox (TON-209): the fix is another harness (except
  // on a side thread, whose harness is locked to its parent — fall back to Retry there).
  const harnessFailed = !view.isSideThread && view.steps.some((s) => s.id === "harness_config" && s.status === "error");
  const action = harnessFailed && !readOnly ? (
    <SetupFixAction label="Switch harness" onClick={() => openModelPicker()} />
  ) : view.fix && !readOnly ? (
    onFix ? (
      <SetupFixAction label={view.fix.label} onClick={onFix} pending={fixPending} />
    ) : thread && view.fix.kind === "add_machine" ? (
      <AddMachineFix thread={thread} label={view.fix.label} />
    ) : thread ? (
      <SetupFixButton thread={thread} fix={view.fix} />
    ) : null
  ) : null;

  return (
    <div
      data-slot="setup-environment"
      data-phase="error"
      className={cn("flex min-w-0 flex-col", className)}
    >
      <SetupErrorLine
        title={view.title}
        reason={view.errorReason}
        fullMessage={view.error}
        action={
          view.requestId ? (
            <span className="inline-flex shrink-0 flex-wrap items-center gap-1.5">
              <span className="inline-flex shrink-0 items-center gap-1 text-muted-foreground-2">
                <span className="shrink-0">Request ID</span>
                <CopyableId value={view.requestId} display={shortRequestId(view.requestId)} label="Request ID" iconAlways className="shrink-0 text-[12px]" />
              </span>
              {action && (
                <span aria-hidden="true" className="shrink-0 text-muted-foreground-3">
                  ·
                </span>
              )}
              {action}
            </span>
          ) : (
            action
          )
        }
        live
      />
      {failedCommand?.command && (
        <ShellToolView
          command={failedCommand.command}
          output={failedCommand.output}
          status="error"
        />
      )}
    </div>
  );
}

/**
 * A turn status line with a hint of the error tone: a small muted error dot (the one failed
 * command rows use), the headline in the normal foreground, the reason muted and at most one
 * quiet inline fix ("• Couldn't clone acme/web  permission denied · Connect GitHub"). Also
 * used, without the fix, for earlier turns that failed on their checkout.
 */
export function SetupErrorLine({
  title,
  reason,
  message,
  fullMessage,
  action,
  live = false,
  className,
}: {
  title?: string;
  reason?: string;
  /** Full message, split into headline and reason when `title` is absent. */
  message?: string;
  fullMessage?: string;
  action?: React.ReactNode;
  /** Announce it (the current setup); earlier turns' failures stay quiet. */
  live?: boolean;
  className?: string;
}): React.JSX.Element {
  const split = title ? { title, reason } : splitSetupError(message || "Couldn't check out the repository");
  // A reason that says what to do (". Connect its folder in …") is shown whole, never cut off.
  const longReason = Boolean(split.reason?.includes(". "));
  const safeTooltip = [split.title, split.reason].filter(Boolean).join(": ");
  return (
    <div
      data-slot="setup-error-line"
      role={live ? "status" : undefined}
      aria-live={live ? "polite" : undefined}
      title={safeTooltip || fullMessage || message}
      className={cn(
        "flex min-h-6 min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 text-[13px] leading-[18px]",
        className,
      )}
    >
      <span className="inline-flex min-w-0 max-w-full items-center gap-1.5">
        <span
          aria-hidden="true"
          data-slot="setup-error-dot"
          className="size-1.5 shrink-0 rounded-full bg-destructive/60"
        />
        <span className="shrink-0 font-medium text-foreground/85">{split.title}</span>
        {split.reason && !longReason && (
          <span className="min-w-0 truncate text-muted-foreground-2">{split.reason}</span>
        )}
      </span>
      {longReason && (
        <span data-slot="setup-error-reason" className="min-w-0 pl-3 break-words text-muted-foreground-2 sm:pl-0">
          {split.reason}
        </span>
      )}
      {action && (
        <span
          className={cn(
            "inline-flex shrink-0 flex-wrap items-center gap-1.5 whitespace-nowrap",
            longReason && "max-sm:pl-3",
          )}
        >
          <span
            aria-hidden="true"
            className={cn("shrink-0 text-muted-foreground-3", longReason && "max-sm:hidden")}
          >
            ·
          </span>
          {action}
        </span>
      )}
    </div>
  );
}

/**
 * The steps as transcript rows under a hairline, like an opened "Ran N commands". Also the
 * snapshot build's steps on the project page and in Cloud history (TON-209: one step model).
 */
export function SetupStepRows({ steps }: { steps: readonly SetupEnvironmentStep[] }): React.JSX.Element {
  return (
    <ol
      data-slot="setup-step-list"
      className="flex flex-col gap-0.5 border-l border-border-1/75 pl-3"
    >
      {steps.map((step) => (
        <li
          key={step.id}
          data-slot="setup-step-row"
          data-step-id={step.id}
          data-step-status={step.status}
        >
          <SetupStepRow step={step} />
        </li>
      ))}
    </ol>
  );
}

function SetupStepRow({ step }: { step: SetupEnvironmentStep }): React.JSX.Element {
  const isRunning = step.status === "running";
  const isPending = step.status === "pending";
  const isError = step.status === "error";
  const isSkipped = step.status === "skipped";

  // A step that had nothing to do (TON-209): listed anyway, muted, with its reason
  // ("Fetch code · skipped: ton618 has no git remote (its folder is on MacBook)").
  if (isSkipped) {
    return <SkippedStepRow step={step} />;
  }

  // A step that runs a command is a command row, exactly like the agent's own.
  if (step.command && !isPending) {
    return (
      <ShellToolView
        command={step.command}
        output={step.output}
        status={isRunning ? "running" : isError ? "error" : "completed"}
      />
    );
  }

  const { action, object } = setupStepPhrase(step);
  const duration = step.status === "completed" ? formatSettledSetupDuration(step.durationMs) : undefined;
  const detail = step.detail?.trim();
  const details = (
    <span className="inline-flex min-w-0 items-baseline gap-1.5">
      {object && <span className="min-w-0 truncate">{object}</span>}
      {isPending && step.command && (
        <span className="min-w-0 truncate font-mono text-[12px]">{step.command}</span>
      )}
      {detail && (
        <span
          className={cn(
            "min-w-0 truncate text-muted-foreground-3",
            !/\s/.test(detail) && "font-mono text-[12px]",
          )}
        >
          {detail}
        </span>
      )}
      {isRunning && step.percent !== undefined && (
        <span className="inline-flex shrink-0 items-center gap-1.5">
          <span
            data-slot="setup-step-progress-bar"
            className="inline-block h-1 w-14 overflow-hidden rounded-full bg-border-1"
          >
            <span
              className="block h-full rounded-full bg-muted-foreground-2 transition-[width] duration-200"
              style={{ width: `${step.percent}%` }}
            />
          </span>
          <span className="inline-block min-w-[4ch] shrink-0 text-muted-foreground-3 tabular-nums">
            <NumberRoll value={step.percent} suffix="%" className="font-sans" />
          </span>
        </span>
      )}
      {duration && <span className="shrink-0 text-muted-foreground-3 tabular-nums">{duration}</span>}
    </span>
  );

  return (
    <div className={cn(isPending && "opacity-60")}>
      <CollapsibleStep
        action={action}
        details={details}
        loading={isRunning}
        tone="tertiary"
        trailing={
          isError ? (
            <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground-2">
              <span className="size-1.5 rounded-full bg-destructive/80" />
              <span>failed</span>
            </span>
          ) : undefined
        }
        collapsible={Boolean(step.output)}
      >
        {step.output && (
          <pre
            data-slot="setup-step-output"
            style={{ fontFamily: "var(--font-terminal)" }}
            className="max-h-56 overflow-auto rounded-lg border border-border-1 bg-section/45 px-3 py-2 text-[11.5px] leading-relaxed whitespace-pre-wrap break-words text-muted-foreground-1"
          >
            {step.output}
          </pre>
        )}
      </CollapsibleStep>
    </div>
  );
}

/** A skipped step: the label in the step's base form and its reason, both muted, no chevron. */
function SkippedStepRow({ step }: { step: SetupEnvironmentStep }): React.JSX.Element {
  const reason = step.detail?.trim();
  return (
    <div
      data-slot="setup-step-skipped"
      className="flex min-h-6 min-w-0 items-baseline gap-1.5 text-[13px] leading-[18px] text-muted-foreground-3"
    >
      <span className="shrink-0">{step.label}</span>
      {reason && (
        <>
          <span aria-hidden="true">·</span>
          <span className="min-w-0 truncate" title={reason}>
            {reason}
          </span>
        </>
      )}
    </div>
  );
}

/** The inline fix: a quiet muted link that underlines on hover, not a call to action. */
export function SetupFixAction({
  label,
  onClick,
  pending,
}: {
  label: string;
  onClick: () => void;
  pending?: boolean;
}): React.JSX.Element {
  return (
    <Pressable
      type="button"
      data-slot="setup-fix-action"
      onClick={onClick}
      disabled={pending}
      className="shrink-0 cursor-pointer rounded-sm text-muted-foreground-1 underline decoration-muted-foreground-3/60 underline-offset-[3px] outline-none transition-colors hover:text-foreground hover:decoration-current focus-visible:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default disabled:opacity-50"
    >
      {label}
    </Pressable>
  );
}

/** The single inline fix action for a failed environment setup. */
function SetupFixButton({
  thread,
  fix,
}: {
  thread: SetupThread;
  fix: NonNullable<SetupEnvironmentView["fix"]>;
}): React.JSX.Element {
  const retry = useRetryCheckout();
  const connect = useConnectGitHubIntegration();
  const integration = useGitHubIntegration({
    staleTime: 30_000,
    retry: false,
    enabled: fix.kind === "add_repo_access",
  });
  const updateThread = useUpdateThread();
  const platform = usePlatform();
  const nav = useOptionalNavigation();

  const openGitHub = (intent: "connect" | "install") =>
    connect.mutate(
      { returnTo: nav ? `${nav.pathname}` : undefined, intent },
      {
        onSuccess: ({ url }) => {
          if (platform.isDesktop) {
            void platform.openExternal(url);
            toast.message("Continue on GitHub in your browser, then Retry here.");
          } else {
            window.location.assign(url);
          }
        },
        onError: (e) => toast.error(e.message),
      },
    );

  const onClick = () => {
    switch (fix.kind) {
      case "retry":
        retry.mutate(thread.id, { onError: (e) => toast.error(e.message) });
        return;
      case "connect_github":
        openGitHub("connect");
        return;
      case "add_repo_access": {
        const manageUrl = integration.data?.installations.find((i) => !i.suspended)?.manageUrl;
        if (manageUrl) {
          window.open(manageUrl, "_blank", "noopener,noreferrer");
          toast.message("Add the repository on GitHub, then Retry here.");
        } else {
          openGitHub("install");
        }
        return;
      }
      case "use_cloud":
        // "Continue in cloud" (TON-204): the thread moves to a cloud sandbox, then retries.
        updateThread.mutate(
          { id: thread.id, patch: { runOn: "cloud" } },
          {
            onSuccess: () => {
              toast.success("Continuing in cloud");
              retry.mutate(thread.id, { onError: () => undefined });
            },
            onError: (e) => {
              const r = runtimeSwitchError(e);
              if (r.quiet) toast.message(r.message);
              else toast.error(r.message);
            },
          },
        );
        return;
    }
  };

  const pending = retry.isPending || connect.isPending || updateThread.isPending;

  return <SetupFixAction label={fix.label} onClick={onClick} pending={pending} />;
}
