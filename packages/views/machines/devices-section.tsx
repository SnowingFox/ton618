import * as React from "react";
import { Check, Copy, Laptop, MoreHorizontal, Server, Trash2 } from "lucide-react";
import {
  useApprovePairing,
  useAuthMe,
  useCreateDeviceSetupKey,
  useDevicePairings,
  useDevices,
  useMachinesConfig,
  usePlatform,
  useRejectPairing,
  useRevokeDevice,
  useUpdateDevice,
  type DevicePairing,
  type DeviceSetupKey,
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
  Skeleton,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { Disclosure } from "../common/disclosure";
import { resolvePairCommand } from "../devboxes/devbox-utils";
import { LineStrut } from "./machine-status";
import { useSkeletonCount } from "./use-live-ui";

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
            <Button size="xs" onClick={() => setApproving(pairing)}>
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
          <Button size="sm" disabled={!valid || approve.isPending} onClick={handleApprove}>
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
          <Button size="sm" disabled={!confirmed || approve.isPending} onClick={handleApprove}>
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

function DeviceRow({ device }: { device: PairedDevice }): React.JSX.Element {
  const update = useUpdateDevice();
  const canShare = useCanShareDevices();
  const revoke = useRevokeDevice();
  const [confirmOpen, setConfirmOpen] = React.useState(false);

  return (
    <div data-slot="device-row" className="flex items-center gap-3 px-4 py-3">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">
        {device.kind === "pool" ? <Server className="size-4" /> : <Laptop className="size-4" />}
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate text-label font-medium text-foreground">{device.name}</span>
          <span
            aria-label={device.online ? "Online" : "Offline"}
            className={cn(
              "size-1.5 shrink-0 rounded-full",
              device.online ? "bg-success" : "bg-muted-foreground-3",
            )}
          />
          <span className="shrink-0 text-caption text-muted-foreground-2 max-sm:hidden">
            {device.kind === "pool" ? "Hosts cloud machines" : "Device"} ·{" "}
            {device.online ? "Online" : "Offline"}
          </span>
        </div>
        <div className="truncate font-mono text-micro text-muted-foreground-2">
          {device.hostname} · {device.os}/{device.arch}
          {!device.online && device.lastSeenAt
            ? ` · seen ${formatRelativeTimeAgo(device.lastSeenAt)}`
            : ""}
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
          <DropdownMenuItem variant="destructive" onClick={() => setConfirmOpen(true)}>
            <Trash2 className="size-3.5" />
            <span>Revoke</span>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Revoke {device.name}?</DialogTitle>
            <DialogDescription>
              The device is disconnected and its token stops working. Threads on
              it wait until it is paired again.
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
                    toast.success(`Revoked ${device.name}`);
                  },
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              {revoke.isPending ? "Revoking…" : "Revoke"}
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
      <Skeleton className="size-8 shrink-0 rounded-md" />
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

function CopyCommandBox({ command }: { command: string }): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  return (
    <button
      type="button"
      onClick={() =>
        void copyText(command).then((ok) => {
          if (ok) {
            setCopied(true);
            toast.success("Copied command");
            window.setTimeout(() => setCopied(false), 1600);
          }
        })
      }
      className="group flex w-full min-w-0 cursor-pointer items-center gap-2.5 rounded-lg bg-secondary/65 px-3 py-2.5 text-left transition-colors hover:bg-secondary"
    >
      <span
        aria-hidden="true"
        className="shrink-0 font-mono text-[12px] text-muted-foreground-3 select-none"
      >
        $
      </span>
      <code
        title={command}
        className="mask-fade-r min-w-0 flex-1 overflow-x-auto font-mono text-[12px] whitespace-nowrap text-foreground no-scrollbar"
      >
        {command}
      </code>
      <span className="inline-flex shrink-0 items-center gap-1 text-[11.5px] text-muted-foreground-2 transition-colors group-hover:text-foreground">
        {copied ? (
          <>
            <Check className="size-3.5 text-success" />
            <span>Copied</span>
          </>
        ) : (
          <Copy className="size-3.5" />
        )}
      </span>
    </button>
  );
}

/** Same footprint as CopyCommandBox while its command loads. */
function CopyCommandSkeleton(): React.JSX.Element {
  return (
    <div
      aria-hidden="true"
      className="flex w-full items-center gap-2.5 rounded-lg bg-secondary/65 px-3 py-2.5"
    >
      <span className="shrink-0 font-mono text-[12px] text-muted-foreground-3 select-none">$</span>
      <Skeleton className="h-[18px] w-3/4 rounded-[3px]" />
    </div>
  );
}

function Step({
  n,
  title,
  children,
}: {
  n: number;
  title: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex items-center gap-2 text-caption font-medium text-foreground">
        <span className="inline-flex size-4 shrink-0 items-center justify-center rounded-full bg-secondary text-[10.5px] font-semibold text-foreground">
          {n}
        </span>
        <span>{title}</span>
      </div>
      <div className="flex min-w-0 flex-col gap-1 pl-6">{children}</div>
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

/** The install line shown before `pair` (served by the site; see apps/site/public/install.sh). */
export const INSTALL_COMMAND = "curl -fsSL https://ton618.ai-skills.sh/install.sh | sh";

/**
 * "This Mac" in the desktop app: one click registers this computer with the signed-in account
 * (Remote mode). In Local mode this computer already is the server's own Local Machine.
 */
function ThisComputerCard({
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
  const [conn, setConn] = React.useState<PlatformDesktopConnection | null>(null);
  const [busy, setBusy] = React.useState(false);
  const label = platform.os === "macos" ? "This Mac" : "This computer";
  const addLabel = platform.os === "macos" ? "Add this Mac" : "Add this computer";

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
  const added = conn?.mode === "local" || Boolean(device);

  const add = async () => {
    setBusy(true);
    try {
      const res = await desktopAuth.enrollRelay();
      if (!res.ok || !res.nodeId) {
        toast.error(res.error || `Couldn't add ${label === "This Mac" ? "this Mac" : "this computer"}`);
        return;
      }
      if (access === "shared") {
        await update.mutateAsync({ nodeId: res.nodeId, patch: { access } }).catch(() => undefined);
      }
      toast.success(label === "This Mac" ? "Added this Mac" : "Added this computer");
      await refresh();
      onAdded();
    } finally {
      setBusy(false);
    }
  };

  let detail: string;
  let action: React.ReactNode = null;
  if (!conn) {
    detail = "";
  } else if (conn.mode === "local") {
    detail = "Added as Local Machine";
  } else if (!conn.signedIn) {
    detail = "Sign in to add it";
    action = (
      <Button size="xs" onClick={() => void desktopAuth.startBrowserSignIn()}>
        Sign in
      </Button>
    );
  } else if (device) {
    detail = `Added · ${device.access === "shared" ? "Shared" : "Personal"}`;
  } else {
    detail = "Runs threads on this computer";
    action = (
      <Button size="xs" disabled={busy} onClick={() => void add()}>
        {busy ? "Adding…" : addLabel}
      </Button>
    );
  }

  return (
    <div
      data-slot="this-computer"
      className="flex items-center gap-3 rounded-lg border-[0.5px] border-card-hairline bg-card px-3 py-2.5"
    >
      <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">
        <Laptop className="size-3.5" />
      </span>
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="text-caption font-medium text-foreground">{label}</span>
        {conn ? (
          <span className="flex items-center gap-1 truncate text-micro text-muted-foreground-2">
            {added && <Check className="size-3 shrink-0 text-success" />}
            {detail}
          </span>
        ) : (
          <div className="flex items-center">
            <LineStrut className="text-micro" />
            <Skeleton className="h-3 w-32 rounded-[3px]" />
          </div>
        )}
      </div>
      {action}
    </div>
  );
}

/**
 * Add a device: one flow for every computer. Pick the scope once; on the desktop app add this
 * computer in one click; for any other computer install the daemon and run one command that
 * carries a single-use setup key (no approval code). Hosting cloud machines (pool nodes) is
 * a quiet admin-only option.
 */
export function AddDeviceDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const canShare = useCanShareDevices();
  const machinesConfig = useMachinesConfig();
  const devicesQuery = useDevices({ enabled: open });
  const mint = useCreateDeviceSetupKey();
  const [access, setAccess] = React.useState<Access>("personal");
  const [setupKey, setSetupKey] = React.useState<DeviceSetupKey | null>(null);
  const [connected, setConnected] = React.useState<string | null>(null);
  const [codeOpen, setCodeOpen] = React.useState(false);
  const knownDevices = React.useRef<Set<string> | null>(null);
  const mintRef = React.useRef(mint.mutate);
  mintRef.current = mint.mutate;

  // A fresh key whenever the dialog opens or the scope changes.
  React.useEffect(() => {
    if (!open) {
      setSetupKey(null);
      setConnected(null);
      knownDevices.current = null;
      return;
    }
    setSetupKey(null);
    mintRef.current(access, {
      onSuccess: setSetupKey,
      onError: (err) => toast.error(err.message),
    });
  }, [open, access]);

  // A device that shows up while the dialog is open used the key: say so, mint the next one.
  const devices = devicesQuery.data;
  React.useEffect(() => {
    if (!open || !devices) return;
    const ids = new Set(devices.filter((d) => !d.revokedAt).map((d) => d.nodeId));
    if (knownDevices.current === null) {
      knownDevices.current = ids;
      return;
    }
    const fresh = devices.find((d) => !d.revokedAt && !knownDevices.current?.has(d.nodeId));
    knownDevices.current = ids;
    if (fresh) {
      setConnected(fresh.name);
      mintRef.current(access, { onSuccess: setSetupKey });
    }
  }, [open, devices, access]);

  const serverUrl = setupKey?.serverUrl || platform.apiBaseUrl;
  const pairCommand = setupKey ? resolvePairCommand(serverUrl, false, setupKey.key) : null;
  const poolCommand = setupKey ? resolvePairCommand(serverUrl, true, setupKey.key) : null;
  const showPool = canShare && Boolean(machinesConfig.data?.enabled);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-[minmax(0,1fr)] sm:max-w-[480px]">
        <DialogHeader>
          <DialogTitle>Add a device</DialogTitle>
          <DialogDescription>Run threads on your own computer.</DialogDescription>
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

          {platform.isDesktop && platform.desktopAuth && (
            <ThisComputerCard access={access} onAdded={() => onOpenChange(false)} />
          )}

          <div className="flex min-w-0 flex-col gap-3">
            {platform.isDesktop && platform.desktopAuth && (
              <span className="text-micro font-medium text-muted-foreground-2">
                Another computer
              </span>
            )}
            <Step n={1} title="Install">
              <CopyCommandBox command={INSTALL_COMMAND} />
            </Step>
            <Step n={2} title="Connect">
              {pairCommand ? <CopyCommandBox command={pairCommand} /> : <CopyCommandSkeleton />}
              <span
                data-slot="pair-status"
                className="flex items-center gap-1 text-micro text-muted-foreground-2"
              >
                {connected ? (
                  <>
                    <Check className="size-3 shrink-0 text-success" />
                    <span className="truncate">Connected {connected}.</span>
                  </>
                ) : (
                  <span>Connects on its own. Keep it running.</span>
                )}
              </span>
            </Step>
          </div>

          <div className="flex min-w-0 items-center gap-1 text-micro text-muted-foreground-2">
            <span>Started without a key?</span>
            <button
              type="button"
              data-slot="approve-code"
              className="font-medium text-foreground underline-offset-2 hover:underline"
              onClick={() => setCodeOpen(true)}
            >
              Approve its code
            </button>
          </div>

          {showPool && (
            <Disclosure label="Host cloud machines">
              <div className="flex flex-col gap-1.5">
                <span className="text-micro text-muted-foreground-2">
                  A Docker server that runs the workspace's cloud machines. Always shared.
                </span>
                {poolCommand ? (
                  <CopyCommandBox command={poolCommand} />
                ) : (
                  <CopyCommandSkeleton />
                )}
              </div>
            </Disclosure>
          )}
        </div>

        <DialogFooter>
          <Button variant="outline" size="sm" onClick={() => onOpenChange(false)}>
            Done
          </Button>
        </DialogFooter>
      </DialogContent>
      <ApproveCodeDialog open={codeOpen} onClose={() => setCodeOpen(false)} />
    </Dialog>
  );
}
