import * as React from "react";
import { useParams, useSearchParams } from "react-router-dom";
import { Cloud, Laptop, Plus, Server } from "lucide-react";
import {
  useDevices,
  useMachines,
  useMachinesConfig,
  useNodes,
  useTargets,
  type MachineView,
} from "@ton618/core";
import { Button, SettingsCard, SettingsSection, cn } from "@ton618/ui";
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
import { MachineCard, MachineCardSkeleton } from "./machine-card";
import { MachineDetailSheet } from "./machine-detail-sheet";
import { describeLifecyclePolicy, resolveDisplayStatus } from "./machine-model";
import { NewMachineDialog } from "./new-machine-dialog";
import { useNow, useSkeletonCount } from "./use-live-ui";
import { useThreadLayout } from "../thread/use-thread-layout";

function SectionActionButton({
  label,
  onClick,
}: {
  label: string;
  onClick: () => void;
}): React.JSX.Element {
  return (
    <Button type="button" variant="outline" size="sm" onClick={onClick} className="text-caption">
      <Plus className="size-3.5 text-muted-foreground-1" />
      <span>{label}</span>
    </Button>
  );
}

/**
 * Machines: cloud machines (lifecycle: sleep, wake, checkpoints), always-on SSH devboxes,
 * and your devices (this computer plus any connected workstations/servers).
 */
export function MachinesPage(): React.JSX.Element {
  const { machineId } = useParams<{ machineId?: string }>();
  const nav = useNavigation();
  const layout = useThreadLayout();
  const configQuery = useMachinesConfig();
  const machinesQuery = useMachines();
  const targetsQuery = useTargets();
  const nodesQuery = useNodes();
  const devicesQuery = useDevices();

  const [newMachineOpen, setNewMachineOpen] = React.useState(false);
  const [addDevboxOpen, setAddDevboxOpen] = React.useState(false);
  const [addDeviceOpen, setAddDeviceOpen] = React.useState(false);
  // `/devices?pair=CODE` (the link `ton618-daemon pair` prints) opens that approval.
  const [searchParams] = useSearchParams();
  // `/devices?approve=code` (what a multi-tenant server prints, TON-121) opens the code dialog.
  const pairCode = searchParams.get("pair") ?? (searchParams.get("approve") === "code" ? "" : null);

  const machines = machinesQuery.data ?? [];
  const machineSkeletons = useSkeletonCount("machines", machinesQuery.data?.length);
  const sizes = configQuery.data?.sizes ?? [];
  const policy = configQuery.data?.policy;
  const policyLine = policy ? describeLifecyclePolicy(policy) : "";
  // Machines off on this server (prod today): one quiet line, no New action, no empty table.
  const machinesOff = configQuery.data?.enabled === false && machines.length === 0;
  // A countdown is on screen only while some machine is idle or kept awake.
  const ticking = machines.some((m) => {
    const status = resolveDisplayStatus(m);
    return status === "idle" || status === "active";
  });
  const now = useNow(1000, ticking);

  const devboxTargets = (targetsQuery.data ?? []).filter((t) => !isMachineTarget(t));
  const localTargets = devboxTargets.filter((t) => t.kind === "local");
  const remoteTargets = devboxTargets.filter((t) => t.kind === "ssh");
  const embeddedNode = (nodesQuery.data ?? []).find((n) => n.embedded);
  const pairedDevices = (devicesQuery.data ?? []).filter((d) => !d.revokedAt);
  // Paired devices are listed by ConnectedDeviceRows; their own targets would list them twice.
  const pairedNodeIds = new Set(pairedDevices.map((d) => d.nodeId));
  const ownTargets = localTargets.filter((t) => !pairedNodeIds.has(t.nodeId));
  const noDevice =
    !targetsQuery.isLoading && !devicesQuery.isLoading && ownTargets.length === 0 && pairedDevices.length === 0;

  const openMachine = (machine: MachineView) => nav.push(`/devices/${machine.id}`);
  const closeMachine = () => nav.push("/devices");

  return (
    <div data-slot="machines-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar title="Devices" />

      <div ref={layout.containerRef} className="relative flex min-h-0 flex-1">
        <div className="min-h-0 min-w-0 flex-1 overflow-x-hidden overflow-y-auto px-4 py-5 sm:px-6 sm:py-6">
          <div className="mx-auto flex w-full max-w-4xl min-w-0 flex-col gap-6">
            {/* Cloud machines */}
            <SettingsSection
              title="Cloud machines"
              count={machines.length > 0 ? machines.length : undefined}
              description={
                machinesOff
                  ? "Linux boxes that sleep when idle and wake on the next message."
                  : policyLine
                    ? `${policyLine}.`
                    : "Sleep when idle and wake on the next message. You pay only while awake."
              }
              action={
                machinesOff ? undefined : (
                  <SectionActionButton
                    label="New"
                    onClick={() => setNewMachineOpen(true)}
                  />
                )
              }
            >
              {machinesOff ? (
                <div
                  data-slot="machines-off"
                  className="flex items-center justify-center gap-2 rounded-[var(--radius-card)] border border-dashed border-border-2 px-4 py-5 text-caption text-muted-foreground-2"
                >
                  <Cloud className="size-3.5 shrink-0 text-muted-foreground-3" />
                  <span>Cloud machines are turned off on this server.</span>
                </div>
              ) : (
              <SettingsCard>
                {machinesQuery.isLoading ? (
                  Array.from({ length: machineSkeletons }, (_, i) => (
                    <MachineCardSkeleton key={i} />
                  ))
                ) : machinesQuery.isError && machines.length === 0 ? (
                  <EmptyMachines
                    title="Couldn't load cloud machines"
                    body={machinesQuery.error?.message ?? "Try again in a moment."}
                  />
                ) : machines.length === 0 ? (
                  <EmptyMachines
                    title="No cloud machines yet"
                    body="A cloud machine gives a thread its own Linux box with your project's environment. It sleeps when idle and costs nothing asleep."
                    action={
                      <Button size="xs" variant="outline" onClick={() => setNewMachineOpen(true)}>
                        <Plus className="size-3" />
                        <span>New cloud machine</span>
                      </Button>
                    }
                  />
                ) : (
                  machines.map((machine) => (
                    <MachineCard
                      key={machine.id}
                      machine={machine}
                      size={sizes.find((s) => s.id === machine.size)}
                      now={now}
                      selected={machine.id === machineId}
                      onOpen={() => openMachine(machine)}
                    />
                  ))
                )}
              </SettingsCard>
              )}
            </SettingsSection>

            {/* Always-on SSH devboxes */}
            <SettingsSection
              title="SSH devboxes"
              count={remoteTargets.length > 0 ? remoteTargets.length : undefined}
              description="Always on, never billed: your own remote hosts connected over SSH."
              action={
                <SectionActionButton
                  label="Add SSH"
                  onClick={() => setAddDevboxOpen(true)}
                />
              }
            >
              {targetsQuery.isLoading ? (
                <SettingsCard>
                  <DevboxRowSkeleton />
                </SettingsCard>
              ) : remoteTargets.length === 0 ? (
                <div className="flex items-center justify-center gap-2 rounded-[var(--radius-card)] border border-dashed border-border-2 px-4 py-5 text-caption text-muted-foreground-2">
                  <Server className="size-3.5 shrink-0 text-muted-foreground-3" />
                  <span>No SSH devboxes yet.</span>
                </div>
              ) : (
                <SettingsCard>
                  {remoteTargets.map((target) => (
                    <DevboxRow key={target.id} target={target} />
                  ))}
                </SettingsCard>
              )}
            </SettingsSection>

            {/* Your devices (this computer + any connected machines) */}
            <SettingsSection
              title="Your devices"
              count={
                ownTargets.length + pairedDevices.length > 0
                  ? ownTargets.length + pairedDevices.length
                  : undefined
              }
              description={
                embeddedNode
                  ? `${embeddedNode.hostname} · ${embeddedNode.os}/${embeddedNode.arch} and your other computers.`
                  : "Your own computers. Threads run with their files and tools."
              }
              action={
                <SectionActionButton
                  label="Add a device"
                  onClick={() => setAddDeviceOpen(true)}
                />
              }
            >
              <PairingRequestsBanner focusCode={pairCode} />
              {noDevice ? (
                <NoDeviceRow onAddDevice={() => setAddDeviceOpen(true)} />
              ) : (
                <SettingsCard>
                  {targetsQuery.isLoading ? (
                    <DevboxRowSkeleton />
                  ) : (
                    ownTargets.map((target) => <DevboxRow key={target.id} target={target} />)
                  )}
                  <ConnectedDeviceRows />
                </SettingsCard>
              )}
            </SettingsSection>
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

      <NewMachineDialog open={newMachineOpen} onOpenChange={setNewMachineOpen} />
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
  action,
}: {
  title: string;
  body: string;
  action?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className={cn("flex flex-col items-center gap-2 px-6 py-8 text-center")}>
      <Cloud className="size-6 text-muted-foreground-3" />
      <p className="text-caption font-medium text-foreground">{title}</p>
      <p className="max-w-md text-micro leading-relaxed text-muted-foreground-2">{body}</p>
      {action}
    </div>
  );
}

/**
 * No device yet: one quiet line (same footprint as "No SSH devboxes yet."); the line itself
 * opens Add a device, like the section's own button.
 */
export function NoDeviceRow({ onAddDevice }: { onAddDevice: () => void }): React.JSX.Element {
  return (
    <button
      type="button"
      data-slot="no-device"
      onClick={onAddDevice}
      className="flex w-full cursor-pointer items-center justify-center gap-2 rounded-[var(--radius-card)] border border-dashed border-border-2 px-4 py-5 text-caption text-muted-foreground-2 transition-colors hover:border-border-3 hover:text-foreground"
    >
      <Laptop className="size-3.5 shrink-0 text-muted-foreground-3" />
      <span>No devices yet. Add your computer to run threads on it.</span>
    </button>
  );
}
