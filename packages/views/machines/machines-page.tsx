import * as React from "react";
import { useSearchParams } from "react-router-dom";
import { ChevronRight, Cloud, Laptop, Plus } from "lucide-react";
import { isAdminPrincipal, useCloudConfig, useDevices, useNodes, useTargets, useWhoAmI } from "@ton618/core";
import { Button, SettingsCard, SettingsSection, Skeleton, cn } from "@ton618/ui";
import { AppLink } from "../navigation";
import { TopBar } from "../shell/topbar";
import { DevboxRow, DevboxRowSkeleton } from "../devboxes/devbox-row";
import { isMachineTarget } from "../devboxes/devbox-utils";
import { cloudDevicesRow } from "../cloud/cloud-model";
import { CloudSizeSection } from "../cloud/cloud-size-section";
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
 * Devices: one quiet Cloud row (provider, running count, link to Cloud history) and your devices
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
            <div className="flex flex-col gap-3">
              <CloudDevicesRow />
              <CloudSizeSection />
            </div>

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

/**
 * The one quiet Cloud row (TON-204, design §8.2): "☁ Cloud   E2B · 2 running   History ›". No zero
 * counts; "Not set up" when the server has no provider (admins get a pointer to the operator
 * docs). The whole row opens Cloud history. Same height while loading.
 */
export function CloudDevicesRow(): React.JSX.Element {
  const configQuery = useCloudConfig();
  const whoami = useWhoAmI();
  const view = cloudDevicesRow(configQuery.data);
  const isAdmin = isAdminPrincipal(whoami.data);
  const loading = configQuery.isLoading;

  const body = (
    <>
      <span className="inline-flex size-7 shrink-0 items-center justify-center rounded-[6px] border-[0.5px] border-border-1 bg-secondary/50 text-muted-foreground-1">
        <Cloud className="size-3.5" strokeWidth={1.75} />
      </span>
      <span className="w-20 shrink-0 text-label font-medium text-foreground">Cloud</span>
      {loading ? (
        <Skeleton className="h-3.5 w-28 rounded-[3px]" />
      ) : (
        <span className="flex min-w-0 flex-1 items-center gap-2 text-caption text-muted-foreground-2">
          <span className="truncate tabular-nums">{view.summary}</span>
          {view.problem && (
            <>
              <span aria-hidden className="text-muted-foreground-3">·</span>
              <span className="inline-flex min-w-0 items-center gap-1.5">
                <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-warning-fg/60" />
                <span className="truncate">{view.problem}</span>
              </span>
            </>
          )}
          {!view.enabled && isAdmin && (
            <>
              <span aria-hidden className="text-muted-foreground-3">·</span>
              <span className="truncate text-muted-foreground-3">Set TON618_CLOUD_PROVIDER to turn it on</span>
            </>
          )}
        </span>
      )}
      {(view.enabled || loading) && (
        <span className="ml-auto inline-flex shrink-0 items-center gap-0.5 text-caption text-muted-foreground-2 transition-colors group-hover/cloud:text-foreground">
          History
          <ChevronRight className="size-3.5" />
        </span>
      )}
    </>
  );

  const rowClass =
    "group/cloud flex h-12 w-full min-w-0 items-center gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-3.5 shadow-card outline-none";
  return view.enabled || loading ? (
    <AppLink
      to="/devices/cloud"
      data-slot="devices-cloud-row"
      className={cn(rowClass, "cursor-pointer transition-colors duration-100 hover:bg-row-hover focus-visible:ring-2 focus-visible:ring-ring/25")}
    >
      {body}
    </AppLink>
  ) : (
    <div data-slot="devices-cloud-row" data-enabled="false" className={rowClass}>
      {body}
    </div>
  );
}

/**
 * No device yet: one quiet line; the line itself opens Add a device, like the section's own
 * button.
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
