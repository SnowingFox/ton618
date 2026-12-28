import * as React from "react";
import { Check, Folder, FolderGit2, Info, Lock, Users } from "lucide-react";
import type { Project } from "@ton618/core";
import { Pressable, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import {
  formatUnavailableReason,
  isRepoProject,
  projectScope,
  projectScopeLabel,
  type ProjectScope,
} from "./project-picker-model";

/** Subtle icon distinguishing repository projects from local folder projects. */
export function ProjectKindIcon({
  project,
  className,
}: {
  project: Pick<Project, "repoUrl" | "runsOn" | "onlyUserId" | "localFolder"> | null | undefined;
  className?: string;
}): React.JSX.Element {
  const Icon = project && isRepoProject(project) ? FolderGit2 : Folder;
  return <Icon aria-hidden="true" className={cn("size-3.5 shrink-0", className)} />;
}

/** Quiet, flat Personal / Workspace badge used on picker rows and trigger. */
export function ProjectScopeBadge({
  scope,
  className,
}: {
  scope: ProjectScope;
  className?: string;
}): React.JSX.Element {
  const Icon = scope === "personal" ? Lock : Users;
  return (
    <span
      data-slot="project-scope-badge"
      data-scope={scope}
      className={cn(
        "inline-flex shrink-0 items-center gap-1 rounded-[4px] bg-secondary/75 px-1.5 py-0.5 text-[10.5px] leading-none font-normal text-muted-foreground-2",
        className,
      )}
    >
      <Icon aria-hidden="true" className="size-2.5 shrink-0 opacity-75" />
      <span>{projectScopeLabel(scope)}</span>
    </span>
  );
}

/**
 * Quiet info icon with hover, focus, and tap tooltip explaining why a project cannot be used.
 * Rendered outside any `opacity-50` disabled wrapper so the icon stays legible and interactive.
 */
export function ProjectInfoTooltip({
  reason,
  label = "Why this project is unavailable",
  side = "right",
  className,
}: {
  reason: string;
  label?: string;
  side?: "top" | "bottom" | "left" | "right";
  className?: string;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const text = formatUnavailableReason(reason);

  return (
    <Tooltip open={open} onOpenChange={setOpen}>
      <TooltipTrigger
        delay={120}
        render={
          <Pressable
            type="button"
            aria-label={label}
            data-slot="project-unavailable-info"
            onMouseDown={(e) => {
              e.preventDefault();
              e.stopPropagation();
            }}
            onClick={(e) => {
              e.preventDefault();
              e.stopPropagation();
              setOpen((v) => !v);
            }}
            className={cn(
              "inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors outline-none hover:bg-secondary/80 hover:text-foreground focus-visible:text-foreground",
              className,
            )}
          />
        }
      >
        <Info className="size-3.5" aria-hidden="true" />
      </TooltipTrigger>
      <TooltipContent
        side={side}
        sideOffset={6}
        data-slot="project-unavailable-tooltip"
        className="max-w-[240px] leading-snug"
      >
        {text}
      </TooltipContent>
    </Tooltip>
  );
}

export interface ProjectPickerRowProps {
  project: Project;
  selected: boolean;
  active: boolean;
  secondary?: string;
  unavailableReason?: string;
  index: number;
  onSelect: (project: Project) => void;
  onHover: (index: number) => void;
}

/** One project row inside the shared Project Picker popover. */
export function ProjectPickerRow({
  project,
  selected,
  active,
  secondary,
  unavailableReason,
  index,
  onSelect,
  onHover,
}: ProjectPickerRowProps): React.JSX.Element {
  const scope = projectScope(project);
  const disabled = Boolean(unavailableReason);

  return (
    <div
      data-slot="project-picker-row"
      data-disabled={disabled ? "" : undefined}
      data-index={index}
      onMouseMove={() => {
        if (!disabled && !active) onHover(index);
      }}
      className={cn(
        "flex min-h-9 items-center gap-2 rounded-md px-2 py-1.5 text-caption transition-colors select-none max-sm:min-h-11",
        disabled
          ? "cursor-not-allowed"
          : active
            ? "cursor-pointer bg-popover-hover text-foreground"
            : "cursor-pointer text-foreground/90",
      )}
    >
      <div
        role="option"
        aria-selected={selected}
        aria-disabled={disabled ? true : undefined}
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => {
          if (!disabled) onSelect(project);
        }}
        className={cn(
          "flex min-w-0 flex-1 items-center gap-2",
          disabled && "opacity-50",
        )}
      >
        <ProjectKindIcon
          project={project}
          className="text-muted-foreground-2"
        />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="truncate text-[12.5px] leading-4 font-normal text-foreground">
            {project.name}
          </span>
          {secondary && (
            <span className="truncate text-[11px] leading-3.5 text-muted-foreground-3">
              {secondary}
            </span>
          )}
        </span>
        <ProjectScopeBadge scope={scope} />
      </div>
      <span className="flex size-5 shrink-0 items-center justify-center">
        {unavailableReason ? (
          <ProjectInfoTooltip
            reason={unavailableReason}
            label={`Why ${project.name} is unavailable`}
          />
        ) : (
          <Check
            aria-hidden="true"
            className={cn(
              "size-3.5 text-foreground",
              selected ? "opacity-100" : "opacity-0",
            )}
          />
        )}
      </span>
    </div>
  );
}
