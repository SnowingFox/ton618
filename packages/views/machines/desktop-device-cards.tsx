import * as React from "react";
import { Laptop } from "lucide-react";
import {
  detectDesktopArch,
  detectDesktopPlatform,
  resolveDesktopDownload,
  useDesktopDownloadInfo,
  useDevices,
  usePlatform,
  useUpdateDevice,
  type DesktopArch,
  type DesktopDownload,
  type DesktopOS,
  type PairedDevice,
  type PlatformDesktopConnection,
} from "@ton618/core";
import {
  Button,
  SetupRow,
  SetupStateAction,
  Skeleton,
  Ton618AppIcon,
  buttonVariants,
  copyText,
  toast,
} from "@ton618/ui";
import { useNavigation } from "../navigation";
import { resolveThisComputerView } from "./add-device-model";
import { AddDevicePicker } from "./add-device-picker";
import { DeviceInvites, useCanShareDevices, type DeviceAccess } from "./device-access-controls";
import {
  PairingStatus,
  useDeviceSessionKey,
  useNewDevice,
  useSetupKeyWatch,
  useStartThreadOnDevice,
} from "./device-pairing";

/** Desktop download for this browser: OS from the user agent, CPU refined by client hints. */
function useDesktopDownload(): DesktopDownload | null {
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
  const info = useDesktopDownloadInfo();
  return React.useMemo(
    () => (info.data ? resolveDesktopDownload(info.data, platform.os, platform.arch) : null),
    [info.data, platform],
  );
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
  const info = useDesktopDownloadInfo();
  const name = info.data?.productName?.trim() || "TON 618";
  return (
    <div
      data-slot="desktop-download"
      className="flex flex-col gap-4 rounded-lg border-[0.5px] border-border-2 px-4 py-4"
    >
      <div className="flex items-center gap-3">
        <Ton618AppIcon size={40} />
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-label font-medium text-foreground">{name} Desktop</span>
          <span className="text-caption text-muted-foreground-2">
            Sign in once. This computer is added and stays connected.
          </span>
        </div>
      </div>
      <div className="flex min-h-[var(--h-control-sm,28px)] min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
        {download ? (
          <>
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
          </>
        ) : info.isError ? (
          <span className="text-caption text-muted-foreground-2">Couldn't load the download. Try again later.</span>
        ) : (
          <span aria-hidden="true" className="flex items-center gap-3">
            <Skeleton className="h-7 w-40 rounded-md" />
            <Skeleton className="h-3 w-32" />
          </span>
        )}
      </div>
    </div>
  );
}

/**
 * "This Mac" inside the desktop app: one click registers this computer with the signed-in
 * account (Remote mode) at the chosen scope. In Local mode it already is the Local Machine.
 */
export function ThisComputerRow({
  access,
  onAdded,
}: {
  access: DeviceAccess;
  onAdded: () => void;
}): React.JSX.Element | null {
  const platform = usePlatform();
  const desktopAuth = platform.desktopAuth;
  const devicesQuery = useDevices();
  const update = useUpdateDevice();
  const memberUserIds = React.useContext(DeviceInvites);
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
  const mounted = React.useRef(false);
  React.useEffect(() => {
    mounted.current = true;
    void refresh();
    return () => {
      mounted.current = false;
    };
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
      if (!mounted.current) return;
      if (!res.ok || !res.nodeId) {
        toast.error(res.error || `Couldn't add ${computer}`);
        return;
      }
      if (access !== "personal") {
        try {
          const devices = await devicesQuery.refetch({ throwOnError: true });
          if (!mounted.current) return;
          const enrolled = devices.data?.find((d) => d.nodeId === res.nodeId);
          if (enrolled?.access !== "personal") throw new Error("Review its current access in Device settings.");
          await update.mutateAsync({
            nodeId: res.nodeId,
            patch: { access, memberUserIds, sharingVersion: enrolled.sharingVersion },
          });
        } catch (err) {
          if (!mounted.current) return;
          toast.error(`Added ${computer}. ${err instanceof Error ? err.message : "Couldn't share it."}`);
          await refresh();
          return;
        }
      }
      if (!mounted.current) return;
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
 * Add a device (TON-146, picker since TON-190): see add-device-picker.tsx. The Desktop step is
 * "Add this Mac" in the app and the download (from this server's download source) on the web;
 * the Command line step and SSH host carry this server's endpoint and a single-use pair code.
 */
export function AddDeviceDialog({
  open,
  onOpenChange,
  initialMode,
  onStartThread,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** "Start a thread on <device>": opens Home on it, unless given. Null leaves the button out. */
  onStartThread?: ((device: PairedDevice) => void) | null;
  /** Open straight on a step (`ton devices add-ssh` docs link, empty state). */
  initialMode?: "computer" | "ssh" | "cli";
}): React.JSX.Element {
  const platform = usePlatform();
  const canShare = useCanShareDevices();
  const desktop = platform.isDesktop && Boolean(platform.desktopAuth);
  const session = useDeviceSessionKey();
  const fresh = useNewDevice(open, "personal");
  const info = useDesktopDownloadInfo();
  const nav = useNavigation();
  const openHome = useStartThreadOnDevice(nav.push);
  const startThread = onStartThread === null ? undefined : (onStartThread ?? openHome);

  return (
    <AddDevicePicker
      key={session}
      open={open}
      onOpenChange={onOpenChange}
      initialWay={initialMode === "ssh" ? "ssh" : initialMode === "cli" ? "cli" : undefined}
      canShare={canShare}
      onStartThread={startThread}
      renderDesktop={(access, _close) =>
        desktop ? (
          <>
            <ThisComputerRow access={access} onAdded={() => undefined} />
            <AnotherComputerLine url={info.data?.pageUrl} name={info.data?.productName} />
          </>
        ) : (
          <DesktopDownloadCard />
        )
      }
      watcher={(access, close, way, cli) => {
        if (way === "desktop" && !desktop && fresh?.access === "personal" && access !== "personal") {
          return <ConfirmDesktopShare device={fresh} access={access} onClose={close} />;
        }
        const onStart = startThread && ((device: PairedDevice) => {
          close();
          startThread(device);
        });
        if (way === "cli") {
          return (
            <CliPairingWatcher
              open={open}
              setupKeyId={cli?.setupKeyId ?? null}
              allowListFallback={cli?.allowListFallback ?? false}
              fresh={fresh}
              onResolved={cli?.onResolved}
              onRenewKey={cli?.onRenewKey}
              onDone={close}
              onStartThread={onStart}
            />
          );
        }
        return (
          <PairingStatus
            device={fresh}
            waitingTitle={way === "desktop" && desktop ? "Waiting for a computer…" : undefined}
            waitingHelp={
              desktop
                ? "Add this computer above, or sign in to the app on another one."
                : "Open the app and sign in with this account."
            }
            onDone={close}
            onStartThread={onStart}
          />
        );
      }}
    />
  );
}

/**
 * Watches the Command line step: when the server minted a key with an ID, resolves exclusively
 * from that setup key so unrelated devices in the list cannot complete it (M4). Reserves list
 * fallback for older servers that issue no setup-key ID, and surfaces terminal errors with a
 * recovery action (M6).
 */
export function CliPairingWatcher({
  open,
  setupKeyId,
  allowListFallback = false,
  fresh,
  onResolved,
  onRenewKey,
  onDone,
  onStartThread,
}: {
  open: boolean;
  setupKeyId: string | null;
  allowListFallback?: boolean;
  fresh: PairedDevice | null;
  onResolved?: () => void;
  onRenewKey?: () => void;
  onDone?: () => void;
  onStartThread?: (device: PairedDevice) => void;
}): React.JSX.Element {
  const watch = useSetupKeyWatch(open, setupKeyId);
  const device = watch.resolution?.device ?? (allowListFallback ? fresh : null);
  const alreadyConnected = Boolean(watch.resolution?.alreadyConnected);

  React.useEffect(() => {
    if (device) onResolved?.();
  }, [device, onResolved]);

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
      device={device}
      alreadyConnected={alreadyConnected}
      waitingHelp={
        waitingError
          ? "Copy a fresh command and run it on the machine you want to add."
          : "Run the command on the machine you want to add."
      }
      waitingError={waitingError}
      onRetryWaiting={waitingError ? retryHandler : undefined}
      retryWaitingLabel={retryLabel}
      onDone={onDone}
      onStartThread={onStartThread}
    />
  );
}

/** In the desktop app: the link for another computer, from this server's download source. */
function AnotherComputerLine({ url, name }: { url?: string; name?: string }): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  return (
    <div className="flex min-w-0 items-center justify-between gap-3 text-caption">
      <span className="min-w-0 text-muted-foreground-2">
        Another computer: install {name?.trim() || "TON 618"} Desktop there and sign in.
      </span>
      <SetupStateAction
        className="shrink-0 text-caption"
        disabled={!url}
        onClick={() =>
          url &&
          void copyText(url).then((ok) => {
            if (ok) setCopied(true);
          })
        }
      >
        {copied ? "Link copied" : "Copy link"}
      </SetupStateAction>
    </div>
  );
}

// A browser download cannot carry an enrollment ID. Confirm the actual device
// before promotion so another concurrent enrollment can never be silently shared.
function ConfirmDesktopShare({ device, access, onClose }: {
  device: import("@ton618/core").PairedDevice;
  access: DeviceAccess;
  onClose: () => void;
}) {
  const update = useUpdateDevice();
  const memberUserIds = React.useContext(DeviceInvites);
  return (
    <div className="flex flex-col gap-2 text-caption">
      <span>Share {device.name} with {access === "selected" ? "the selected people" : "everyone in the workspace"}?</span>
      <div className="flex items-center gap-2">
        <Button variant="plate" size="sm" disabled={update.isPending}
          onClick={() => update.mutate({ nodeId: device.nodeId, patch: { access, memberUserIds, sharingVersion: device.sharingVersion } },
            { onError: (err) => toast.error(err.message) })}>Share device</Button>
        <Button variant="ghost" size="sm" disabled={update.isPending} onClick={onClose}>Keep personal</Button>
      </div>
    </div>
  );
}
