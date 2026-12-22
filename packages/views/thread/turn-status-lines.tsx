import * as React from "react";
import { Check, Copy, RotateCcw } from "lucide-react";
import type { Thread, TurnRecord } from "@ton618/core";
import { Pressable, TextShimmer, cn, copyText, usePresence } from "@ton618/ui";
import type { ChatRoom } from "../workstreams/chat-presentation";
import { queuedForCheckoutHint } from "./checkout-status-model";
import { SandboxStatusLine } from "./cloud-transcript-lines";
import { SERVER_RESTARTED_LABEL } from "./llm-error-notice";
import { MachineStatusLine, TurnRetryLine } from "./machine-turn-status";
import { SetupEnvironmentLine } from "./setup-environment-block";
import type { SetupEnvironmentView } from "./setup-environment-model";
import { formatWaitingLabel, type WaitingHint } from "./transcript-model";

export interface TurnPreStreamStatusProps {
  machineStatus?: TurnRecord["machineStatus"];
  sandboxStatus?: TurnRecord["sandboxStatus"];
  setupView?: SetupEnvironmentView | null;
  setupThread?: Pick<Thread, "id" | "projectId" | "targetId" | "title">;
  setupRunning: boolean;
  setupFailedLive: boolean;
  setupFailedNote: React.ReactNode;
  setupStandaloneRow: React.ReactNode;
  repoWaiting: boolean;
  waitingForRepo?: string;
  machineWaking: boolean;
  retrying?: TurnRecord["retrying"];
}

export function TurnPreStreamStatus({
  machineStatus,
  sandboxStatus,
  setupView,
  setupThread,
  setupRunning,
  setupFailedLive,
  setupFailedNote,
  setupStandaloneRow,
  repoWaiting,
  waitingForRepo,
  machineWaking,
  retrying,
}: TurnPreStreamStatusProps): React.JSX.Element {
  return (
    <>
      {machineStatus && <MachineStatusLine status={machineStatus} />}
      {sandboxStatus && <SandboxStatusLine status={sandboxStatus} />}
      {(setupRunning || setupFailedLive) && setupView && (
        <SetupEnvironmentLine view={setupView} thread={setupThread} />
      )}
      {!machineStatus && setupFailedNote}
      {!machineStatus && setupStandaloneRow}
      {repoWaiting && (
        <div
          data-slot="turn-waiting-for-repo"
          className="glass-rise-in flex min-h-6 items-center gap-2 text-[13px] leading-[18px] text-muted-foreground-2"
        >
          <TextShimmer tone="tertiary" className="font-medium">
            {queuedForCheckoutHint(waitingForRepo)}
          </TextShimmer>
        </div>
      )}
      {!machineWaking && retrying && <TurnRetryLine retrying={retrying} />}
    </>
  );
}

export interface TurnFooterProps {
  room: ChatRoom | null;
  turnStatus: TurnRecord["status"];
  isSettled: boolean;
  canRetry: boolean;
  retryingPending: boolean;
  onRetry: () => void;
  interruptedByServer: boolean;
  fullAssistantText: string;
  timestampLabel: string;
  tailWaiting: boolean;
  waitingHint?: WaitingHint | null;
  /** The turn's device lost its connection; the agent keeps running (TON-374). */
  reconnecting: boolean;
}

export const RECONNECTING_LABEL = "Reconnecting";

/** The same quiet line in a chat, where the footer only shows for a retry. */
export function ReconnectingLine(): React.JSX.Element {
  return (
    <div
      data-slot="turn-reconnecting"
      aria-live="polite"
      className="glass-rise-in flex min-h-6 items-center text-[13px] leading-[18px]"
    >
      <TextShimmer tone="secondary" className="font-medium">
        {RECONNECTING_LABEL}
      </TextShimmer>
    </div>
  );
}

export function TurnFooter({
  room,
  turnStatus,
  isSettled,
  canRetry,
  retryingPending,
  onRetry,
  interruptedByServer,
  fullAssistantText,
  timestampLabel,
  tailWaiting,
  waitingHint,
  reconnecting,
}: TurnFooterProps): React.JSX.Element {
  const [copiedAssistant, setCopiedAssistant] = React.useState(false);

  const hintPresence = usePresence(
    reconnecting
      ? RECONNECTING_LABEL
      : tailWaiting && waitingHint
        ? formatWaitingLabel(waitingHint.subagents, waitingHint.shells)
        : null,
    220,
  );

  const handleCopyAssistant = async () => {
    if (!fullAssistantText) return;
    if (await copyText(fullAssistantText)) {
      setCopiedAssistant(true);
      window.setTimeout(() => setCopiedAssistant(false), 1600);
    }
  };

  return (
    <>
      {/* Failed turn: a quiet Retry under the error (F14) */}
      {canRetry && (
        <div
          data-slot="turn-retry"
          className="flex items-center gap-2 pt-0.5 text-micro text-muted-foreground-3"
        >
          <Pressable
            type="button"
            onClick={onRetry}
            disabled={retryingPending}
            aria-label="Retry this message"
            title="Send this message again"
            className="-ml-1.5 inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default disabled:opacity-60 disabled:hover:bg-transparent"
          >
            <RotateCcw className="size-3" />
            {retryingPending ? (
              <TextShimmer tone="tertiary" className="text-micro">
                Retrying
              </TextShimmer>
            ) : (
              <span>Retry</span>
            )}
          </Pressable>
          {interruptedByServer && <span>{SERVER_RESTARTED_LABEL}</span>}
          {timestampLabel && <span>{timestampLabel}</span>}
        </div>
      )}

      {/* Quiet turn footer (transcript mode only; chat layout keeps copy & time hover-only) */}
      {!room && isSettled && (fullAssistantText || timestampLabel) && (
        <div data-slot="turn-footer" className="flex items-center gap-1 text-[10.5px] leading-4 text-muted-foreground-2">
          {fullAssistantText && (
            <Pressable
              type="button"
              onClick={handleCopyAssistant}
              aria-label="Copy response"
              title="Copy response"
              className="inline-flex size-6 -ml-1 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
            >
              {copiedAssistant ? (
                <Check className="size-3 text-success" />
              ) : (
                <Copy className="size-3" />
              )}
            </Pressable>
          )}
          {/* The Retry row above already carries the time and the interruption note. */}
          {timestampLabel && !canRetry && <span>{timestampLabel}</span>}
          {turnStatus === "cancelled" &&
            !canRetry &&
            (interruptedByServer ? (
              <span>· {SERVER_RESTARTED_LABEL}</span>
            ) : (
              <span>· Cancelled</span>
            ))}
        </div>
      )}

      {/* Idle on background work: a quiet text hint (glides smoothly without snapping height) */}
      {hintPresence.value && (
        <div
          data-slot="waiting-hint"
          aria-live="polite"
          className={cn(
            "grid transition-[grid-template-rows,opacity] duration-200 ease-out",
            hintPresence.leaving
              ? "grid-rows-[0fr] opacity-0"
              : "grid-rows-[1fr] opacity-100",
          )}
        >
          <div className="min-h-0 overflow-hidden">
            <div className="flex min-h-6 items-center text-[13px] leading-[18px]">
              <TextShimmer tone="secondary" className="font-medium">
                {hintPresence.value}
              </TextShimmer>
            </div>
          </div>
        </div>
      )}
    </>
  );
}
