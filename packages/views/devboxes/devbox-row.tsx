import * as React from "react";
import {
  MoreHorizontal,
  Play,
  RefreshCw,
  RotateCw,
  Square,
  Star,
  Trash2,
} from "lucide-react";
import {
  useDeleteTarget,
  useDockerAction,
  useJobs,
  useProbeTarget,
  useUpdateTarget,
  useCanChangeWorkspaceConfig,
  ADMIN_ONLY_HINT,
  type ExecutionTarget,
} from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  HarnessLogo,
  SetupStateDot,
  Skeleton,
  type SetupStateKind,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import {
  HARNESS_META,
  HARNESS_ORDER,
  formatRelativeTimeAgo,
} from "../common/format";
import { DevboxKindIcon } from "./devbox-kind-icon";
import {
  DEVBOX_KIND_LABEL,
  getDevboxKind,
  getDevboxSubtitle,
  selectRecentJobs,
} from "./devbox-utils";
import { LineStrut } from "../machines/machine-status";
import { JobProgressRow } from "./job-progress";
import { DEVICE_OFFLINE_MESSAGE, isDeviceOfflineError } from "../common/device-offline-notice";

/** Target status in the shared setup-state language (TON-146 R2). */
const TARGET_STATE: Record<ExecutionTarget["status"], SetupStateKind> = {
  online: "connected",
  offline: "offline",
  probing: "detecting",
  error: "error",
  unknown: "offline",
};

function StatusDot({ status }: { status: ExecutionTarget["status"] }) {
  return (
    <span aria-label={status} className="inline-flex shrink-0">
      <SetupStateDot state={TARGET_STATE[status] ?? "offline"} />
    </span>
  );
}

/** An always-on devbox (this computer, SSH host or Docker container) with its harnesses. */
export function DevboxRow({ target }: { target: ExecutionTarget }): React.JSX.Element {
  const probeTarget = useProbeTarget();
  const deleteTarget = useDeleteTarget();
  const updateTarget = useUpdateTarget();
  const dockerAction = useDockerAction();
  // TON-126: a shared devbox's default flag and removal affect every member.
  const { canChange: isAdmin } = useCanChangeWorkspaceConfig();
  const jobsQuery = useJobs();

  const kind = getDevboxKind(target);
  const isProbing = probeTarget.isPending && probeTarget.variables === target.id;
  const installJobs = React.useMemo(
    () =>
      selectRecentJobs(
        jobsQuery.data,
        (job) =>
          job.kind === "harness_install" &&
          job.targetId === target.id &&
          job.status !== "completed",
      ),
    [jobsQuery.data, target.id],
  );

  const handleProbe = () => {
    probeTarget.mutate(target.id, {
      onSuccess: () => toast.success(`Checked ${target.name}`),
      onError: (err) => toast.error(err.message),
    });
  };

  const runDocker = (action: "start" | "stop" | "restart") =>
    dockerAction.mutate(
      { id: target.id, action },
      {
        onSuccess: () => toast.success(`${target.name}: ${action} sent`),
        onError: (err) => toast.error(err.message),
      },
    );

  const subtitle = getDevboxSubtitle(target);
  // Paths, user@host and container names read as code; the plain fallback ("This machine") doesn't.
  const codeSubtitle = kind !== "local" || Boolean(target.defaultCwd);

  // Stacked for the Device sheet (TON-340): name and status, then the subtitle, then the
  // harnesses with the last check. Nothing depends on the viewport width, so a narrow sheet
  // on a wide screen never squeezes one line into another.
  return (
    <div data-slot="devbox-row" className="flex min-w-0 flex-col gap-3 px-4 py-3">
      <div className="flex min-w-0 items-start gap-3">
        <span className="flex size-8 shrink-0 items-center justify-center text-muted-foreground-2">
          <DevboxKindIcon kind={kind} className="size-4" />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="truncate text-label font-medium text-foreground">{target.name}</span>
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
            <StatusDot status={target.status} />
            <span className="truncate">
              {DEVBOX_KIND_LABEL[kind]}
              {target.isDefault ? " · Default" : ""}
            </span>
          </span>
        </div>

        <div className="flex shrink-0 items-center gap-1">
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={`Re-check ${target.name}`}
            disabled={isProbing}
            onClick={handleProbe}
          >
            <RefreshCw className={cn("size-3.5", isProbing && "animate-spin")} />
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={`More actions for ${target.name}`}
                />
              }
            >
              <MoreHorizontal className="size-3.5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-44">
              <DropdownMenuItem
                disabled={target.isDefault || !isAdmin}
                title={!target.isDefault && !isAdmin ? ADMIN_ONLY_HINT : undefined}
                onClick={() =>
                  updateTarget.mutate(
                    { id: target.id, patch: { isDefault: true } },
                    {
                      onSuccess: () =>
                        toast.success(`${target.name} is now the default`),
                      onError: (err) => toast.error(err.message),
                    },
                  )
                }
              >
                <Star className="size-3.5" />
                <span>Make default</span>
              </DropdownMenuItem>
              {target.kind === "docker" && (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onClick={() => runDocker("start")}>
                    <Play className="size-3.5" />
                    <span>Start container</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => runDocker("stop")}>
                    <Square className="size-3.5" />
                    <span>Stop container</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => runDocker("restart")}>
                    <RotateCw className="size-3.5" />
                    <span>Restart container</span>
                  </DropdownMenuItem>
                </>
              )}
              {!target.isDefault && isAdmin && (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    onClick={() =>
                      deleteTarget.mutate(target.id, {
                        onSuccess: () => toast.success(`Removed ${target.name}`),
                        onError: (err) => toast.error(err.message),
                      })
                    }
                  >
                    <Trash2 className="size-3.5" />
                    <span>Remove</span>
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>

      <div className="ml-11 flex min-w-0 flex-col gap-2.5">
        {target.error && isDeviceOfflineError(target.error) ? (
          <p className="text-caption text-muted-foreground-2">{DEVICE_OFFLINE_MESSAGE}</p>
        ) : target.error ? (
          <p className="text-caption break-words text-destructive">{target.error}</p>
        ) : (
          <p
            title={subtitle}
            className={cn(
              "truncate text-muted-foreground-2",
              codeSubtitle ? "font-mono text-micro" : "text-caption",
            )}
          >
            {subtitle}
          </p>
        )}

        <div className="flex min-w-0 items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-1.5">
            {HARNESS_ORDER.map((harness) => {
              const info = target.harnesses?.find((h) => h.harness === harness);
              const installed = Boolean(info?.installed);
              return (
                <Tooltip key={harness}>
                  <TooltipTrigger
                    render={
                      <span
                        className={cn(
                          "flex size-6 shrink-0 items-center justify-center rounded-md",
                          installed ? "bg-section" : "opacity-35",
                        )}
                      />
                    }
                  >
                    <HarnessLogo harness={harness} size={13} mono={!installed} />
                  </TooltipTrigger>
                  <TooltipContent>
                    {HARNESS_META[harness].label}
                    {installed
                      ? info?.version
                        ? ` · ${info.version}`
                        : " · installed"
                      : " · not installed"}
                  </TooltipContent>
                </Tooltip>
              );
            })}
          </div>
          <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
            {target.lastProbedAt
              ? `Checked ${formatRelativeTimeAgo(target.lastProbedAt)}`
              : "Not checked"}
          </span>
        </div>

        {installJobs.length > 0 && (
          <div className="flex flex-col gap-2.5">
            {installJobs.map((job) => (
              <JobProgressRow key={job.id} job={job} />
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

/** Same footprint as `DevboxRow`. */
export function DevboxRowSkeleton(): React.JSX.Element {
  return (
    <div data-slot="devbox-row-skeleton" className="flex flex-col gap-3 px-4 py-3" aria-hidden="true">
      <div className="flex items-start gap-3">
        <Skeleton className="size-8 shrink-0 rounded-md" />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <div className="flex items-center">
            <LineStrut className="text-label" />
            <Skeleton className="h-3.5 w-32 rounded-[3px]" />
          </div>
          <div className="flex items-center">
            <LineStrut className="text-caption" />
            <Skeleton className="h-3 w-24 rounded-[3px]" />
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Skeleton className="size-[var(--button-height-xs)] rounded-md" />
          <Skeleton className="size-[var(--button-height-xs)] rounded-md" />
        </div>
      </div>
      <div className="ml-11 flex flex-col gap-2.5">
        <div className="flex items-center">
          <LineStrut className="font-mono text-micro" />
          <Skeleton className="h-3 w-44 rounded-[3px]" />
        </div>
        <div className="flex items-center justify-between gap-3">
          <div className="flex items-center gap-1.5">
            <Skeleton className="size-6 rounded-md" />
            <Skeleton className="size-6 rounded-md" />
            <Skeleton className="size-6 rounded-md" />
          </div>
          <Skeleton className="h-3 w-20 rounded-[3px]" />
        </div>
      </div>
    </div>
  );
}
