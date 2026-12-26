import * as React from "react";
import { CircleHelp, Cloud, Folder, Laptop, Lock, Server, UserRound, Users } from "lucide-react";
import type { CaptainAvatar as CaptainAvatarValue } from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { CanvasStars, CrewActivity, PacketLink } from "./workstream-activity";
import {
  PREVIEW_COLUMN_WIDTH,
  WORKSTREAM_SEAT_PITCH,
  workstreamTeamSeats,
  type WorkstreamPreviewPerson,
} from "./workstream-preview-model";

export type { WorkstreamPreviewPerson } from "./workstream-preview-model";

export const WORKSTREAM_VISIBILITY = {
  private: { label: "Private to editors", Icon: Lock },
  /** The project is only yours: the lock says it, without words (TON-533). */
  onlyYou: { label: "", Icon: Lock },
  workspace: { label: "Workspace can view", Icon: Users },
  unknown: { label: "Visibility unconfirmed", Icon: CircleHelp },
};

export interface WorkstreamPreviewCanvasProps {
  name: string;
  avatar: CaptainAvatarValue;
  seed: string;
  people: readonly WorkstreamPreviewPerson[];
  visibility: keyof typeof WORKSTREAM_VISIBILITY;
  /** Undefined until it is known where the workstream would run. */
  runtimeLabel?: string;
  runtimeKind: "cloud" | "device" | "ssh";
  projectName?: string;
}

/**
 * A quiet architectural preview of a workstream as a team space: three people seats (the real
 * editors first, open seats otherwise) wired into the workstream node, which hands work to its
 * crew. Hidden below `md`, where the form fills the dialog.
 */
export function WorkstreamPreviewCanvas({
  name,
  avatar,
  seed,
  people,
  visibility,
  runtimeLabel,
  runtimeKind,
  projectName,
}: WorkstreamPreviewCanvasProps): React.JSX.Element {
  const { seats, overflow } = workstreamTeamSeats(people);
  const RuntimeIcon = runtimeKind === "cloud" ? Cloud : runtimeKind === "ssh" ? Server : Laptop;
  const { Icon: VisibilityIcon, label } = WORKSTREAM_VISIBILITY[visibility];

  return (
    <div
      data-slot="workstream-preview"
      aria-hidden="true"
      className={cn(
        "relative hidden border-r-[0.5px] border-border-1 bg-section/60 bg-[radial-gradient(circle,var(--color-border-2)_1px,transparent_1.2px)] bg-[length:14px_14px] md:flex md:flex-col",
        PREVIEW_COLUMN_WIDTH,
      )}
    >
      <CanvasStars />
      <span className="absolute top-4 left-4 inline-flex max-w-[calc(100%-2rem)] items-center gap-1.5 truncate rounded-md border-[0.5px] border-border-2 bg-card/90 px-2 py-1 font-mono text-[11px] text-muted-foreground-1 shadow-sm">
        {runtimeLabel ? (
          <>
            <RuntimeIcon className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="truncate">{runtimeLabel}</span>
          </>
        ) : (
          <Skeleton className="my-[3px] h-2.5 w-16 rounded-[3px]" />
        )}
      </span>

      <div className="relative flex min-h-0 flex-1 flex-col items-center justify-center">
        <div data-slot="workstream-preview-team" className="relative flex items-center" style={{ gap: WORKSTREAM_SEAT_PITCH - 28 }}>
          {seats.map((seat) =>
            seat.kind === "person" ? (
              <span
                key={seat.id}
                data-slot="workstream-preview-person"
                className="animate-rise-in shrink-0 rounded-full ring-2 ring-section"
              >
                <PersonAvatar url={seat.person.avatarUrl} seed={seat.person.id} size={28} />
              </span>
            ) : (
              <span
                key={seat.id}
                data-slot="workstream-preview-open-seat"
                className="grid size-7 shrink-0 place-items-center rounded-full border-[0.5px] border-dashed border-border-3 bg-card/80 text-muted-foreground-3"
              >
                <UserRound className="size-3.5" strokeWidth={1.75} aria-hidden="true" />
              </span>
            ),
          )}
          {overflow > 0 && (
            <span className="absolute top-1/2 left-full ml-1.5 -translate-y-1/2 text-[10px] text-muted-foreground-2 tabular-nums">
              +{overflow}
            </span>
          )}
        </div>
        <PacketLink kind="gather" />

        <div className="flex max-w-[min(264px,calc(100%-2rem))] items-center gap-2 rounded-xl border-[0.5px] border-border-2 bg-card px-3 py-2 shadow-plate">
          <CaptainAvatar avatar={avatar} name={name} seed={seed} size={30} />
          <div className="min-w-0">
            <span className={cn("block truncate text-caption font-medium", name === "Untitled workstream" ? "text-muted-foreground-1" : "text-foreground")}>
              {name}
            </span>
            {projectName && (
              <span className="mt-0.5 flex min-w-0 items-center gap-1 text-[10px] text-muted-foreground-2">
                <Folder className="size-3 shrink-0" aria-hidden="true" />
                <span className="truncate">{projectName}</span>
              </span>
            )}
          </div>
        </div>
        <PacketLink kind="branch" />

        <div className="flex items-center gap-1.5">
          {[0, 1, 2].map((slot) => (
            <CrewActivity key={slot} slot={slot} />
          ))}
        </div>
        <span className="mt-2 max-w-[calc(100%-2rem)] truncate text-[11px] text-muted-foreground-2">{runtimeLabel ? `crew on ${runtimeLabel}` : "crew"}</span>
      </div>

      <span title={label || undefined} className="absolute bottom-4 left-4 inline-flex items-center gap-1.5 rounded-md border-[0.5px] border-border-2 bg-card/90 px-2 py-1 text-[11px] text-muted-foreground-1 shadow-sm">
        <VisibilityIcon className="size-3.5" aria-hidden="true" />
        {visibility === "private" ? <span className="sr-only">{label}</span> : label}
      </span>
    </div>
  );
}
