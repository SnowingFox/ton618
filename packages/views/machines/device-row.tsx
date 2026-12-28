import * as React from "react";
import { Laptop, Monitor, Server, SquareTerminal } from "lucide-react";
import { type ExecutionTarget, type NodeInfo, type PairedDevice } from "@ton618/core";
import { ListLine, ScopeLabel } from "../common/scoped-list";
import { deviceRowView, displayVersion, sshHostAddress } from "./add-device-model";
import { isPersonalDevice } from "./device-access-controls";
import { DeviceOfflinePopover } from "./device-offline-guidance";
import { deviceOfflineGuidance } from "./device-offline-hint";
import { osLabel } from "./device-pairing";

export function deviceScopeLabel(device: PairedDevice) {
  if (isPersonalDevice(device)) return "Personal";
  if (device.access !== "selected") return "Workspace";
  const count = device.memberCount ?? device.memberUserIds?.length ?? 0;
  if (!count) return "Admins only";
  return count === 1 ? "1 person" : `${count} people`;
}

export function DeviceRow({ device, onOpen }: { device: PairedDevice; onOpen: () => void }) {
  const ssh = device.kind === "ssh";
  const platform = ssh ? sshHostAddress(device.ssh) || device.hostname : osLabel(device.os);
  const view = deviceRowView(device, null);
  const guidance = ssh ? null : deviceOfflineGuidance(device);
  const status = guidance?.lastSeen ? (
    <>
      {view.label}
      <span className="sm:hidden"> · last seen {guidance.lastSeen}</span>
    </>
  ) : (
    view.label
  );
  return (
    <DeviceLine
      icon={ssh ? SquareTerminal : device.os === "linux" ? Server : Laptop}
      name={device.name}
      status={status}
      online={device.online}
      meta={
        ssh
          ? `SSH · ${platform}`
          : [
              platform,
              displayVersion(device.version),
              guidance?.lastSeen ? `last seen ${guidance.lastSeen}` : undefined,
              device.addedAgain && (device.addedAgain.updateTo ? "added again, update its daemon" : "added again"),
            ]
              .filter(Boolean)
              .join(" · ")
      }
      scope={deviceScopeLabel(device)}
      menu={guidance ? <DeviceOfflinePopover device={device} /> : null}
      menuVisible={Boolean(guidance)}
      onOpen={onOpen}
    />
  );
}

export function LocalRow({
  target,
  node,
  onOpen,
}: {
  target: ExecutionTarget;
  node?: NodeInfo;
  onOpen: () => void;
}) {
  const online = (node?.status ?? target.status) === "online";
  return (
    <DeviceLine
      icon={Monitor}
      online={online}
      name={target.name}
      status={online ? "Online" : "Offline"}
      meta={osLabel(node?.os, node?.arch)}
      scope={node?.embedded ? "This computer" : "Workspace"}
      menu={null}
      onOpen={onOpen}
    />
  );
}

function DeviceLine({
  icon: Icon,
  online,
  scope,
  ...line
}: {
  name: string;
  icon: typeof Laptop;
  online: boolean;
  status: React.ReactNode;
  meta: string;
  scope: string;
  menu?: React.ReactNode;
  menuVisible?: boolean;
  onOpen: () => void;
}) {
  return (
    <ListLine
      slot="device-row"
      icon={<Icon className="size-4" strokeWidth={1.65} />}
      live={online}
      scope={<ScopeLabel scope={scope} />}
      {...line}
    />
  );
}
