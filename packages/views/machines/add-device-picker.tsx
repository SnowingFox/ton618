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
 * Scope (Personal/Shared) sits quietly in the footer and applies to every way in.
 *
 * TON-196: each step opens with a light line drawing of its way in (laptop, terminal, server)
 * and ends in the shared waiting → connected state (device-pairing.tsx).
 */
import * as React from "react";
import { ArrowLeft, Check, Copy, Monitor, Search, Server, SquareTerminal } from "lucide-react";
import {
  deviceInstallCommand,
  useCreateDeviceSetupKey,
  useDesktopDownloadInfo,
  usePlatform,
  type DeviceSetupKey,
  type PairedDevice,
} from "@galaxia/core";
import {
  AutoHeight,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Skeleton,
  cn,
  copyText,
} from "@galaxia/ui";
import {
  PaletteFooter,
  PaletteInput,
  ROW,
  SectionLabel,
  listKeys,
  useCursor,
} from "../projects/new-project-dialog";
import { PHONE_SHEET } from "../settings/responsive";
import { filterByLabel } from "../projects/new-project-model";
import { SshHostForm } from "./ssh-host-form";
import { DeviceIllustration } from "./device-illustrations";
import { PairingConnected } from "./device-pairing";

type Access = PairedDevice["access"];
export type AddDeviceWay = "desktop" | "cli" | "ssh";

export interface AddDeviceRow {
  id: AddDeviceWay;
  label: string;
  hint: string;
}

/** The picker's rows; hints say what each way needs, in a few words. */
export function addDeviceRows(input: { isDesktop: boolean; os?: string; productName?: string; version?: string }): AddDeviceRow[] {
  const computer = input.os === "macos" ? "this Mac" : "this computer";
  return [
    {
      id: "desktop",
      label: input.isDesktop ? `Add ${computer}` : `${input.productName?.trim() || "Galaxia"} Desktop`,
      hint: input.isDesktop ? "One click, stays connected" : input.version ? `Download · ${input.version}` : "Download for your OS",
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

const SCOPE_HINT: Record<Access, string> = {
  personal: "Only you can use it",
  shared: "Everyone in the workspace",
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
  watcher: (access: Access, close: () => void, way: "desktop" | "cli") => React.ReactNode;
  /** "Start a thread on <device>" after a device connects. */
  onStartThread?: (device: PairedDevice) => void;
}): React.JSX.Element {
  const [way, setWay] = React.useState<AddDeviceWay | null>(initialWay ?? null);
  const [direction, setDirection] = React.useState<"forward" | "back">("forward");
  const [access, setAccess] = React.useState<Access>("personal");

  React.useEffect(() => {
    if (!open) {
      setWay(initialWay ?? null);
      setDirection("forward");
    }
  }, [open, initialWay]);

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
          "top-[18%] translate-y-0 gap-0 overflow-hidden p-0 sm:max-w-[600px]",
          "data-[ending-style]:translate-y-0 data-[starting-style]:translate-y-0",
          PHONE_SHEET,
        )}
      >
        <DialogTitle className="sr-only">Add a device</DialogTitle>
        <DialogDescription className="sr-only">Choose how to add a computer or server.</DialogDescription>
        {open && (
          <div className="flex min-h-0 min-w-0 flex-col max-sm:flex-1">
            <AutoHeight className="max-sm:flex-1" innerClassName="min-w-0">
              <div
                key={way ?? "list"}
                className={cn("flex min-w-0 flex-col", direction === "forward" ? "galaxia-step-forward" : "galaxia-step-back")}
              >
                {way === null ? (
                  <WayList
                    onPick={(w) => {
                      setDirection("forward");
                      setWay(w);
                    }}
                    onClose={close}
                    access={access}
                    onAccess={setAccess}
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
                      <CliStep access={access} watcher={watcher(access, close, "cli")} />
                    ) : (
                      <SshStep access={access} onClose={close} onBack={back} onStartThread={onStartThread} />
                    )}
                  </StepFrame>
                )}
              </div>
            </AutoHeight>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

function ScopeSwitch({
  access,
  onAccess,
  canShare,
}: {
  access: Access;
  onAccess: (a: Access) => void;
  canShare: boolean;
}): React.JSX.Element {
  return (
    <span className="flex min-w-0 items-center gap-2" data-slot="add-device-scope">
      <span role="radiogroup" aria-label="Scope" className="inline-flex items-center gap-0.5">
        {(["personal", "shared"] as const).map((id) => {
          const disabled = id === "shared" && !canShare;
          return (
            <button
              key={id}
              type="button"
              role="radio"
              aria-checked={access === id}
              disabled={disabled}
              title={disabled ? "Only admins can share devices" : undefined}
              onClick={() => onAccess(id)}
              className={cn(
                "h-6 cursor-pointer rounded-md px-1.5 text-caption transition-colors outline-none focus-visible:bg-row-hover disabled:cursor-not-allowed disabled:opacity-40",
                access === id ? "bg-row-hover text-foreground" : "text-muted-foreground-2 hover:text-foreground",
              )}
            >
              {id === "personal" ? "Personal" : "Shared"}
            </button>
          );
        })}
      </span>
      <span className="truncate text-muted-foreground-3 max-sm:hidden">{SCOPE_HINT[access]}</span>
    </span>
  );
}

function WayList({
  onPick,
  onClose,
  access,
  onAccess,
  canShare,
}: {
  onPick: (way: AddDeviceWay) => void;
  onClose: () => void;
  access: Access;
  onAccess: (a: Access) => void;
  canShare: boolean;
}): React.JSX.Element {
  const platform = usePlatform();
  const isDesktop = platform.isDesktop && Boolean(platform.desktopAuth);
  const info = useDesktopDownloadInfo();
  const [query, setQuery] = React.useState("");
  const rows = filterByLabel(
    addDeviceRows({ isDesktop, os: platform.os, productName: info.data?.productName, version: info.data?.version }),
    query,
  );
  const cursor = useCursor(rows.length, query);

  return (
    <>
      <PaletteInput
        icon={<Search className="size-4 shrink-0 text-muted-foreground-2" />}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => listKeys(e, cursor, { enter: () => rows[cursor.active] && onPick(rows[cursor.active]!.id) })}
        placeholder="Search ways to add a device"
        aria-label="Search ways to add a device"
      />
      <div role="listbox" aria-label="How do you want to add a device?" className="flex flex-col p-1.5">
        <SectionLabel>How do you want to add a device?</SectionLabel>
        {rows.map((row, i) => (
          <div
            key={row.id}
            role="option"
            aria-selected={cursor.active === i}
            data-index={i}
            data-slot={`add-device-${row.id}`}
            onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
            onClick={() => onPick(row.id)}
            className={cn(ROW, cursor.active === i && "bg-popover-hover")}
          >
            <span className="grid size-4 shrink-0 place-items-center text-muted-foreground-1">{ICONS[row.id]}</span>
            <span className="min-w-0 flex-1 truncate text-foreground">{row.label}</span>
            {row.id === "desktop" && !isDesktop && info.isLoading ? (
              <Skeleton className="h-3 w-24" />
            ) : (
              <span className="shrink-0 truncate text-caption text-muted-foreground-2 tabular-nums">{row.hint}</span>
            )}
          </div>
        ))}
        {rows.length === 0 && <div className="px-3 py-4 text-caption text-muted-foreground-2">Nothing matches.</div>}
      </div>
      <div className="flex h-11 shrink-0 items-center justify-between gap-4 border-t-[0.5px] border-border-1 px-4 text-caption text-muted-foreground-2 max-sm:h-auto max-sm:flex-wrap max-sm:py-3 max-sm:pb-[max(0.75rem,env(safe-area-inset-bottom))]">
        <ScopeSwitch access={access} onAccess={onAccess} canShare={canShare} />
        <PaletteFooter
          hints={[
            { keys: "↵", label: "Open" },
            { keys: "Esc", label: "Close" },
          ]}
          action={
            <button
              type="button"
              onClick={onClose}
              className="hidden h-10 flex-1 rounded-md border border-border-2 text-caption max-sm:inline-flex max-sm:items-center max-sm:justify-center"
            >
              Close
            </button>
          }
          bare
        />
      </div>
    </>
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
        <button
          type="button"
          onClick={onBack}
          aria-label="Back"
          className="grid size-8 cursor-pointer place-items-center rounded-md text-muted-foreground-2 outline-none hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover"
        >
          <ArrowLeft className="size-4" />
        </button>
        <span className="grid size-4 place-items-center text-muted-foreground-1">{ICONS[way]}</span>
        <span className="min-w-0 flex-1 truncate text-label text-foreground">{STEP_TITLE[way]}</span>
        <span className="shrink-0 pr-2 text-caption text-muted-foreground-2">
          {access === "shared" ? "Shared" : "Personal"}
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

/** A single-use key for this server, minted when the step opens and again after expiry. */
function useSetupKey(access: Access): { key: DeviceSetupKey | null; error: string | null; renew: () => void } {
  const mint = useCreateDeviceSetupKey();
  const mutate = mint.mutate;
  const [key, setKey] = React.useState<DeviceSetupKey | null>(null);
  const [error, setError] = React.useState<string | null>(null);
  const renew = React.useCallback(() => {
    setError(null);
    mutate(access, {
      onSuccess: setKey,
      onError: (err) => setError(err.message),
    });
  }, [access, mutate]);
  React.useEffect(() => {
    setKey(null);
    renew();
  }, [renew]);
  React.useEffect(() => {
    if (!key) return;
    const ms = new Date(key.expiresAt).getTime() - Date.now();
    if (!Number.isFinite(ms)) return;
    const t = window.setTimeout(renew, Math.max(5_000, ms - 5_000));
    return () => window.clearTimeout(t);
  }, [key, renew]);
  return { key, error, renew };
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
            <button type="button" onClick={onRetry} className="cursor-pointer text-foreground underline underline-offset-2">
              Try again
            </button>
          )}
        </span>
      ) : (
        <span className="flex min-w-0 flex-1 flex-col gap-1.5 pt-1" aria-hidden="true">
          <Skeleton className="h-3 w-[92%]" />
          <Skeleton className="h-3 w-[58%]" />
        </span>
      )}
      <button
        type="button"
        disabled={!command}
        aria-label="Copy command"
        onClick={() => command && void copyText(command).then((ok) => ok && setCopied(true))}
        className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-transparent px-2 text-caption text-muted-foreground-1 outline-none hover:border-border-2 hover:text-foreground focus-visible:border-border-2 disabled:cursor-default disabled:opacity-40"
      >
        {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
        <span>{copied ? "Copied" : "Copy"}</span>
      </button>
    </div>
  );
}

export function usePairCommand(access: Access) {
  const info = useDesktopDownloadInfo();
  const { key, error, renew } = useSetupKey(access);
  const serverUrl = key?.serverUrl?.replace(/\/+$/, "") || info.data?.serverUrl;
  const command =
    key && serverUrl
      ? deviceInstallCommand({ serverUrl, installScriptUrl: `${serverUrl}/install.sh` }, key.key)
      : null;
  return { command, key, error, renew, serverUrl };
}

function CliStep({ access, watcher }: { access: Access; watcher: React.ReactNode }): React.JSX.Element {
  const { command, key, error, renew, serverUrl } = usePairCommand(access);
  return (
    <>
      <p className="text-caption text-muted-foreground-1">
        Run this on the computer you are adding (macOS or Linux). It installs{" "}
        <code className="font-mono">galaxia-daemon</code> and pairs with{" "}
        <span className="text-foreground">{serverUrl ? hostOf(serverUrl) : "this server"}</span>.
      </p>
      <CommandBox command={command} error={error} onRetry={renew} />
      <p className="min-h-[1lh] text-micro text-muted-foreground-2 tabular-nums">
        {key ? `Single-use pair code, expires in ${minutesLeft(key.expiresAt)} min. No approval step.` : " "}
      </p>
      {watcher}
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
      <div className="galaxia-step-forward">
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
        <button
          type="button"
          onClick={() => setSelf((v) => !v)}
          aria-expanded={self}
          className="cursor-pointer text-micro text-muted-foreground-2 underline-offset-2 hover:text-foreground hover:underline"
        >
          {self ? "Hide the pair command" : "No key to share? Run the pair command on the host instead"}
        </button>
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
      <CommandBox command={command ? `ssh <user>@<host> '${command.replace(/'/g, `'\\''`)}'` : null} error={error} onRetry={renew} />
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
