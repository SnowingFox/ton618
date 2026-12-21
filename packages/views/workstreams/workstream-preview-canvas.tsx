import * as React from "react";
import { CircleHelp, Cloud, Folder, Laptop, Lock, Server, Users } from "lucide-react";
import type { CaptainAvatar as CaptainAvatarValue } from "@ton618/core";
import { cn } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { CanvasStars, CrewActivity, PacketLink } from "./workstream-activity";

export interface WorkstreamPreviewPerson {
  id: string;
  name: string;
  avatarUrl?: string;
}

export const WORKSTREAM_VISIBILITY = {
  private: { label: "Private to editors", Icon: Lock },
  workspace: { label: "Workspace can view", Icon: Users },
  unknown: { label: "Visibility unconfirmed", Icon: CircleHelp },
};

export interface WorkstreamPreviewCanvasProps {
  name: string;
  avatar: CaptainAvatarValue;
  seed: string;
  people: readonly WorkstreamPreviewPerson[];
  visibility: keyof typeof WORKSTREAM_VISIBILITY;
  runtimeLabel: string;
  runtimeKind: "cloud" | "device" | "ssh";
  projectName?: string;
}

/** A quiet architectural preview of the people, captain, and crew that make up a workstream. */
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
  const shownPeople = people.slice(0, 5);
  const overflow = people.length - shownPeople.length;
  const RuntimeIcon = runtimeKind === "cloud" ? Cloud : runtimeKind === "ssh" ? Server : Laptop;
  const { Icon: VisibilityIcon, label } = WORKSTREAM_VISIBILITY[visibility];

  return (
    <div
      data-slot="workstream-preview"
      aria-hidden="true"
      className="relative hidden w-[290px] shrink-0 border-r-[0.5px] border-border-1 bg-section/60 bg-[radial-gradient(circle,var(--color-border-2)_1px,transparent_1.2px)] bg-[length:14px_14px] sm:flex sm:flex-col"
    >
      <CanvasStars />
      <span className="absolute top-4 left-4 inline-flex max-w-[calc(100%-2rem)] items-center gap-1.5 truncate rounded-md border-[0.5px] border-border-2 bg-card/90 px-2 py-1 font-mono text-[11px] text-muted-foreground-1 shadow-sm">
        <RuntimeIcon className="size-3.5 shrink-0" aria-hidden="true" />
        <span className="truncate">{runtimeLabel}</span>
      </span>

      <div className="relative flex min-h-0 flex-1 flex-col items-center justify-center">
        <div className="flex max-w-[250px] items-center justify-center gap-2">
          {shownPeople.map((person) => (
            <span key={person.id} className="animate-rise-in shrink-0 rounded-full ring-2 ring-section">
              <PersonAvatar url={person.avatarUrl} seed={person.id} size={28} />
            </span>
          ))}
          {overflow > 0 && (
            <span className="grid size-7 shrink-0 place-items-center rounded-full bg-card text-[11px] text-muted-foreground-1 ring-[0.5px] ring-border-2">
              +{overflow}
            </span>
          )}
        </div>
        <PacketLink />

        <div className="flex max-w-[238px] items-center gap-2 rounded-xl border-[0.5px] border-border-2 bg-card px-3 py-2 shadow-plate">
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
        <PacketLink branch />

        <div className="flex items-center gap-1.5">
          {[0, 1, 2].map((slot) => (
            <CrewActivity key={slot} slot={slot} />
          ))}
        </div>
        <span className="mt-2 text-[11px] text-muted-foreground-2">crew on {runtimeLabel}</span>
      </div>

      <span className="absolute bottom-4 left-4 inline-flex items-center gap-1.5 rounded-md border-[0.5px] border-border-2 bg-card/90 px-2 py-1 text-[11px] text-muted-foreground-1 shadow-sm">
        <VisibilityIcon className="size-3.5" aria-hidden="true" />
        {label}
      </span>
    </div>
  );
}
