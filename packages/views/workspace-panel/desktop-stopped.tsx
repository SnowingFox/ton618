import * as React from "react";
import { Notice, NoticeAction } from "@ton618/ui";
import type { DesktopErrorView } from "./desktop-tab-model";
import { asleepWords, isWakingKey } from "./sleep-news";

/** The note of a desktop whose sandbox sleeps. */
export const DESKTOP_ASLEEP = "Machine sleeping";
const MACHINE_NOTES = [DESKTOP_ASLEEP, "Machine ended", "Machine unavailable"];

export interface DesktopStoppedProps {
  /** Null: it is only disconnected, and note says why. */
  error: DesktopErrorView | null;
  note: string;
  canEdit: boolean;
  programsEnded: boolean;
  onReconnect: () => void;
}

/** Disconnected / Error calm state (no icon tile, restrained one-line + action). Asleep, any key or click wakes it. */
export const DesktopStopped = React.forwardRef<HTMLDivElement, DesktopStoppedProps>(function DesktopStopped(
  { error, note, canEdit, programsEnded, onReconnect },
  ref,
) {
  const machineStopped = !error && MACHINE_NOTES.includes(note);
  const asleep = !error && note === DESKTOP_ASLEEP;
  const wakes = asleep && canEdit;
  const canRetry = error ? error.canRetry : canEdit || !machineStopped;
  let action = "Reconnect";
  if (asleep) action = "Wake";
  else if (machineStopped) action = "Wake machine";
  return (
    <div
      ref={ref}
      data-slot={error ? "desktop-error" : "desktop-disconnected"}
      tabIndex={wakes ? -1 : undefined}
      onKeyDown={wakes ? (ev) => ev.target === ev.currentTarget && isWakingKey(ev) && onReconnect() : undefined}
      onClick={wakes ? onReconnect : undefined}
      className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-panel px-6 text-center outline-none"
    >
      <Notice
        form="block"
        live
        tone={error && !error.refused ? "error" : "neutral"}
        details={error?.detail ? [{ label: "Message", value: error.detail }] : []}
        action={
          canRetry ? (
            <NoticeAction
              onClick={(ev) => {
                ev.stopPropagation();
                onReconnect();
              }}
            >
              {action}
            </NoticeAction>
          ) : undefined
        }
      >
        {wakes ? asleepWords("desktop", programsEnded) : asleep ? "Asleep." : `${error?.title ?? note}.`}
      </Notice>
    </div>
  );
});
