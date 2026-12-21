/**
 * Onboarding "Set up a device" (TON-196, brief §3): after workspace and profile, one optional
 * step that adds a computer with the same pieces as Add a device. Three ways (Desktop app
 * recommended, Command line, SSH host), each with its light drawing and the shared waiting →
 * connected state. Skippable: cloud machines work without a device.
 */
import * as React from "react";
import { ArrowLeft, ChevronRight, Monitor, Server, SquareTerminal } from "lucide-react";
import { useDevices, usePlatform, type PairedDevice } from "@ton618/core";
import { Pill, Skeleton, cn } from "@ton618/ui";
import { CommandBox, usePairCommand } from "../machines/add-device-picker";
import { DesktopDownloadCard, ThisComputerRow } from "../machines/devices-section";
import { DeviceIllustration, type DeviceIllustrationKind } from "../machines/device-illustrations";
import {
  PairingConnected,
  PairingStatus,
  useDeviceSessionKey,
  useNewDevice,
  useSetupKeyWatch,
} from "../machines/device-pairing";
import { SshHostForm } from "../machines/ssh-host-form";

const WAYS: ReadonlyArray<{ id: DeviceIllustrationKind; label: string; hint: string; icon: React.ReactNode }> = [
  { id: "desktop", label: "Desktop app", hint: "Sign in once, stays connected", icon: <Monitor className="size-4" /> },
  { id: "cli", label: "Command line", hint: "One command, pairs itself", icon: <SquareTerminal className="size-4" /> },
  { id: "ssh", label: "SSH host", hint: "Host, user and key", icon: <Server className="size-4" /> },
];

const ROW =
  "flex w-full min-w-0 cursor-pointer items-center gap-3 px-4 py-3 text-left outline-none transition-colors hover:bg-secondary/35 focus-visible:bg-secondary/35";

export function OnboardingDeviceStep({
  className,
  onAdded,
}: {
  className?: string;
  /** A device connected or was added during this step. */
  onAdded?: (device: PairedDevice) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const devices = useDevices();
  const session = useDeviceSessionKey();
  const [way, setWay] = React.useState<DeviceIllustrationKind | null>(null);
  const [sshAdded, setSshAdded] = React.useState<{ session: string; device: PairedDevice } | null>(null);
  const activeSshAdded = sshAdded?.session === session ? sshAdded.device : null;
  // Reserve list-based detection for Desktop only; CLI resolves exclusively from its setup-key ID (M4).
  const watchingDesktop = way === "desktop";
  const freshDesktop = useNewDevice(watchingDesktop, "personal");
  const existing = (devices.data ?? []).filter((d) => !d.revokedAt && d.kind !== "pool");

  React.useEffect(() => {
    setSshAdded((prev) => (prev && prev.session !== session ? null : prev));
  }, [session]);

  React.useEffect(() => {
    if (watchingDesktop && freshDesktop) onAdded?.(freshDesktop);
  }, [watchingDesktop, freshDesktop, onAdded]);

  return (
    <div className={cn("flex min-w-0 flex-col gap-4", className)} data-slot="onboarding-device">
      {way === null ? (
        <>
          <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-2">
            {WAYS.map((w) => (
              <button key={w.id} type="button" className={ROW} onClick={() => setWay(w.id)} data-slot={`onboarding-device-${w.id}`}>
                <span className="grid size-8 shrink-0 place-items-center rounded-md text-muted-foreground-1">{w.icon}</span>
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="flex min-w-0 items-center gap-2">
                    <span className="truncate text-label font-medium text-foreground">
                      {w.id === "desktop" && platform.isDesktop ? (platform.os === "macos" ? "This Mac" : "This computer") : w.label}
                    </span>
                    {w.id === "desktop" && <Pill size="sm">Recommended</Pill>}
                  </span>
                  <span className="truncate text-caption text-muted-foreground-2">{w.hint}</span>
                </span>
                <ChevronRight className="size-4 shrink-0 text-muted-foreground-3" />
              </button>
            ))}
          </div>
          <ExistingDevices devices={existing} loading={devices.isLoading} />
        </>
      ) : (
        <div key={way} className="ton-step-forward flex min-w-0 flex-col gap-4">
          <div className="flex min-w-0 items-center gap-3">
            <button
              type="button"
              onClick={() => {
                setWay(null);
                setSshAdded(null);
              }}
              aria-label="Other ways"
              className="grid size-7 shrink-0 cursor-pointer place-items-center rounded-md text-muted-foreground-2 outline-none hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover"
            >
              <ArrowLeft className="size-4" />
            </button>
            <DeviceIllustration kind={way} />
            <span className="min-w-0 text-caption text-muted-foreground-1">
              {way === "desktop"
                ? "Install the app on your computer and sign in. It shows up here."
                : way === "cli"
                  ? "Run this on the computer you are adding (macOS or Linux)."
                  : "This server connects to the host with a key you add."}
            </span>
          </div>
          {way === "desktop" ? (
            <>
              {platform.isDesktop ? <ThisComputerRow access="personal" onAdded={() => undefined} /> : <DesktopDownloadCard />}
              <PairingStatus device={freshDesktop} waitingHelp="Open the app and sign in with this account." />
            </>
          ) : way === "cli" ? (
            <CliPair key={session} onResolved={onAdded} />
          ) : activeSshAdded ? (
            <PairingConnected device={activeSshAdded} />
          ) : (
            <SshHostForm
              key={session}
              access="personal"
              onAdded={(d) => {
                setSshAdded({ session, device: d });
                onAdded?.(d);
              }}
              onCancel={() => setWay(null)}
            />
          )}
        </div>
      )}
    </div>
  );
}

function CliPair({
  onResolved,
}: {
  onResolved?: (device: PairedDevice) => void;
}): React.JSX.Element {
  const [resolved, setResolved] = React.useState(false);
  const { command, key, error, renew } = usePairCommand("personal", { paused: resolved });
  const allowListFallback = Boolean(key && !key.id);
  const legacyFresh = useNewDevice(allowListFallback, "personal");
  const handleRenew = React.useCallback(() => {
    setResolved(false);
    renew();
  }, [renew]);
  const handleResolved = React.useCallback(
    (d: PairedDevice) => {
      setResolved(true);
      onResolved?.(d);
    },
    [onResolved],
  );
  return (
    <>
      <CommandBox command={command} error={error} onRetry={handleRenew} />
      <OnboardingCliPairing
        device={legacyFresh}
        allowListFallback={allowListFallback}
        setupKeyId={key?.id ?? null}
        onResolved={handleResolved}
        onRenewKey={handleRenew}
      />
    </>
  );
}

/**
 * Watches the onboarding Command line step: resolves exclusively from `setupKeyId` when present
 * (so unrelated devices in the workspace list never complete onboarding, M4), falls back to
 * `device` only on older servers without setup-key IDs, and surfaces terminal errors (M6).
 */
export function OnboardingCliPairing({
  device,
  allowListFallback = false,
  setupKeyId,
  onResolved,
  onRenewKey,
}: {
  device: PairedDevice | null;
  allowListFallback?: boolean;
  setupKeyId: string | null;
  onResolved?: (device: PairedDevice) => void;
  onRenewKey?: () => void;
}): React.JSX.Element {
  const watch = useSetupKeyWatch(true, setupKeyId);
  const resolved = watch.resolution?.device ?? (allowListFallback ? device : null);
  const alreadyConnected = Boolean(watch.resolution?.alreadyConnected);
  const notifiedRef = React.useRef<string | null>(null);

  React.useEffect(() => {
    if (!resolved) {
      notifiedRef.current = null;
      return;
    }
    const marker = `${setupKeyId ?? "legacy"}:${resolved.nodeId}`;
    if (notifiedRef.current === marker) return;
    notifiedRef.current = marker;
    onResolved?.(resolved);
  }, [resolved, setupKeyId, onResolved]);

  const waitingError =
    watch.terminalError === "expired"
      ? "This setup key expired."
      : watch.terminalError === "failed"
        ? "Pairing didn't finish for this setup key."
        : watch.terminalError === "error"
          ? "Couldn't check pairing status."
          : null;
  const retryHandler =
    watch.terminalError === "expired" || watch.terminalError === "failed"
      ? onRenewKey ?? watch.retryStatus
      : watch.retryStatus;
  const retryLabel =
    watch.terminalError === "expired" || watch.terminalError === "failed"
      ? onRenewKey
        ? "New command"
        : "Try again"
      : "Try again";

  return (
    <PairingStatus
      device={resolved}
      alreadyConnected={alreadyConnected}
      waitingHelp={
        waitingError
          ? "Copy a fresh command and run it on the machine you want to add."
          : "Run the command on the machine you want to add."
      }
      waitingError={waitingError}
      onRetryWaiting={waitingError ? retryHandler : undefined}
      retryWaitingLabel={retryLabel}
    />
  );
}

/** Devices already here (an invited member, or a second visit): a quiet line, never a wall. */
function ExistingDevices({ devices, loading }: { devices: PairedDevice[]; loading: boolean }): React.JSX.Element {
  return (
    <div className="min-h-[1lh] text-caption text-muted-foreground-2">
      {loading ? (
        <Skeleton className="inline-block h-3 w-48 align-middle" />
      ) : devices.length > 0 ? (
        <>
          Already here: <span className="text-foreground">{devices.slice(0, 3).map((d) => d.name).join(", ")}</span>
          {devices.length > 3 ? ` and ${devices.length - 3} more` : ""}.
        </>
      ) : (
        "You can skip this: Cloud works without a device, and you can add one later from Devices."
      )}
    </div>
  );
}
