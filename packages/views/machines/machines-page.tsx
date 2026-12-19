import * as React from "react";
import { useSearchParams } from "react-router-dom";
import { ChevronRight, Cloud, Laptop, Plus } from "lucide-react";
import { useCloudConfig, useDevices, useNodes, useTargets } from "@ton618/core";
import { Button, SettingsCard, SettingsSection, Skeleton } from "@ton618/ui";
import { AppLink } from "../navigation";
import { TopBar } from "../shell/topbar";
import { DevboxRow, DevboxRowSkeleton } from "../devboxes/devbox-row";
import { isMachineTarget } from "../devboxes/devbox-utils";
import { CloudSizePicker } from "../cloud/cloud-size-picker";
import {
  AddDeviceDialog,
  ConnectedDeviceRows,
  PairingRequestsBanner,
} from "./devices-section";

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
 * Devices: one quiet Cloud row (size and link to Cloud history) and your devices
 * (this computer, connected computers and SSH hosts, TON-160: one list, one Add a device). Cloud
 * machines are operator-only since TON-204 and are not listed here.
 */
export function MachinesPage(): React.JSX.Element {
  const targetsQuery = useTargets();
  const nodesQuery = useNodes();
  const devicesQuery = useDevices();

  const [addDeviceOpen, setAddDeviceOpen] = React.useState(false);
  // `/devices?pair=CODE` (the link `ton618-daemon pair` prints) opens that approval.
  const [searchParams] = useSearchParams();
  // `/devices?approve=code` (what a multi-tenant server prints, TON-121) opens the code dialog.
  const pairCode = searchParams.get("pair") ?? (searchParams.get("approve") === "code" ? "" : null);

  const devboxTargets = (targetsQuery.data ?? []).filter((t) => !isMachineTarget(t) && t.kind !== "cloud");
  // SSH hosts are device rows (ConnectedDeviceRows) since TON-160; their targets aren't listed.
  const localTargets = devboxTargets.filter((t) => t.kind === "local");
  const embeddedNode = (nodesQuery.data ?? []).find((n) => n.embedded);
  const pairedDevices = (devicesQuery.data ?? []).filter((d) => !d.revokedAt);
  // Paired devices are listed by ConnectedDeviceRows; their own targets would list them twice.
  const pairedNodeIds = new Set(pairedDevices.map((d) => d.nodeId));
  const ownTargets = localTargets.filter((t) => !pairedNodeIds.has(t.nodeId));
  const noDevice =
    !targetsQuery.isLoading && !devicesQuery.isLoading && ownTargets.length === 0 && pairedDevices.length === 0;

  return (
    <div data-slot="machines-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar title="Devices" />

      <div className="relative flex min-h-0 flex-1">
        <div className="min-h-0 min-w-0 flex-1 overflow-x-hidden overflow-y-auto px-4 py-5 sm:px-6 sm:py-6">
          <div className="mx-auto flex w-full max-w-4xl min-w-0 flex-col gap-6">
            <CloudDevicesRow />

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
      </div>

      <AddDeviceDialog open={addDeviceOpen} onOpenChange={setAddDeviceOpen} />
    </div>
  );
}

/** Size and History are separate targets, never a button nested inside a link. */
export function CloudDevicesRow(): React.JSX.Element {
  const { data: config, isLoading, isError } = useCloudConfig();
  return (
    <div
      data-slot="devices-cloud-row"
      data-enabled={config?.enabled}
      className="flex h-12 min-w-0 items-center gap-2 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-3.5 shadow-card"
    >
      <span className="mr-1 inline-flex size-7 shrink-0 items-center justify-center rounded-[6px] border-[0.5px] border-border-1 bg-secondary/50 text-muted-foreground-1">
        <Cloud className="size-3.5" strokeWidth={1.75} />
      </span>
      <span className="text-label font-medium text-foreground">Cloud</span>
      <span aria-hidden className="text-muted-foreground-3">·</span>
      {isLoading ? (
        <>
          <Skeleton className="h-3.5 w-10 rounded-[3px]" />
          <Skeleton className="ml-auto h-3.5 w-14 rounded-[3px]" />
        </>
      ) : config?.enabled ? (
        <>
          <CloudSizePicker config={config} />
          {config.provider && !config.provider.available && (
            <span className="inline-flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
              <span aria-hidden className="text-muted-foreground-3">·</span>
              <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-warning-fg/60" />
              <span className="truncate">{config.provider.problem || "Unavailable"}</span>
            </span>
          )}
          <AppLink
            to="/devices/cloud"
            className="ml-auto inline-flex h-8 shrink-0 items-center gap-0.5 rounded-md px-1 text-caption text-muted-foreground-2 outline-none transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
          >
            History
            <ChevronRight className="size-3.5" />
          </AppLink>
        </>
      ) : (
        <span className="truncate text-caption text-muted-foreground-2">{isError ? "Unavailable" : "Not set up"}</span>
      )}
    </div>
  );
}

/**
 * No device yet: one quiet line; the line itself opens Add a device, like the section's own
 * button.
 */
export function NoDeviceRow({ onAddDevice }: { onAddDevice: () => void }): React.JSX.Element {
  return (
    <Button variant="ghost"
      type="button"
      data-slot="no-device"
      onClick={onAddDevice}
      className="flex w-full cursor-pointer items-center justify-center gap-2 rounded-[var(--radius-card)] border border-dashed border-border-2 px-4 py-5 text-caption text-muted-foreground-2 transition-colors hover:border-border-3 hover:text-foreground"
    >
      <Laptop className="size-3.5 shrink-0 text-muted-foreground-3" />
      <span>No devices yet. Add your computer to run threads on it.</span>
    </Button>
  );
}
