import * as React from "react";
import { useThreadLiveStatuses, type Thread } from "@ton618/core";
import { DotGridLoader, Pressable, cn } from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import type { ChatRoom } from "../workstreams/chat-presentation";
import { openCrewInPane } from "./crew-update-row";

/** How many running crew names the live line spells out before "+N". */
const MAX_NAMED = 2;

const WORKING = new Set(["running", "awaiting_approval", "awaiting_question", "awaiting_plan"]);

/** The crew threads working right now (live status first, saved status otherwise). */
export function runningCrew(
  crew: readonly Pick<Thread, "id" | "title" | "code" | "status" | "archived">[],
  live: ReadonlyMap<string, string>,
): Pick<Thread, "id" | "title" | "code">[] {
  return crew.filter((t) => !t.archived && WORKING.has(live.get(t.id) ?? t.status));
}

/**
 * Capy's live line for a captain chat (TON-349): while crew threads run, the chat's last row
 * names them ("Workstream status…, Right panel…, +1") beside the captain's avatar with a quiet
 * loader. Each name opens that crew thread in the right pane.
 */
export function CrewLiveLine({
  room,
  crew,
}: {
  room: ChatRoom;
  crew: readonly Thread[] | undefined;
}): React.JSX.Element | null {
  const ids = React.useMemo(() => (crew ?? []).map((t) => t.id), [crew]);
  const live = useThreadLiveStatuses(ids);
  const running = React.useMemo(() => runningCrew(crew ?? [], live), [crew, live]);
  if (running.length === 0) return null;
  const named = running.slice(0, MAX_NAMED);
  const more = running.length - named.length;
  return (
    <div
      data-slot="crew-live-line"
      aria-live="polite"
      className="glass-rise-in grid min-w-0 grid-cols-[1.5rem_minmax(0,1fr)] gap-x-2 px-[var(--conversation-text-inset)] pt-2 pb-1"
    >
      <span className="flex w-6 items-center">
        <CaptainAvatar
          avatar={room.captain.avatar}
          name={room.captain.name}
          seed={room.captain.id}
          size={20}
          className="size-5 rounded-(--radius-inner)"
        />
      </span>
      <div className="flex min-h-6 min-w-0 items-center gap-1.5 text-[12.5px] text-muted-foreground-2">
        <span className="flex min-w-0 items-center gap-1 overflow-hidden">
          {named.map((t, idx) => (
            <React.Fragment key={t.id}>
              {idx > 0 && <span className="shrink-0 text-muted-foreground-3">,</span>}
              <Pressable
                type="button"
                onClick={() => openCrewInPane(room.captain.id, t.id)}
                title={t.code ? `${t.code} · ${t.title}` : t.title}
                className={cn(
                  "min-w-0 max-w-[14rem] cursor-pointer truncate rounded-sm text-foreground/85 outline-none",
                  "hover:text-foreground hover:underline focus-visible:underline",
                )}
              >
                {t.title || t.code || "Crew thread"}
              </Pressable>
            </React.Fragment>
          ))}
          {more > 0 && <span className="shrink-0 text-muted-foreground-3 tabular-nums">+{more}</span>}
        </span>
        <span className="shrink-0 text-muted-foreground-3">working</span>
        <DotGridLoader shape="sweep_3x3" size={10} label="Crew working" className="shrink-0 text-muted-foreground-2" />
      </div>
    </div>
  );
}
