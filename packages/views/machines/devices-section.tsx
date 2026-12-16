import * as React from "react";
import { ChevronRight, KeyRound, Laptop, MoreHorizontal, Server, Terminal, Trash2 } from "lucide-react";
import {
  DESKTOP_RELEASES_URL,
  detectDesktopArch,
  detectDesktopPlatform,
  resolveDesktopDownload,
  useApprovePairing,
  useAuthMe,
  useDevicePairings,
  useDevices,
  usePlatform,
  useRejectPairing,
  useRevokeDevice,
  useUpdateDevice,
  type DesktopArch,
  type DesktopDownload,
  type DesktopOS,
  type DevicePairing,
  type PairedDevice,
  type PlatformDesktopConnection,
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
  Input,
  Label,
  SegmentedControl,
  SegmentedControlItem,
  SetupRow,
  SetupState,
  SetupStateAction,
  SetupStateDot,
  Skeleton,
  Ton618AppIcon,
  buttonVariants,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { deviceOfflineHint } from "./device-offline-hint";
import {
  DEVICE_TERMINAL_DOCS_URL,
  deviceRowView,
  sshHostAddress,
  resolveThisComputerView,
  type DeviceRowView,
} from "./add-device-model";
import { LineStrut } from "./machine-status";
import { useSkeletonCount } from "./use-live-ui";
import { SshHostForm, SshKeyForm } from "./ssh-host-form";

type Access = PairedDevice["access"];

function AccessToggle({
  value,
  onChange,
  disabled,
  sharedDisabled,
  size = "sm",
}: {
  value: Access;
  onChange: (next: Access) => void;
  disabled?: boolean;
  /** Members can't share devices (the server refuses); admins can. */
  sharedDisabled?: boolean;
  size?: "sm" | "md";
}): React.JSX.Element {
  return (
    <SegmentedControl aria-label="Access">
      {(
        [
          { id: "personal", label: "Personal" },
          { id: "shared", label: "Shared" },
        ] as const
      ).map((opt) => (
        <SegmentedControlItem
          key={opt.id}
          size={size === "sm" ? "sm" : "default"}
          active={value === opt.id}
          disabled={disabled || (opt.id === "shared" && sharedDisabled && value !== "shared")}
          title={
            opt.id === "shared" && sharedDisabled && value !== "shared"
              ? "Only admins can share devices"
              : undefined
          }
          onClick={() => value !== opt.id && onChange(opt.id)}
        >
          {opt.label}
        </SegmentedControlItem>
      ))}
    </SegmentedControl>
  );
}

const ACCESS_HELP = "Personal: only you. Shared: everyone in the workspace.";

/**
 * Pending pairing requests (a daemon started without a setup key); each needs an explicit
 * Approve with a name and scope. `focusCode` (from `/devices?pair=CODE`) opens that request, or
 * the type-the-code dialog when it is not listed ("" from `/devices?approve=code`).
 */
export function PairingRequestsBanner({
  focusCode,
}: {
  focusCode?: string | null;
} = {}): React.JSX.Element | null {
  // TON-121: on a multi-tenant server pending requests are not listed (the code on the device
  // is the proof of presence); `/devices?pair=CODE` still pre-fills the code dialog.
  const [codeEntry, setCodeEntry] = React.useState<string | null>(null);
  const pairingsQuery = useDevicePairings();
  const pending = (pairingsQuery.data ?? []).filter((p) => p.status === "pending");
  const [approving, setApproving] = React.useState<DevicePairing | null>(null);
  const focused = React.useRef<string | null>(null);
  React.useEffect(() => {
    // focusCode "" (`?approve=code`) opens an empty code dialog; null means nothing to open.
    if (focusCode == null || pairingsQuery.isLoading) return;
    const want = normalizePairCode(focusCode);
    const key = want || "<empty>";
    if (focused.current === key) return;
    focused.current = key;
    const match = want ? pending.find((p) => normalizePairCode(p.code) === want) : undefined;
    if (match) setApproving(match);
    else setCodeEntry(focusCode);
  }, [focusCode, pending, pairingsQuery.isLoading]);
  const reject = useRejectPairing();
  // Requests are rare: hold space only if the last visit had some.
  const skeletonRows = useSkeletonCount(
    "pairings",
    pairingsQuery.data ? pending.length : undefined,
    0,
    4,
    0,
  );

  const codeDialog = (
    <ApproveCodeDialog
      open={codeEntry !== null}
      initialCode={codeEntry ?? ""}
      onClose={() => setCodeEntry(null)}
    />
  );
  if (pairingsQuery.isLoading) {
    return skeletonRows > 0 ? <PairingRequestsSkeleton rows={skeletonRows} /> : null;
  }
  if (pending.length === 0) return codeDialog;

  return (
    <section data-slot="pairing-requests" className={PAIRING_FRAME}>
      <div className="flex flex-col gap-0.5">
        <h2 className="text-label font-medium text-foreground">
          {pending.length === 1
            ? "A device wants to connect"
            : `${pending.length} devices want to connect`}
        </h2>
        <p className="text-caption text-muted-foreground-2">
          Approve only a code on a computer you're setting up now.
        </p>
      </div>
      <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-lg border-[0.5px] border-card-hairline bg-card">
        {pending.map((pairing) => (
          <div key={pairing.id} className="flex items-center gap-3 px-3 py-2">
            <code className="shrink-0 rounded-md bg-secondary px-2 py-0.5 font-mono text-label font-semibold tracking-[0.12em] text-foreground">
              {pairing.code}
            </code>
            <div className="flex min-w-0 flex-1 flex-col">
              <span className="truncate text-caption font-medium text-foreground">
                {pairing.requestedName || pairing.hostname}
              </span>
              <span className="truncate font-mono text-micro text-muted-foreground-2">
                {pairing.hostname} · {pairing.os}/{pairing.arch}
                {pairing.kind === "pool" ? " · hosts cloud machines" : ""}
              </span>
            </div>
            <Button
              size="xs"
              variant="ghost"
              disabled={reject.isPending}
              onClick={() =>
                reject.mutate(pairing.id, {
                  onSuccess: () => toast.success(`Rejected ${pairing.code}`),
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              Reject
            </Button>
            <Button variant="outline" size="xs" onClick={() => setApproving(pairing)}>
              Approve
            </Button>
          </div>
        ))}
      </div>
      <ApprovePairingDialog pairing={approving} onClose={() => setApproving(null)} />
      {codeDialog}
    </section>
  );
}

/**
 * Approve a device by typing the code it shows (TON-121). The code is what proves you are at
 * the computer being added: anyone who types it adds that computer to their own account, so
 * the dialog never offers a list of other people's requests to pick from.
 */
export function ApproveCodeDialog({
  open,
  initialCode = "",
  onClose,
}: {
  open: boolean;
  initialCode?: string;
  onClose: () => void;
}): React.JSX.Element {
  const approve = useApprovePairing();
  const canShare = useCanShareDevices();
  const [code, setCode] = React.useState("");
  const [name, setName] = React.useState("");
  const [access, setAccess] = React.useState<Access>("personal");

  React.useEffect(() => {
    if (open) {
      setCode(initialCode);
      setName("");
      setAccess("personal");
    }
  }, [open, initialCode]);

  const normalized = normalizePairCode(code);
  const valid = normalized.length === 8;
  const handleApprove = () => {
    if (!valid) return;
    const formatted = `${normalized.slice(0, 4)}-${normalized.slice(4)}`;
    approve.mutate(
      { id: formatted, input: { name: name.trim(), access } },
      {
        onSuccess: (res) => {
          toast.success(`Paired ${res?.device?.name || formatted}`);
          onClose();
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Approve a device</DialogTitle>
          <DialogDescription>
            Type the code shown on the computer you're adding.
          </DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            handleApprove();
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pair-code" className="text-caption text-muted-foreground-1">
              Code
            </Label>
            <Input
              id="pair-code"
              autoFocus
              autoComplete="off"
              spellCheck={false}
              placeholder="ABCD-2345"
              value={code}
              onChange={(e) => setCode(e.target.value)}
              className="font-mono uppercase tracking-[0.12em]"
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pair-code-name" className="text-caption text-muted-foreground-1">
              Device name
            </Label>
            <Input
              id="pair-code-name"
              placeholder="Its hostname"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <span className="text-caption text-muted-foreground-1">Scope</span>
            <AccessToggle
              value={access}
              onChange={setAccess}
              size="md"
              sharedDisabled={!canShare}
            />
            <span className="text-micro text-muted-foreground-2">{SCOPE_HINT[access]}</span>
          </div>
        </form>
        <DialogFooter>
          <Button variant="outline" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="plate" size="sm" disabled={!valid || approve.isPending} onClick={handleApprove}>
            {approve.isPending ? "Approving…" : "Approve"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** `abcd2345`, `ABCD-2345` → `ABCD2345` (codes are case-insensitive, the dash optional). */
export function normalizePairCode(code: string | null | undefined): string {
  return (code ?? "").toUpperCase().replace(/[^A-Z0-9]/g, "");
}

const PAIRING_FRAME =
  "flex flex-col gap-2 rounded-[var(--radius-card)] border-[0.5px] border-primary/30 bg-primary-soft/40 px-4 py-3";

function PairingRequestsSkeleton({ rows }: { rows: number }): React.JSX.Element {
  return (
    <div data-slot="pairing-requests-skeleton" aria-hidden="true" className={PAIRING_FRAME}>
      <div className="flex flex-col gap-0.5">
        <div className="flex items-center">
          <LineStrut className="text-label" />
          <Skeleton className="h-3.5 w-48 rounded-[3px]" />
        </div>
        <div className="flex items-center">
          <LineStrut className="text-caption" />
          <Skeleton className="h-3 w-96 max-w-full rounded-[3px]" />
        </div>
      </div>
      <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-lg border-[0.5px] border-card-hairline bg-card">
        {Array.from({ length: rows }, (_, i) => (
          <div key={i} className="flex items-center gap-3 px-3 py-2">
            <Skeleton className="h-[26px] w-[104px] shrink-0 rounded-md" />
            <div className="min-w-0 flex-1">
              <div className="flex items-center">
                <LineStrut className="text-caption" />
                <Skeleton className="h-3 w-24 rounded-[3px]" />
              </div>
              <div className="flex items-center">
                <LineStrut className="font-mono text-micro" />
                <Skeleton className="h-3 w-40 rounded-[3px]" />
              </div>
            </div>
            <Skeleton className="h-[var(--button-height-xs)] w-[132px] rounded-md" />
          </div>
        ))}
      </div>
    </div>
  );
}

function ApprovePairingDialog({
  pairing,
  onClose,
}: {
  pairing: DevicePairing | null;
  onClose: () => void;
}): React.JSX.Element {
  const approve = useApprovePairing();
  const canShare = useCanShareDevices();
  const [name, setName] = React.useState("");
  const [access, setAccess] = React.useState<Access>("personal");
  const [confirmed, setConfirmed] = React.useState(false);

  React.useEffect(() => {
    if (pairing) {
      setName(pairing.requestedName || pairing.hostname);
      setAccess(pairing.kind === "pool" ? "shared" : "personal");
      setConfirmed(false);
    }
  }, [pairing]);

  const handleApprove = () => {
    if (!pairing) return;
    approve.mutate(
      { id: pairing.id, input: { name: name.trim() || pairing.hostname, access } },
      {
        onSuccess: () => {
          toast.success(`Paired ${name.trim() || pairing.hostname}`);
          onClose();
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <Dialog open={pairing !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Approve {pairing?.code}</DialogTitle>
          <DialogDescription>
            {pairing ? `${pairing.hostname} · ${pairing.os}/${pairing.arch}` : ""}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pair-name" className="text-caption text-muted-foreground-1">
              Device name
            </Label>
            <Input id="pair-name" value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="flex flex-col gap-1.5">
            <span className="text-caption text-muted-foreground-1">Scope</span>
            {pairing?.kind === "pool" ? (
              <span className="text-caption text-foreground">Shared · hosts cloud machines</span>
            ) : (
              <>
                <AccessToggle
                  value={access}
                  onChange={setAccess}
                  size="md"
                  sharedDisabled={!canShare}
                />
                <span className="text-micro text-muted-foreground-2">{SCOPE_HINT[access]}</span>
              </>
            )}
          </div>
          <label className="flex cursor-pointer items-start gap-2 text-caption text-foreground">
            <input
              type="checkbox"
              checked={confirmed}
              onChange={(e) => setConfirmed(e.target.checked)}
              className="mt-0.5 accent-[var(--color-primary)]"
            />
            <span>I see this code on a computer I'm setting up.</span>
          </label>
        </div>
        <DialogFooter>
          <Button variant="outline" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="plate" size="sm" disabled={!confirmed || approve.isPending} onClick={handleApprove}>
            {approve.isPending ? "Approving…" : "Approve"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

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

function DeviceRow({ device }: { device: PairedDevice }): React.JSX.Element {
  const update = useUpdateDevice();
  const canShare = useCanShareDevices();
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
              {device.hostname} · {device.os}/{device.arch}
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

/** Whether the caller may share devices (admins, owners, the local owner). */
export function useCanShareDevices(): boolean {
  const me = useAuthMe();
  const data = me.data;
  if (!data) return false;
  if (data.kind === "local_owner") return true;
  const wsId = data.activeWorkspaceId || data.workspaceId;
  const role = data.workspaces?.find((w) => w.id === wsId)?.role ?? data.role;
  return role === "owner" || role === "admin";
}

const SCOPE_HINT: Record<Access, string> = {
  personal: "Only you can use it.",
  shared: "Everyone in the workspace can use it.",
};


/** Desktop download for this browser: OS from the user agent, CPU refined by client hints. */
function useDesktopDownload(): DesktopDownload {
  const [platform, setPlatform] = React.useState<{ os: DesktopOS; arch: DesktopArch }>(() =>
    typeof navigator === "undefined"
      ? { os: "macos", arch: "arm64" }
      : detectDesktopPlatform(navigator.userAgent, navigator.maxTouchPoints),
  );
  React.useEffect(() => {
    let live = true;
    void detectDesktopArch().then((arch) => {
      if (live && arch) setPlatform((prev) => (prev.arch === arch ? prev : { ...prev, arch }));
    });
    return () => {
      live = false;
    };
  }, []);
  return React.useMemo(() => resolveDesktopDownload(platform.os, platform.arch), [platform]);
}

/** Pixel down-arrow in the mark's 1-bit style (same glyph as the site's download button). */
function DownloadGlyph(): React.JSX.Element {
  return (
    <svg aria-hidden="true" viewBox="0 0 8 8" className="size-3" fill="currentColor" shapeRendering="crispEdges">
      <rect x="3" y="0" width="2" height="4" />
      <rect x="1" y="3" width="6" height="1" />
      <rect x="2" y="4" width="4" height="1" />
      <rect x="3" y="5" width="2" height="1" />
      <rect x="0" y="7" width="8" height="1" />
    </svg>
  );
}

/**
 * The web's way to add a computer (TON-146 R3): the desktop app. Logo, one download button for
 * this OS and CPU, and one line on what happens next. Signing in to the app adds the computer.
 */
export function DesktopDownloadCard(): React.JSX.Element {
  const download = useDesktopDownload();
  return (
    <div
      data-slot="desktop-download"
      className="flex flex-col gap-4 rounded-lg border-[0.5px] border-border-2 px-4 py-4"
    >
      <div className="flex items-center gap-3">
        <Ton618AppIcon size={40} />
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-label font-medium text-foreground">TON 618 Desktop</span>
          <span className="text-caption text-muted-foreground-2">
            Sign in once. This computer is added and stays connected.
          </span>
        </div>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
        <a
          href={download.url}
          data-slot="desktop-download-button"
          className={buttonVariants({ variant: "outline", size: "sm", className: "gap-2" })}
        >
          <DownloadGlyph />
          <span>{download.label}</span>
        </a>
        <span className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
          <span className="tabular-nums">{download.note}</span>
          {download.alternates.map((alt) => (
            <React.Fragment key={alt.url}>
              <span aria-hidden="true" className="text-muted-foreground-3">
                ·
              </span>
              <a
                href={alt.url}
                className="text-muted-foreground-1 underline-offset-2 hover:text-foreground hover:underline"
              >
                {alt.label}
              </a>
            </React.Fragment>
          ))}
        </span>
      </div>
    </div>
  );
}

/**
 * "This Mac" inside the desktop app: one click registers this computer with the signed-in
 * account (Remote mode) at the chosen scope. In Local mode it already is the Local Machine.
 */
function ThisComputerRow({
  access,
  onAdded,
}: {
  access: Access;
  onAdded: () => void;
}): React.JSX.Element | null {
  const platform = usePlatform();
  const desktopAuth = platform.desktopAuth;
  const devicesQuery = useDevices();
  const update = useUpdateDevice();
  const [conn, setConn] = React.useState<PlatformDesktopConnection | null | undefined>(undefined);
  const [busy, setBusy] = React.useState(false);
  const isMac = platform.os === "macos";
  const title = isMac ? "This Mac" : "This computer";
  const computer = isMac ? "this Mac" : "this computer";

  const refresh = React.useCallback(async () => {
    if (!desktopAuth) return;
    try {
      setConn(await desktopAuth.getConnection());
    } catch {
      setConn(null);
    }
  }, [desktopAuth]);
  React.useEffect(() => {
    void refresh();
  }, [refresh]);

  if (!desktopAuth) return null;

  const device = conn?.nodeId
    ? (devicesQuery.data ?? []).find((d) => d.nodeId === conn.nodeId && !d.revokedAt)
    : undefined;
  const view = resolveThisComputerView(conn, device, { busy, computer });

  const add = async () => {
    setBusy(true);
    try {
      const res = await desktopAuth.enrollRelay();
      if (!res.ok || !res.nodeId) {
        toast.error(res.error || `Couldn't add ${computer}`);
        return;
      }
      if (access === "shared") {
        try {
          await update.mutateAsync({ nodeId: res.nodeId, patch: { access } });
        } catch (err) {
          toast.error(
            `Added ${computer} as Personal. ${err instanceof Error ? err.message : "Couldn't share it."}`,
          );
        }
      }
      toast.success(`Added ${computer}`);
      await refresh();
      onAdded();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      data-slot="this-computer"
      className="overflow-hidden rounded-lg border-[0.5px] border-border-2"
    >
      <SetupRow
        icon={<Laptop />}
        title={title}
        state={view.state}
        stateLabel={view.label}
        stateDetail={view.detail}
        dimIcon={view.state === "found" || view.state === "signed_out"}
        action={
          view.action === "add" ? (
            <Button variant="outline" size="xs" onClick={() => void add()}>
              {isMac ? "Add this Mac" : "Add this computer"}
            </Button>
          ) : view.action === "sign_in" ? (
            <Button size="xs" variant="outline" onClick={() => void desktopAuth.startBrowserSignIn()}>
              Sign in
            </Button>
          ) : null
        }
      />
    </div>
  );
}

/**
 * Watches the device list while the dialog is open: a computer that signs in to the desktop app
 * (or pairs) shows up as "Connected <name>", and gets the scope picked here.
 */
function useNewDeviceWatcher(open: boolean, access: Access): PairedDevice | null {
  const devicesQuery = useDevices({ enabled: open });
  const update = useUpdateDevice();
  const updateRef = React.useRef(update.mutate);
  updateRef.current = update.mutate;
  const known = React.useRef<Set<string> | null>(null);
  const [fresh, setFresh] = React.useState<PairedDevice | null>(null);
  const devices = devicesQuery.data;

  React.useEffect(() => {
    if (!open) {
      known.current = null;
      setFresh(null);
    }
  }, [open]);

  React.useEffect(() => {
    if (!open || !devices) return;
    // Computers that sign in; an SSH host is added in this dialog's own form.
    const live = devices.filter((d) => !d.revokedAt && d.kind !== "ssh");
    const ids = new Set(live.map((d) => d.nodeId));
    if (known.current === null) {
      known.current = ids;
      return;
    }
    const added = live.find((d) => !known.current?.has(d.nodeId));
    known.current = ids;
    if (!added) return;
    setFresh(added);
    if (access === "shared" && added.access !== "shared" && added.kind !== "pool") {
      updateRef.current(
        { nodeId: added.nodeId, patch: { access: "shared" } },
        { onError: (err) => toast.error(err.message) },
      );
    }
  }, [open, devices, access]);

  if (!fresh) return null;
  const current = devices?.find((d) => d.nodeId === fresh.nodeId);
  return current ?? fresh;
}

/**
 * Add a device (TON-146): desktop first. On the web, download TON 618 Desktop (logo, one button
 * for this OS and CPU); signing in to it adds the computer. In the desktop app, add this
 * computer in one click. Terminal setup for headless servers and cloud-machine hosts lives in
 * the docs only; a code started without a key is approved from the Devices page.
 */
export function AddDeviceDialog({
  open,
  onOpenChange,
  initialMode = "computer",
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Open straight on the SSH form (`ton devices add-ssh` docs link, empty state). */
  initialMode?: "computer" | "ssh";
}): React.JSX.Element {
  const platform = usePlatform();
  const canShare = useCanShareDevices();
  const [access, setAccess] = React.useState<Access>("personal");
  const desktop = platform.isDesktop && Boolean(platform.desktopAuth);
  const fresh = useNewDeviceWatcher(open, access);
  const [linkCopied, setLinkCopied] = React.useState(false);
  // TON-160: the second way in is an SSH host, added with its key in this same dialog.
  const [mode, setMode] = React.useState<"computer" | "ssh">(initialMode);

  React.useEffect(() => {
    if (!open) {
      setLinkCopied(false);
      setMode(initialMode);
    }
  }, [open, initialMode]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-[minmax(0,1fr)] sm:max-w-[480px]">
        <DialogHeader>
          <DialogTitle>Add a device</DialogTitle>
          <DialogDescription>
            {mode === "ssh" ? "A server you reach over SSH, with its key." : "Run threads on your own computer."}
          </DialogDescription>
        </DialogHeader>

        <div className="flex min-w-0 flex-col gap-4 pt-1">
          <div className="flex min-w-0 items-center gap-3">
            <span className="text-caption text-muted-foreground-1">Scope</span>
            <SegmentedControl aria-label="Scope">
              {(["personal", "shared"] as const).map((id) => (
                <SegmentedControlItem
                  key={id}
                  size="sm"
                  active={access === id}
                  disabled={id === "shared" && !canShare}
                  title={id === "shared" && !canShare ? "Only admins can share devices" : undefined}
                  onClick={() => access !== id && setAccess(id)}
                >
                  {id === "personal" ? "Personal" : "Shared"}
                </SegmentedControlItem>
              ))}
            </SegmentedControl>
            <span className="min-w-0 truncate text-micro text-muted-foreground-2">
              {SCOPE_HINT[access]}
            </span>
          </div>

          {mode === "ssh" ? (
            <div key="ssh" className="ton-step-forward min-w-0">
              <SshHostForm
                access={access}
                onAdded={() => onOpenChange(false)}
                onCancel={() => setMode("computer")}
              />
            </div>
          ) : (
            <div key="computer" className={cn("flex min-w-0 flex-col gap-4", initialMode === "ssh" || "ton-step-back")}>
              {desktop ? (
                <>
                  <ThisComputerRow access={access} onAdded={() => onOpenChange(false)} />
                  <div className="flex min-w-0 items-center justify-between gap-3 text-caption">
                    <span className="min-w-0 text-muted-foreground-2">
                      Another computer: install TON 618 Desktop there and sign in.
                    </span>
                    <SetupStateAction
                      className="shrink-0 text-caption"
                      onClick={() =>
                        void copyText(DESKTOP_RELEASES_URL).then((ok) => {
                          if (ok) setLinkCopied(true);
                        })
                      }
                    >
                      {linkCopied ? "Link copied" : "Copy link"}
                    </SetupStateAction>
                  </div>
                </>
              ) : (
                <DesktopDownloadCard />
              )}

              <SshHostEntry onOpen={() => setMode("ssh")} />

              {!desktop && (
                <SetupState
                  data-slot="device-watch"
                  size="micro"
                  live
                  state={fresh ? (fresh.online ? "connected" : "offline") : "detecting"}
                  label={fresh ? `Connected ${fresh.name}` : "Waiting for a computer to sign in"}
                  detail={
                    fresh
                      ? fresh.access === "shared" || access === "shared"
                        ? "Shared"
                        : "Personal"
                      : undefined
                  }
                />
              )}
            </div>
          )}
        </div>

        {mode === "computer" ? (
          <DialogFooter className="items-center sm:justify-between">
            <a
              href={DEVICE_TERMINAL_DOCS_URL}
              target="_blank"
              rel="noreferrer"
              data-slot="terminal-docs"
              className="text-micro text-muted-foreground-2 underline-offset-2 hover:text-foreground hover:underline max-sm:order-last max-sm:self-center"
            >
              Headless server? Set it up from a terminal
            </a>
            <Button variant="outline" size="sm" onClick={() => onOpenChange(false)}>
              Done
            </Button>
          </DialogFooter>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

/** The compact second way in (TON-160): one hairline row that opens the SSH form. */
function SshHostEntry({ onOpen }: { onOpen: () => void }): React.JSX.Element {
  return (
    <button
      type="button"
      data-slot="ssh-host-entry"
      onClick={onOpen}
      className="group flex min-w-0 cursor-pointer items-center gap-3 rounded-lg border-[0.5px] border-border-2 px-4 py-3 text-left transition-colors hover:bg-row-hover"
    >
      <span className="flex size-8 shrink-0 items-center justify-center text-muted-foreground-2">
        <Terminal className="size-4" />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="text-label font-medium text-foreground">SSH host</span>
        <span className="truncate text-caption text-muted-foreground-2">Host, user and a private key.</span>
      </span>
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3 transition-transform group-hover:translate-x-0.5" />
    </button>
  );
}
