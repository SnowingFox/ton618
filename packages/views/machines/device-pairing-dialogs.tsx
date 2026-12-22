import * as React from "react";
import {
  useApprovePairing,
  useDevicePairings,
  useRejectPairing,
  type DevicePairing,
  type EarlierDevicePrompt,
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
  Label,
  Skeleton,
  toast,
} from "@ton618/ui";
import {
  DeviceScope,
  PERSONAL,
  useCanShareDevices,
  type DeviceSharing,
} from "./device-access-controls";
import { EarlierDeviceNotice, earlierDevicePrompt } from "./earlier-device-notice";
import { LineStrut } from "./machine-status";
import { useSkeletonCount } from "./use-live-ui";

/** `abcd2345`, `ABCD-2345` → `ABCD2345` (codes are case-insensitive, the dash optional). */
export function normalizePairCode(code: string | null | undefined): string {
  return (code ?? "").toUpperCase().replace(/[^A-Z0-9]/g, "");
}

const PAIRING_FRAME =
  "flex flex-col gap-2 rounded-[var(--radius-card)] border-[0.5px] border-primary/30 bg-primary-soft/40 px-4 py-3";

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
                {pairing.kind === "pool" ? " · shared" : ""}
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
  const [sharing, setSharing] = React.useState<DeviceSharing>(PERSONAL);
  const [earlier, setEarlier] = React.useState<EarlierDevicePrompt | null>(null);

  React.useEffect(() => {
    if (open) {
      setCode(initialCode);
      setName("");
      setSharing(PERSONAL);
      setEarlier(null);
    }
  }, [open, initialCode]);

  const normalized = normalizePairCode(code);
  const valid = normalized.length === 8;
  const handleApprove = () => {
    if (!valid) return;
    const formatted = `${normalized.slice(0, 4)}-${normalized.slice(4)}`;
    approve.mutate(
      { id: formatted, input: { name: name.trim(), ...(canShare ? sharing : PERSONAL), earlierDevice: earlier?.earlierDevice.nodeId } },
      {
        onSuccess: (res) => {
          toast.success(`Paired ${res?.device?.name || formatted}`);
          onClose();
        },
        onError: (err) => {
          const prompt = earlierDevicePrompt(err);
          setEarlier(prompt);
          if (!prompt) toast.error(err.message);
        },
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
              onChange={(e) => {
                setCode(e.target.value);
                setEarlier(null);
              }}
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
          {canShare && <DeviceScope value={sharing} onChange={setSharing} />}
          {earlier && <EarlierDeviceNotice prompt={earlier} />}
        </form>
        <DialogFooter>
          <Button variant="outline" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="plate" size="sm" disabled={!valid || approve.isPending} onClick={handleApprove}>
            {approve.isPending ? "Approving…" : earlier ? "Approve as the same device" : "Approve"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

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
  const [sharing, setSharing] = React.useState<DeviceSharing>(PERSONAL);
  const [earlier, setEarlier] = React.useState<EarlierDevicePrompt | null>(null);
  const [confirmed, setConfirmed] = React.useState(false);

  React.useEffect(() => {
    if (pairing) {
      setName(pairing.requestedName || pairing.hostname);
      setSharing(pairing.kind === "pool" ? { access: "shared" } : PERSONAL);
      setConfirmed(false);
      setEarlier(null);
    }
  }, [pairing]);

  const handleApprove = () => {
    if (!pairing) return;
    approve.mutate(
      { id: pairing.id, input: { name: name.trim() || pairing.hostname, ...(canShare ? sharing : PERSONAL), earlierDevice: earlier?.earlierDevice.nodeId } },
      {
        onSuccess: () => {
          toast.success(`Paired ${name.trim() || pairing.hostname}`);
          onClose();
        },
        onError: (err) => {
          const prompt = earlierDevicePrompt(err);
          setEarlier(prompt);
          if (!prompt) toast.error(err.message);
        },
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
          {canShare && <DeviceScope value={sharing} onChange={setSharing} />}
          {earlier && <EarlierDeviceNotice prompt={earlier} />}
          <label className="flex cursor-pointer items-start gap-2 text-caption text-foreground">
            <Input
              type="checkbox"
              checked={confirmed}
              onChange={(e) => setConfirmed(e.target.checked)}
              // The keyboard outline every plain checkbox has; the field style takes it away.
              className="mt-0.5 h-auto w-auto rounded-none border-0 bg-transparent p-0 shadow-none accent-[var(--color-primary)] focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring/70"
            />
            <span>I see this code on a computer I'm setting up.</span>
          </label>
        </div>
        <DialogFooter>
          <Button variant="outline" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="plate" size="sm" disabled={!confirmed || approve.isPending} onClick={handleApprove}>
            {approve.isPending ? "Approving…" : earlier ? "Approve as the same device" : "Approve"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
