/**
 * Magpie (TON-196, brief §5): the sidebar card in Capy's ref-3 style and the guide sheet it opens.
 *
 * Card: shown when this person has no Magpie route and no subscription of their own connected
 * (and the Finish setting up card isn't already asking). The official Magpie icon on a quiet
 * hairline plate, "Use your subscription in TON 618", one muted line. Closing it is remembered.
 *
 * Sheet: one column of numbered steps that follow real state.
 *   1. A device. With none: the Desktop app (recommended) or one CLI command, inline, with the
 *      shared waiting → connected state. With one: done, names it.
 *   2. Magpie on that device: the official app download, the install line, other ways (Go,
 *      Docker) and the official links.
 *   3. Waiting → found: the device reports Magpie (the relay sees it); then "Your subscription
 *      models are ready" and a way to the model picker.
 *
 * Magpie stays the only route that turns on by itself (TON-144): nothing here connects a CLI
 * subscription; those still need Connect in Settings → Models.
 */
import * as React from "react";
import { ArrowUpRight, Check, X } from "lucide-react";
import { useDevices, useGatewayStatus, usePlatform, type PairedDevice } from "@ton618/core";
import {
  Button,
  CARD_CLASS,
  DotGridLoader,
  MagpieAppIcon,
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
  buttonVariants,
  cn,
} from "@ton618/ui";
import { useNavigation } from "../navigation";
import { CommandBox, usePairCommand } from "../machines/add-device-picker";
import { DesktopDownloadCard } from "../machines/devices-section";
import {
  PairingStatus,
  useDeviceSessionKey,
  useNewDevice,
  useSetupKeyWatch,
} from "../machines/device-pairing";
import { RelayIllustration } from "../machines/device-illustrations";
import { openModelPicker } from "../model-picker/model-picker";
import {
  MAGPIE_GO_INSTALL_COMMAND,
  MAGPIE_INSTALL_COMMAND,
  MAGPIE_LINKS,
  magpieGuideStage,
} from "./setup-progress";
import { OPEN_MAGPIE_GUIDE_EVENT, useDismissedCards, useSetupState } from "./use-setup-state";

export const MAGPIE_CARD_TITLE = "Use your subscription in TON 618";
export const MAGPIE_CARD_LINE = "Magpie relays your Claude/Codex subscription to TON 618.";

/** The official icon on a flat plate, the ref-3 "visual on top". */
function MagpieVisual({ className }: { className?: string }): React.JSX.Element {
  return (
    <div
      aria-hidden="true"
      className={cn(
        "grid h-[72px] place-items-center rounded-[calc(var(--radius-card)-3px)] bg-secondary/60",
        className,
      )}
    >
      <MagpieAppIcon size={44} className="rounded-[10px] ring-[0.5px] ring-border-2" />
    </div>
  );
}

/** ref-3: visual on top, bold title, one muted line. The whole card opens the guide. */
export function MagpieCard({
  onOpen,
  onClose,
  className,
}: {
  onOpen: () => void;
  onClose?: () => void;
  className?: string;
}): React.JSX.Element {
  return (
    <div data-slot="magpie-card" className={cn("group/magpie relative", className)}>
      <button
        type="button"
        onClick={onOpen}
        className={cn(
          CARD_CLASS,
          "flex w-full cursor-pointer flex-col gap-2 p-1.5 pb-2.5 text-left outline-none transition-colors hover:bg-row-hover/40 focus-visible:ring-2 focus-visible:ring-ring/25",
        )}
      >
        <MagpieVisual />
        <span className="flex min-w-0 flex-col gap-0.5 px-1.5">
          <span className="line-clamp-2 text-label font-medium text-foreground">{MAGPIE_CARD_TITLE}</span>
          <span className="line-clamp-2 text-caption text-muted-foreground-2">{MAGPIE_CARD_LINE}</span>
        </span>
      </button>
      {onClose && (
        <button
          type="button"
          onClick={onClose}
          aria-label="Close the Magpie card"
          className="absolute top-2.5 right-2.5 grid size-5 cursor-pointer place-items-center rounded-md text-muted-foreground-2 opacity-0 outline-none transition-opacity group-hover/magpie:opacity-100 hover:bg-row-hover hover:text-foreground focus-visible:opacity-100 pointer-coarse:opacity-100"
        >
          <X className="size-3" />
        </button>
      )}
    </div>
  );
}

/**
 * The sidebar slot: the Magpie card when it applies and the checklist isn't showing, plus the
 * guide sheet (also opened by `openMagpieGuide()` from onboarding and the checklist).
 */
export function SidebarMagpieCard({ className }: { className?: string }): React.JSX.Element | null {
  const setup = useSetupState();
  const dismissed = useDismissedCards();
  const checklistShowing =
    setup.progress.ready && !setup.progress.complete && !dismissed.isDismissed("finish-setup");
  const show =
    setup.progress.ready &&
    dismissed.loaded &&
    !checklistShowing &&
    !setup.subscriptionReady &&
    !dismissed.isDismissed("magpie-guide");
  return show ? (
    <div className={cn("glass-rise-in px-2 pb-2", className)}>
      <MagpieCard onOpen={() => window.dispatchEvent(new Event(OPEN_MAGPIE_GUIDE_EVENT))} onClose={() => dismissed.dismiss("magpie-guide")} />
    </div>
  ) : null;
}

/** Mounted once in the shell (and on /onboarding): listens for `openMagpieGuide()`. */
export function MagpieGuideHost(): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  React.useEffect(() => {
    const onOpen = () => setOpen(true);
    window.addEventListener(OPEN_MAGPIE_GUIDE_EVENT, onOpen);
    return () => window.removeEventListener(OPEN_MAGPIE_GUIDE_EVENT, onOpen);
  }, []);
  return <MagpieGuideSheet open={open} onOpenChange={setOpen} />;
}

function StepNumber({ n, done, active }: { n: number; done: boolean; active: boolean }): React.JSX.Element {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "grid size-5 shrink-0 place-items-center rounded-full text-micro tabular-nums",
        done
          ? "bg-secondary text-muted-foreground-1"
          : active
            ? "border-[0.5px] border-foreground/50 text-foreground"
            : "border-[0.5px] border-border-2 text-muted-foreground-2",
      )}
    >
      {done ? <Check className="size-3" strokeWidth={2.5} /> : n}
    </span>
  );
}

function GuideStep({
  n,
  title,
  done,
  active,
  aside,
  children,
}: {
  n: number;
  title: string;
  done: boolean;
  active: boolean;
  aside?: React.ReactNode;
  children?: React.ReactNode;
}): React.JSX.Element {
  return (
    <li data-slot="magpie-guide-step" data-done={done ? "true" : "false"} className="flex min-w-0 gap-3">
      <div className="flex flex-col items-center pt-px">
        <StepNumber n={n} done={done} active={active} />
      </div>
      <div className="flex min-w-0 flex-1 flex-col gap-2.5 pb-1">
        <div className="flex min-h-5 min-w-0 items-center justify-between gap-3">
          <span className={cn("text-label font-medium", done || active ? "text-foreground" : "text-muted-foreground-2")}>{title}</span>
          {aside}
        </div>
        {children}
      </div>
    </li>
  );
}

function ExternalLink({ href, children }: { href: string; children: React.ReactNode }): React.JSX.Element {
  return (
    <a
      href={href}
      target="_blank"
      rel="noreferrer"
      className="inline-flex items-center gap-0.5 text-caption text-muted-foreground-1 underline-offset-2 hover:text-foreground hover:underline"
    >
      {children}
      <ArrowUpRight className="size-3" />
    </a>
  );
}

/** Step 1 when there is no device: Desktop (recommended) or one CLI command, then waiting. */
function DeviceFirst({
  onConnected,
  onPendingCliChange,
}: {
  onConnected: (resolved: { device: PairedDevice; alreadyConnected: boolean }) => void;
  onPendingCliChange?: (pending: boolean) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const [way, setWay] = React.useState<"desktop" | "cli">("desktop");
  const [resolved, setResolved] = React.useState(false);
  const { command, key, error, renew } = usePairCommand("personal", { paused: way !== "cli" || resolved });
  const allowListFallback = way === "desktop" || Boolean(way === "cli" && key && !key.id);
  const fresh = useNewDevice(allowListFallback, "personal");
  const watch = useSetupKeyWatch(way === "cli", key?.id ?? null);
  const device = way === "cli"
    ? watch.resolution?.device ?? (allowListFallback ? fresh : null)
    : fresh;
  const alreadyConnected = way === "cli" && Boolean(watch.resolution?.alreadyConnected);
  const holdCliStep = way === "cli" && !allowListFallback && !device;
  const notifiedRef = React.useRef<string | null>(null);

  React.useEffect(() => {
    onPendingCliChange?.(holdCliStep);
    return () => onPendingCliChange?.(false);
  }, [holdCliStep, onPendingCliChange]);

  React.useEffect(() => {
    if (!device) return;
    const marker = `${way}:${key?.id ?? "list"}:${device.nodeId}`;
    if (notifiedRef.current === marker) return;
    notifiedRef.current = marker;
    setResolved(true);
    onConnected({ device, alreadyConnected });
  }, [device, alreadyConnected, way, key?.id, onConnected]);

  const handleRenew = React.useCallback(() => {
    setResolved(false);
    renew();
  }, [renew]);

  const waitingError =
    way === "cli"
      ? watch.terminalError === "expired"
        ? "This setup key expired."
        : watch.terminalError === "failed"
          ? "Pairing didn't finish for this setup key."
          : watch.terminalError === "error"
            ? "Couldn't check pairing status."
            : null
      : null;
  const retryHandler =
    watch.terminalError === "expired" || watch.terminalError === "failed"
      ? handleRenew
      : watch.retryStatus;
  const retryLabel =
    watch.terminalError === "expired" || watch.terminalError === "failed"
      ? "New command"
      : "Try again";

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <p className="text-caption text-muted-foreground-1">
        Magpie runs on a computer of yours, and TON 618 reaches it through that computer. Add one first.
      </p>
      <div role="tablist" aria-label="How to add it" className="inline-flex w-fit items-center gap-0.5">
        {(
          [
            { id: "desktop", label: "Desktop app · recommended" },
            { id: "cli", label: "Command line" },
          ] as const
        ).map((tab) => (
          <button
            key={tab.id}
            type="button"
            role="tab"
            aria-selected={way === tab.id}
            onClick={() => setWay(tab.id)}
            className={cn(
              "h-6 cursor-pointer rounded-md px-2 text-caption outline-none transition-colors focus-visible:bg-row-hover",
              way === tab.id ? "bg-row-hover text-foreground" : "text-muted-foreground-2 hover:text-foreground",
            )}
          >
            {tab.label}
          </button>
        ))}
      </div>
      {way === "desktop" ? (
        platform.isDesktop ? (
          <p className="text-caption text-muted-foreground-2">Add this computer from Devices → Add a device.</p>
        ) : (
          <DesktopDownloadCard />
        )
      ) : (
        <CommandBox command={command} error={error} onRetry={handleRenew} />
      )}
      <PairingStatus
        device={device}
        alreadyConnected={alreadyConnected}
        waitingHelp={
          waitingError
            ? "Copy a fresh command and run it on the machine you want to add."
            : way === "desktop"
              ? "Sign in to the app; this computer shows up here."
              : "Run the command on the machine you want to add."
        }
        waitingError={waitingError}
        onRetryWaiting={waitingError ? retryHandler : undefined}
        retryWaitingLabel={retryLabel}
      />
    </div>
  );
}

function InstallMagpie({ deviceName }: { deviceName?: string }): React.JSX.Element {
  const [more, setMore] = React.useState(false);
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <p className="text-caption text-muted-foreground-1">
        Install Magpie on {deviceName ? <span className="text-foreground">{deviceName}</span> : "that computer"} and add
        the plans you pay for in it. The app is the easiest way; the command installs the same thing.
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <a
          href={MAGPIE_LINKS.website}
          target="_blank"
          rel="noreferrer"
          className={buttonVariants({ variant: "outline", size: "sm", className: "gap-1.5" })}
        >
          <span>Download Magpie</span>
          <ArrowUpRight className="size-3" />
        </a>
        <span className="text-micro text-muted-foreground-2">macOS, Windows, Linux</span>
      </div>
      <CommandBox command={MAGPIE_INSTALL_COMMAND} />
      <div className="flex flex-col gap-2">
        <button
          type="button"
          onClick={() => setMore((v) => !v)}
          aria-expanded={more}
          className="w-fit cursor-pointer text-micro text-muted-foreground-2 underline-offset-2 hover:text-foreground hover:underline"
        >
          {more ? "Hide other ways" : "Other ways: Go, Docker"}
        </button>
        {more && (
          <div className="flex min-w-0 flex-col gap-2">
            <CommandBox command={MAGPIE_GO_INSTALL_COMMAND} />
            <p className="text-micro text-muted-foreground-2">
              Docker: see <ExternalLink href={MAGPIE_LINKS.docker}>the Docker guide</ExternalLink>
            </p>
          </div>
        )}
      </div>
      <div className="flex flex-wrap gap-x-4 gap-y-1">
        <ExternalLink href={MAGPIE_LINKS.website}>Website</ExternalLink>
        <ExternalLink href={MAGPIE_LINKS.docs}>Docs</ExternalLink>
        <ExternalLink href={MAGPIE_LINKS.repository}>Repository</ExternalLink>
        <ExternalLink href={MAGPIE_LINKS.releases}>Releases</ExternalLink>
      </div>
    </div>
  );
}

function MagpieWaiting(): React.JSX.Element {
  // The relay re-checks a device for Magpie at most every 5 s; while this waits, ask a little
  // more often than the shell's 15 s so "found" follows the install within seconds.
  useGatewayStatus({ refetchInterval: 4_000 });
  return (
    <div role="status" aria-live="polite" className="flex min-h-[52px] items-center gap-3 rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-2.5">
      <span className="grid size-7 shrink-0 place-items-center">
        <DotGridLoader size={12} className="text-muted-foreground-2" label="Waiting" />
      </span>
      <span className="flex min-w-0 flex-col gap-0.5">
        <span className="ton-shimmer w-fit text-caption font-medium">Waiting for Magpie…</span>
        <span className="text-micro text-muted-foreground-2">Open Magpie and add a plan. It shows up here on its own.</span>
      </span>
    </div>
  );
}

function MagpieReady({ onPickModel }: { onPickModel: () => void }): React.JSX.Element {
  return (
    <div role="status" aria-live="polite" className="ton-step-forward flex min-w-0 flex-col gap-3 rounded-lg border-[0.5px] border-border-2 px-3 py-3">
      <div className="flex items-center gap-3">
        <span className="ton-check-pop grid size-7 shrink-0 place-items-center rounded-full border-[0.5px] border-border-2 text-success [animation-duration:180ms]">
          <svg viewBox="0 0 24 24" className="size-3.5" fill="none" stroke="currentColor" strokeWidth={2.2} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path className="ton-check-draw [animation-delay:90ms] [animation-duration:200ms]" d="M5 12.5l4.5 4.5L19 7.5" />
          </svg>
        </span>
        <span className="flex min-w-0 flex-col gap-0.5">
          <span className="text-caption font-medium text-foreground">Your subscription models are ready</span>
          <span className="text-micro text-muted-foreground-2">Magpie found. Pick one of its models in any thread.</span>
        </span>
      </div>
      <div className="flex justify-end">
        <Button type="button" variant="outline" size="sm" onClick={onPickModel}>
          Pick a model
        </Button>
      </div>
    </div>
  );
}

export function MagpieGuideSheet({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const setup = useSetupState({ enabled: open });
  const devices = useDevices({ enabled: open });
  const session = useDeviceSessionKey();
  const nav = useNavigation();
  const [connected, setConnected] = React.useState<{
    session: string;
    device: PairedDevice;
    alreadyConnected: boolean;
  } | null>(null);
  const [pendingCli, setPendingCli] = React.useState<{ session: string; active: boolean }>({
    session,
    active: false,
  });
  const activeConnected = connected?.session === session ? connected : null;
  const cliKeyPending = pendingCli.session === session && pendingCli.active && !activeConnected;
  const hasDevice = cliKeyPending ? false : setup.hasDevice || Boolean(activeConnected);
  // While an identified CLI setup key is outstanding, keep Step 1 mounted across both
  // device-list and gateway/quota refreshes so unrelated devices never preempt it (M4).
  const stage = cliKeyPending
    ? "device"
    : magpieGuideStage({ hasDevice, magpieFound: setup.magpieFound });
  const liveConnectedDevice = activeConnected
    ? (devices.data ?? []).find((d) => d.nodeId === activeConnected.device.nodeId && !d.revokedAt) ??
      activeConnected.device
    : undefined;
  const device =
    liveConnectedDevice ??
    (devices.data ?? []).find((d) => !d.revokedAt && d.kind === "device" && d.online) ??
    (devices.data ?? []).find((d) => !d.revokedAt && d.kind === "device");
  const onConnected = React.useCallback(
    (resolved: { device: PairedDevice; alreadyConnected: boolean }) =>
      setConnected({ session, ...resolved }),
    [session],
  );
  const onPendingCliChange = React.useCallback(
    (active: boolean) => setPendingCli({ session, active }),
    [session],
  );

  React.useEffect(() => {
    if (!open) {
      setConnected(null);
      setPendingCli({ session, active: false });
      return;
    }
    setConnected((prev) => (prev && prev.session !== session ? null : prev));
    setPendingCli((prev) => (prev.session !== session ? { session, active: false } : prev));
  }, [open, session]);

  const pickModel = () => {
    onOpenChange(false);
    if (nav.pathname !== "/new" && !nav.pathname.startsWith("/threads/")) nav.push("/new");
    // The composer mounts its picker listener on the next frame after navigating.
    window.setTimeout(() => openModelPicker(), 120);
  };

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        showCloseButton={false}
        data-slot="magpie-guide"
        className="flex h-full w-full flex-col gap-0 bg-card p-0 sm:max-w-[480px]"
      >
        <div className="flex shrink-0 items-center justify-between gap-3 border-b-[0.5px] border-border-1 px-5 py-3.5 max-sm:pt-[max(0.875rem,env(safe-area-inset-top))]">
          <SheetTitle className="text-label font-medium text-foreground">{MAGPIE_CARD_TITLE}</SheetTitle>
          <Button type="button" variant="ghost" size="icon-xs" aria-label="Close" onClick={() => onOpenChange(false)}>
            <X className="size-4" />
          </Button>
        </div>
        <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-5 py-5 pb-[max(1.25rem,env(safe-area-inset-bottom))]">
          <div className="flex items-center gap-4">
            <MagpieAppIcon size={40} className="rounded-[9px] ring-[0.5px] ring-border-2" />
            <RelayIllustration className="max-sm:hidden" />
          </div>
          <SheetDescription className="text-caption text-muted-foreground-1">
            Magpie relays the Claude, ChatGPT and other plans you already pay for from your own computer.
            Your sign-ins stay there; TON 618 never sees them, and nothing is billed by us.
          </SheetDescription>
          {!setup.progress.ready ? (
            <div aria-hidden="true" className="flex flex-col gap-4">
              {[0, 1, 2].map((i) => (
                <div key={i} className="flex items-center gap-3">
                  <span className="size-5 rounded-full bg-secondary" />
                  <span className="h-3.5 w-40 rounded-[3px] bg-secondary" />
                </div>
              ))}
            </div>
          ) : (
            <ol className="flex flex-col gap-5">
              <GuideStep
                n={1}
                title={hasDevice ? `Device${device ? `: ${device.name}` : ""}` : "Add a device"}
                done={hasDevice}
                active={stage === "device"}
              >
                {stage === "device" ? (
                  <DeviceFirst key={session} onConnected={onConnected} onPendingCliChange={onPendingCliChange} />
                ) : activeConnected?.alreadyConnected && device ? (
                  <p data-slot="magpie-already-paired" className="text-caption text-muted-foreground-1">
                    {device.online
                      ? `This computer is already connected as ${device.name}.`
                      : `This computer is already paired as ${device.name} (offline right now).`}
                  </p>
                ) : null}
              </GuideStep>
              <GuideStep n={2} title="Install Magpie" done={stage === "found"} active={stage === "install"}>
                {stage === "install" && <InstallMagpie deviceName={device?.name} />}
              </GuideStep>
              <GuideStep n={3} title="Magpie found" done={stage === "found"} active={stage === "install" || stage === "found"}>
                {stage === "install" ? <MagpieWaiting /> : stage === "found" ? <MagpieReady onPickModel={pickModel} /> : null}
              </GuideStep>
            </ol>
          )}
          <p className="mt-auto text-micro text-muted-foreground-2">
            Claude Code and Codex logins found on a device still need Connect in Settings → Models.
          </p>
        </div>
      </SheetContent>
    </Sheet>
  );
}
