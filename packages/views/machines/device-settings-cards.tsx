/**
 * The Device settings drawer's header with the device's badge and live status, and its facts
 * (TON-331, Capy two-tier settings).
 */
import * as React from "react";
import { useAuthMe, useUpdateDeviceDaemon, type PairedDevice } from "@ton618/core";
import { Button, cn, toast } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { formatRelativeTimeAgo } from "../common/format";
import { FactRow, SettingsDrawerHeader } from "../common/settings-drawer";
import { DeviceAddedAgain } from "./device-added-again";
import { deviceRowView, deviceUpdateView, displayVersion, sshHostAddress } from "./add-device-model";
import { DeviceKindBadge, DeviceStatus, deviceKindOf } from "./device-badges";
import { DeviceOfflineDrawerGuidance } from "./device-offline-guidance";
import { deviceOfflineGuidance, deviceOfflineHint } from "./device-offline-hint";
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
    <SettingsDrawerHeader title={title} badge={device && <DeviceKindBadge kind={deviceKindOf(device)} size="lg" />}>
      {device && status ? (
        <DeviceStatus online={device.online} label={status.label} />
      ) : (
        title !== "Device settings" && <span className="text-caption text-muted-foreground-2">Device settings</span>
      )}
    </SettingsDrawerHeader>
  );
}

/** Status, platform, daemon, hostname and update for the General card. */
export function DeviceFacts({ device, editable }: { device: PairedDevice; editable: boolean }) {
  const { data: me } = useAuthMe();
  const update = useUpdateDeviceDaemon();
  const version = deviceUpdateView(device);
  const ssh = device.kind === "ssh";
  const guidance = ssh ? null : deviceOfflineGuidance(device);
  const hint = ssh ? null : deviceOfflineHint(device);
  const status = deviceRowView(device, hint, guidance?.lastSeen);
  const isMe = Boolean(device.ownerUserId && me?.userId && device.ownerUserId === me.userId);
  const ownerName = device.ownerName?.trim() || (isMe ? me?.name?.trim() : "");
  const ownerAvatarUrl = device.ownerAvatarUrl || (isMe ? me?.avatarUrl : undefined);
  return (
    <>
      <FactRow label="Status">
        <DeviceStatus online={device.online} label={status.label} className="text-label" />
        {status.detail && <span className="truncate text-caption text-muted-foreground-2">{status.detail}</span>}
      </FactRow>
      {guidance && <DeviceOfflineDrawerGuidance device={device} />}
      <DeviceAddedAgain device={device} className="px-4 py-2.5" />
      {device.ownerUserId && (
        <FactRow label="Owner">
          <PersonAvatar url={ownerAvatarUrl} seed={device.ownerUserId} size={18} />
          <span className="truncate">{ownerName || (isMe ? "You" : "Workspace member")}</span>
        </FactRow>
      )}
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
      {!device.online && device.lastSeenAt && !status.detail && (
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
