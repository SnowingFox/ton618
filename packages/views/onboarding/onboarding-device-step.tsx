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
import { PairingConnected, PairingStatus, useNewDevice, useSetupKeyResolution } from "../machines/device-pairing";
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
  const [way, setWay] = React.useState<DeviceIllustrationKind | null>(null);
  const [sshAdded, setSshAdded] = React.useState<PairedDevice | null>(null);
  const watching = way === "desktop" || way === "cli";
  const fresh = useNewDevice(watching, "personal");
  const existing = (devices.data ?? []).filter((d) => !d.revokedAt && d.kind !== "pool");

  React.useEffect(() => {
    if (fresh) onAdded?.(fresh);
  }, [fresh, onAdded]);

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
              <PairingStatus device={fresh} waitingHelp="Open the app and sign in with this account." />
            </>
          ) : way === "cli" ? (
            <CliPair device={fresh} onResolved={onAdded} />
          ) : sshAdded ? (
            <PairingConnected device={sshAdded} />
          ) : (
            <SshHostForm
              access="personal"
              onAdded={(d) => {
                setSshAdded(d);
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
  device,
  onResolved,
}: {
  device: PairedDevice | null;
  onResolved?: (device: PairedDevice) => void;
}): React.JSX.Element {
  const { command, key, error, renew } = usePairCommand("personal");
  return (
    <>
      <CommandBox command={command} error={error} onRetry={renew} />
      <OnboardingCliPairing device={device} setupKeyId={key?.id ?? null} onResolved={onResolved} />
    </>
  );
}

/**
 * Watches the onboarding Command line step: resolves to a new device (fresh or switched from an
 * older account) or to an already-registered device in this workspace (TON-334).
 */
export function OnboardingCliPairing({
  device,
  setupKeyId,
  onResolved,
}: {
  device: PairedDevice | null;
  setupKeyId: string | null;
  onResolved?: (device: PairedDevice) => void;
}): React.JSX.Element {
  const keyResolution = useSetupKeyResolution(true, setupKeyId);
  const resolved = device ?? keyResolution?.device ?? null;
  const alreadyConnected = !device && Boolean(keyResolution?.alreadyConnected);
  React.useEffect(() => {
    if (!device && keyResolution?.device) onResolved?.(keyResolution.device);
  }, [device, keyResolution?.device, onResolved]);
  return (
    <PairingStatus
      device={resolved}
      alreadyConnected={alreadyConnected}
      waitingHelp="Run the command on the machine you want to add."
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
