import * as React from "react";
import { useParams } from "react-router-dom";
import { Cloud, Laptop, Plus } from "lucide-react";
import {
  useBillingAccount,
  useMachines,
  useMachinesConfig,
  useNodes,
  useProjects,
  useTargets,
  type MachineView,
  type MachinesConfig,
} from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import { useNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import { AddDevboxDialog } from "../devboxes/add-devbox-dialog";
import { DevboxRow, DevboxRowSkeleton } from "../devboxes/devbox-row";
import { isMachineTarget } from "../devboxes/devbox-utils";
import {
  AddDeviceDialog,
  ConnectedDeviceRows,
  PairingRequestsBanner,
} from "./devices-section";
import { MachineDetailSheet } from "./machine-detail-sheet";
import {
  availableProviders,
  describeLifecyclePolicy,
  pickDefaultSize,
  providerLabel,
  resolveDisplayStatus,
  resolveSizeOptions,
} from "./machine-model";
import { LineStrut } from "./machine-status";
import { SandboxRow, SandboxRowSkeleton } from "./sandbox-row";
import {
  formatMemoryInUse,
  sortByCreation,
  summarizeSandboxSizes,
  type SandboxSizeSummary,
} from "./sandbox-model";
import { useNow, useSkeletonCount } from "./use-live-ui";
import { useThreadLayout } from "../thread/use-thread-layout";

function SectionHeader({
  title,
  description,
  action,
}: {
  title: string;
  description: React.ReactNode;
  action?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex items-center justify-between gap-3 px-0.5">
      <div className="flex min-w-0 flex-col gap-0.5">
        <h2 className="text-label font-medium text-foreground">{title}</h2>
        <div className="text-caption text-muted-foreground-2">{description}</div>
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </div>
  );
}

function SectionActionButton({
  label,
  onClick,
}: {
  label: string;
  onClick: () => void;
}): React.JSX.Element {
  return (
    <button
      type="button"
      onClick={onClick}
      className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-lg border-[0.5px] border-border-2 bg-card px-2.5 text-[12px] font-medium text-foreground shadow-plate transition-colors outline-none hover:bg-secondary/75 focus-visible:ring-1 focus-visible:ring-ring/40"
    >
      <Plus className="size-3.5 text-muted-foreground-1" />
      <span>{label}</span>
    </button>
  );
}

const CARD_FRAME =
  "divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card";

/** Default size line for the Cloud header: "Large · 4 vCPU · 16 GB · 64 GB disk · Docker". */
function describeDefaultSandbox(config: MachinesConfig): string | undefined {
  const providers = availableProviders(config.providers);
  const provider =
    providers.find((p) => p.id === config.defaultProvider) ??
    providers.find((p) => p.isDefault) ??
    providers[0];
  const options = resolveSizeOptions(config.sizes, provider);
  const sizeId = pickDefaultSize(options);
  const size = config.sizes.find((s) => s.id === sizeId);
  if (!size) return undefined;
  const spec = `${size.label} · ${size.vcpu} vCPU · ${size.memoryGb} GB · ${size.diskGb} GB disk`;
  return provider ? `${spec} · ${providerLabel(provider.id)}` : spec;
}

/** Cloud section description: default sandbox spec and provider, then the lifecycle policy. */
function CloudDescription({ config }: { config?: MachinesConfig }): React.JSX.Element {
  if (!config) {
    return (
      <span aria-hidden="true" className="flex flex-col">
        <span className="flex items-center">
          <LineStrut className="text-caption" />
          <Skeleton className="h-3 w-64 rounded-[3px]" />
        </span>
        <span className="flex items-center">
          <LineStrut className="text-caption" />
          <Skeleton className="h-3 w-80 max-w-full rounded-[3px]" />
        </span>
      </span>
    );
  }
  const spec = describeDefaultSandbox(config);
  return (
    <span className="flex flex-col">
      <span className="truncate tabular-nums">
        {spec ? `Every cloud thread gets its own sandbox · ${spec}` : "Every cloud thread gets its own sandbox"}
      </span>
      <span className="tabular-nums">{describeLifecyclePolicy(config.policy)}.</span>
    </span>
  );
}

function SizeChip({
  summary,
  capGb,
}: {
  summary: SandboxSizeSummary;
  capGb?: number;
}): React.JSX.Element {
  return (
    <div
      data-slot="sandbox-size-chip"
      className="inline-flex h-7 items-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-card px-2.5 text-[12px] text-muted-foreground-1 tabular-nums"
    >
      <span className="font-medium text-foreground">{summary.label}</span>
      <span className="inline-flex items-center gap-1">
        <span aria-hidden="true" className="size-1.5 rounded-full bg-success" />
        <span>{summary.awake} awake</span>
      </span>
      <span className="inline-flex items-center gap-1">
        <span aria-hidden="true" className="size-1.5 rounded-full bg-muted-foreground-3" />
        <span>{summary.sleeping} asleep</span>
      </span>
      {summary.awakeMemoryGb > 0 && (
        <span className="text-muted-foreground-2">{formatMemoryInUse(summary.awakeMemoryGb, capGb)}</span>
      )}
    </div>
  );
}

function SizeChipSkeleton(): React.JSX.Element {
  return <Skeleton aria-hidden="true" className="h-7 w-48 rounded-lg" />;
}

/**
 * Machines: one sandbox per cloud thread (read-only overview: sizes, status, last checkpoint,
 * lifecycle timeline), always-on SSH devboxes, and your devices. Sandboxes are created with
 * their thread and deleted by archiving it; there is no "New" here.
 */
export function MachinesPage(): React.JSX.Element {
  const { machineId } = useParams<{ machineId?: string }>();
  const nav = useNavigation();
  const layout = useThreadLayout();
  const configQuery = useMachinesConfig();
  const machinesQuery = useMachines();
  const projectsQuery = useProjects();
  const accountQuery = useBillingAccount({ staleTime: 60_000, retry: false });
  const targetsQuery = useTargets();
  const nodesQuery = useNodes();

  const [addDevboxOpen, setAddDevboxOpen] = React.useState(false);
  const [addDeviceOpen, setAddDeviceOpen] = React.useState(false);

  const machines = React.useMemo(
    () =>
      sortByCreation(
        (machinesQuery.data ?? []).filter((m) => resolveDisplayStatus(m) !== "deleting"),
      ),
    [machinesQuery.data],
  );
  const machineSkeletons = useSkeletonCount("machines", machinesQuery.data?.length);
  const sizes = configQuery.data?.sizes ?? [];
  const projectNames = React.useMemo(
    () => new Map((projectsQuery.data ?? []).map((p) => [p.id, p.name])),
    [projectsQuery.data],
  );
  const summaries = React.useMemo(() => summarizeSandboxSizes(machines, sizes), [machines, sizes]);
  const memoryCapGb = accountQuery.data?.plan?.memoryCapGb;
  // A countdown is on screen only while some sandbox is idle (or a checkpoint age ticks).
  const ticking = machines.some((m) => {
    const status = resolveDisplayStatus(m);
    return status === "idle" || status === "active";
  });
  const now = useNow(1000, ticking);

  const devboxTargets = (targetsQuery.data ?? []).filter((t) => !isMachineTarget(t));
  const localTargets = devboxTargets.filter((t) => t.kind === "local");
  const remoteTargets = devboxTargets.filter((t) => t.kind === "ssh");
  const embeddedNode = (nodesQuery.data ?? []).find((n) => n.embedded);

  const openMachine = (machine: MachineView) => nav.push(`/machines/${machine.id}`);
  const closeMachine = () => nav.push("/machines");

  return (
    <div data-slot="machines-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar title="Machines" />

      <div ref={layout.containerRef} className="relative flex min-h-0 flex-1">
        <div className="min-h-0 min-w-0 flex-1 overflow-x-hidden overflow-y-auto px-4 py-6 sm:px-6 sm:py-8">
          <div className="mx-auto flex w-full max-w-3xl min-w-0 flex-col gap-8">
            {/* Cloud sandboxes: one per cloud thread */}
            <section className="flex flex-col gap-2.5">
              <SectionHeader
                title="Cloud sandboxes"
                description={<CloudDescription config={configQuery.data} />}
              />
              {machinesQuery.isLoading ? (
                <div className="flex flex-wrap gap-1.5 px-0.5">
                  <SizeChipSkeleton />
                </div>
              ) : summaries.length > 0 ? (
                <div className="flex flex-wrap gap-1.5 px-0.5">
                  {summaries.map((s) => (
                    <SizeChip key={s.sizeId} summary={s} capGb={memoryCapGb} />
                  ))}
                </div>
              ) : null}
              <div className={CARD_FRAME}>
                {machinesQuery.isLoading ? (
                  Array.from({ length: machineSkeletons }, (_, i) => <SandboxRowSkeleton key={i} />)
                ) : machinesQuery.isError && machines.length === 0 ? (
                  <EmptyMachines
                    title="Couldn't load cloud sandboxes"
                    body={machinesQuery.error?.message ?? "Try again in a moment."}
                  />
                ) : machines.length === 0 ? (
                  <EmptyMachines
                    title="No cloud sandboxes yet"
                    body="Start a thread on Cloud and it gets its own Linux sandbox with your project's environment. It sleeps when idle and costs nothing asleep; archiving the thread deletes it."
                  />
                ) : (
                  machines.map((machine) => (
                    <SandboxRow
                      key={machine.id}
                      machine={machine}
                      size={sizes.find((s) => s.id === machine.size)}
                      projectName={machine.projectId ? projectNames.get(machine.projectId) : undefined}
                      now={now}
                      selected={machine.id === machineId}
                      onOpen={() => openMachine(machine)}
                    />
                  ))
                )}
              </div>
            </section>

            {/* Always-on SSH devboxes */}
            <section className="flex flex-col gap-2.5">
              <SectionHeader
                title="SSH devboxes"
                description="Always on, never billed: your own remote hosts connected over SSH."
                action={
                  <SectionActionButton
                    label="Add SSH"
                    onClick={() => setAddDevboxOpen(true)}
                  />
                }
              />
              <div className={CARD_FRAME}>
                {targetsQuery.isLoading ? (
                  <DevboxRowSkeleton />
                ) : remoteTargets.length === 0 ? (
                  <div className="px-4 py-6 text-center text-caption text-muted-foreground-2">
                    No SSH devboxes yet.
                  </div>
                ) : (
                  remoteTargets.map((target) => <DevboxRow key={target.id} target={target} />)
                )}
              </div>
            </section>

            {/* Your devices (this computer + any connected machines) */}
            <section className="flex flex-col gap-2.5">
              <SectionHeader
                title="Your devices"
                description={
                  embeddedNode
                    ? `${embeddedNode.hostname} · ${embeddedNode.os}/${embeddedNode.arch} and any other machines connected to run threads locally.`
                    : "This computer and any other machines connected to run threads locally."
                }
                action={
                  <SectionActionButton
                    label="Add device"
                    onClick={() => setAddDeviceOpen(true)}
                  />
                }
              />
              <PairingRequestsBanner />
              <div className={CARD_FRAME}>
                {targetsQuery.isLoading ? (
                  <DevboxRowSkeleton />
                ) : localTargets.length === 0 ? (
                  <div className="flex items-center gap-3 px-4 py-3 text-caption text-muted-foreground-2">
                    <Laptop className="size-4 shrink-0" />
                    <span>Waiting for the local device…</span>
                  </div>
                ) : (
                  localTargets.map((target) => <DevboxRow key={target.id} target={target} />)
                )}
                <ConnectedDeviceRows />
              </div>
            </section>
          </div>
        </div>

        {machineId && (
          <MachineDetailSheet
            key={machineId}
            machineId={machineId}
            presentation={layout.mode}
            now={now}
            onClose={closeMachine}
          />
        )}
      </div>

      <AddDevboxDialog
        open={addDevboxOpen}
        onOpenChange={setAddDevboxOpen}
        defaultNodeId={embeddedNode?.id ?? nodesQuery.data?.[0]?.id}
      />
      <AddDeviceDialog open={addDeviceOpen} onOpenChange={setAddDeviceOpen} />
    </div>
  );
}

function EmptyMachines({
  title,
  body,
}: {
  title: string;
  body: string;
}): React.JSX.Element {
  return (
    <div className={cn("flex flex-col items-center gap-2 px-6 py-8 text-center")}>
      <Cloud className="size-6 text-muted-foreground-3" />
      <p className="text-caption font-medium text-foreground">{title}</p>
      <p className="max-w-md text-micro leading-relaxed text-muted-foreground-2">{body}</p>
    </div>
  );
}
