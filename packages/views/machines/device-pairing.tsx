/**
 * The pairing feedback every way of adding a device shares (TON-196): a calm waiting state
 * while the device is on its way, then a connected state with what we know about it.
 *
 * - Waiting: the pixel loader, "Waiting for your device…" and one muted help line. It follows
 *   the workspace's device events (`node.status` refreshes the device list); nothing polls.
 * - Connected: a small check that draws itself (≤300 ms, instant with reduced motion),
 *   "<name> is connected", the device's facts (OS, agent CLIs found, Magpie found or not), then
 *   one outline "Start a thread on <name>" (the main action; the solid primary is for decision
 *   cards only) and a ghost "Done".
 *
 * Used by Add a device (Desktop, Command line, SSH host), the onboarding device step and the
 * Magpie guide, so the three always read the same.
 */
import * as React from "react";
import {
  DEVICE_FACTS_POLL_LIMIT,
  deviceFactsPending,
  isTerminalSetupKeyStatusError,
  useComposerStore,
  useDeviceFacts,
  useDeviceSetupKeyStatus,
  useDevices,
  useAuthMe,
  useWorkspaceStore,
  type DeviceFacts,
  type DeviceSetupKeyStatus,
  type PairedDevice,
} from "@ton618/core";
import { Button, DotGridLoader, Skeleton, cn } from "@ton618/ui";

import { DeviceAddedAgain } from "./device-added-again";
import { observePairing, type PairingWatch } from "./pairing-watch";

type Access = PairedDevice["access"];

/** The facts poll runs every 3 s up to DEVICE_FACTS_POLL_LIMIT times; then the rows settle. */
const DEVICE_FACTS_SETTLE_MS = DEVICE_FACTS_POLL_LIMIT * 3_000;

/** The device target id of a paired computer (or the SSH host's own target). */
export function deviceTargetId(device: Pick<PairedDevice, "nodeId" | "ssh">): string {
  return device.ssh?.targetId || `tgt-${device.nodeId}`;
}

/** Remount transient forms, setup keys and device selections across identity changes. */
export function useDeviceSessionKey() {
  const { data: me } = useAuthMe();
  // The revision also changes when a switch away and back is batched into one render.
  const revision = useWorkspaceStore((state) => state.scopeRevision);
  return JSON.stringify([me?.userId, me?.activeWorkspaceId || me?.workspaceId, revision]);
}

/**
 * Watches the device list while `active`: the first device that wasn't there when watching
 * started is the one being added. Scope is persisted by the creating method, never inferred from list order.
 */
export function useNewDevice(
  active: boolean,
  _access: Access,
  kinds: ReadonlyArray<PairedDevice["kind"]> = ["device", "pool"],
): PairedDevice | null {
  const devicesQuery = useDevices({ enabled: active });
  const { data: me } = useAuthMe();
  const session = useDeviceSessionKey();
  const [watch, setWatch] = React.useState<PairingWatch | null>(null);
  const devices = devicesQuery.data;
  const kindsKey = kinds.join(",");
  const userId = me?.userId;

  React.useEffect(() => {
    setWatch((previous) => active
      ? observePairing(previous, session, userId, devices, kindsKey.split(","))
      : null);
  }, [active, devices, userId, session, kindsKey]);

  if (!active || watch?.session !== session || !watch.freshId) return null;
  return devices?.find((d) => d.nodeId === watch.freshId && !d.revokedAt && d.ownerUserId === userId) ?? null;
}

export interface PairingResolution {
  device: PairedDevice;
  /** True when the setup key matched a computer already registered in this workspace (TON-334). */
  alreadyConnected: boolean;
}

/** Pure derivation from a setup-key status response and the live device list. */
export function resolveSetupKeyStatus(
  statusData: DeviceSetupKeyStatus | undefined,
  devices: ReadonlyArray<PairedDevice> | undefined,
): PairingResolution | null {
  if (!statusData) return null;
  if (statusData.status !== "already_paired" && statusData.status !== "paired") {
    return null;
  }
  const live = statusData.nodeId
    ? devices?.find((d) => d.nodeId === statusData.nodeId && !d.revokedAt)
    : undefined;
  const device = live ?? statusData.device;
  if (!device) return null;
  return {
    device,
    alreadyConnected:
      statusData.status === "already_paired" || Boolean(statusData.alreadyPaired),
  };
}

export interface SetupKeyWatchState {
  resolution: PairingResolution | null;
  /** Terminal status failure (key expired, failed on server, or non-retryable 4xx lookup error). */
  terminalError: "expired" | "failed" | "error" | null;
  retryStatus: () => void;
}

/**
 * Watches a minted setup key (`GET /api/devices/setup-keys/{id}`) so an already-paired or newly
 * paired computer resolves the dialog exclusively for that key (TON-334, H2, M4, M6).
 * Resets immediately on session/workspace switch or when `setupKeyId` changes to a new key, and
 * prefers the live copy from `useDevices()` once listed.
 */
export function useSetupKeyWatch(
  active: boolean,
  setupKeyId: string | null | undefined,
): SetupKeyWatchState {
  const session = useDeviceSessionKey();
  const [latched, setLatched] = React.useState<{
    session: string;
    keyId: string;
    resolution: PairingResolution;
  } | null>(null);
  const activeLatched =
    setupKeyId && latched?.session === session && latched.keyId === setupKeyId
      ? latched.resolution
      : null;
  const statusQuery = useDeviceSetupKeyStatus(setupKeyId, {
    enabled: active && Boolean(setupKeyId) && !activeLatched,
  });
  const current =
    active && setupKeyId ? resolveSetupKeyStatus(statusQuery.data, undefined) : null;
  const targetNodeId = activeLatched?.device.nodeId ?? current?.device.nodeId ?? null;
  const devicesQuery = useDevices({ enabled: active && Boolean(targetNodeId) });

  React.useEffect(() => {
    if (!active || !setupKeyId) {
      setLatched(null);
      return;
    }
    setLatched((prev) =>
      prev && (prev.session !== session || prev.keyId !== setupKeyId) ? null : prev,
    );
  }, [active, session, setupKeyId]);

  React.useEffect(() => {
    if (!active || !setupKeyId || activeLatched || !current) return;
    setLatched({ session, keyId: setupKeyId, resolution: current });
  }, [active, setupKeyId, activeLatched, current, session]);

  const refetchStatus = statusQuery.refetch;
  const retryStatus = React.useCallback(() => {
    void refetchStatus();
  }, [refetchStatus]);

  const resolved = active && setupKeyId ? (activeLatched ?? current) : null;
  if (resolved) {
    const live = devicesQuery.data?.find(
      (d) => d.nodeId === resolved.device.nodeId && !d.revokedAt,
    );
    return {
      resolution: {
        device: live ?? resolved.device,
        alreadyConnected: resolved.alreadyConnected,
      },
      terminalError: null,
      retryStatus,
    };
  }

  let terminalError: SetupKeyWatchState["terminalError"] = null;
  if (active && setupKeyId) {
    if (statusQuery.data?.status === "expired") {
      terminalError = "expired";
    } else if (statusQuery.data?.status === "failed") {
      terminalError = "failed";
    } else if (statusQuery.isError && isTerminalSetupKeyStatusError(statusQuery.error)) {
      terminalError = "error";
    }
  }
  return { resolution: null, terminalError, retryStatus };
}

/** Convenience wrapper returning just the resolved device for `setupKeyId`. */
export function useSetupKeyResolution(
  active: boolean,
  setupKeyId: string | null | undefined,
): PairingResolution | null {
  return useSetupKeyWatch(active, setupKeyId).resolution;
}

const AGENT_NAMES: Record<string, string> = {
  "claude-code": "Claude Code",
  codex: "Codex",
  opencode: "OpenCode",
};

/** "macOS", "Linux", "Windows" from the daemon's GOOS-style os. */
export function osLabel(os: string | undefined, arch?: string): string {
  const name =
    os === "darwin" || os === "macos"
      ? "macOS"
      : os === "linux"
        ? "Linux"
        : os === "windows"
          ? "Windows"
          : os || "";
  const cpu = arch === "arm64" ? "Apple silicon" : arch === "amd64" || arch === "x64" ? "x86-64" : arch || "";
  if (!name) return cpu;
  return os === "darwin" || os === "macos" ? (arch === "arm64" ? `${name} · Apple silicon` : name) : cpu ? `${name} · ${cpu}` : name;
}

export interface DeviceFactRow {
  label: string;
  value: string;
  /** Still being checked (the probe that runs on connect hasn't answered). */
  pending?: boolean;
  /** A muted value ("None found", "Not found"). */
  muted?: boolean;
}

/** The facts shown under "<name> is connected", in a fixed order so nothing jumps. */
export function deviceFactRows(
  device: PairedDevice,
  facts: DeviceFacts | undefined,
  opts: { settled?: boolean } = {},
): DeviceFactRow[] {
  const rows: DeviceFactRow[] = [];
  if (device.kind === "ssh") {
    const ssh = device.ssh;
    rows.push({ label: "Host", value: ssh ? `${ssh.user ? `${ssh.user}@` : ""}${ssh.host}${ssh.port && ssh.port !== 22 ? `:${ssh.port}` : ""}` : device.hostname });
  } else {
    rows.push({ label: "System", value: osLabel(device.os, device.arch) || "Unknown", muted: !device.os });
  }
  const installed = (facts?.agents ?? []).filter((a) => a.installed);
  const settled = opts.settled ?? false;
  if (!facts || (!facts.probed && facts.online && !settled)) {
    rows.push({ label: "Agents", value: "Checking", pending: true });
  } else if (!facts.probed) {
    rows.push({ label: "Agents", value: facts.online ? "Not checked yet" : "Checked when it's online", muted: true });
  } else {
    rows.push({
      label: "Agents",
      value: installed.length ? installed.map((a) => AGENT_NAMES[a.harness] ?? a.harness).join(", ") : "None found",
      muted: installed.length === 0,
    });
  }
  if (device.kind !== "ssh" && facts?.magpieCheckable !== false) {
    if (!facts || (!facts.magpieChecked && facts.online && !settled)) {
      rows.push({ label: "Magpie", value: "Checking", pending: true });
    } else if (!facts.magpieChecked) {
      rows.push({ label: "Magpie", value: facts.online ? "Not checked yet" : "Checked when it's online", muted: true });
    } else {
      rows.push({ label: "Magpie", value: facts.magpie ? "Found" : "Not found", muted: !facts.magpie });
    }
  }
  return rows;
}

/** The check that draws itself once: disc ≤150 ms, tick ≤300 ms in total; still under reduced motion. */
export function ConnectedCheck({ className }: { className?: string }): React.JSX.Element {
  return (
    <span
      aria-hidden="true"
      data-slot="connected-check"
      className={cn(
        "ton-check-pop grid size-7 shrink-0 place-items-center rounded-full border-[0.5px] border-border-2 text-success [animation-duration:180ms]",
        className,
      )}
    >
      <svg viewBox="0 0 24 24" className="size-3.5" fill="none" stroke="currentColor" strokeWidth={2.2} strokeLinecap="round" strokeLinejoin="round">
        <path className="ton-check-draw [animation-delay:90ms] [animation-duration:200ms]" d="M5 12.5l4.5 4.5L19 7.5" />
      </svg>
    </span>
  );
}

/** "Waiting for your device…" with the pixel loader and one help line. Same height as Connected's head. */
export function PairingWaiting({
  title = "Waiting for your device…",
  help,
  errorText,
  onRetry,
  retryLabel = "Try again",
  className,
}: {
  title?: string;
  help: React.ReactNode;
  /** Shown when waiting stopped on a terminal error (expired/failed key or 4xx status, M6). */
  errorText?: string | null;
  onRetry?: () => void;
  retryLabel?: string;
  className?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot="pairing-waiting"
      role="status"
      aria-live="polite"
      className={cn("flex min-h-[52px] min-w-0 items-center justify-between gap-3 rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-2.5", className)}
    >
      <div className="flex min-w-0 items-center gap-3">
        <span className="grid size-7 shrink-0 place-items-center">
          {errorText ? (
            <span aria-hidden="true" className="size-1.5 rounded-full bg-muted-foreground-3" />
          ) : (
            <DotGridLoader size={12} className="text-muted-foreground-2" label="Waiting" />
          )}
        </span>
        <span className="flex min-w-0 flex-col gap-0.5">
          {errorText ? (
            <span className="text-caption font-medium text-foreground">{errorText}</span>
          ) : (
            <span className="ton-shimmer w-fit text-caption font-medium">{title}</span>
          )}
          <span className="text-micro text-muted-foreground-2">{help}</span>
        </span>
      </div>
      {errorText && onRetry && (
        <Button type="button" variant="outline" size="xs" onClick={onRetry} className="shrink-0">
          {retryLabel}
        </Button>
      )}
    </div>
  );
}

/** "<name> is connected" with the device's facts and the two actions. */
export function PairingConnected({
  device,
  alreadyConnected = false,
  onStartThread,
  onDone,
  doneLabel = "Done",
  startLabel,
  className,
}: {
  device: PairedDevice;
  /** The setup key resolved to a computer already registered in this workspace (TON-334). */
  alreadyConnected?: boolean;
  /** Omit to hide "Start a thread on …" (onboarding continues instead). */
  onStartThread?: () => void;
  onDone?: () => void;
  doneLabel?: string;
  startLabel?: string;
  className?: string;
}): React.JSX.Element {
  const facts = useDeviceFacts(device.nodeId);
  // After a minute of asking, show what we have instead of skeletons that never resolve.
  const [mountedAt] = React.useState(() => Date.now());
  const [now, setNow] = React.useState(mountedAt);
  const pending = deviceFactsPending(facts.data);
  React.useEffect(() => {
    if (!pending) return;
    const t = window.setTimeout(() => setNow(Date.now()), DEVICE_FACTS_SETTLE_MS);
    return () => window.clearTimeout(t);
  }, [pending]);
  const settled = now - mountedAt >= DEVICE_FACTS_SETTLE_MS;
  const rows = deviceFactRows(device, facts.data, { settled });
  const online = device.online;
  return (
    <div
      data-slot="pairing-connected"
      data-online={online ? "true" : "false"}
      data-already-connected={alreadyConnected ? "true" : undefined}
      role="status"
      aria-live="polite"
      className={cn("flex min-w-0 flex-col gap-3 rounded-lg border-[0.5px] border-border-2 px-3 py-3", className)}
    >
      <div className="flex min-h-7 min-w-0 items-center gap-3">
        {online ? (
          <ConnectedCheck />
        ) : (
          <span aria-hidden="true" className="grid size-7 shrink-0 place-items-center rounded-full border-[0.5px] border-border-2">
            <span className="size-1.5 rounded-full bg-muted-foreground-3" />
          </span>
        )}
        <span className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate text-caption font-medium text-foreground">
            {alreadyConnected
              ? online
                ? `This computer is already connected as ${device.name}`
                : `This computer is already paired as ${device.name}`
              : online
                ? `${device.name} is connected`
                : `${device.name} was added`}
          </span>
          <span className="text-micro text-muted-foreground-2">
            {!online
              ? device.kind === "ssh"
                ? "Can't reach it yet; check the host and its key on Devices"
                : "Offline right now; it connects when it's back"
              : device.access === "selected" ? "Shared with specific people" : device.access === "shared"
                ? "Shared with the workspace"
                : "Personal, only you can use it"}
          </span>
        </span>
      </div>
      <dl data-slot="device-facts" className="grid grid-cols-[72px_minmax(0,1fr)] gap-x-3 gap-y-1 pl-10 text-caption">
        {rows.map((row) => (
          <React.Fragment key={row.label}>
            <dt className="text-muted-foreground-2">{row.label}</dt>
            <dd className={cn("min-w-0 truncate", row.muted ? "text-muted-foreground-2" : "text-foreground")}>
              {row.pending ? (
                <span className="inline-flex items-center gap-1.5 text-muted-foreground-2">
                  <Skeleton className="h-3 w-24 rounded-[3px]" />
                  <span className="sr-only">Checking</span>
                </span>
              ) : (
                row.value
              )}
            </dd>
          </React.Fragment>
        ))}
      </dl>
      <DeviceAddedAgain device={device} className="pl-10" />
      {(onStartThread || onDone) && (
        <div className="flex flex-wrap items-center justify-end gap-2 pt-0.5">
          {onDone && (
            <Button type="button" variant="ghost" size="sm" onClick={onDone}>
              {doneLabel}
            </Button>
          )}
          {onStartThread && (
            <Button type="button" variant="outline" size="sm" onClick={onStartThread} className="max-w-full">
              <span className="truncate">{startLabel ?? `Start a thread on ${device.name}`}</span>
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

/** Points the home composer at the device and opens /new. */
export function useStartThreadOnDevice(navigate: (to: string) => void): (device: PairedDevice) => void {
  const setSelectedTargetId = useComposerStore((s) => s.setSelectedTargetId);
  return React.useCallback(
    (device: PairedDevice) => {
      setSelectedTargetId(deviceTargetId(device));
      navigate("/new");
    },
    [navigate, setSelectedTargetId],
  );
}

/** Waiting until `device` arrives, then Connected. One slot, so the panel only grows once. */
export function PairingStatus({
  device,
  alreadyConnected = false,
  waitingHelp,
  waitingTitle,
  waitingError,
  onRetryWaiting,
  retryWaitingLabel,
  onStartThread,
  onDone,
  doneLabel,
}: {
  device: PairedDevice | null;
  alreadyConnected?: boolean;
  waitingHelp: React.ReactNode;
  waitingTitle?: string;
  waitingError?: string | null;
  onRetryWaiting?: () => void;
  retryWaitingLabel?: string;
  onStartThread?: (device: PairedDevice) => void;
  onDone?: () => void;
  doneLabel?: string;
}): React.JSX.Element {
  return device ? (
    <div key="connected" className="ton-step-forward">
      <PairingConnected
        device={device}
        alreadyConnected={alreadyConnected}
        onStartThread={onStartThread ? () => onStartThread(device) : undefined}
        onDone={onDone}
        doneLabel={doneLabel}
      />
    </div>
  ) : (
    <PairingWaiting
      key="waiting"
      title={waitingTitle}
      help={waitingHelp}
      errorText={waitingError}
      onRetry={onRetryWaiting}
      retryLabel={retryWaitingLabel}
    />
  );
}
