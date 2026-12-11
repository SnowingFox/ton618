import * as React from "react";
import { Check, Copy, Laptop, MoreHorizontal, Server, Trash2 } from "lucide-react";
import {
  useApprovePairing,
  useDevicePairings,
  useDevices,
  usePlatform,
  useRejectPairing,
  useRevokeDevice,
  useUpdateDevice,
  type DevicePairing,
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
  Input,
  Label,
  Skeleton,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { resolvePairCommand } from "../devboxes/devbox-utils";
import { LineStrut } from "./machine-status";
import { useSkeletonCount } from "./use-live-ui";

type Access = PairedDevice["access"];

function AccessToggle({
  value,
  onChange,
  disabled,
  size = "sm",
}: {
  value: Access;
  onChange: (next: Access) => void;
  disabled?: boolean;
  size?: "sm" | "md";
}): React.JSX.Element {
  return (
    <div
      role="radiogroup"
      aria-label="Access"
      className="inline-flex shrink-0 rounded-md bg-secondary p-0.5"
    >
      {(
        [
          { id: "personal", label: "Personal" },
          { id: "shared", label: "Shared" },
        ] as const
      ).map((opt) => (
        <button
          key={opt.id}
          type="button"
          role="radio"
          aria-checked={value === opt.id}
          disabled={disabled}
          onClick={() => value !== opt.id && onChange(opt.id)}
          className={cn(
            "cursor-pointer rounded-[calc(var(--radius-button)-2px)] font-medium transition-colors disabled:cursor-not-allowed",
            size === "sm" ? "h-6 px-2 text-micro" : "h-7 px-3 text-caption",
            value === opt.id
              ? "bg-card text-foreground shadow-plate"
              : "text-muted-foreground-1 hover:text-foreground",
          )}
        >
          {opt.label}
        </button>
      ))}
    </div>
  );
}

const ACCESS_HELP =
  "Personal: only you can run threads on it. Shared: everyone in the workspace can.";

/** Pending pairing requests; each needs an explicit Approve with a name and access. */
export function PairingRequestsBanner(): React.JSX.Element | null {
  const pairingsQuery = useDevicePairings();
  const pending = (pairingsQuery.data ?? []).filter((p) => p.status === "pending");
  const [approving, setApproving] = React.useState<DevicePairing | null>(null);
  const reject = useRejectPairing();
  // Requests are rare: hold space only if the last visit had some.
  const skeletonRows = useSkeletonCount(
    "pairings",
    pairingsQuery.data ? pending.length : undefined,
    0,
    4,
    0,
  );

  if (pairingsQuery.isLoading) {
    return skeletonRows > 0 ? <PairingRequestsSkeleton rows={skeletonRows} /> : null;
  }
  if (pending.length === 0) return null;

  return (
    <section data-slot="pairing-requests" className={PAIRING_FRAME}>
      <div className="flex flex-col gap-0.5">
        <h2 className="text-label font-medium text-foreground">
          {pending.length === 1
            ? "A device is asking to connect"
            : `${pending.length} devices are asking to connect`}
        </h2>
        <p className="text-caption text-muted-foreground-2">
          Only approve a code shown on a machine you are setting up right now.
          Never approve a code someone sent you.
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
                {pairing.kind === "pool" ? " · pool node" : ""}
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
    </section>
  );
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
          <DialogTitle>Approve pairing {pairing?.code}</DialogTitle>
          <DialogDescription>
            {pairing
              ? `${pairing.hostname} (${pairing.os}/${pairing.arch}) will run threads as an always-on devbox.`
              : ""}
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
            <span className="text-caption text-muted-foreground-1">Access</span>
            <AccessToggle value={access} onChange={setAccess} size="md" />
            <span className="text-micro text-muted-foreground-2">{ACCESS_HELP}</span>
          </div>
          <label className="flex cursor-pointer items-start gap-2 text-caption text-foreground">
            <input
              type="checkbox"
              checked={confirmed}
              onChange={(e) => setConfirmed(e.target.checked)}
              className="mt-0.5 accent-[var(--color-primary)]"
            />
            <span>This code is on a machine I am setting up right now.</span>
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
            {device.kind === "pool" ? "Pool node" : "Device"} ·{" "}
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
          disabled={update.isPending}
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
      <code className="min-w-0 flex-1 overflow-x-auto font-mono text-[12px] whitespace-nowrap text-foreground no-scrollbar">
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

/** Focused, restrained guide modal opened from "+ Add device" in Your devices. */
export function AddDeviceDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const [mode, setMode] = React.useState<"device" | "pool">("device");
  const command = resolvePairCommand(platform.apiBaseUrl, mode === "pool");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle>Add a device</DialogTitle>
          <DialogDescription>
            Connect another Mac, Linux workstation, or self-hosted server to run threads with your local environment.
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-4 pt-1">
          {/* Mode selector */}
          <div className="flex flex-col gap-1.5">
            <div
              role="radiogroup"
              aria-label="Device mode"
              className="grid grid-cols-2 rounded-lg bg-secondary/65 p-1"
            >
              {(
                [
                  { id: "device", label: "Personal device" },
                  { id: "pool", label: "Shared VPS pool" },
                ] as const
              ).map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  role="radio"
                  aria-checked={mode === opt.id}
                  onClick={() => setMode(opt.id)}
                  className={cn(
                    "h-7 cursor-pointer rounded-md text-caption font-medium transition-colors",
                    mode === opt.id
                      ? "bg-card text-foreground shadow-plate"
                      : "text-muted-foreground-2 hover:text-foreground",
                  )}
                >
                  {opt.label}
                </button>
              ))}
            </div>
            <p className="text-micro text-muted-foreground-2">
              {mode === "device"
                ? "Runs threads directly on your laptop or workstation."
                : "Registers a self-hosted server that can host threads for your workspace."}
            </p>
          </div>

          {/* Step 1 */}
          <div className="flex flex-col gap-2">
            <div className="flex items-center gap-2 text-caption font-medium text-foreground">
              <span className="inline-flex size-4 shrink-0 items-center justify-center rounded-full bg-secondary text-[10.5px] font-semibold text-foreground">
                1
              </span>
              <span>Run on the device you want to connect</span>
            </div>
            <CopyCommandBox command={command} />
          </div>

          {/* Step 2 */}
          <div className="flex flex-col gap-1">
            <div className="flex items-center gap-2 text-caption font-medium text-foreground">
              <span className="inline-flex size-4 shrink-0 items-center justify-center rounded-full bg-secondary text-[10.5px] font-semibold text-foreground">
                2
              </span>
              <span>Approve the verification code</span>
            </div>
            <p className="pl-6 text-micro leading-relaxed text-muted-foreground-2">
              The command prints a 6-character code. An approval banner appears automatically on this page—confirm the code matches to finish connecting.
            </p>
          </div>

          {/* Live incoming requests appear right here if the user runs it while modal is open */}
          <PairingRequestsBanner />
        </div>

        <DialogFooter>
          <Button variant="outline" size="sm" onClick={() => onOpenChange(false)}>
            Done
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
