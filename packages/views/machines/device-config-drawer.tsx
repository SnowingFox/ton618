import * as React from "react";
import { KeyRound } from "lucide-react";
import {
  Ton618ApiError,
  useAuthMe,
  useRevokeDevice,
  useUpdateDevice,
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
  SettingsRow,
  SideSheet,
  SideSheetBody,
  toast,
} from "@ton618/ui";
import { useIsPhone } from "../settings/responsive";
import {
  isPersonalDevice,
  useCanManageDevice,
  useCanShareDevices,
  type DeviceSharing,
  currentSharingDraft,
} from "./device-access-controls";
import { DeviceAudienceRows, DeviceScopeTrack, scopeCaption } from "./device-audience-controls";
import { isImeEnter, shareDialogAfterRevision } from "./device-settings-model";
import { DeviceFacts, DeviceSheetHeader, FactRow, SettingsGroup } from "./device-settings-cards";
import { SshKeyForm } from "./ssh-host-form";

/**
 * The right-hand Device settings drawer (TON-331). A modal sheet portalled over the whole
 * viewport, sidebar included, with a focus trap. Its body is the calm canvas that the white
 * settings cards float on; an optional footer stays pinned under the scrolling cards.
 */
export function DeviceSheet({
  onClose,
  title = "Device settings",
  device,
  footer,
  children,
}: React.PropsWithChildren<{
  onClose: () => void;
  title?: string;
  device?: PairedDevice;
  footer?: React.ReactNode;
}>) {
  const phone = useIsPhone();
  return (
    <SideSheet
      modal
      label="Device settings"
      onClose={onClose}
      presentation={phone ? "fullscreen" : "overlay"}
      className={phone ? undefined : "w-[min(440px,calc(100%-48px))]"}
    >
      <DeviceSheetHeader title={title} device={device} />
      <SideSheetBody className="flex flex-col gap-5 bg-bg px-4 pt-4 pb-6 text-caption">{children}</SideSheetBody>
      {footer}
    </SideSheet>
  );
}

/** What a viewer who cannot configure the device is told about its audience. */
function accessSummary(device: PairedDevice): { title: string; detail: string } {
  if (isPersonalDevice(device)) return { title: "Personal", detail: "Only you" };
  if (device.access === "shared") return { title: "Workspace", detail: "Shared with workspace" };
  const others = Math.max(0, (device.memberCount ?? 1) - 1);
  return {
    title: "Specific people",
    detail:
      others === 0 ? "Shared with you" : `Shared with you + ${others} ${others === 1 ? "other" : "others"}`,
  };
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
  // A live revision change discards the draft; close a pending Share confirmation with it, the
  // same way a 409 does, so the next scope pick never reopens a stale "Share device".
  const revision = device.sharingVersion;
  const [seenRevision, setSeenRevision] = React.useState(revision);
  if (seenRevision !== revision) {
    setSeenRevision(revision);
    setDialog((open) => shareDialogAfterRevision(open));
  }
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
  const configurable = editable && canShare && device.kind !== "pool";
  const allowPersonal = Boolean(me?.userId && me.userId === device.ownerUserId);
  const readOnly = accessSummary(device);
  const dirty = editable && (renamed || sharingChanged);
  const footer = dirty ? (
    <div
      data-slot="device-settings-footer"
      className="flex shrink-0 items-center justify-end gap-2 border-t-[0.5px] border-border-1 bg-panel px-4 py-3 max-sm:pb-[calc(env(safe-area-inset-bottom)+0.75rem)]"
    >
      <span className="mr-auto text-caption text-muted-foreground-2">Unsaved changes</span>
      <Button
        variant="ghost"
        size="sm"
        disabled={busy}
        onClick={() => {
          setDraft(undefined);
          setName(undefined);
        }}
      >
        Discard
      </Button>
      <Button
        variant="primary"
        size="sm"
        disabled={busy || !nextName}
        onClick={() => (isPersonalDevice(device) && sharingChanged ? setDialog("share") : save())}
      >
        {update.isPending ? "Saving…" : "Save changes"}
      </Button>
    </div>
  ) : null;
  return (
    <DeviceSheet onClose={onClose} title={device.name} device={device} footer={footer}>
      <SettingsGroup label="General">
        {editable && (
          <label className="flex min-h-12 items-center gap-4 px-4 py-2">
            <span className="shrink-0 text-caption whitespace-nowrap text-muted-foreground-2">Device name</span>
            <Input
              value={name ?? device.name}
              aria-label="Device name"
              className="h-8 flex-1 text-label"
              maxLength={255}
              disabled={busy}
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key !== "Enter" || isImeEnter(e)) return;
                if (renamed && nextName && !sharingChanged) save();
              }}
            />
          </label>
        )}
        <DeviceFacts device={device} editable={editable} />
        {ssh && editable && (
          <FactRow label="SSH key">
            <Button variant="plate" size="sm" onClick={() => setDialog("key")}>
              <KeyRound /> {device.ssh?.needsKey ? "Add key" : "Replace key"}
            </Button>
          </FactRow>
        )}
      </SettingsGroup>

      <SettingsGroup label="Access & visibility">
        {configurable ? (
          <>
            {(stale || conflict) && (
              <p role="status" className="bg-secondary/40 px-4 py-2.5 text-caption text-muted-foreground-1">
                Sharing changed elsewhere. Review the current list before editing again.
              </p>
            )}
            {allowPersonal ? (
              <SettingsRow
                title="Scope"
                className="max-sm:flex-wrap"
                description={scopeCaption(sharing.access)}
                control={
                  <DeviceScopeTrack
                    key={device.sharingVersion}
                    value={sharing}
                    onChange={(next) => {
                      if (busy) return;
                      setConflict(false);
                      setDraft({ ...next, sharingVersion: device.sharingVersion });
                    }}
                  />
                }
              />
            ) : (
              <SettingsRow title="Scope" description="Workspace device. Only its owner can make it personal again." />
            )}
            {sharing.access !== "personal" && (
              <DeviceAudienceRows
                key={device.sharingVersion}
                value={sharing}
                onChange={(next) => {
                  if (busy) return;
                  setConflict(false);
                  setDraft({ ...next, sharingVersion: device.sharingVersion });
                }}
              />
            )}
          </>
        ) : (
          <SettingsRow
            title={readOnly.title}
            description={
              editable && isPersonalDevice(device)
                ? `${readOnly.detail}. A workspace admin can share it with others.`
                : readOnly.detail
            }
          />
        )}
      </SettingsGroup>

      {editable && (
        <SettingsGroup label="Danger zone">
          <SettingsRow
            title="Remove device"
            description={
              ssh
                ? "Deletes its stored key and moves its threads to the default device."
                : "Disconnects it and revokes its token. Pair it again to reconnect."
            }
            control={
              <Button variant="destructiveGhost" size="sm" disabled={busy} onClick={() => setDialog("remove")}>
                Remove
              </Button>
            }
          />
        </SettingsGroup>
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
              {dialog === "share" ? (
                <Button variant="primary" size="sm" disabled={busy} onClick={save}>
                  Share device
                </Button>
              ) : (
                <Button
                  variant="destructive"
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
