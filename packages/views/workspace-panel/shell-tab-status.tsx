import * as React from "react";
import { Plus, RotateCw } from "lucide-react";
import { Button, DotGridLoader, Pressable, Tooltip, TooltipContent, TooltipTrigger } from "@ton618/ui";
import { MachineConnectingState } from "./machine-state";
import { ShellCloudError } from "./shell-cloud-error";
import { shouldOfferShellWake } from "./shell-model";
import { asleepWords } from "./sleep-news";

export interface ShellCenterOverlayProps {
  failed: boolean;
  isDevice: boolean;
  /** What it waits for. */
  label: string;
  code: string | null;
  message: string | null;
  /** Missing when the viewer can't open a terminal here. */
  onRetry?: () => void;
}

/** Shared waking / connecting state (UI-REVIEW A8) or calm initial error, while the terminal shows nothing yet. */
export function ShellCenterOverlay({ failed, isDevice, label, code, message, onRetry }: ShellCenterOverlayProps): React.JSX.Element {
  if (!failed) return <MachineConnectingState label={label} dataSlot="shell-overlay" className="absolute inset-0" />;
  if (!isDevice) return <ShellCloudError code={code} message={message} onRetry={onRetry} />;
  return (
    <div data-slot="shell-overlay" className="absolute inset-0 flex flex-col items-center justify-center gap-3 px-6 text-center">
      <p className="max-w-xs text-[13px] text-muted-foreground-1">{message || "Couldn't open shell"}</p>
      {onRetry && code !== "access_revoked" && (
        <Button variant="outline" size="sm" onClick={onRetry}>
          <RotateCw className="size-3.5" />
          Retry
        </Button>
      )}
    </div>
  );
}

/** Subtle pill while the connection is gone. keeps: something was typed since. */
export function ShellReconnectingPill({ keeps }: { keeps: boolean }): React.JSX.Element {
  return (
    <div
      data-slot="shell-reconnecting-badge"
      className="pointer-events-none absolute right-3 bottom-3 inline-flex items-center gap-1.5 rounded-md border-[0.5px] border-border-1 bg-panel/95 px-2.5 py-1 text-[11.5px] text-muted-foreground-1 shadow-xs backdrop-blur-xs"
    >
      <DotGridLoader size={9} label="Reconnecting" className="text-muted-foreground-2" />
      <span>{keeps ? "Reconnecting… What you type is kept." : "Reconnecting…"}</span>
    </div>
  );
}

const QUICK_ACTION =
  "inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground";

/** Quiet hover controls (bottom-right, never covering the top-left shell prompt). */
export function ShellQuickActions({ onNewShell, onReconnect }: { onNewShell?: () => void; onReconnect: () => void }): React.JSX.Element {
  return (
    <div
      data-slot="shell-quick-actions"
      className="absolute right-2.5 bottom-2.5 flex items-center gap-0.5 rounded-md border-[0.5px] border-border-1 bg-panel/90 p-0.5 opacity-0 shadow-xs backdrop-blur-xs transition-opacity duration-150 group-hover/shell:opacity-100 focus-within:opacity-100"
    >
      {onNewShell && (
        <Tooltip>
          <TooltipTrigger render={<Pressable type="button" aria-label="New shell" onClick={onNewShell} className={QUICK_ACTION} />}>
            <Plus className="size-3.5" />
          </TooltipTrigger>
          <TooltipContent side="top">New shell</TooltipContent>
        </Tooltip>
      )}
      <Tooltip>
        <TooltipTrigger render={<Pressable type="button" aria-label="Reconnect shell" onClick={onReconnect} className={QUICK_ACTION} />}>
          <RotateCw className="size-3" />
        </TooltipTrigger>
        <TooltipContent side="top">Reconnect</TooltipContent>
      </Tooltip>
    </div>
  );
}

export interface ShellStatusBarProps {
  exited: boolean;
  exitCode: number | null;
  errorCode: string | null;
  errorMessage: string | null;
  isDevice: boolean;
  readOnly: boolean;
  /** The shell goes on once its sandbox wakes. */
  shellGoesOn: boolean;
  onWake: () => void;
  onReconnect: () => void;
}

/** Calm bottom hairline bar on exit / disconnect / sleep / mid-session error. */
export function ShellStatusBar({ exited, exitCode, errorCode, errorMessage, isDevice, readOnly, shellGoesOn, onWake, onReconnect }: ShellStatusBarProps): React.JSX.Element {
  const asleep = !isDevice && !exited && errorCode === "sandbox_sleeping";
  let text = errorMessage || "Disconnected";
  if (exited) text = `Shell exited${exitCode !== null && exitCode !== 0 ? ` (code ${exitCode})` : ""}`;
  else if (asleep) text = readOnly ? "Asleep." : asleepWords("shell", !shellGoesOn);
  return (
    <div
      data-slot="shell-status-bar"
      className="flex h-9 shrink-0 items-center justify-between gap-2 border-t-[0.5px] border-border-1 bg-panel px-3 text-[12px] text-muted-foreground-1"
    >
      <span className="truncate">{text}</span>
      {!readOnly && (
        <div className="flex shrink-0 items-center gap-1.5">
          {asleep || (!isDevice && errorCode === "sandbox_ended") ? (
            <Button variant="outline" size="sm" onClick={onWake}>
              {asleep ? "Wake" : "Wake machine"}
            </Button>
          ) : (
            <>
              {!isDevice && shouldOfferShellWake(errorCode) && (
                <Button variant="ghost" size="sm" onClick={onWake}>
                  Wake machine
                </Button>
              )}
              <Button variant="outline" size="sm" onClick={onReconnect}>
                <RotateCw className="size-3" />
                Reconnect
              </Button>
            </>
          )}
        </div>
      )}
    </div>
  );
}
