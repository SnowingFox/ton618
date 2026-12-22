/**
 * Building blocks of the Device settings drawer (TON-331, Capy two-tier settings): a header with
 * the device's badge and live status, quiet section labels over hairline cards, and compact
 * label/value fact rows.
 */
import * as React from "react";
import { useUpdateDeviceDaemon, type PairedDevice } from "@ton618/core";
import {
  Button,
  SettingsCard,
  SideSheetBack,
  SideSheetClose,
  SideSheetHeader,
  cn,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { DeviceAddedAgain } from "./device-added-again";
import { deviceRowView, deviceUpdateView, displayVersion, sshHostAddress } from "./add-device-model";
import { DeviceKindBadge, DeviceStatus, deviceKindOf } from "./device-badges";
import { deviceOfflineHint } from "./device-offline-hint";
import { osLabel } from "./device-pairing";

export function DeviceSheetHeader({
  title,
  device,
}: {
  title: string;
  device?: PairedDevice;
}): React.JSX.Element {
  const status = device ? deviceRowView(device, null) : null;
  return (
    <SideSheetHeader className="min-h-14 items-center gap-2.5 px-4 py-2.5">
      <SideSheetBack />
      {device && <DeviceKindBadge kind={deviceKindOf(device)} size="lg" />}
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-medium text-foreground">{title}</span>
        {device && status ? (
          <DeviceStatus online={device.online} label={status.label} />
        ) : (
          title !== "Device settings" && <span className="text-caption text-muted-foreground-2">Device settings</span>
        )}
      </span>
      <SideSheetClose />
    </SideSheetHeader>
  );
}

/** A quiet 12px label above a card, like Settings v2. */
export function SettingsGroup({
  label,
  children,
  className,
}: React.PropsWithChildren<{ label: string; className?: string }>): React.JSX.Element {
  return (
    <section aria-label={label} className={cn("flex flex-col gap-2", className)}>
      <h3 className="px-0.5 text-caption font-medium text-muted-foreground-2">{label}</h3>
      <SettingsCard>{children}</SettingsCard>
    </section>
  );
}

/** One label/value line inside a card: 12px muted label left, 13px value right. */
export function FactRow({
  label,
  children,
  className,
}: React.PropsWithChildren<{ label: React.ReactNode; className?: string }>): React.JSX.Element {
  return (
    <div className={cn("flex min-h-10 items-center justify-between gap-4 px-4 py-2", className)}>
      <span className="shrink-0 text-caption text-muted-foreground-2">{label}</span>
      <span className="flex min-w-0 items-center justify-end gap-2 text-right text-label text-foreground">
        {children}
      </span>
    </div>
  );
}

/** Status, platform, daemon, hostname and update for the General card. */
export function DeviceFacts({ device, editable }: { device: PairedDevice; editable: boolean }) {
  const update = useUpdateDeviceDaemon();
  const version = deviceUpdateView(device);
  const ssh = device.kind === "ssh";
  const hint = ssh ? null : deviceOfflineHint(device);
  const status = deviceRowView(device, hint);
  return (
    <>
      <FactRow label="Status">
        <DeviceStatus online={device.online} label={status.label} className="text-label" />
        {status.detail && <span className="truncate text-caption text-muted-foreground-2">{status.detail}</span>}
      </FactRow>
      {hint && (
        <p className="px-4 py-2.5 text-caption text-muted-foreground-1">
          {hint.fix === "Open Ton618" ? (
            "Open TON 618 on this computer to reconnect."
          ) : (
            <>
              Run <code className="font-mono text-foreground">ton618-daemon start</code> on this computer to
              reconnect.
            </>
          )}
        </p>
      )}
      <DeviceAddedAgain device={device} className="px-4 py-2.5" />
      {ssh ? (
        <FactRow label="SSH host">
          <span className="truncate font-mono text-caption">{sshHostAddress(device.ssh) || device.hostname}</span>
        </FactRow>
      ) : (
        <>
          <FactRow label="Platform">
            <span className="truncate">{osLabel(device.os, device.arch) || "Unknown"}</span>
          </FactRow>
          <FactRow label="Daemon">
            <span className="font-mono text-caption tabular-nums">{displayVersion(device.version) || "Unknown"}</span>
          </FactRow>
          {device.hostname && (
            <FactRow label="Hostname">
              <span className="truncate font-mono text-caption">{device.hostname}</span>
            </FactRow>
          )}
        </>
      )}
      {device.drops && device.drops.last24h > 0 && (
        <>
          <FactRow label="Connection drops">
            <span className="tabular-nums">{device.drops.last24h} in the last 24 hours</span>
          </FactRow>
          {device.drops.lastReason && (
            <FactRow label="Last drop">
              <span className="truncate text-muted-foreground-1" title={device.drops.lastReason}>
                {[formatRelativeTimeAgo(device.drops.lastAt), device.drops.lastReason].filter(Boolean).join(" · ")}
              </span>
            </FactRow>
          )}
        </>
      )}
      {!device.online && device.lastSeenAt && !hint?.lastSeen && (
        <FactRow label="Last seen">
          <span className="text-muted-foreground-1">{formatRelativeTimeAgo(device.lastSeenAt)}</span>
        </FactRow>
      )}
      {version && (
        <FactRow
          label={
            <span
              title={version.title}
              className={cn(
                "text-caption",
                version.busy && "ton-shimmer",
                version.tone === "warn" ? "text-warning-fg" : "text-muted-foreground-1",
              )}
            >
              {version.text}
            </span>
          }
        >
          {version.action && editable && (
            <Button
              variant="plate"
              size="sm"
              disabled={update.isPending}
              onClick={() =>
                update.mutate(device.nodeId, {
                  onSuccess: () => toast.success(`${device.name} is updating`),
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              Update now
            </Button>
          )}
        </FactRow>
      )}
    </>
  );
}
