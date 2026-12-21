import * as React from "react";
import { KeyRound, Trash2 } from "lucide-react";
import {
  Ton618ApiError,
  useAuthMe,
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
  Input,
  SideSheet,
  SideSheetBack,
  SideSheetBody,
  SideSheetClose,
  SideSheetHeader,
  cn,
  toast,
} from "@ton618/ui";
import { useIsPhone } from "../settings/responsive";
import { formatRelativeTimeAgo } from "../common/format";
import { deviceRowView, deviceUpdateView, displayVersion, sshHostAddress } from "./add-device-model";
import {
  DeviceScope,
  isPersonalDevice,
  useCanManageDevice,
  useCanShareDevices,
  type DeviceSharing,
  currentSharingDraft,
} from "./device-access-controls";
import { deviceOfflineHint } from "./device-offline-hint";
import { osLabel } from "./device-pairing";
import { SshKeyForm } from "./ssh-host-form";

export function DeviceSheet({ onClose, children }: React.PropsWithChildren<{ onClose: () => void }>) {
  const phone = useIsPhone();
  return (
    <SideSheet modal label="Device settings" onClose={onClose} presentation={phone ? "fullscreen" : "overlay"}>
      <SideSheetHeader className="min-h-11 items-center px-4 py-2">
        <SideSheetBack />
        <span className="flex-1 text-label font-medium">Device settings</span>
        <SideSheetClose />
      </SideSheetHeader>
      <SideSheetBody className="flex flex-col gap-5 p-5 text-caption">{children}</SideSheetBody>
    </SideSheet>
  );
}

function Fact({ label, children }: React.PropsWithChildren<{ label: string }>) {
  return (
    <div className="flex min-h-7 items-center gap-3">
      <dt className="w-24 shrink-0 text-muted-foreground-2">{label}</dt>
      <dd className="min-w-0 flex-1 truncate">{children}</dd>
    </div>
  );
}

function DeviceDetails({ device, editable }: { device: PairedDevice; editable: boolean }) {
  const update = useUpdateDeviceDaemon();
  const version = deviceUpdateView(device);
  const ssh = device.kind === "ssh";
  const hint = ssh ? null : deviceOfflineHint(device);
  const status = deviceRowView(device, hint);
  return (
    <div>
      <dl>
        <Fact label="Status">
          <span className="inline-flex items-center gap-1.5">
            <span
              className={cn(
                "size-1.5 rounded-full",
                device.online ? "bg-emerald-500/80" : "bg-muted-foreground-3",
              )}
            />
            {status.label}
          </span>
          {status.detail && <span className="text-muted-foreground-2"> · {status.detail}</span>}
        </Fact>
        {ssh ? (
          <Fact label="SSH host">{sshHostAddress(device.ssh) || device.hostname}</Fact>
        ) : (
          <>
            <Fact label="Platform">{osLabel(device.os, device.arch) || "Unknown"}</Fact>
            <Fact label="Daemon">{displayVersion(device.version) || "Unknown"}</Fact>
            {device.hostname && <Fact label="Hostname">{device.hostname}</Fact>}
          </>
        )}
        {!device.online && device.lastSeenAt && !hint?.lastSeen && (
          <Fact label="Last seen">{formatRelativeTimeAgo(device.lastSeenAt)}</Fact>
        )}
      </dl>
      {hint && (
        <p className="mt-1 text-muted-foreground-2">
          {hint.fix === "Open Ton618" ? (
            "Open TON 618 on this computer to reconnect."
          ) : (
            <>
              Run <code>ton618-daemon start</code> on this computer to reconnect.
            </>
          )}
        </p>
      )}
      {version && (
        <div
          className="mt-2 flex items-center justify-between gap-2 text-muted-foreground-1"
          title={version.title}
        >
          <span className={cn(version.busy && "ton-shimmer", version.tone === "warn" && "text-warning-fg")}>
            {version.text}
          </span>
          {version.action && editable && (
            <Button
              variant="outline"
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
        </div>
      )}
    </div>
  );
}

function summary(device: PairedDevice) {
  if (isPersonalDevice(device)) return "Personal · Only you";
  if (device.access === "shared") return "Shared with workspace";
  const others = Math.max(0, (device.memberCount ?? 1) - 1);
  return others === 0 ? "Shared with you" : `Shared with you + ${others} ${others === 1 ? "other" : "others"}`;
}

export function DeviceConfigDrawer({ device, onClose }: { device: PairedDevice; onClose: () => void }) {
  const { data: me } = useAuthMe();
  const canShare = useCanShareDevices();
  const editable = useCanManageDevice(device);
  const update = useUpdateDevice();
  const remove = useRevokeDevice();
  const [name, setName] = React.useState<string>();
  const [draft, setDraft] = React.useState<DeviceSharing & { sharingVersion?: number }>();
  const [conflict, setConflict] = React.useState(false);
  const [dialog, setDialog] = React.useState<"remove" | "share" | "key" | null>(null);
  const ssh = device.kind === "ssh";
  const nextName = (name ?? device.name).trim();
  const renamed = nextName !== device.name;
  // Keep the first edit's revision. A live refresh must never rebase the old roster.
  const current = currentSharingDraft(device, draft);
  const stale = draft !== undefined && current === undefined;
  const sharing = current ?? device;
  const sharingChanged =
    sharing.access !== device.access ||
    (sharing.access === "selected" &&
      [...(sharing.memberUserIds ?? [])].sort().join() !== [...(device.memberUserIds ?? [])].sort().join());
  const save = () => {
    update.mutate(
      {
        nodeId: device.nodeId,
        patch: { ...(renamed ? { name: nextName } : {}), ...(sharingChanged ? current : {}) },
      },
      {
        onSuccess: () => {
          setName(undefined);
          setDraft(undefined);
          setDialog(null);
          setConflict(false);
          toast.success("Device settings saved");
        },
        onError: (err) => {
          if (err instanceof Ton618ApiError && err.status === 409) {
            setDraft(undefined);
            setDialog(null);
            setConflict(true);
            return;
          }
          toast.error(err.message);
        },
      },
    );
  };
  const busy = remove.isPending || update.isPending;
  return (
    <DeviceSheet onClose={onClose}>
      <div className="flex flex-col gap-2">
        {editable ? (
          <label className="flex flex-col gap-2">
            <span className="text-label font-medium">Device name</span>
            <Input
              value={name ?? device.name}
              className="h-8 text-label"
              maxLength={255}
              disabled={busy}
              onChange={(e) => setName(e.target.value)}
            />
          </label>
        ) : (
          <h2 className="truncate text-label font-medium">{device.name}</h2>
        )}
        <DeviceDetails device={device} editable={editable} />
        {ssh && editable && (
          <Button variant="outline" size="sm" className="self-start" onClick={() => setDialog("key")}>
            <KeyRound /> {device.ssh?.needsKey ? "Add key" : "Replace key"}
          </Button>
        )}
      </div>
      <section className="flex flex-col gap-3 border-t-[0.5px] border-border-1 pt-4">
        <h2 className="text-label font-medium">Access &amp; visibility</h2>
        {editable && canShare && device.kind !== "pool" ? (
          <>
            {(stale || conflict) && (
              <p role="status" className="text-caption text-muted-foreground-1">
                Sharing changed elsewhere. Review the current list before editing again.
              </p>
            )}
            <DeviceScope
              key={device.sharingVersion}
              value={sharing}
              onChange={(next) => {
                if (busy) return;
                setConflict(false);
                setDraft({ ...next, sharingVersion: device.sharingVersion });
              }}
              allowPersonal={Boolean(me?.userId && me.userId === device.ownerUserId)}
            />
          </>
        ) : (
          <p className="text-muted-foreground-1">{summary(device)}</p>
        )}
      </section>
      {editable && (renamed || sharingChanged) && (
        <div className="flex items-center justify-end gap-2">
          <Button
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={() => {
              setDraft(undefined);
              setName(undefined);
            }}
          >
            Cancel
          </Button>
          <Button
            variant="plate"
            size="sm"
            disabled={busy || !nextName}
            onClick={() => (isPersonalDevice(device) && sharingChanged ? setDialog("share") : save())}
          >
            {update.isPending ? "Saving…" : "Save changes"}
          </Button>
        </div>
      )}
      {editable && (
        <div className="border-t-[0.5px] border-border-1 pt-3">
          <Button
            variant="ghost"
            intent="danger"
            size="sm"
            className="-ml-2 opacity-80 hover:opacity-100"
            disabled={busy}
            onClick={() => setDialog("remove")}
          >
            <Trash2 /> Remove device
          </Button>
        </div>
      )}
      <Dialog
        open={dialog !== null && !(dialog === "share" && stale)}
        onOpenChange={(open) => {
          if (!open) setDialog(null);
        }}
      >
        <DialogContent className="grid-cols-[minmax(0,1fr)] sm:max-w-[420px]">
          <DialogHeader>
            <DialogTitle className="break-words text-label">
              {dialog === "key"
                ? "SSH key"
                : dialog === "share"
                  ? `Share ${device.name}?`
                  : `Remove ${device.name}?`}
            </DialogTitle>
            <DialogDescription className="text-caption">
              {dialog === "key"
                ? "Only this key is used to connect."
                : dialog === "share"
                  ? `${sharing.access === "shared" ? "Everyone in the workspace" : "Workspace admins, owners and the people you selected"} can run commands and access files on this device.`
                  : ssh
                    ? "This deletes its stored key and moves its threads to the default device."
                    : "This disconnects the device and revokes its token. To reconnect, pair it again."}
            </DialogDescription>
          </DialogHeader>
          {dialog === "key" ? (
            <SshKeyForm device={device} onDone={() => setDialog(null)} onCancel={() => setDialog(null)} />
          ) : (
            <DialogFooter>
              <Button variant="ghost" size="sm" onClick={() => setDialog(null)}>
                Cancel
              </Button>
              {dialog === "share" ? (
                <Button variant="plate" size="sm" disabled={busy} onClick={save}>
                  Share device
                </Button>
              ) : (
                <Button
                  variant="outline"
                  intent="danger"
                  size="sm"
                  disabled={busy}
                  onClick={() =>
                    remove.mutate(device.nodeId, {
                      onSuccess: () => {
                        onClose();
                        toast.success(`Removed ${device.name}`);
                      },
                      onError: (err) => toast.error(err.message),
                    })
                  }
                >
                  Remove device
                </Button>
              )}
            </DialogFooter>
          )}
        </DialogContent>
      </Dialog>
    </DeviceSheet>
  );
}
