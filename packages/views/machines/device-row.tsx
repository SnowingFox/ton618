import * as React from "react";
import { KeyRound, Laptop, MoreHorizontal, Server, Trash2 } from "lucide-react";
import {
  useDevices,
  useRevokeDevice,
  useUpdateDevice,
  useUpdateDeviceDaemon,
  type PairedDevice,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  SetupState,
  SetupStateAction,
  SetupStateDot,
  Skeleton,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import {
  deviceRowView,
  deviceUpdateView,
  displayVersion,
  sshHostAddress,
  type DeviceRowView,
} from "./add-device-model";
import {
  ACCESS_HELP,
  AccessToggle,
  useCanManageDevice,
  useCanShareDevices,
} from "./device-access-controls";
import { deviceOfflineHint } from "./device-offline-hint";
import { LineStrut } from "./machine-status";
import { SshKeyForm } from "./ssh-host-form";
import { useSkeletonCount } from "./use-live-ui";

/** Connected remote devices rendered as rows inside the unified "Your devices" card. */
export function ConnectedDeviceRows(): React.JSX.Element | null {
  const devicesQuery = useDevices();
  const devices = (devicesQuery.data ?? []).filter((d) => !d.revokedAt);
  const skeletons = useSkeletonCount(
    "devices",
    devicesQuery.data ? devices.length : undefined,
    0,
    4,
    0,
  );

  if (devicesQuery.isLoading) {
    return skeletons > 0 ? (
      <>
        {Array.from({ length: skeletons }, (_, i) => (
          <DeviceRowSkeleton key={i} />
        ))}
      </>
    ) : null;
  }
  if (devices.length === 0) return null;
  return (
    <>
      {devices.map((device) => (
        <DeviceRow key={device.nodeId} device={device} />
      ))}
    </>
  );
}

/** @deprecated Use ConnectedDeviceRows + AddDeviceDialog inside the unified Your devices section. */
export function PairedDevicesList(): React.JSX.Element {
  return (
    <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
      <ConnectedDeviceRows />
    </div>
  );
}

/** The one way back for an offline device: open the desktop app there, or start the service. */
function DeviceFix({
  fix,
  onAddKey,
}: {
  fix: NonNullable<DeviceRowView["fix"]>;
  onAddKey?: () => void;
}): React.JSX.Element {
  if (fix.kind === "open_app") {
    return <span className="text-muted-foreground-1">{fix.label}</span>;
  }
  if (fix.kind === "add_key") {
    return <SetupStateAction onClick={onAddKey}>{fix.label}</SetupStateAction>;
  }
  return (
    <SetupStateAction
      title="Copy the command to run on that computer"
      onClick={() =>
        void copyText(fix.command).then((ok) => {
          if (ok) toast.success("Copied ton618-daemon start");
        })
      }
      className="font-mono text-[11.5px] font-normal"
    >
      {fix.command}
    </SetupStateAction>
  );
}

/**
 * The device's daemon version and, when there is news, its quiet update line (TON-198):
 * "v0.2.1 · Update available · v0.2.2  Update now", "Updating to v0.2.2…", "Updated to v0.2.2".
 * Update now is a ghost action for whoever may manage the device (owner, or an admin for shared).
 */
function DeviceUpdateLine({ device, canManage }: { device: PairedDevice; canManage: boolean }): React.JSX.Element | null {
  const updateDaemon = useUpdateDeviceDaemon();
  const view = deviceUpdateView(device);
  if (!view) return null;
  const withAction = view.action && canManage;
  const latest = displayVersion(device.update?.latest || device.update?.version);
  const run = () =>
    updateDaemon.mutate(device.nodeId, {
      onSuccess: () => toast.success(`${device.name} is updating`),
      onError: (err) => toast.error(err.message),
    });
  const actionTitle = "Check for the new version now. It restarts on it once no agent is running there.";
  return (
    <>
      {/* Phones: the address is hidden while there is news, so the line starts here. */}
      <span aria-hidden="true" className="max-sm:hidden"> · </span>
      <span
        data-slot="device-update"
        title={view.title}
        className={cn(
          "font-sans",
          view.busy && "ton-shimmer",
          view.tone === "warn" ? "text-warning-fg" : "text-muted-foreground-1",
          // Phones: only room for one thing, the action when there is one.
          withAction && "max-sm:hidden",
        )}
      >
        {view.text}
      </span>
      {withAction && (
        <>
          <span aria-hidden="true" className="max-sm:hidden">{"  "}</span>
          <SetupStateAction
            className="font-sans text-micro max-sm:hidden"
            disabled={updateDaemon.isPending}
            title={actionTitle}
            onClick={run}
          >
            {updateDaemon.isPending ? "Asking…" : "Update now"}
          </SetupStateAction>
          <SetupStateAction
            className="font-sans text-micro sm:hidden"
            disabled={updateDaemon.isPending}
            title={`${view.text}. ${actionTitle}`}
            onClick={run}
          >
            {updateDaemon.isPending ? "Asking…" : latest ? `Update to ${latest}` : "Update now"}
          </SetupStateAction>
        </>
      )}
    </>
  );
}

function DeviceRow({ device }: { device: PairedDevice }): React.JSX.Element {
  const update = useUpdateDevice();
  const canShare = useCanShareDevices();
  const canManage = useCanManageDevice(device);
  const revoke = useRevokeDevice();
  const [confirmOpen, setConfirmOpen] = React.useState(false);
  const [keyOpen, setKeyOpen] = React.useState(false);
  const isSsh = device.kind === "ssh";
  const view = deviceRowView(
    device,
    deviceOfflineHint(device),
    device.lastSeenAt ? formatRelativeTimeAgo(device.lastSeenAt) : undefined,
  );

  return (
    <div data-slot="device-row" data-kind={device.kind} className="flex items-center gap-3 px-4 py-3">
      <span
        className={cn(
          "flex size-8 shrink-0 items-center justify-center text-muted-foreground-2 transition-opacity",
          isSsh && device.ssh?.needsKey && "opacity-60",
        )}
      >
        {device.kind === "pool" || isSsh ? <Server className="size-4" /> : <Laptop className="size-4" />}
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate text-label font-medium text-foreground">{device.name}</span>
          <SetupState
            size="caption"
            state={view.state}
            label={view.label}
            detail={view.detail}
            title={
              view.fragile
                ? "Runs in a terminal: it stops when that terminal closes, on logout or reboot. Pair it again to install the background service."
                : undefined
            }
            action={view.fix ? <DeviceFix fix={view.fix} onAddKey={() => setKeyOpen(true)} /> : undefined}
            className="min-w-0 max-sm:hidden"
          />
          <SetupStateDot state={view.state} className="sm:hidden" />
        </div>
        <div className="truncate font-mono text-micro text-muted-foreground-2">
          {isSsh ? (
            view.fix?.kind === "add_key" ? (
              <>
                {/* Phones: the state line is hidden, so the one action takes the address's place. */}
                <SetupStateAction
                  className="font-sans text-micro sm:hidden"
                  title={view.label}
                  onClick={() => setKeyOpen(true)}
                >
                  {view.fix.label}
                </SetupStateAction>
                <span className="max-sm:hidden">{sshHostAddress(device.ssh) || device.hostname}</span>
              </>
            ) : (
              sshHostAddress(device.ssh) || device.hostname
            )
          ) : (
            <>
              <span className={cn(deviceUpdateView(device) && "max-sm:hidden")}>
                {device.hostname} · {device.os}/{device.arch}
                {device.version && <> · {displayVersion(device.version)}</>}
              </span>
              <DeviceUpdateLine device={device} canManage={canManage} />
            </>
          )}
        </div>
      </div>
      <div title={ACCESS_HELP}>
        <AccessToggle
          value={device.access}
          disabled={update.isPending || device.kind === "pool"}
          sharedDisabled={!canShare}
          onChange={(access) =>
            update.mutate(
              { nodeId: device.nodeId, patch: { access } },
              {
                onSuccess: () =>
                  toast.success(
                    `${device.name} is now ${access === "shared" ? "shared" : "personal"}`,
                  ),
                onError: (err) => toast.error(err.message),
              },
            )
          }
        />
      </div>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={`More actions for ${device.name}`}
            />
          }
        >
          <MoreHorizontal className="size-3.5" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-44">
          {isSsh && (
            <DropdownMenuItem onClick={() => setKeyOpen(true)}>
              <KeyRound className="size-3.5" />
              <span>{device.ssh?.needsKey ? "Add key" : "Replace key"}</span>
            </DropdownMenuItem>
          )}
          <DropdownMenuItem variant="destructive" onClick={() => setConfirmOpen(true)}>
            <Trash2 className="size-3.5" />
            <span>{isSsh ? "Remove" : "Revoke"}</span>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      {isSsh && (
        <Dialog open={keyOpen} onOpenChange={setKeyOpen}>
          <DialogContent className="grid-cols-[minmax(0,1fr)] sm:max-w-[440px]">
            <DialogHeader>
              <DialogTitle>
                {device.ssh?.needsKey ? "Add key" : "Replace key"} · {device.name}
              </DialogTitle>
              <DialogDescription>Only this key is used to connect.</DialogDescription>
            </DialogHeader>
            <SshKeyForm
              device={device}
              onDone={() => setKeyOpen(false)}
              onCancel={() => setKeyOpen(false)}
            />
          </DialogContent>
        </Dialog>
      )}

      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>
              {isSsh ? "Remove" : "Revoke"} {device.name}?
            </DialogTitle>
            <DialogDescription>
              {isSsh
                ? "Its stored key is deleted. Threads on it move to your default device."
                : "The device is disconnected and its token stops working. Threads on it wait until it is paired again."}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" size="sm" onClick={() => setConfirmOpen(false)}>
              Cancel
            </Button>
            <Button
              variant="destructive"
              size="sm"
              disabled={revoke.isPending}
              onClick={() =>
                revoke.mutate(device.nodeId, {
                  onSuccess: () => {
                    setConfirmOpen(false);
                    toast.success(`${isSsh ? "Removed" : "Revoked"} ${device.name}`);
                  },
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              {revoke.isPending ? (isSsh ? "Removing…" : "Revoking…") : isSsh ? "Remove" : "Revoke"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function DeviceRowSkeleton(): React.JSX.Element {
  return (
    <div data-slot="device-row-skeleton" className="flex items-center gap-3 px-4 py-3" aria-hidden="true">
      <Skeleton className="mx-2 size-4 shrink-0 rounded-[4px]" />
      <div className="min-w-0 flex-1">
        <div className="flex items-center">
          <LineStrut className="text-label" />
          <Skeleton className="h-3.5 w-36 rounded-[3px]" />
        </div>
        <div className="flex items-center">
          <LineStrut className="font-mono text-micro" />
          <Skeleton className="h-3 w-48 rounded-[3px]" />
        </div>
      </div>
      <Skeleton className="h-7 w-[124px] rounded-md" />
      <Skeleton className="size-[var(--button-height-xs)] rounded-md" />
    </div>
  );
}
