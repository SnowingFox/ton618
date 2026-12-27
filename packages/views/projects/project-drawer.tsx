import * as React from "react";
import { ChevronRight, Cloud, Folder, Pin, PinOff, Plus, X } from "lucide-react";
import {
  projectPlaceProblem,
  useRemoveProjectLocation,
  type ExecutionTarget,
  type MemberProject,
  type Project,
} from "@ton618/core";
import { Button, Pressable, SettingsRow, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { compactPath, formatRelativeTimeAgo } from "../common/format";
import { FactRow, SettingsDrawer, SettingsDrawerFooter, SettingsDrawerHeader, SettingsGroup } from "../common/settings-drawer";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind } from "../devboxes/devbox-utils";
import { isCloudProject, projectLocations, projectSourceLabel } from "./new-project-model";
import { ProjectAccessRow } from "./project-access-row";
import { DEVICE_ONLY_HINT } from "./project-access-model";
import { ProjectStatus, type ProjectActions } from "./project-row";
import { projectSourceText, type ProjectStats } from "./projects-list-model";
import { ProjectGlyph } from "./project-ui";
import { projectNotices } from "./project-notices";

const badge = (icon: React.ReactNode): React.JSX.Element => (
  <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">{icon}</span>
);

/** A project of the list: what it is, where it lives, who sees it, and the way into it. */
export function ProjectDrawer({
  project,
  cloudReady,
  stats,
  pinned,
  targetsById,
  actions,
  onClose,
}: {
  project: Project;
  cloudReady?: boolean;
  stats?: ProjectStats;
  pinned: boolean;
  targetsById: ReadonlyMap<string, ExecutionTarget>;
  actions: ProjectActions;
  onClose: () => void;
}): React.JSX.Element {
  return (
    <SettingsDrawer
      label="Project"
      onClose={onClose}
      header={
        <SettingsDrawerHeader title={project.name} badge={badge(<ProjectGlyph project={project} size={16} />)}>
          <span className="truncate text-caption text-muted-foreground-2">
            {project.onlyUserId ? "Personal project" : "Workspace project"}
          </span>
        </SettingsDrawerHeader>
      }
      footer={
        <SettingsDrawerFooter slot="project-drawer-footer">
          <Button variant="ghost" size="sm" className="mr-auto -ml-2" onClick={actions.onTogglePin}>
            {pinned ? <PinOff /> : <Pin />} {pinned ? "Unpin" : "Pin"}
          </Button>
          <Button variant="plate" size="sm" onClick={actions.onNewThread}>
            New thread
          </Button>
          <Button variant="primary" size="sm" onClick={() => actions.onOpen()}>
            Open project
          </Button>
        </SettingsDrawerFooter>
      }
    >
      <SettingsGroup label="General">
        <FactRow label="Source">
          <span className="truncate">{projectSourceText(project)}</span>
        </FactRow>
        {project.defaultBranch && (
          <FactRow label="Branch">
            <span className="truncate font-mono text-caption">{project.defaultBranch}</span>
          </FactRow>
        )}
        <FactRow label="Threads">
          <span className="tabular-nums">{stats?.threadCount ?? 0}</span>
        </FactRow>
        <FactRow label="Last used">
          <span className="text-muted-foreground-1">
            <ProjectStatus stats={stats} updatedAt={project.updatedAt} />
          </span>
        </FactRow>
      </SettingsGroup>

      <ProjectMachines project={project} cloudReady={cloudReady} targetsById={targetsById} onAdd={actions.onAddMachine} />

      <SettingsGroup label="Access & visibility">
        {project.onlyUserId ? (
          <ProjectAccessRow project={project} title="Personal" />
        ) : (
          <SettingsRow title="Workspace" description="Everyone in the workspace sees it and can work in it." />
        )}
      </SettingsGroup>

      <SettingsGroup label="Set up">
        <LinkRow title="Dev environment" detail="What runs before a thread starts" onClick={() => actions.onOpen("environment")} />
        <LinkRow title="Settings" detail="Name, Git address, defaults, delete" onClick={() => actions.onOpen("settings")} />
      </SettingsGroup>
    </SettingsDrawer>
  );
}

function LinkRow({ title, detail, onClick }: { title: string; detail: string; onClick: () => void }): React.JSX.Element {
  return (
    <Pressable onClick={onClick} className="group flex min-h-12 w-full items-center gap-3 px-4 py-2 text-left transition-colors hover:bg-card-hover/50">
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label text-foreground">{title}</span>
        <span className="truncate text-caption text-muted-foreground-2">{detail}</span>
      </span>
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3 group-hover:text-foreground" />
    </Pressable>
  );
}

function ProjectMachines({
  project,
  cloudReady,
  targetsById,
  onAdd,
}: {
  project: Project;
  cloudReady?: boolean;
  targetsById: ReadonlyMap<string, ExecutionTarget>;
  onAdd: () => void;
}): React.JSX.Element {
  const removeLocation = useRemoveProjectLocation();
  const [confirm, setConfirm] = React.useState<string | null>(null);
  const locations = projectLocations(project);
  const stays = projectPlaceProblem(project, {});

  const forget = (targetId: string, primary: boolean) => {
    if (primary && confirm !== targetId) {
      setConfirm(targetId);
      return;
    }
    setConfirm(null);
    const notice = projectNotices();
    removeLocation.mutate(
      { projectId: project.id, targetId },
      {
        onSuccess: () => notice.success(`Forgot ${project.name} on ${targetsById.get(targetId)?.name ?? "that machine"}`),
        onError: notice.failed,
      },
    );
  };

  return (
    <SettingsGroup label="Where it runs">
      {isCloudProject(project, { cloudReady }) && (
        <div className="flex min-h-11 items-center gap-2.5 px-4 py-2">
          <Cloud className="size-4 shrink-0 text-muted-foreground-2" />
          <span className="text-label text-foreground">Cloud</span>
          <span className="ml-auto min-w-0 truncate font-mono text-micro text-muted-foreground-3">{project.machineCheckoutPath}</span>
        </div>
      )}
      {locations.map((loc) => {
        const target = targetsById.get(loc.targetId);
        const online = target?.status === "online";
        const name = target?.name ?? "Machine";
        return (
          <div key={loc.targetId} data-slot="project-location" className="group/loc flex min-h-11 items-center gap-2.5 px-4 py-2">
            {target ? (
              <DevboxKindIcon kind={getDevboxKind(target)} className="size-4 shrink-0 text-muted-foreground-2" />
            ) : (
              <Folder className="size-4 shrink-0 text-muted-foreground-2" />
            )}
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="flex min-w-0 items-center gap-1.5">
                <span className="truncate text-label text-foreground">{name}</span>
                <span
                  role="img"
                  aria-label={online ? "Online" : "Offline"}
                  className={cn("size-1.5 shrink-0 rounded-full", online ? "bg-emerald-500/80" : "bg-muted-foreground-3/65")}
                />
              </span>
              <span className="truncate font-mono text-micro text-muted-foreground-2">{compactPath(loc.path)}</span>
            </span>
            {confirm === loc.targetId ? (
              <span className="flex shrink-0 items-center gap-1">
                <Button size="xs" variant="ghost" onClick={() => setConfirm(null)}>
                  Keep
                </Button>
                <Button size="xs" variant="outline" onClick={() => forget(loc.targetId, loc.primary)}>
                  Forget
                </Button>
              </span>
            ) : (
              <>
                {loc.primary && locations.length > 1 && <span className="shrink-0 text-micro text-muted-foreground-3">Home</span>}
                {locations.length > 1 && (
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <Button
                          size="icon-xs"
                          variant="ghost"
                          aria-label={`Forget ${project.name} on ${name}`}
                          onClick={() => forget(loc.targetId, loc.primary)}
                          disabled={removeLocation.isPending}
                          className="text-muted-foreground-3 opacity-0 group-hover/loc:opacity-100 focus-visible:opacity-100 pointer-coarse:opacity-100"
                        />
                      }
                    >
                      <X />
                    </TooltipTrigger>
                    <TooltipContent side="top">Forget (files stay)</TooltipContent>
                  </Tooltip>
                )}
              </>
            )}
          </div>
        );
      })}
      {stays && (
        <p className="px-4 py-2.5 text-caption text-muted-foreground-2">
          {project.targetId ? `${DEVICE_ONLY_HINT} until its Git address works.` : `${stays}.`}
        </p>
      )}
      {(!stays || project.needsComputer) && (
        <Pressable onClick={onAdd} className="flex min-h-11 w-full items-center gap-2.5 px-4 py-2 text-left text-label text-muted-foreground-1 transition-colors hover:bg-card-hover/50 hover:text-foreground">
          <Plus className="size-4 shrink-0" /> Add a machine
        </Pressable>
      )}
    </SettingsGroup>
  );
}

/** Somebody else's personal project, for an admin. There is nothing to open and nothing to change. */
export function MemberProjectDrawer({ project, onClose }: { project: MemberProject; onClose: () => void }): React.JSX.Element {
  const { person } = project;
  return (
    <SettingsDrawer
      label="Project"
      onClose={onClose}
      header={
        <SettingsDrawerHeader title={project.name} badge={badge(<ProjectGlyph project={project} size={16} />)}>
          <span className="truncate text-caption text-muted-foreground-2">Personal project of {person.name}</span>
        </SettingsDrawerHeader>
      }
    >
      <SettingsGroup label="General">
        <FactRow label="Person">
          <PersonAvatar url={person.avatarUrl} seed={person.userId} size={18} />
          <span className="truncate">{person.name}</span>
        </FactRow>
        <FactRow label="Source">
          <span className="truncate">{projectSourceLabel(project).text}</span>
        </FactRow>
        <FactRow label="Machine">
          <span className="truncate">{project.machine || "Cloud"}</span>
        </FactRow>
        <FactRow label="Last used">
          <span className="text-muted-foreground-1">{formatRelativeTimeAgo(project.lastUsedAt)}</span>
        </FactRow>
      </SettingsGroup>
      <SettingsGroup label="Access & visibility">
        <SettingsRow
          title="Personal"
          description={`Only ${person.name} can open it. As an admin you see that it exists, not its threads, files, issues or variables.`}
        />
      </SettingsGroup>
    </SettingsDrawer>
  );
}
