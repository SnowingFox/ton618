import * as React from "react";
import { AlertCircle, Check, ChevronRight } from "lucide-react";
import {
  useConnectGitHubIntegration,
  useCreateMachine,
  useGitHubIntegration,
  useMachinesConfig,
  usePlatform,
  useRetryCheckout,
  useUpdateThread,
  type Thread,
} from "@ton618/core";
import { Button, DotGridLoader, DurationRoll, TextShimmer, cn, toast } from "@ton618/ui";
import { useOptionalNavigation } from "../navigation";
import {
  formatSettledSetupDuration,
  formatSetupStepDetail,
  type SetupEnvironmentStep,
  type SetupEnvironmentView,
} from "./setup-environment-model";

export interface SetupEnvironmentBlockProps {
  view: SetupEnvironmentView;
  /** Thread metadata for executing real inline fix actions (optional in pure tests/stories). */
  thread?: Pick<Thread, "id" | "projectId" | "title">;
  /** Optional override for initial expand state (defaults to expanded while running/error, collapsed when ready). */
  defaultOpen?: boolean;
  /** Presentational override for the single inline fix action (tests/stories). */
  onFix?: () => void;
  fixPending?: boolean;
  className?: string;
}

function useSetupLiveElapsedMs(
  active: boolean,
  startedAt?: string,
  reportedElapsedMs?: number,
): number | undefined {
  const startedAtMs = startedAt ? Date.parse(startedAt) : NaN;
  const hasStart = Number.isFinite(startedAtMs);
  const [nowMs, setNowMs] = React.useState(() => Date.now());

  React.useEffect(() => {
    if (!active || !hasStart) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [active, hasStart]);

  if (!active) return reportedElapsedMs;
  if (hasStart) {
    return Math.max(reportedElapsedMs ?? 0, Math.max(0, nowMs - startedAtMs));
  }
  return reportedElapsedMs;
}

/**
 * Restrained, collapsible "Setup environment" command block placed at the top of the thread
 * transcript (TON-84). Designed around a structured step list so future sandbox initialization
 * steps (boot container, restore snapshot, run setup.json scripts, stream logs) append without
 * redesigning the UI.
 *
 * - Running: flat hairline-bordered collapsible block, expanded by default, live step timeline.
 * - Ready: auto-collapses to a single quiet muted line (`> ✓ Environment ready · acme/web · 3.4s`),
 *   clickable to inspect the completed steps.
 * - Error: stays expanded with a muted red indicator, concise one-line error reason, and one
 *   inline fix button.
 */
export function SetupEnvironmentBlock({
  view,
  thread,
  defaultOpen,
  onFix,
  fixPending,
  className,
}: SetupEnvironmentBlockProps): React.JSX.Element {
  const panelId = React.useId();
  const [open, setOpen] = React.useState<boolean>(() => defaultOpen ?? view.phase !== "ready");
  const prevPhaseRef = React.useRef(view.phase);

  React.useEffect(() => {
    const prev = prevPhaseRef.current;
    prevPhaseRef.current = view.phase;
    if (prev === view.phase) return;
    if (view.phase === "ready") {
      setOpen(false);
    } else {
      setOpen(true);
    }
  }, [view.phase]);

  const isRunning = view.phase === "running";
  const isReady = view.phase === "ready";
  const isError = view.phase === "error";

  const liveElapsedMs = useSetupLiveElapsedMs(isRunning, view.startedAt, view.elapsedMs);
  const settledDuration = formatSettledSetupDuration(view.elapsedMs);

  // Ready state: ultra-quiet single muted line at rest; expands into the flat hairline step card.
  if (isReady) {
    return (
      <div
        data-slot="setup-environment-block"
        data-phase="ready"
        data-raw-phase={view.rawPhase}
        data-open={open || undefined}
        role="status"
        aria-live="polite"
        aria-atomic="false"
        className={cn("flex flex-col", className)}
      >
        <div className="px-[var(--conversation-text-inset)]">
          <button
            type="button"
            data-slot="setup-environment-toggle"
            aria-expanded={open}
            aria-controls={panelId}
            onClick={() => setOpen((prev) => !prev)}
            className="group/setup inline-flex min-h-6 max-w-full cursor-pointer items-center gap-1.5 rounded-sm py-0.5 text-left text-[12.5px] leading-[18px] text-muted-foreground-2 outline-none select-none transition-colors hover:text-muted-foreground-1 focus-visible:text-foreground"
          >
            <ChevronRight
              aria-hidden="true"
              className={cn(
                "size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150 group-hover/setup:text-muted-foreground-2",
                open && "rotate-90",
              )}
            />
            <Check
              aria-hidden="true"
              strokeWidth={2.2}
              className="size-3 shrink-0 text-muted-foreground-2"
            />
            <span className="shrink-0 font-medium">{view.title}</span>
            {view.repo && (
              <>
                <span aria-hidden="true" className="text-muted-foreground-3">
                  ·
                </span>
                <span className="min-w-0 truncate text-muted-foreground-3">{view.repo}</span>
              </>
            )}
            {settledDuration && (
              <>
                <span aria-hidden="true" className="text-muted-foreground-3">
                  ·
                </span>
                <span className="shrink-0 text-muted-foreground-3 tabular-nums">
                  {settledDuration}
                </span>
              </>
            )}
          </button>
        </div>

        <div
          id={panelId}
          data-slot="setup-environment-panel"
          className="ton-collapse-grid"
          data-open={open ? "true" : "false"}
          aria-hidden={!open || undefined}
          inert={!open ? true : undefined}
        >
          <div>
            <div className="mt-1.5 overflow-hidden rounded-[10px] border border-border-1 bg-card/80">
              <SetupStepList steps={view.steps} />
              {view.path && (
                <div
                  data-slot="setup-environment-path"
                  className="truncate border-t border-border-1 bg-section/40 px-3 py-1.5 font-mono text-[11px] leading-[15px] text-muted-foreground-3"
                  title={view.path}
                >
                  {view.path}
                </div>
              )}
            </div>
          </div>
        </div>
      </div>
    );
  }

  // Running or Error state: restrained flat hairline collapsible command block.
  return (
    <div
      data-slot="setup-environment-block"
      data-phase={view.phase}
      data-raw-phase={view.rawPhase}
      data-open={open || undefined}
      role="status"
      aria-live="polite"
      aria-atomic="false"
      className={cn(
        "overflow-hidden rounded-[10px] border border-border-1 bg-card/85 text-card-foreground transition-colors",
        className,
      )}
    >
      <button
        type="button"
        data-slot="setup-environment-toggle"
        aria-expanded={open}
        aria-controls={panelId}
        onClick={() => setOpen((prev) => !prev)}
        className="group/setup flex min-h-9 w-full cursor-pointer items-center gap-2 px-3 py-2 text-left text-[12.5px] leading-[18px] outline-none select-none transition-colors hover:bg-section/50 focus-visible:bg-section/60"
      >
        <span className="flex size-3.5 shrink-0 items-center justify-center">
          {isError ? (
            <AlertCircle aria-hidden="true" className="size-3.5 text-destructive/85" />
          ) : (
            <DotGridLoader
              shape="sweep_3x3"
              size={11}
              role="presentation"
              aria-hidden="true"
              className="text-muted-foreground-2"
            />
          )}
        </span>

        {isRunning ? (
          <TextShimmer tone="secondary" className="shrink-0 font-medium">
            {view.title}
          </TextShimmer>
        ) : (
          <span className="shrink-0 font-medium text-foreground/90">{view.title}</span>
        )}

        <span aria-hidden="true" className="shrink-0 text-muted-foreground-3">
          ·
        </span>

        <span className="flex min-w-0 flex-1 items-baseline gap-1.5 overflow-hidden">
          {isRunning ? (
            <>
              <span className="min-w-0 truncate text-muted-foreground-2">
                {view.activeLabel}
              </span>
              {view.percent !== undefined && (
                <span className="shrink-0 font-mono text-micro text-muted-foreground-3 tabular-nums">
                  {view.percent}%
                </span>
              )}
            </>
          ) : (
            <span
              className="min-w-0 truncate text-muted-foreground-2"
              title={!open ? view.error : view.repo}
            >
              {!open ? view.error : view.repo}
            </span>
          )}
        </span>

        <span className="ml-auto flex shrink-0 items-center gap-2 text-micro text-muted-foreground-3 tabular-nums">
          {isRunning && liveElapsedMs !== undefined && (
            <DurationRoll
              ms={liveElapsedMs}
              align="end"
              className="text-micro text-muted-foreground-3"
            />
          )}
          {isError && settledDuration && <span>{settledDuration}</span>}
          <ChevronRight
            aria-hidden="true"
            className={cn(
              "size-3.5 text-muted-foreground-3 transition-transform duration-150 group-hover/setup:text-muted-foreground-2",
              open && "rotate-90",
            )}
          />
        </span>
      </button>

      <div
        id={panelId}
        data-slot="setup-environment-panel"
        className="ton-collapse-grid"
        data-open={open ? "true" : "false"}
        aria-hidden={!open || undefined}
        inert={!open ? true : undefined}
      >
        <div>
          <div className="border-t border-border-1">
            <SetupStepList steps={view.steps} />

            {isError && (
              <div
                data-slot="setup-environment-error"
                className="flex flex-wrap items-center justify-between gap-2.5 border-t border-border-1 bg-destructive-soft/15 px-3 py-2"
              >
                <span
                  className="min-w-0 flex-1 text-[12.5px] leading-[18px] text-foreground/85"
                  title={view.error}
                >
                  {view.error}
                </span>
                {view.fix && (
                  <span className="shrink-0">
                    {onFix ? (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-slot="setup-fix-action"
                        onClick={onFix}
                        disabled={fixPending}
                      >
                        {view.fix.label}
                      </Button>
                    ) : thread ? (
                      <SetupFixButton thread={thread} fix={view.fix} />
                    ) : null}
                  </span>
                )}
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

function SetupStepList({ steps }: { steps: readonly SetupEnvironmentStep[] }): React.JSX.Element {
  return (
    <ol data-slot="setup-step-list" className="flex flex-col gap-1.5 px-3 py-2">
      {steps.map((step) => {
        const isRunning = step.status === "running";
        const isCompleted = step.status === "completed";
        const isError = step.status === "error";
        const detailLine = formatSetupStepDetail(step);
        const stepDuration = isCompleted ? formatSettledSetupDuration(step.durationMs) : undefined;
        const inlineMeta = !isRunning
          ? step.detail || (step.command ? `$ ${step.command}` : undefined)
          : undefined;

        return (
          <li
            key={step.id}
            data-slot="setup-step-row"
            data-step-id={step.id}
            data-step-status={step.status}
            className="flex flex-col gap-1"
          >
            <div className="flex min-h-[18px] min-w-0 items-center gap-2 text-[12px] leading-[17px]">
              <span className="flex size-3.5 shrink-0 items-center justify-center">
                {isCompleted ? (
                  <Check
                    aria-hidden="true"
                    strokeWidth={2.2}
                    className="size-3 text-muted-foreground-2"
                  />
                ) : isRunning ? (
                  <DotGridLoader
                    shape="sweep_3x3"
                    size={10}
                    role="presentation"
                    aria-hidden="true"
                    className="text-muted-foreground-1"
                  />
                ) : isError ? (
                  <AlertCircle aria-hidden="true" className="size-3 text-destructive/85" />
                ) : (
                  <span aria-hidden="true" className="size-1.5 rounded-full bg-border-3" />
                )}
              </span>

              <span
                className={cn(
                  "shrink-0",
                  isRunning || isError
                    ? "font-medium text-foreground/90"
                    : isCompleted
                      ? "text-muted-foreground-1"
                      : "text-muted-foreground-3",
                )}
              >
                {step.label}
              </span>

              {inlineMeta && (
                <span
                  className="min-w-0 truncate font-mono text-[11px] text-muted-foreground-3"
                  title={inlineMeta}
                >
                  {inlineMeta}
                </span>
              )}

              {stepDuration && (
                <span className="ml-auto shrink-0 font-mono text-[11px] text-muted-foreground-3 tabular-nums">
                  {stepDuration}
                </span>
              )}
            </div>

            {(isRunning || step.output) && (
              <div className="flex flex-col gap-1 pl-[22px]">
                {isRunning && step.command && (
                  <code className="block truncate font-mono text-[11px] leading-[15px] text-muted-foreground-2">
                    $ {step.command}
                  </code>
                )}
                {isRunning && detailLine && (
                  <span
                    data-slot="setup-step-detail"
                    className="block truncate font-mono text-[11px] leading-[15px] text-muted-foreground-3 tabular-nums"
                  >
                    {detailLine}
                  </span>
                )}
                {isRunning && (
                  <SetupStepProgressBar label={step.label} percent={step.percent} />
                )}
                {step.output && (
                  <pre
                    data-slot="setup-step-output"
                    style={{ fontFamily: "var(--font-terminal)" }}
                    className="mt-0.5 max-h-28 overflow-y-auto rounded-md border border-border-1 bg-section/50 px-2.5 py-1.5 text-[11px] leading-[16px] whitespace-pre-wrap break-words text-muted-foreground-2"
                  >
                    {step.output}
                  </pre>
                )}
              </div>
            )}
          </li>
        );
      })}
    </ol>
  );
}

/** Thin 2px inline progress track: determinate when percent is known, sliding segment otherwise. */
function SetupStepProgressBar({
  label,
  percent,
}: {
  label: string;
  percent?: number;
}): React.JSX.Element {
  const determinate = percent !== undefined;
  return (
    <div
      data-slot="setup-step-progress"
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={determinate ? percent : undefined}
      aria-label={`${label} progress`}
      className="relative mt-0.5 h-[2px] w-full overflow-hidden rounded-full bg-border-1"
    >
      {determinate ? (
        <div
          className="h-full rounded-full bg-muted-foreground-2/85 transition-[width] duration-300 ease-out"
          style={{ width: `${Math.max(2, percent)}%` }}
        />
      ) : (
        <div className="ton-progress-indeterminate h-full w-[28%] rounded-full bg-muted-foreground-3/85" />
      )}
    </div>
  );
}

/** The single inline fix action for a failed environment setup. */
function SetupFixButton({
  thread,
  fix,
}: {
  thread: Pick<Thread, "id" | "projectId" | "title">;
  fix: NonNullable<SetupEnvironmentView["fix"]>;
}): React.JSX.Element {
  const retry = useRetryCheckout();
  const connect = useConnectGitHubIntegration();
  const integration = useGitHubIntegration({
    staleTime: 30_000,
    retry: false,
    enabled: fix.kind === "add_repo_access",
  });
  const createMachine = useCreateMachine();
  const updateThread = useUpdateThread();
  const machinesConfig = useMachinesConfig({ enabled: fix.kind === "use_cloud" });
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
      case "use_cloud": {
        const sizes = machinesConfig.data?.sizes ?? [];
        const size =
          sizes.find((s) => s.id === "large" && !s.locked)?.id ??
          sizes.find((s) => !s.locked)?.id ??
          "small";
        createMachine.mutate(
          { projectId: thread.projectId || undefined, size, start: true },
          {
            onSuccess: (created) =>
              updateThread.mutate(
                { id: thread.id, patch: { machineId: created.id } },
                {
                  onSuccess: () => {
                    toast.success(`Moved to a cloud machine (${created.name})`);
                    retry.mutate(thread.id, { onError: () => undefined });
                  },
                  onError: (e) => toast.error(e.message),
                },
              ),
            onError: (e) => toast.error(e.message),
          },
        );
      }
    }
  };

  const pending =
    retry.isPending || connect.isPending || createMachine.isPending || updateThread.isPending;

  return (
    <Button
      type="button"
      size="xs"
      variant="outline"
      data-slot="setup-fix-action"
      onClick={onClick}
      disabled={pending}
    >
      {fix.label}
    </Button>
  );
}
