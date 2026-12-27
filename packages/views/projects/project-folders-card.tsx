import * as React from "react";
import { Folder, FolderGit2, MoreHorizontal, Plus } from "lucide-react";
import {
  useAddProjectLocation,
  useProjectFolderActions,
  useTargetGit,
  type ExecutionTarget,
  type Project,
  type ProjectFolder,
} from "@ton618/core";
import {
  Button,
  CARD_CLASS,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Pressable,
  SectionLabel,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { compactPath } from "../common/format";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind } from "../devboxes/devbox-utils";
import { NewProjectDialog } from "./new-project-dialog";
import {
  MAX_PROJECT_FOLDERS,
  folderMachineRows,
  projectFolders,
  projectMachineIds,
} from "./project-folders-model";
import { projectNotices } from "./project-notices";

/*
 * The project page's Folders card (TON-194): one row per folder, primary first, with its path on
 * each of the project's machines ("Not on <machine>" + Locate when it isn't there), the git branch
 * when it's a repository, and ⋯ (Make primary, Remove). "+ Add folder" opens the folder browser.
 * A single-folder project shows one row and reads the same as before.
 */

export function ProjectFoldersCard({
  project,
  targets,
}: {
  project: Project;
  targets: readonly ExecutionTarget[];
}): React.JSX.Element | null {
  const folders = projectFolders(project);
  const machines = projectMachineIds(project);
  const targetById = React.useMemo(() => new Map(targets.map((t) => [t.id, t])), [targets]);
  const actions = useProjectFolderActions();
  const [adding, setAdding] = React.useState(false);
  const addLocation = useAddProjectLocation();
  const [choosing, setChoosing] = React.useState(false);
  const [locate, setLocate] = React.useState<{ folder: ProjectFolder; targetId: string } | null>(null);

  // A cloud project has no local folders.
  if (folders.length === 0) return null;

  const full = folders.length >= MAX_PROJECT_FOLDERS;
  const home = project.targetId && targetById.has(project.targetId) ? project.targetId : machines[0];
  const multiMachine = machines.length > 1;

  const makePrimary = (folder: ProjectFolder) => {
    const notice = projectNotices();
    actions.setPrimary.mutate(
      { projectId: project.id, folderId: folder.id },
      {
        onSuccess: () => notice.success(`${folder.name} is the primary folder`),
        onError: notice.failed,
      },
    );
  };
  const remove = (folder: ProjectFolder) => {
    const notice = projectNotices();
    actions.remove.mutate(
      { projectId: project.id, folderId: folder.id },
      {
        onSuccess: () => notice.success(`Removed ${folder.name} from ${project.name} (files stay)`),
        onError: notice.failed,
      },
    );
  };

  return (
    <section data-slot="project-folders" className="flex flex-col gap-2">
      <SectionLabel
        action={
          <span className="tabular-nums text-muted-foreground-3">
            {folders.length} of {MAX_PROJECT_FOLDERS}
          </span>
        }
      >
        Folders
      </SectionLabel>
      <div className={cn(CARD_CLASS, "divide-y-[0.5px] divide-border-1 overflow-hidden")}>
        {folders.map((folder) => (
          <FolderRow
            key={folder.id}
            folder={folder}
            machines={machines}
            targetById={targetById}
            multiMachine={multiMachine}
            busy={actions.setPrimary.isPending || actions.remove.isPending}
            canMakePrimary={!folder.primary && folder.paths.length > 0}
            onMakePrimary={() => makePrimary(folder)}
            onRemove={() => remove(folder)}
            onLocate={(targetId) => setLocate({ folder, targetId })}
            onAddMachine={folder.primary && project.needsComputer ? () => setChoosing(true) : undefined}
          />
        ))}
        <div className="flex h-10 items-center px-2">
          <Tooltip>
            <TooltipTrigger
              render={
                <span className="inline-flex">
                  <Button
                    size="xs"
                    variant="ghost"
                    disabled={full || !home}
                    onClick={() => setAdding(true)}
                    className="text-muted-foreground-1"
                  >
                    <Plus className="size-3" />
                    Add folder
                  </Button>
                </span>
              }
            />
            {full && <TooltipContent side="top">A project has at most {MAX_PROJECT_FOLDERS} folders</TooltipContent>}
          </Tooltip>
          {folders.length > 1 && (
            <span className="ml-auto truncate pr-2 text-micro text-muted-foreground-3 max-sm:hidden">
              Threads work in the primary folder; the others are extra roots.
            </span>
          )}
        </div>
      </div>

      <NewProjectDialog
        open={adding}
        onOpenChange={setAdding}
        addFoldersFor={adding ? project : null}
        folderTargetId={home}
      />
      <NewProjectDialog
        open={choosing}
        onOpenChange={setChoosing}
        addLocationFor={choosing ? project : null}
        onAddLocation={(input) => addLocation.mutateAsync(input)}
      />
      <NewProjectDialog
        open={Boolean(locate)}
        onOpenChange={(open) => !open && setLocate(null)}
        locateFolder={
          locate
            ? { project, folderId: locate.folder.id, folderName: locate.folder.name, targetId: locate.targetId }
            : null
        }
      />
    </section>
  );
}

function FolderRow({
  folder,
  machines,
  targetById,
  multiMachine,
  busy,
  canMakePrimary,
  onMakePrimary,
  onRemove,
  onLocate,
  onAddMachine,
}: {
  folder: ProjectFolder;
  machines: readonly string[];
  targetById: ReadonlyMap<string, ExecutionTarget>;
  multiMachine: boolean;
  busy: boolean;
  canMakePrimary: boolean;
  onMakePrimary: () => void;
  onRemove: () => void;
  onLocate: (targetId: string) => void;
  /** Its computer was removed, and this person can choose another one. */
  onAddMachine?: () => void;
}): React.JSX.Element {
  const rows = folderMachineRows(folder, machines);
  // Git branch from the first machine where the folder is and that is online.
  const gitAt = rows.find((r) => r.path && targetById.get(r.targetId)?.status === "online");
  const git = useTargetGit(gitAt?.targetId, gitAt?.path, { staleTime: 30_000, retry: false });
  const branch = git.data?.isRepo === false ? undefined : git.data?.branch;

  return (
    <div data-slot="project-folder-row" data-folder-id={folder.id} className="group/folder flex items-start gap-3 px-4 py-2.5">
      {folder.repoUrl || branch ? (
        <FolderGit2 className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
      ) : (
        <Folder className="mt-0.5 size-4 shrink-0 text-muted-foreground-2" />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-h-5 min-w-0 items-center gap-2">
          <span className="truncate text-label font-medium text-foreground">{folder.name}</span>
          {folder.primary && (
            <span className="shrink-0 text-micro text-muted-foreground-2" title="Threads start here (working directory)">
              Primary
            </span>
          )}
          {gitAt && git.isPending ? (
            <Skeleton className="h-3 w-14" />
          ) : branch ? (
            <span className="min-w-0 truncate font-mono text-micro text-muted-foreground-3">{branch}</span>
          ) : null}
        </div>
        {rows.length === 0 ? (
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-3">
            <span className="min-w-0 truncate">Not on any of your machines</span>
            {onAddMachine && (
              <Pressable
                type="button"
                onClick={onAddMachine}
                className="relative shrink-0 text-muted-foreground-2 underline-offset-2 transition-colors hover:text-foreground hover:underline pointer-coarse:after:absolute pointer-coarse:after:-inset-x-1.5 pointer-coarse:after:-inset-y-3"
              >
                Add a machine
              </Pressable>
            )}
          </span>
        ) : (
          rows.map((r) => {
            const target = targetById.get(r.targetId);
            const name = target?.name ?? "Machine";
            return (
              <div key={r.targetId} className="flex min-h-5 min-w-0 items-center gap-1.5 text-caption">
                {multiMachine && target && (
                  <DevboxKindIcon kind={getDevboxKind(target)} className="size-3 shrink-0 text-muted-foreground-3" />
                )}
                {multiMachine && r.path && <span className="shrink-0 text-muted-foreground-2">{name}</span>}
                {r.path ? (
                  <button
                    type="button"
                    title={`Copy ${r.path}`}
                    onClick={async () => {
                      if (await copyText(r.path!)) toast.success("Copied path");
                    }}
                    className="min-w-0 cursor-pointer truncate text-left font-mono text-micro text-muted-foreground-2 transition-colors hover:text-foreground"
                  >
                    {compactPath(r.path)}
                  </button>
                ) : (
                  <>
                    <span className="min-w-0 truncate text-muted-foreground-3">Not on {name}</span>
                    {!folder.primary && (
                      <button
                        type="button"
                        onClick={() => onLocate(r.targetId)}
                        className="shrink-0 cursor-pointer text-muted-foreground-2 underline-offset-2 transition-colors hover:text-foreground hover:underline"
                      >
                        Locate
                      </button>
                    )}
                  </>
                )}
              </div>
            );
          })
        )}
      </div>
      {!folder.primary && (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <button
                type="button"
                aria-label={`More for ${folder.name}`}
                disabled={busy}
                className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary disabled:opacity-50"
              />
            }
          >
            <MoreHorizontal className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-52">
            <DropdownMenuItem disabled={!canMakePrimary} onClick={onMakePrimary}>
              Make primary
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onClick={onRemove}>
              Remove from project
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </div>
  );
}
