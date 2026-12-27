import * as React from "react";
import { Ellipsis, FolderGit2, Folder, MessageSquarePlus, MonitorUp, Pin, PinOff, Settings2, SlidersHorizontal, SquareArrowOutUpRight } from "lucide-react";
import { isLocalFolder, projectPlaceProblem, type MemberProject, type Project } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { formatRelativeTimeAgo } from "../common/format";
import { ListLine, ScopeLabel } from "../common/scoped-list";
import { locationSummary, projectSourceLabel } from "./new-project-model";
import { projectSourceText, type ProjectStats } from "./projects-list-model";
import { ProjectGlyph } from "./project-ui";

/** What one can do with a project from the list and from its drawer. */
export interface ProjectActions {
  onOpen: (tab?: string) => void;
  onNewThread: () => void;
  onTogglePin: () => void;
  onAddMachine: () => void;
}

export function ProjectStatus({ stats, updatedAt }: { stats?: ProjectStats; updatedAt: string }): React.JSX.Element {
  if (stats && stats.workingCount > 0) {
    return (
      <span className="inline-flex items-center gap-1.5 text-muted-foreground-1 tabular-nums">
        <DotGridLoader size={8} label="Working" />
        {stats.workingCount} working
      </span>
    );
  }
  return <>{formatRelativeTimeAgo(stats?.lastActivityAt ?? updatedAt)}</>;
}

export function ProjectRow({
  project,
  stats,
  pinned,
  targetName,
  offline,
  onSelect,
  actions,
}: {
  project: Project;
  stats?: ProjectStats;
  pinned: boolean;
  targetName: (id: string) => string | undefined;
  /** The one computer of a local folder can't be reached. */
  offline?: boolean;
  onSelect: () => void;
  actions: ProjectActions;
}): React.JSX.Element {
  return (
    <ListLine
      slot="project-row"
      icon={<ProjectGlyph project={project} size={16} />}
      name={project.name}
      marks={pinned && <Pin aria-label="Pinned" className="size-3 shrink-0 text-muted-foreground-3" />}
      live={offline ? false : undefined}
      status={offline ? "Offline" : <ProjectStatus stats={stats} updatedAt={project.updatedAt} />}
      meta={isLocalFolder(project) ? locationSummary(project, targetName) : `${projectSourceText(project)} · ${locationSummary(project, targetName)}`}
      scope={<ScopeLabel scope={project.onlyUserId ? "Personal" : "Workspace"} />}
      onOpen={onSelect}
      menu={<ProjectMenu project={project} pinned={pinned} actions={actions} />}
    />
  );
}

function ProjectMenu({ project, pinned, actions }: { project: Project; pinned: boolean; actions: ProjectActions }): React.JSX.Element {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={<Button variant="ghost" size="icon-xs" aria-label={`Actions for ${project.name}`} className="text-muted-foreground-2" />}
      >
        <Ellipsis />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-48 flat-overlay">
        <DropdownMenuItem onClick={() => actions.onOpen()}>
          <SquareArrowOutUpRight /> Open project
        </DropdownMenuItem>
        <DropdownMenuItem onClick={actions.onNewThread}>
          <MessageSquarePlus /> New thread
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem onClick={actions.onTogglePin}>
          {pinned ? <PinOff /> : <Pin />} {pinned ? "Unpin" : "Pin"}
        </DropdownMenuItem>
        <DropdownMenuItem disabled={Boolean(projectPlaceProblem(project, {}))} onClick={actions.onAddMachine}>
          <MonitorUp /> Add a machine
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => actions.onOpen("environment")}>
          <SlidersHorizontal /> Dev environment
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => actions.onOpen("settings")}>
          <Settings2 /> Settings
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** Somebody else's personal project, for an admin: that it exists, and whose it is. */
export function MemberProjectRow({ project, onSelect }: { project: MemberProject; onSelect: () => void }): React.JSX.Element {
  const Icon = project.repoUrl ? FolderGit2 : Folder;
  return (
    <ListLine
      slot="member-project-row"
      icon={<Icon className="size-4" strokeWidth={1.65} />}
      name={project.name}
      status={formatRelativeTimeAgo(project.lastUsedAt)}
      meta={`${projectSourceLabel(project).text} · ${project.machine || "Cloud"}`}
      scope={
        <>
          <PersonAvatar url={project.person.avatarUrl} seed={project.person.userId} size={16} />
          <span className="truncate">{project.person.name}</span>
        </>
      }
      onOpen={onSelect}
      menu={null}
    />
  );
}
