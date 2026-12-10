import * as React from "react";
import { useParams } from "react-router-dom";
import { Cloud, Laptop, Plus, Server } from "lucide-react";
import {
  useMachines,
  useMachinesConfig,
  useNodes,
  useTargets,
  type MachineView,
} from "@ton618/core";
import { Button, cn } from "@ton618/ui";
import { useNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import { AddDevboxDialog } from "../devboxes/add-devbox-dialog";
import { DevboxRow, DevboxRowSkeleton } from "../devboxes/devbox-row";
import { isMachineTarget } from "../devboxes/devbox-utils";
import { PairedDevicesList, PairingRequestsBanner } from "./devices-section";
import { MachineCard, MachineCardSkeleton } from "./machine-card";
import { MachineDetailSheet } from "./machine-detail-sheet";
import { describeLifecyclePolicy, resolveDisplayStatus } from "./machine-model";
import { NewMachineDialog } from "./new-machine-dialog";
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
    <div className="flex items-end justify-between gap-3 px-0.5">
      <div className="flex min-w-0 flex-col gap-0.5">
        <h2 className="text-label font-medium text-foreground">{title}</h2>
        <p className="text-caption text-muted-foreground-2">{description}</p>
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </div>
  );
}

const CARD_FRAME =
  "divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card";

/**
 * Machines: cloud machines (lifecycle: sleep, wake, checkpoints) above always-on devboxes
 * (SSH / Docker targets, paired devices, this computer) that never sleep and are not billed.
 */
export function MachinesPage(): React.JSX.Element {
  const { machineId } = useParams<{ machineId?: string }>();
  const nav = useNavigation();
  const layout = useThreadLayout();
  const configQuery = useMachinesConfig();
  const machinesQuery = useMachines();
  const targetsQuery = useTargets();
  const nodesQuery = useNodes();

  const [newMachineOpen, setNewMachineOpen] = React.useState(false);
  const [addDevboxOpen, setAddDevboxOpen] = React.useState(false);

  const machines = machinesQuery.data ?? [];
  const machineSkeletons = useSkeletonCount("machines", machinesQuery.data?.length);
  const sizes = configQuery.data?.sizes ?? [];
  const policy = configQuery.data?.policy;
  // A countdown is on screen only while some machine is idle or kept awake.
  const ticking = machines.some((m) => {
    const status = resolveDisplayStatus(m);
    return status === "idle" || status === "active";
  });
  const now = useNow(1000, ticking);

  const devboxTargets = (targetsQuery.data ?? []).filter((t) => !isMachineTarget(t));
  const localTargets = devboxTargets.filter((t) => t.kind === "local");
  const remoteTargets = devboxTargets.filter((t) => t.kind !== "local");
  const embeddedNode = (nodesQuery.data ?? []).find((n) => n.embedded);

  const openMachine = (machine: MachineView) => nav.push(`/machines/${machine.id}`);
  const closeMachine = () => nav.push("/machines");

  return (
    <div data-slot="machines-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar
        title="Machines"
        actions={
          <>
            <Button size="sm" variant="ghost" onClick={() => setAddDevboxOpen(true)}>
              <Server className="size-3.5" />
              <span className="max-sm:hidden">Add SSH devbox</span>
            </Button>
            <Button size="sm" onClick={() => setNewMachineOpen(true)}>
              <Plus className="size-3.5" />
              <span>New cloud machine</span>
            </Button>
          </>
        }
      />

      <div ref={layout.containerRef} className="relative flex min-h-0 flex-1">
        <div className="min-h-0 min-w-0 flex-1 overflow-x-hidden overflow-y-auto px-4 py-6 sm:px-6 sm:py-8">
          <div className="mx-auto flex w-full max-w-3xl min-w-0 flex-col gap-8">
            {/* Cloud machines */}
            <section className="flex flex-col gap-2.5">
              <SectionHeader
                title="Cloud machines"
                description={
                  policy
                    ? `${describeLifecyclePolicy(policy)}.`
                    : "Sleep when idle and wake on the next message. You pay only while awake."
                }
              />
              <div className={CARD_FRAME}>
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
              </div>
            </section>

            {/* Always-on devboxes */}
            <section className="flex flex-col gap-2.5">
              <SectionHeader
                title="Devboxes"
                description="Always on, never billed: SSH hosts and Docker containers you connect yourself."
                action={
                  <button
                    type="button"
                    onClick={() => setAddDevboxOpen(true)}
                    className="cursor-pointer text-caption text-muted-foreground-2 underline-offset-4 transition-colors hover:text-foreground hover:underline"
                  >
                    Add SSH devbox
                  </button>
                }
              />
              <div className={CARD_FRAME}>
                {targetsQuery.isLoading ? (
                  <DevboxRowSkeleton />
                ) : remoteTargets.length === 0 ? (
                  <div className="px-4 py-6 text-center text-caption text-muted-foreground-2">
                    No SSH or Docker devboxes yet.
                  </div>
                ) : (
                  remoteTargets.map((target) => <DevboxRow key={target.id} target={target} />)
                )}
              </div>
            </section>

            <section className="flex flex-col gap-2.5">
              <SectionHeader
                title="Paired devices"
                description={
                  <>
                    Laptops, build servers and VPS pools running{" "}
                    <code className="font-mono">ton618-daemon</code>.
                  </>
                }
              />
              {/* Next to the device list and the pairing help: the code shows up where it was asked for. */}
              <PairingRequestsBanner />
              <PairedDevicesList />
            </section>

            <section className="flex flex-col gap-2.5">
              <SectionHeader
                title="This computer"
                description={
                  embeddedNode
                    ? `${embeddedNode.hostname} · ${embeddedNode.os}/${embeddedNode.arch}${embeddedNode.version ? ` · v${embeddedNode.version}` : ""}`
                    : "The node built into this Ton618 server."
                }
              />
              <div className={CARD_FRAME}>
                {targetsQuery.isLoading ? (
                  <DevboxRowSkeleton />
                ) : localTargets.length === 0 ? (
                  <div className="flex items-center gap-3 px-4 py-3 text-caption text-muted-foreground-2">
                    <Laptop className="size-4 shrink-0" />
                    <span>Waiting for the local node…</span>
                  </div>
                ) : (
                  localTargets.map((target) => <DevboxRow key={target.id} target={target} />)
                )}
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

      <NewMachineDialog open={newMachineOpen} onOpenChange={setNewMachineOpen} />
      <AddDevboxDialog
        open={addDevboxOpen}
        onOpenChange={setAddDevboxOpen}
        defaultNodeId={embeddedNode?.id ?? nodesQuery.data?.[0]?.id}
      />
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
