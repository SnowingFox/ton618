import * as React from "react";
import {
  ArrowRight,
  Check,
  Copy,
  MoreHorizontal,
  Play,
  Plus,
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
  useNodes,
  usePlatform,
  useProbeTarget,
  useTargets,
  useUpdateTarget,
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
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import {
  HARNESS_META,
  HARNESS_ORDER,
  formatRelativeTimeAgo,
} from "../common/format";
import { TopBar } from "../shell/topbar";
import { AddDevboxDialog, type AddDevboxStep } from "./add-devbox-dialog";
import { DevboxKindIcon } from "./devbox-kind-icon";
import { CloudDevboxCard } from "./cloud-devbox-card";
import {
  DEVBOX_KIND_LABEL,
  getDevboxKind,
  getDevboxSubtitle,
  isCloudDevbox,
  resolveDaemonCommand,
  selectRecentJobs,
} from "./devbox-utils";
import { JobProgressRow } from "./job-progress";

function StatusDot({ status }: { status: ExecutionTarget["status"] }) {
  return (
    <span
      aria-label={status}
      className={cn(
        "size-1.5 shrink-0 rounded-full",
        status === "online"
          ? "bg-success"
          : status === "error"
            ? "bg-destructive"
            : status === "probing"
              ? "animate-pulse bg-muted-foreground-2"
              : "bg-muted-foreground-3",
      )}
    />
  );
}

export function DevboxesPage(): React.JSX.Element {
  const platform = usePlatform();
  const nodesQuery = useNodes();
  const targetsQuery = useTargets();
  const jobsQuery = useJobs();

  const [dialog, setDialog] = React.useState<{
    open: boolean;
    step: AddDevboxStep;
  }>({ open: false, step: "cloud" });
  const [copiedCmd, setCopiedCmd] = React.useState(false);

  const nodes = nodesQuery.data ?? [];
  const targets = targetsQuery.data ?? [];
  const hasCloud = targets.some(isCloudDevbox);
  const cloudJobRunning = (jobsQuery.data ?? []).some(
    (job) => job.kind === "cloud_devbox" && job.status === "running",
  );
  const showCloudGuide = !hasCloud || cloudJobRunning;

  const daemonCmd = resolveDaemonCommand(platform.wsBaseUrl);

  const handleCopyDaemonCmd = async () => {
    if (await copyText(daemonCmd)) {
      setCopiedCmd(true);
      toast.success("Copied daemon command");
      window.setTimeout(() => setCopiedCmd(false), 1600);
    }
  };

  const openDialog = (step: AddDevboxStep) => setDialog({ open: true, step });

  return (
    <div data-slot="devboxes-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar
        title="Machines"
        actions={
          <Button size="sm" onClick={() => openDialog("cloud")}>
            <Plus className="size-3.5" />
            <span>Add devbox</span>
          </Button>
        }
      />

      <div className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-4 py-6 sm:px-6 sm:py-8">
        <div className="mx-auto flex w-full max-w-3xl min-w-0 flex-col gap-8">
          {showCloudGuide && (
            <section className="flex flex-col gap-2.5">
              <div className="flex flex-col gap-0.5 px-0.5">
                <h2 className="text-label font-medium text-foreground">
                  Start with a cloud devbox
                </h2>
                <p className="text-caption text-muted-foreground-2">
                  The fastest way to give agents a place to work. We host it,
                  you just pick a repository.
                </p>
              </div>
              <CloudDevboxCard />
              <button
                type="button"
                onClick={() => openDialog("custom")}
                className="inline-flex w-fit cursor-pointer items-center gap-1 px-0.5 text-caption text-muted-foreground-2 underline-offset-4 transition-colors hover:text-foreground hover:underline"
              >
                <span>Use your own devbox (SSH / Docker)</span>
                <ArrowRight className="size-3" />
              </button>
            </section>
          )}

          <section className="flex flex-col gap-2.5">
            <div className="flex items-end justify-between gap-3 px-0.5">
              <div className="flex flex-col gap-0.5">
                <h2 className="text-label font-medium text-foreground">
                  Your devboxes
                </h2>
                <p className="text-caption text-muted-foreground-2">
                  Where Claude Code, Codex and OpenCode run.
                </p>
              </div>
              {!showCloudGuide && (
                <button
                  type="button"
                  onClick={() => openDialog("custom")}
                  className="cursor-pointer text-caption text-muted-foreground-2 underline-offset-4 transition-colors hover:text-foreground hover:underline"
                >
                  Use your own devbox
                </button>
              )}
            </div>

            <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
              {targetsQuery.isLoading ? (
                <div className="px-4 py-10 text-center text-caption text-muted-foreground-2">
                  Loading devboxes…
                </div>
              ) : targets.length === 0 ? (
                <div className="px-4 py-10 text-center text-caption text-muted-foreground-2">
                  No devboxes yet.
                </div>
              ) : (
                targets.map((target) => (
                  <DevboxRow key={target.id} target={target} />
                ))
              )}
            </div>
          </section>

          <section className="flex flex-col gap-2.5">
            <div className="flex flex-col gap-0.5 px-0.5">
              <h2 className="text-label font-medium text-foreground">Nodes</h2>
              <p className="text-caption text-muted-foreground-2">
                Machines running <code className="font-mono">ton618-daemon</code>.
                Machines are reached through a node.
              </p>
            </div>
            <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
              {nodes.length === 0 ? (
                <div className="px-4 py-6 text-caption text-muted-foreground-2">
                  Waiting for the local node…
                </div>
              ) : (
                nodes.map((node) => (
                  <div
                    key={node.id}
                    className="flex items-center gap-3 px-4 py-3"
                  >
                    <span
                      className={cn(
                        "size-1.5 shrink-0 rounded-full",
                        node.status === "online"
                          ? "bg-success"
                          : node.status === "connecting"
                            ? "animate-pulse bg-muted-foreground-2"
                            : "bg-muted-foreground-3",
                      )}
                    />
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-label font-medium text-foreground">
                        {node.name}
                      </div>
                      <div className="truncate font-mono text-micro text-muted-foreground-2">
                        {node.hostname} · {node.os}/{node.arch}
                        {node.version ? ` · v${node.version}` : ""}
                      </div>
                    </div>
                    <span className="shrink-0 text-caption text-muted-foreground-2">
                      {node.embedded ? "Embedded" : "Daemon"} ·{" "}
                      {node.status === "online" ? "Online" : node.status}
                    </span>
                  </div>
                ))
              )}
              <button
                type="button"
                onClick={() => void handleCopyDaemonCmd()}
                className="group flex w-full cursor-pointer items-center gap-2 px-4 py-2.5 text-left transition-colors hover:bg-row-hover"
              >
                <span className="shrink-0 text-caption text-muted-foreground-2">
                  Connect another machine
                </span>
                <code className="min-w-0 flex-1 truncate font-mono text-micro text-muted-foreground-1 group-hover:text-foreground">
                  {daemonCmd}
                </code>
                {copiedCmd ? (
                  <Check className="size-3.5 shrink-0 text-muted-foreground-1" />
                ) : (
                  <Copy className="size-3.5 shrink-0 text-muted-foreground-2 group-hover:text-foreground" />
                )}
              </button>
            </div>
          </section>
        </div>
      </div>

      <AddDevboxDialog
        open={dialog.open}
        initialStep={dialog.step}
        onOpenChange={(open) => setDialog((prev) => ({ ...prev, open }))}
        defaultNodeId={nodes[0]?.id}
      />
    </div>
  );
}

function DevboxRow({ target }: { target: ExecutionTarget }): React.JSX.Element {
  const probeTarget = useProbeTarget();
  const deleteTarget = useDeleteTarget();
  const updateTarget = useUpdateTarget();
  const dockerAction = useDockerAction();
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

  return (
    <div className="flex flex-col gap-2.5 px-4 py-3">
      <div className="flex items-center gap-3">
        <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">
          <DevboxKindIcon kind={kind} className="size-4" />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate text-label font-medium text-foreground">
              {target.name}
            </span>
            <StatusDot status={target.status} />
            <span className="shrink-0 text-caption text-muted-foreground-2 max-sm:hidden">
              {DEVBOX_KIND_LABEL[kind]}
              {target.isDefault ? " · Default" : ""}
            </span>
          </div>
          <div className="truncate font-mono text-micro text-muted-foreground-2">
            <span className="font-sans sm:hidden">
              {DEVBOX_KIND_LABEL[kind]}
              {target.isDefault ? " · Default" : ""}
              {" · "}
            </span>
            {target.error ? (
              <span className="text-destructive">{target.error}</span>
            ) : (
              getDevboxSubtitle(target)
            )}
          </div>
        </div>

        <div className="hidden shrink-0 items-center gap-1.5 sm:flex">
          {HARNESS_ORDER.map((harness) => {
            const info = target.harnesses?.find((h) => h.harness === harness);
            const installed = Boolean(info?.installed);
            return (
              <Tooltip key={harness}>
                <TooltipTrigger
                  render={
                    <span
                      className={cn(
                        "flex size-6 items-center justify-center rounded-md",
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

        <span className="hidden w-20 shrink-0 text-right text-micro text-muted-foreground-3 md:block">
          {target.lastProbedAt
            ? formatRelativeTimeAgo(target.lastProbedAt)
            : "Not checked"}
        </span>

        <div className="flex shrink-0 items-center">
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
                disabled={target.isDefault}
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
              {!target.isDefault && (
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

      {installJobs.length > 0 && (
        <div className="ml-11 flex flex-col gap-2.5">
          {installJobs.map((job) => (
            <JobProgressRow key={job.id} job={job} />
          ))}
        </div>
      )}
    </div>
  );
}
