/**
 * Add a device (TON-146, redesigned in TON-190 after the New project source picker): one
 * question, "How do you want to add a device?", one row per way, each opening its own step.
 *
 * - Desktop app: this computer in one click inside the app; otherwise the download for this
 *   OS, from this server's own download source (GET /api/desktop/download).
 * - CLI on a computer: one command with this server's endpoint and a single-use pair code
 *   (setup key) filled in: `curl -fsSL <server>/install.sh | sh -s -- --server … --key …`.
 * - SSH host: host, user and key, connected from this server; the same pair command runs on
 *   the host when it should connect by itself instead.
 *
 * Scope is chosen before the method and applies to every way in.
 *
 * TON-196: each step opens with a light line drawing of its way in (laptop, terminal, server)
 * and ends in the shared waiting → connected state (device-pairing.tsx).
 */
import * as React from "react";
import { ArrowLeft, Check, Copy, ChevronRight, Monitor, Server, SquareTerminal, X } from "lucide-react";
import {
  deviceInstallCommand,
  useCreateDeviceSetupKey,
  useDesktopDownloadInfo,
  usePlatform,
  type DeviceSetupKey,
  type PairedDevice,
} from "@ton618/core";
import {
  AutoHeight,
  Button,
  Pressable,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Skeleton,
  cn,
  copyText,
} from "@ton618/ui";
import { DeviceInvites, DeviceScope, PERSONAL, type DeviceSharing } from "./device-access-controls";
import { PHONE_SHEET } from "../settings/responsive";
import { SshHostForm } from "./ssh-host-form";
import { DeviceIllustration } from "./device-illustrations";
import { PairingConnected, useDeviceSessionKey } from "./device-pairing";

type Access = PairedDevice["access"];
export type AddDeviceWay = "desktop" | "cli" | "ssh";

export interface CliWatcherContext {
  setupKeyId: string | null;
  /** True only when an older server minted a setup key without an id (M4). */
  allowListFallback: boolean;
  onResolved: () => void;
  onRenewKey: () => void;
}

export interface AddDeviceRow {
  id: AddDeviceWay;
  label: string;
  hint: string;
}

/** The picker's rows; hints say what each way needs, in a few words. */
export function addDeviceRows(input: {
  isDesktop: boolean;
  os?: string;
  productName?: string;
  version?: string;
}): AddDeviceRow[] {
  const computer = input.os === "macos" ? "this Mac" : "this computer";
  return [
    {
      id: "desktop",
      label: input.isDesktop ? `Add ${computer}` : `${input.productName?.trim() || "TON 618"} Desktop`,
      hint: input.isDesktop
        ? "One click, stays connected"
        : input.version
          ? `Download · ${input.version}`
          : "Download for your OS",
    },
    { id: "cli", label: "Command line", hint: "One command, pairs itself" },
    { id: "ssh", label: "SSH host", hint: "Host, user and key" },
  ];
}

const ICONS: Record<AddDeviceWay, React.ReactNode> = {
  desktop: <Monitor className="size-4" />,
  cli: <SquareTerminal className="size-4" />,
  ssh: <Server className="size-4" />,
};

export function AddDevicePicker({
  open,
  onOpenChange,
  initialWay,
  canShare,
  renderDesktop,
  watcher,
  onStartThread,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initialWay?: AddDeviceWay;
  canShare: boolean;
  /** The Desktop step (download card on the web, "Add this Mac" in the app). */
  renderDesktop: (access: Access, close: () => void) => React.ReactNode;
  /** Waiting → connected (TON-196) under the Desktop and Command line steps. */
  watcher: (access: Access, close: () => void, way: "desktop" | "cli", cli?: CliWatcherContext) => React.ReactNode;
  /** "Start a thread on <device>" after a device connects. */
  onStartThread?: (device: PairedDevice) => void;
}): React.JSX.Element {
  const [way, setWay] = React.useState<AddDeviceWay | null>(initialWay ?? null);
  const [direction, setDirection] = React.useState<"forward" | "back">("forward");
  const [sharing, setSharing] = React.useState<DeviceSharing>(PERSONAL);
  const { access, memberUserIds } = canShare ? sharing : PERSONAL;

  React.useEffect(() => {
    if (!open || !canShare) setSharing(PERSONAL);
    if (!open) {
      setWay(initialWay ?? null);
      setDirection("forward");
    }
  }, [open, initialWay, canShare]);

  const close = () => onOpenChange(false);
  const back = () => {
    setDirection("back");
    setWay(null);
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next, details) => {
        // Esc on a step goes back to the list; on the list it closes.
        if (!next && details?.reason === "escape-key" && way) {
          back();
          return;
        }
        onOpenChange(next);
      }}
    >
      <DialogContent
        forceBackdrop
        showCloseButton={false}
        data-slot="add-device-dialog"
        className={cn(
          "top-[18%] translate-y-0 gap-0 overflow-x-hidden p-0 max-h-[78dvh] overflow-y-auto sm:max-w-[496px]",
          "data-[ending-style]:translate-y-0 data-[starting-style]:translate-y-0",
          PHONE_SHEET,
        )}
      >
        <DialogTitle className="sr-only">Add a device</DialogTitle>
        <DialogDescription className="sr-only">Choose how to add a computer or server.</DialogDescription>
        {open && (
          <div className="flex min-h-0 min-w-0 flex-col max-sm:flex-1">
            <DeviceInvites.Provider value={memberUserIds}>
              <AutoHeight className="max-sm:flex-1" innerClassName="min-w-0">
                <div
                  key={way ?? "list"}
                  className={cn(
                    "flex min-w-0 flex-col",
                    direction === "forward" ? "ton-step-forward" : "ton-step-back",
                  )}
                >
                  {way === null ? (
                    <WayList
                      onPick={(w) => {
                        setDirection("forward");
                        setWay(w);
                      }}
                      onClose={close}
                      value={sharing}
                      onChange={setSharing}
                      canShare={canShare}
                    />
                  ) : (
                    <StepFrame way={way} onBack={back} access={access}>
                      {way === "desktop" ? (
                        <div className="flex min-w-0 flex-col gap-4">
                          {renderDesktop(access, close)}
                          {watcher(access, close, "desktop")}
                        </div>
                      ) : way === "cli" ? (
                        <CliStep access={access} renderWatcher={(cli) => watcher(access, close, "cli", cli)} />
                      ) : (
                        <SshStep access={access} onClose={close} onBack={back} onStartThread={onStartThread} />
                      )}
                    </StepFrame>
                  )}
                </div>
              </AutoHeight>
            </DeviceInvites.Provider>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

function WayList({
  onPick,
  onClose,
  value,
  onChange,
  canShare,
}: {
  onPick: (way: AddDeviceWay) => void;
  onClose: () => void;
  value: DeviceSharing;
  onChange: (next: DeviceSharing) => void;
  canShare: boolean;
}) {
  const platform = usePlatform();
  const isDesktop = platform.isDesktop && Boolean(platform.desktopAuth);
  const info = useDesktopDownloadInfo();
  const rows = addDeviceRows({
    isDesktop,
    os: platform.os,
    productName: info.data?.productName,
    version: info.data?.version,
  });
  return (
    <div className="flex flex-col gap-3 p-4">
      <div className="flex items-center justify-between">
        <span className="text-label font-medium">Add a device</span>
        <Button variant="ghost" size="icon-sm" aria-label="Close" onClick={onClose}>
          <X />
        </Button>
      </div>
      {canShare && <DeviceScope value={value} onChange={onChange} />}
      <div className="flex flex-col gap-1.5">
        {rows.map((row) => (
          <Pressable
            key={row.id}
            data-slot={`add-device-${row.id}`}
            className="flex min-h-[66px] w-full items-center gap-3 rounded-(--radius-card) border-[0.5px] border-border-1 bg-card px-3 py-2 text-left transition-colors hover:bg-section"
            onClick={() => onPick(row.id)}
          >
            <DeviceIllustration kind={row.id} className="h-10 w-[60px]" />
            <span className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="truncate text-label font-medium">{row.label}</span>
              {row.id === "desktop" && !isDesktop && info.isLoading ? (
                <Skeleton className="h-4 w-24" />
              ) : (
                <span className="text-caption text-muted-foreground-2">{row.hint}</span>
              )}
            </span>
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-2" />
          </Pressable>
        ))}
      </div>
    </div>
  );
}

const STEP_TITLE: Record<AddDeviceWay, string> = {
  desktop: "Desktop app",
  cli: "Command line",
  ssh: "SSH host",
};

function StepFrame({
  way,
  onBack,
  access,
  children,
}: {
  way: AddDeviceWay;
  onBack: () => void;
  access: Access;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <>
      <div className="flex h-12 shrink-0 items-center gap-2 border-b-[0.5px] border-border-1 px-2 max-sm:pt-[env(safe-area-inset-top)]">
        <Button
          variant="ghost"
          size="icon-sm"
          type="button"
          onClick={onBack}
          aria-label="Back"
          className="grid size-8 cursor-pointer place-items-center rounded-md text-muted-foreground-2 outline-none hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover"
        >
          <ArrowLeft className="size-4" />
        </Button>
        <span className="grid size-4 place-items-center text-muted-foreground-1">{ICONS[way]}</span>
        <span className="min-w-0 flex-1 truncate text-label text-foreground">{STEP_TITLE[way]}</span>
        <span className="shrink-0 pr-2 text-caption text-muted-foreground-2">
          {access === "selected" ? "Specific people" : access === "shared" ? "Workspace" : "Personal"}
        </span>
      </div>
      <div className="flex min-w-0 flex-col gap-4 p-4">
        <div className="flex min-w-0 items-center gap-4" data-slot="add-device-lede">
          <DeviceIllustration kind={way} />
          <p className="min-w-0 text-caption text-muted-foreground-1">{STEP_LEDE[way]}</p>
        </div>
        {children}
      </div>
    </>
  );
}

/** One line under each method's drawing: what this way does, in plain words. */
const STEP_LEDE: Record<AddDeviceWay, string> = {
  desktop: "The app keeps this computer connected while it runs. Sign in once and it shows up here.",
  cli: "One command installs a small background service that keeps the computer connected.",
  ssh: "This server connects to the host with a key you add. Nothing is installed on it.",
};

/**
 * A single-use key for this server, minted when the step opens and renewed before expiry while
 * still waiting. Keyed by identity/workspace session so workspace switches immediately drop any
 * prior command and discard late in-flight responses (H2, M4).
 */
function useSetupKey(
  access: Access,
  opts: { paused?: boolean } = {},
): { key: DeviceSetupKey | null; error: string | null; renew: () => void } {
  const paused = opts.paused ?? false;
  const session = useDeviceSessionKey();
  const mint = useCreateDeviceSetupKey(React.useContext(DeviceInvites));
  const mutate = mint.mutate;
  const [state, setState] = React.useState<{
    session: string;
    access: Access;
    key: DeviceSetupKey | null;
    error: string | null;
  }>(() => ({ session, access, key: null, error: null }));
  const seqRef = React.useRef(0);
  const sessionRef = React.useRef(session);
  sessionRef.current = session;

  const renew = React.useCallback(() => {
    const reqSeq = ++seqRef.current;
    const reqSession = sessionRef.current;
    setState({ session: reqSession, access, key: null, error: null });
    mutate(access, {
      onSuccess: (next) => {
        if (seqRef.current !== reqSeq || sessionRef.current !== reqSession) return;
        setState({ session: reqSession, access, key: next, error: null });
      },
      onError: (err) => {
        if (seqRef.current !== reqSeq || sessionRef.current !== reqSession) return;
        setState({ session: reqSession, access, key: null, error: err.message });
      },
    });
  }, [access, mutate]);

  React.useEffect(() => {
    renew();
    return () => {
      seqRef.current += 1;
    };
  }, [session, renew]);

  const currentKey = state.session === session && state.access === access ? state.key : null;
  const currentError = state.session === session && state.access === access ? state.error : null;

  React.useEffect(() => {
    if (!currentKey || paused) return;
    const ms = new Date(currentKey.expiresAt).getTime() - Date.now();
    if (!Number.isFinite(ms)) return;
    const t = window.setTimeout(renew, Math.max(5_000, ms - 5_000));
    return () => window.clearTimeout(t);
  }, [currentKey, paused, renew]);

  return { key: currentKey, error: currentError, renew };
}

function minutesLeft(expiresAt: string): number {
  return Math.max(1, Math.round((new Date(expiresAt).getTime() - Date.now()) / 60_000));
}

/** The command with a Copy button; a skeleton of the same height while the key is minted. */
export function CommandBox({
  command,
  error,
  onRetry,
}: {
  command: string | null;
  error?: string | null;
  onRetry?: () => void;
}): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  React.useEffect(() => setCopied(false), [command]);
  return (
    <div
      data-slot="pair-command"
      className="flex min-h-[64px] min-w-0 items-start gap-2 rounded-lg border-[0.5px] border-border-2 bg-muted/40 py-2.5 pr-2 pl-3"
    >
      {command ? (
        <code className="min-w-0 flex-1 font-mono text-caption leading-[1.6] break-all text-foreground select-all">
          {command}
        </code>
      ) : error ? (
        <span className="min-w-0 flex-1 text-caption text-muted-foreground-1">
          {error}{" "}
          {onRetry && (
            <Button
              variant="ghost"
              size="sm"
              type="button"
              onClick={onRetry}
              className="cursor-pointer text-foreground underline underline-offset-2"
            >
              Try again
            </Button>
          )}
        </span>
      ) : (
        <span className="flex min-w-0 flex-1 flex-col gap-1.5 pt-1" aria-hidden="true">
          <Skeleton className="h-3 w-[92%]" />
          <Skeleton className="h-3 w-[58%]" />
        </span>
      )}
      <Button
        variant="ghost"
        size="sm"
        type="button"
        disabled={!command}
        aria-label="Copy command"
        onClick={() => command && void copyText(command).then((ok) => ok && setCopied(true))}
        className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-transparent px-2 text-caption text-muted-foreground-1 outline-none hover:border-border-2 hover:text-foreground focus-visible:border-border-2 disabled:cursor-default disabled:opacity-40"
      >
        {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
        <span>{copied ? "Copied" : "Copy"}</span>
      </Button>
    </div>
  );
}

export function usePairCommand(access: Access, opts?: { paused?: boolean }) {
  const info = useDesktopDownloadInfo();
  const { key, error, renew } = useSetupKey(access, opts);
  const serverUrl = key?.serverUrl?.replace(/\/+$/, "") || info.data?.serverUrl;
  const command =
    key && serverUrl
      ? deviceInstallCommand({ serverUrl, installScriptUrl: `${serverUrl}/install.sh` }, key.key)
      : null;
  return { command, key, error, renew, serverUrl };
}

function CliStep({
  access,
  renderWatcher,
}: {
  access: Access;
  renderWatcher: (cli: CliWatcherContext) => React.ReactNode;
}): React.JSX.Element {
  const [resolved, setResolved] = React.useState(false);
  const { command, key, error, renew, serverUrl } = usePairCommand(access, { paused: resolved });
  const handleResolved = React.useCallback(() => setResolved(true), []);
  const handleRenew = React.useCallback(() => {
    setResolved(false);
    renew();
  }, [renew]);
  return (
    <>
      <p className="text-caption text-muted-foreground-1">
        Run this on the computer you are adding (macOS or Linux). It installs{" "}
        <code className="font-mono">ton618-daemon</code> and pairs with{" "}
        <span className="text-foreground">{serverUrl ? hostOf(serverUrl) : "this server"}</span>.
      </p>
      <CommandBox command={command} error={error} onRetry={handleRenew} />
      <p className="min-h-[1lh] text-micro text-muted-foreground-2 tabular-nums">
        {key ? `Single-use pair code, expires in ${minutesLeft(key.expiresAt)} min. No approval step.` : " "}
      </p>
      {renderWatcher({
        setupKeyId: key?.id ?? null,
        allowListFallback: Boolean(key && !key.id),
        onResolved: handleResolved,
        onRenewKey: handleRenew,
      })}
    </>
  );
}

function SshStep({
  access,
  onClose,
  onBack,
  onStartThread,
}: {
  access: Access;
  onClose: () => void;
  onBack: () => void;
  onStartThread?: (device: PairedDevice) => void;
}): React.JSX.Element {
  const [self, setSelf] = React.useState(false);
  const [added, setAdded] = React.useState<PairedDevice | null>(null);
  if (added) {
    return (
      <div className="ton-step-forward">
        <PairingConnected
          device={added}
          onDone={onClose}
          onStartThread={
            onStartThread
              ? () => {
                  onClose();
                  onStartThread(added);
                }
              : undefined
          }
        />
      </div>
    );
  }
  return (
    <>
      <SshHostForm access={access} onAdded={setAdded} onCancel={onBack} />
      <div className="border-t-[0.5px] border-border-1 pt-3">
        <Button
          variant="ghost"
          size="sm"
          type="button"
          onClick={() => setSelf((v) => !v)}
          aria-expanded={self}
          className="h-auto whitespace-normal text-left text-caption text-muted-foreground-2 hover:text-foreground"
        >
          {self ? "Hide the pair command" : "No key to share? Run the pair command on the host instead"}
        </Button>
        {self && (
          <div className="mt-3 flex min-w-0 flex-col gap-2">
            <SshSelfPair access={access} />
          </div>
        )}
      </div>
    </>
  );
}

function SshSelfPair({ access }: { access: Access }): React.JSX.Element {
  const { command, key, error, renew } = usePairCommand(access);
  return (
    <>
      <p className="text-caption text-muted-foreground-1">
        Over SSH on the host, run this. The host then connects to this server by itself, with no key stored here.
      </p>
      <CommandBox
        command={command ? `ssh <user>@<host> '${command.replace(/'/g, `'\\''`)}'` : null}
        error={error}
        onRetry={renew}
      />
      <p className="min-h-[1lh] text-micro text-muted-foreground-2 tabular-nums">
        {key ? `Single-use pair code, expires in ${minutesLeft(key.expiresAt)} min.` : " "}
      </p>
    </>
  );
}

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}
