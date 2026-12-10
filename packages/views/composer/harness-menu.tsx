import * as React from "react";
import { Check, ChevronDown } from "lucide-react";
import {
  useInstallHarness,
  useJobs,
  useTargets,
  type BackgroundJob,
  type ExecutionTarget,
  type HarnessId,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
  HarnessLogo,
  Sheet,
  SheetContent,
  SheetTitle,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER } from "../common/format";
import { useIsMobile } from "./use-is-mobile";

export interface HarnessMenuProps {
  harness: HarnessId;
  target?: ExecutionTarget;
  onSelect: (harness: HarnessId) => void;
}

function latestInstallJob(
  jobs: readonly BackgroundJob[] | undefined,
  harness: HarnessId,
  targetId: string | undefined,
): BackgroundJob | undefined {
  if (!jobs || !targetId) return undefined;
  let latest: BackgroundJob | undefined;
  for (const job of jobs) {
    if (job.kind !== "harness_install" || job.harness !== harness || job.targetId !== targetId) {
      continue;
    }
    if (!latest || Date.parse(job.startedAt) > Date.parse(latest.startedAt)) latest = job;
  }
  return latest;
}

function InstallProgress({
  progress,
  stage,
}: {
  progress?: number;
  stage: string;
}): React.JSX.Element {
  const known = typeof progress === "number" && progress > 0;
  const pct = known ? Math.max(4, Math.min(100, Math.round(progress))) : 0;
  return (
    <div data-slot="harness-install-progress" className="mt-1.5 flex flex-col gap-1">
      <div className="h-[3px] w-full overflow-hidden rounded-full bg-border-1">
        <div
          className={cn(
            "h-full rounded-full bg-foreground/70 transition-[width] duration-500 ease-out motion-reduce:transition-none",
            !known && "w-1/3 animate-pulse",
          )}
          style={known ? { width: `${pct}%` } : undefined}
        />
      </div>
      <div className="flex items-center justify-between gap-2 text-micro text-muted-foreground-2">
        <span className="min-w-0 truncate">{stage}</span>
        {known && <span className="shrink-0 tabular-nums">{pct}%</span>}
      </div>
    </div>
  );
}

/**
 * Harness picker (Claude Code / Codex / OpenCode). A harness the selected devbox
 * reports as not installed can't be picked; it offers "Install now", which starts
 * a background install job and shows its live progress inline.
 * Collapses to logo-only below 384px container width and opens as a bottom sheet on phones.
 */
export function HarnessMenu({ harness, target, onSelect }: HarnessMenuProps): React.JSX.Element {
  const isMobile = useIsMobile();
  const [sheetOpen, setSheetOpen] = React.useState(false);
  const jobsQuery = useJobs();
  const installHarness = useInstallHarness();
  const [pendingHarness, setPendingHarness] = React.useState<HarnessId | null>(null);

  const targetsQuery = useTargets({ enabled: false });
  const refetchTargets = targetsQuery.refetch;

  const getProbe = (id: HarnessId) => target?.harnesses?.find((h) => h.harness === id);
  const activeProbe = getProbe(harness);

  // When an install job for a not-installed harness completes, refresh the
  // target probe so the row becomes selectable even if the job.completed
  // websocket frame was missed.
  const completedSignature = HARNESS_ORDER.map((id) => {
    const probe = getProbe(id);
    const job = latestInstallJob(jobsQuery.data, id, target?.id);
    return probe && !probe.installed && job?.status === "completed" ? job.id : "";
  }).join("|");
  React.useEffect(() => {
    if (completedSignature.replace(/\|/g, "") === "") return;
    void refetchTargets();
    let tries = 0;
    const timer = window.setInterval(() => {
      tries += 1;
      if (tries > 10) window.clearInterval(timer);
      else void refetchTargets();
    }, 2000);
    return () => window.clearInterval(timer);
  }, [completedSignature, refetchTargets]);

  const startInstall = (id: HarnessId) => {
    if (!target) return;
    setPendingHarness(id);
    installHarness.mutate(
      { targetId: target.id, harness: id },
      {
        onError: (err) => toast.error(`Couldn't start install: ${err.message}`),
        onSettled: () => setPendingHarness(null),
      },
    );
  };

  const triggerClass =
    "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-foreground transition-colors outline-none hover:bg-secondary focus-visible:ring-1 focus-visible:ring-ring/40 data-[popup-open]:bg-secondary @max-[384px]/composer:w-7 @max-[384px]/composer:justify-center @max-[384px]/composer:gap-0 @max-[384px]/composer:px-0";

  const triggerInner = (
    <>
      <HarnessLogo harness={harness} size={14} />
      <span className="whitespace-nowrap @max-[384px]/composer:hidden">
        {HARNESS_META[harness].label}
      </span>
      {activeProbe && !activeProbe.installed && (
        <span
          aria-label="Not installed on this devbox"
          className="size-1.5 rounded-full bg-muted-foreground-3 @max-[384px]/composer:hidden"
        />
      )}
      <ChevronDown className="size-3 text-muted-foreground-3 @max-[384px]/composer:hidden" />
    </>
  );

  const renderNotInstalledRow = (id: HarnessId, isTouch: boolean) => {
    const job = latestInstallJob(jobsQuery.data, id, target?.id);
    const installing = pendingHarness === id || job?.status === "running";
    const finishing = job?.status === "completed";

    return (
      <div
        key={id}
        role={isTouch ? undefined : "menuitem"}
        aria-disabled="true"
        data-slot="harness-row-not-installed"
        data-install-state={
          finishing ? "finishing" : installing ? "installing" : (job?.status ?? "idle")
        }
        data-job-id={job?.id}
        title={target ? `${HARNESS_META[id].label} is not installed on ${target.name}` : undefined}
        className={cn(
          "flex items-start gap-2.5 rounded-md px-2 text-label select-none",
          isTouch ? "py-2.5" : "py-1.5",
        )}
      >
        <HarnessLogo harness={id} size={15} className="mt-0.5 opacity-45" />
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex items-center gap-1.5">
            <span className="font-medium text-muted-foreground-1">
              {HARNESS_META[id].label}
            </span>
            {!installing && !finishing && (
              <span className="text-micro text-muted-foreground-3">Not installed</span>
            )}
          </div>
          {installing || finishing ? (
            <InstallProgress
              progress={finishing ? 100 : job?.progress}
              stage={
                finishing
                  ? "Finishing…"
                  : job?.stage || (pendingHarness === id ? "Starting install…" : "Installing…")
              }
            />
          ) : job?.status === "failed" ? (
            <span className="truncate text-micro text-destructive" title={job.error}>
              Install failed{job.error ? ` · ${job.error}` : ""}
            </span>
          ) : (
            <span className="truncate text-micro text-muted-foreground-3">
              {HARNESS_META[id].description}
            </span>
          )}
        </div>
        {target && !installing && !finishing && (
          <button
            type="button"
            data-slot="harness-install-button"
            onClick={(e) => {
              e.preventDefault();
              e.stopPropagation();
              startInstall(id);
            }}
            className="mt-px inline-flex h-7 shrink-0 cursor-pointer items-center rounded-md bg-secondary px-2.5 text-micro font-medium text-foreground transition-colors outline-none hover:bg-secondary-hover focus-visible:ring-1 focus-visible:ring-ring/40"
          >
            {job?.status === "failed" ? "Retry" : "Install now"}
          </button>
        )}
      </div>
    );
  };

  if (isMobile) {
    return (
      <>
        <button
          type="button"
          data-slot="harness-picker-trigger"
          aria-label={`Agent harness: ${HARNESS_META[harness].label}`}
          onClick={() => setSheetOpen(true)}
          className={cn(triggerClass, sheetOpen && "bg-secondary")}
        >
          {triggerInner}
        </button>

        <Sheet open={sheetOpen} onOpenChange={setSheetOpen}>
          <SheetContent
            side="bottom"
            showCloseButton={false}
            data-slot="harness-picker-sheet"
            className="max-h-[80dvh] gap-0 overflow-y-auto rounded-t-2xl px-3 pt-2.5 pb-[calc(1rem+var(--safe-bottom))]"
          >
            <div className="mx-auto mb-2.5 h-1 w-9 rounded-full bg-border-3" aria-hidden="true" />
            <div className="px-2 pb-2">
              <SheetTitle className="text-label font-medium text-foreground">
                Agent harness
              </SheetTitle>
            </div>
            <div className="flex flex-col gap-0.5">
              {HARNESS_ORDER.map((id) => {
                const probe = getProbe(id);
                const selected = id === harness;
                const notInstalled = probe ? !probe.installed : false;

                if (!notInstalled) {
                  return (
                    <button
                      key={id}
                      type="button"
                      onClick={() => {
                        onSelect(id);
                        setSheetOpen(false);
                      }}
                      className={cn(
                        "flex min-h-11 w-full cursor-pointer items-start gap-2.5 rounded-lg px-2.5 py-2 text-left text-label transition-colors active:bg-popover-hover",
                        selected ? "bg-popover-hover" : "hover:bg-popover-hover",
                      )}
                    >
                      <HarnessLogo harness={id} size={16} className="mt-0.5 shrink-0" />
                      <div className="flex min-w-0 flex-1 flex-col">
                        <span className="font-medium text-foreground">
                          {HARNESS_META[id].label}
                        </span>
                        <span className="text-micro text-muted-foreground-2">
                          {HARNESS_META[id].description}
                        </span>
                      </div>
                      {selected && <Check className="mt-0.5 size-4 shrink-0 text-foreground" />}
                    </button>
                  );
                }

                return renderNotInstalledRow(id, true);
              })}
            </div>
          </SheetContent>
        </Sheet>
      </>
    );
  }

  return (
    <DropdownMenu>
      <Tooltip>
        <TooltipTrigger
          render={
            <DropdownMenuTrigger
              render={
                <button
                  type="button"
                  data-slot="harness-picker-trigger"
                  aria-label={`Agent harness: ${HARNESS_META[harness].label}`}
                  className={triggerClass}
                />
              }
            />
          }
        >
          {triggerInner}
        </TooltipTrigger>
        <TooltipContent side="top">
          {HARNESS_META[harness].label}
          {activeProbe && !activeProbe.installed ? " · Not installed" : ""}
        </TooltipContent>
      </Tooltip>

      <DropdownMenuContent side="top" align="start" className="w-72">
        <DropdownMenuLabel>Agent harness</DropdownMenuLabel>
        {HARNESS_ORDER.map((id) => {
          const probe = getProbe(id);
          const selected = id === harness;
          const notInstalled = probe ? !probe.installed : false;

          if (!notInstalled) {
            return (
              <DropdownMenuItem
                key={id}
                onClick={() => onSelect(id)}
                className="flex items-start gap-2.5 py-1.5"
              >
                <HarnessLogo harness={id} size={15} className="mt-0.5" />
                <div className="flex min-w-0 flex-1 flex-col">
                  <span className="font-medium text-foreground">{HARNESS_META[id].label}</span>
                  <span className="text-micro text-muted-foreground-2">
                    {HARNESS_META[id].description}
                  </span>
                </div>
                {selected && <Check className="mt-0.5 size-3.5 shrink-0 text-foreground" />}
              </DropdownMenuItem>
            );
          }

          return renderNotInstalledRow(id, false);
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
