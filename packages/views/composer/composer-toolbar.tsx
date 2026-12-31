import * as React from "react";
import { ArrowUp, CornerDownLeft, ListTodo, Plus, Square } from "lucide-react";
import type {
  EffortLevel,
  ExecutionTarget,
  HarnessId,
  ModelCatalogEntry,
} from "@ton618/core";
import {
  DotGridLoader,
  HarnessLogo,
  Pressable,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { HARNESS_META } from "../common/format";
import { ModelPicker } from "../model-picker/model-picker";
import { ContextUsageButton } from "./context-usage-popover";
import { HarnessMenu } from "./harness-menu";

// Toolbar children only depend on model/harness props, so typing (which
// re-renders the card) must not re-render them.
const MemoHarnessMenu = React.memo(HarnessMenu);
const MemoModelPicker = React.memo(ModelPicker);
const MemoContextUsageButton = React.memo(ContextUsageButton);

export interface ComposerToolbarProps {
  canAttach: boolean;
  onOpenFilePicker: () => void;
  planActive: boolean;
  onExitPlanMode: () => void;
  sideThread: boolean;
  /** Fixed harness without the read-only note (a crew pane, TON-349). */
  harnessLocked?: boolean;
  harness: HarnessId;
  target?: ExecutionTarget;
  onHarnessSelect: (next: HarnessId) => void;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  onSelectModel: (entry: ModelCatalogEntry) => void;
  onEffortChange: (effort: EffortLevel) => void;
  onFastModeChange: (fastMode: boolean) => void;
  resolvedThreadId?: string | null;
  onCompact?: () => void;
  showContextUsage?: boolean;
  showRunningIndicator: boolean;
  primaryControl: "stop" | "send";
  onCancel?: () => void;
  canSend: boolean;
  isWaitingToSend: boolean;
  onCancelQueuedSend: () => void;
  onTriggerPrimaryAction: () => void;
  hasSideText: boolean;
  isStreaming: boolean;
  requiresModel: boolean;
  hasValidModel: boolean;
  enterToSend: boolean;
}

export function ComposerToolbar({
  canAttach,
  onOpenFilePicker,
  planActive,
  onExitPlanMode,
  sideThread,
  harnessLocked = false,
  harness,
  target,
  onHarnessSelect,
  modelKey,
  routeId,
  effort,
  fastMode,
  onSelectModel,
  onEffortChange,
  onFastModeChange,
  resolvedThreadId,
  onCompact,
  showContextUsage = true,
  showRunningIndicator,
  primaryControl,
  onCancel,
  canSend,
  isWaitingToSend,
  onCancelQueuedSend,
  onTriggerPrimaryAction,
  hasSideText,
  isStreaming,
  requiresModel,
  hasValidModel,
  enterToSend,
}: ComposerToolbarProps): React.JSX.Element {
  return (
    <div
      data-slot="composer-toolbar"
      className="flex flex-nowrap items-center justify-between gap-1.5 px-2 pb-1.5"
    >
      <div className="flex min-w-0 flex-1 flex-nowrap items-center gap-0.5 sm:gap-1">
        {canAttach && (
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={onOpenFilePicker}
                  aria-label="Attach images or files"
                  data-slot="composer-attach-button"
                  className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors outline-none hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
                />
              }
            >
              <Plus className="size-3.5" />
            </TooltipTrigger>
            <TooltipContent side="top">Attach images or files</TooltipContent>
          </Tooltip>
        )}

        {planActive && (
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={onExitPlanMode}
                  aria-label="Exit plan mode"
                  data-slot="composer-plan-indicator"
                  className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-token-plan transition-colors outline-none hover:bg-secondary focus-visible:ring-1 focus-visible:ring-ring/40"
                />
              }
            >
              <ListTodo className="size-3.5" />
            </TooltipTrigger>
            <TooltipContent side="top">Plan mode · click to exit</TooltipContent>
          </Tooltip>
        )}

        {sideThread || harnessLocked ? (
          <span
            data-slot="composer-harness-locked"
            title={
              sideThread
                ? `${HARNESS_META[harness]?.label ?? "Agent"} · same as the main thread. Read-only: it can look and answer, not change files.`
                : `${HARNESS_META[harness]?.label ?? "Agent"} · this crew thread's agent`
            }
            className="inline-flex h-7 shrink-0 items-center gap-1.5 pr-1 pl-1.5 text-muted-foreground-2"
          >
            <HarnessLogo harness={harness} size={15} />
            {sideThread && (
              <span className="text-[11.5px] whitespace-nowrap @max-[300px]/composer:hidden">
                Read-only
              </span>
            )}
          </span>
        ) : (
          <MemoHarnessMenu
            harness={harness}
            target={target}
            onSelect={onHarnessSelect}
          />
        )}

        <span
          className="h-3.5 w-px shrink-0 bg-border-1 @max-[256px]/composer:hidden"
          aria-hidden="true"
        />

        <MemoModelPicker
          harness={harness}
          threadId={resolvedThreadId}
          targetId={target?.id}
          modelKey={modelKey}
          routeId={routeId}
          effort={effort}
          fastMode={fastMode}
          onSelectModel={onSelectModel}
          onEffortChange={onEffortChange}
          onFastModeChange={onFastModeChange}
        />
      </div>

      {/* Right Controls: context ring + primary action. While a turn runs: Stop with an empty
          input; with a steer typed, Send plus the pixel loader beside it, so the composer always
          says the turn is live (TON-138). The loader is not a button: a mistap next to Send
          must never cancel the turn. */}
      <div className="flex shrink-0 items-center gap-1.5">
        {showContextUsage && (
          <MemoContextUsageButton
            threadId={resolvedThreadId}
            onCompact={onCompact}
          />
        )}

        {showRunningIndicator && (
          <span
            data-slot="composer-running-indicator"
            title="Working. Your message steers without interrupting"
            className="inline-flex size-7 shrink-0 items-center justify-center text-muted-foreground-1"
          >
            <DotGridLoader size={11} label="Working" />
          </span>
        )}

        {primaryControl === "stop" ? (
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={onCancel}
                  aria-label="Stop turn"
                  data-slot="composer-stop-button"
                  className="inline-flex size-7 cursor-pointer items-center justify-center rounded-full bg-secondary text-foreground outline-none transition-colors hover:bg-secondary-hover focus-visible:ring-1 focus-visible:ring-ring/40"
                />
              }
            >
              <Square className="size-2.5 fill-current" />
            </TooltipTrigger>
            <TooltipContent side="top">Stop</TooltipContent>
          </Tooltip>
        ) : (
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  disabled={!canSend && !isWaitingToSend}
                  onClick={
                    isWaitingToSend ? onCancelQueuedSend : onTriggerPrimaryAction
                  }
                  aria-label={
                    isWaitingToSend
                      ? "Preparing attachments to send"
                      : hasSideText
                        ? "Open side chat"
                        : isStreaming
                          ? "Send without interrupting"
                          : "Send message"
                  }
                  data-slot="composer-send-button"
                  data-preparing={isWaitingToSend || undefined}
                  className={cn(
                    // TON-171: no black fill. Ready = a white plate with a hairline; idle = muted.
                    "inline-flex size-7 items-center justify-center rounded-full border-[0.5px] transition-[color,background-color,border-color,box-shadow] duration-100 outline-none focus-visible:ring-1 focus-visible:ring-ring/40 disabled:pointer-events-auto disabled:opacity-100",
                    canSend || isWaitingToSend
                      ? "cursor-pointer border-[0.5px] border-border-2 bg-button text-foreground shadow-plate hover:bg-button-hover"
                      : "cursor-not-allowed border-transparent bg-secondary text-muted-foreground-3",
                  )}
                />
              }
            >
              {isWaitingToSend ? (
                <DotGridLoader size={12} label="Preparing attachments" />
              ) : (
                <ArrowUp className="size-4" />
              )}
            </TooltipTrigger>
            <TooltipContent side="top">
              <span className="inline-flex items-center gap-1">
                <span>
                  {isWaitingToSend
                    ? "Preparing attachments… (click or Esc to cancel)"
                    : hasSideText
                      ? "Open side chat (/side)"
                      : requiresModel && !hasValidModel
                        ? "Select a model to send"
                        : isStreaming
                          ? "Steer without interrupting"
                          : enterToSend
                            ? "Send"
                            : "Send (Cmd+Enter)"}
                </span>
                {!isWaitingToSend && !(requiresModel && !hasValidModel) && (
                  <CornerDownLeft className="size-3" />
                )}
              </span>
            </TooltipContent>
          </Tooltip>
        )}
      </div>
    </div>
  );
}
