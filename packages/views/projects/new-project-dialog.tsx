import * as React from "react";
import {
  AlertTriangle,
  ArrowUpLeft,
  Check,
  ChevronRight,
  Cloud,
  Folder,
  FolderGit2,
  FolderOpen,
  GitBranch,
  Inbox,
  Link2,
  Monitor,
  MoreHorizontal,
  Plus,
  Search,
  X,
} from "lucide-react";
import {
  useCreateProject,
  useGitHubBranches,
  useGitHubIntegration,
  useGitHubIntegrationRepos,
  useMachinesConfig,
  usePlatform,
  useProjectFolderActions,
  useTargetBranches,
  useTargetDirs,
  useTargets,
  useUpdateProject,
  type DirEntry,
  type ExecutionTarget,
  type GitHubIntegrationRepo,
  type Project,
} from "@ton618/core";
import {
  AutoHeight,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  GitHubLogo,
  Kbd,
  PROPERTY_CHIP_STATIC,
  Skeleton,
  SpinningLoader,
  cn,
  toast,
} from "@ton618/ui";
import { compactPath, formatRelativeTimeAgo } from "../common/format";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind, getDevboxSubtitle, isMachineTarget } from "../devboxes/devbox-utils";
import { useNavigation } from "../navigation";
import { PHONE_SHEET } from "../settings/responsive";
import { useDebouncedValue } from "./combobox";
import { gitHubPickerState, parseRepoInput } from "./github-repo-picker";
import {
  asDir,
  basenameOfPath,
  detectGitHostFromUrl,
  emptyProjectDir,
  filterByLabel,
  filterFolders,
  homeFromEntries,
  parentDir,
  popStep,
  popToCreate,
  pushStep,
  repoNameFromUrl,
  repoOwnerFromUrl,
  shortRemote,
  sourceRows,
  splitBrowseInput,
  stepKey,
  validateGitUrl,
  type MachinePurpose,
  type NewProjectSource,
  type NewProjectStep,
} from "./new-project-model";
import {
  MAX_PROJECT_FOLDERS,
  addPicks,
  folderKey,
  makePrimaryPick,
  nestedPicks,
  pickCounter,
  projectNameForPicks,
  togglePick,
} from "./project-folders-model";

/*
 * New project (TON-161): one keyboard-first dialog. Source → (GitHub repo | machine → folder |
 * Git URL → machine | machine) → Create sheet. Also adds another machine to an existing project
 * (Projects page "Add a machine"). ↵ opens, Esc goes back, ⌘↵ selects / creates.
 */

/** ton618's own clones on a device live here (TON-77); ~ is expanded on the device. */
export const WORKBENCH_ROOT = "~/.ton618/workbench";

/** Where a GitHub project runs: "cloud" (any cloud machine; nothing to clone now) or a device. */
export const CLOUD_PROJECT_TARGET = "cloud";

export function basenameOf(path: string): string {
  return basenameOfPath(path);
}

/**
 * Where a repository is cloned on the chosen device: ~/.ton618/workbench/<owner>/<repo>
 * (a docker target keeps /workspace/<repo>).
 */
export function defaultCloneDir(
  target: Pick<ExecutionTarget, "kind" | "defaultCwd" | "env"> | undefined,
  repo: string | { owner?: string; name: string },
): string {
  const name = typeof repo === "string" ? repo : repo.name;
  const owner = typeof repo === "string" ? "" : (repo.owner ?? "");
  if (target?.kind === "docker") return `/workspace/${name}`;
  return owner ? `${WORKBENCH_ROOT}/${owner}/${name}` : `${WORKBENCH_ROOT}/${name}`;
}

export interface NewProjectDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  defaultTargetId?: string | null;
  onCreated?: (project: Project) => void;
  /** Where focus goes on close (e.g. the project picker that opened it from another dialog). */
  finalFocus?: React.RefObject<HTMLElement | null>;
  /**
   * Add another machine to this project instead of creating one: opens at the machine chooser.
   * A repo project clones (or finds) it there; a folder project picks the folder on that machine.
   */
  addLocationFor?: Project | null;
  /** Adds the location (Projects page wires useAddProjectLocation here). */
  onAddLocation?: (input: { projectId: string; targetId: string; path?: string; clone?: boolean }) => Promise<unknown>;
  /**
   * Add more folders to this project (TON-194, the Folders card's "+ Add folder"): opens at the
   * machine chooser (or straight at the folder browser when `folderTargetId` is set) with room for
   * the folders the project still has.
   */
  addFoldersFor?: Project | null;
  /** Machine to browse when adding folders (the project's home). */
  folderTargetId?: string;
  /** Locate one folder on a machine where it is missing ("Not on <machine>" → Locate). */
  locateFolder?: { project: Project; folderId: string; folderName: string; targetId: string } | null;
}

/** Kept for existing callers (captain dialog, new machine, composer). */
export type AddProjectDialogProps = NewProjectDialogProps;

export function AddProjectDialog(props: NewProjectDialogProps): React.JSX.Element {
  return <NewProjectDialog {...props} />;
}

/* -------------------------------------------------------------------------- */
/* Draft                                                                       */
/* -------------------------------------------------------------------------- */

interface Draft {
  source: NewProjectSource;
  /** GitHub repo (owner/name + clone URL). */
  repo?: { owner: string; name: string; fullName: string; cloneUrl: string; defaultBranch?: string };
  gitUrl?: string;
  /** "cloud" or a target id. */
  targetId?: string;
  /** Folder on the machine (folder source), clone dir (repos), new dir (empty). */
  path?: string;
  name: string;
  nameTouched: boolean;
  branch?: string;
  /** Folder source (TON-194): the picked folders in order; path is the first (the primary). */
  folders?: string[];
}

const EMPTY_DRAFT: Draft = { source: "github", name: "", nameTouched: false };

function initialStack(
  addLocationFor: Project | null | undefined,
  addFoldersFor?: Project | null,
  folderTargetId?: string,
  locate?: NewProjectDialogProps["locateFolder"],
): NewProjectStep[] {
  if (locate) return [{ kind: "folder", targetId: locate.targetId, addLocation: true }];
  if (addFoldersFor) {
    return folderTargetId ? [{ kind: "folder", targetId: folderTargetId }] : [{ kind: "machine", purpose: "folder" }];
  }
  if (addLocationFor) return [{ kind: "machine", purpose: "add-location" }];
  return [{ kind: "source" }];
}

/* -------------------------------------------------------------------------- */
/* Dialog                                                                      */
/* -------------------------------------------------------------------------- */

export function NewProjectDialog({
  open,
  onOpenChange,
  defaultTargetId,
  onCreated,
  finalFocus,
  addLocationFor,
  onAddLocation,
  addFoldersFor,
  folderTargetId,
  locateFolder,
}: NewProjectDialogProps): React.JSX.Element {
  const flowRef = React.useRef<{ back: () => void } | null>(null);
  return (
    <Dialog
      open={open}
      onOpenChange={(next, details) => {
        // Esc goes one step back; only the first step closes.
        if (!next && details?.reason === "escape-key" && flowRef.current) {
          flowRef.current.back();
          return;
        }
        onOpenChange(next);
      }}
    >
      <DialogContent
        forceBackdrop
        finalFocus={finalFocus}
        showCloseButton={false}
        data-slot="new-project-dialog"
        className={cn(
          "top-[18%] translate-y-0 gap-0 overflow-hidden p-0 sm:max-w-[600px]",
          "data-[ending-style]:translate-y-0 data-[starting-style]:translate-y-0",
          PHONE_SHEET,
        )}
      >
        <DialogTitle className="sr-only">
          {locateFolder
            ? `Locate ${locateFolder.folderName}`
            : addFoldersFor
              ? `Add folders to ${addFoldersFor.name}`
              : addLocationFor
                ? `Add a machine to ${addLocationFor.name}`
                : "New project"}
        </DialogTitle>
        <DialogDescription className="sr-only">Choose where the project lives.</DialogDescription>
        {open && (
          <NewProjectFlow
            ref={flowRef}
            defaultTargetId={defaultTargetId}
            addLocationFor={addLocationFor ?? null}
            onAddLocation={onAddLocation}
            addFoldersFor={addFoldersFor ?? null}
            folderTargetId={folderTargetId}
            locateFolder={locateFolder ?? null}
            onClose={() => onOpenChange(false)}
            onCreated={onCreated}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

interface FlowProps {
  defaultTargetId?: string | null;
  addLocationFor: Project | null;
  onAddLocation?: NewProjectDialogProps["onAddLocation"];
  addFoldersFor: Project | null;
  folderTargetId?: string;
  locateFolder: NewProjectDialogProps["locateFolder"] | null;
  onClose: () => void;
  onCreated?: (project: Project) => void;
}

const NewProjectFlow = React.forwardRef<{ back: () => void }, FlowProps>(function NewProjectFlow(
  { defaultTargetId, addLocationFor, onAddLocation, addFoldersFor, folderTargetId, locateFolder, onClose, onCreated },
  ref,
) {
  const nav = useNavigation();
  const targetsQuery = useTargets();
  const machinesConfig = useMachinesConfig({ retry: false });
  const cloudEnabled = machinesConfig.data?.enabled ?? true;
  const createProject = useCreateProject();
  const updateProject = useUpdateProject();
  const folderActions = useProjectFolderActions();

  // Machines = my devices and devboxes (the server hides teammates' personal devices); cloud
  // machines' own targets are not places to keep a project.
  const machines = React.useMemo(
    () => (targetsQuery.data ?? []).filter((t) => !isMachineTarget(t)),
    [targetsQuery.data],
  );
  const targetById = React.useCallback((id?: string) => machines.find((t) => t.id === id), [machines]);
  const defaultMachine =
    machines.find((t) => t.id === defaultTargetId && t.status === "online") ??
    machines.find((t) => t.isDefault && t.status === "online") ??
    machines.find((t) => t.status === "online");

  const [stack, setStack] = React.useState<NewProjectStep[]>(() =>
    initialStack(addLocationFor, addFoldersFor, folderTargetId, locateFolder),
  );
  const [direction, setDirection] = React.useState<"forward" | "back">("forward");
  const [draft, setDraft] = React.useState<Draft>(EMPTY_DRAFT);
  const [error, setError] = React.useState<string | null>(null);
  const [pending, setPending] = React.useState(false);
  const step = stack[stack.length - 1]!;

  const go = (next: NewProjectStep) => {
    setError(null);
    setDirection("forward");
    setStack((s) => pushStep(s, next));
  };
  const back = React.useCallback(() => {
    setError(null);
    setDirection("back");
    setStack((s) => {
      const next = popStep(s);
      if (!next) {
        onClose();
        return s;
      }
      return next;
    });
  }, [onClose]);
  React.useImperativeHandle(ref, () => ({ back }), [back]);

  const patch = (p: Partial<Draft>) => setDraft((d) => ({ ...d, ...p }));
  const withName = (d: Draft, name: string): Draft => (d.nameTouched ? d : { ...d, name });

  /* ---------------- submit ---------------- */

  const finish = (project: Project) => {
    toast.success(`Created ${project.name}`);
    onClose();
    onCreated?.(project);
  };

  const fail = (err: unknown) => {
    setPending(false);
    setError(err instanceof Error ? err.message : "Something went wrong");
  };

  const create = async (d: Draft = draft) => {
    const name = d.name.trim();
    if (!name || pending) return;
    setPending(true);
    setError(null);
    try {
      const onCloud = d.targetId === CLOUD_PROJECT_TARGET;
      let created: Project;
      if (d.source === "folder") {
        const folders = (d.folders ?? []).map((f) => f.trim()).filter(Boolean);
        created = await createProject.mutateAsync({
          name,
          cwd: d.path!.trim(),
          targetId: d.targetId!,
          defaultBranch: d.branch?.trim() || undefined,
          ...(folders.length > 1 ? { folders } : {}),
        });
      } else if (d.source === "empty") {
        created = await createProject.mutateAsync({
          name,
          cwd: (d.path ?? emptyProjectDir(name)).trim(),
          targetId: d.targetId!,
          empty: true,
        });
      } else {
        const repoUrl = d.source === "github" ? d.repo!.cloneUrl : d.gitUrl!;
        const branch = d.branch?.trim();
        const knownBranch = d.source === "github" ? d.repo?.defaultBranch : undefined;
        created = await createProject.mutateAsync({
          name,
          cwd: onCloud ? "" : (d.path ?? "").trim(),
          targetId: onCloud ? CLOUD_PROJECT_TARGET : d.targetId!,
          repoUrl,
          clone: true,
          // A branch that doesn't exist on the remote yet is set after the clone.
          defaultBranch: branch && (!knownBranch || branch === knownBranch) ? branch : undefined,
        });
        if (branch && knownBranch && branch !== knownBranch && created.defaultBranch !== branch) {
          created = await updateProject.mutateAsync({ id: created.id, patch: { defaultBranch: branch } }).catch(() => created);
        }
      }
      setPending(false);
      finish(created);
    } catch (err) {
      fail(err);
    }
  };

  /** "+ Add folder" on the project page: more folders for an existing project (TON-194). */
  const addFolders = async (targetId: string, paths: string[]) => {
    if (!addFoldersFor || pending || paths.length === 0) return;
    setPending(true);
    setError(null);
    try {
      await folderActions.add.mutateAsync({ projectId: addFoldersFor.id, targetId, folders: paths.map((path) => ({ path })) });
      setPending(false);
      toast.success(
        paths.length === 1
          ? `Added ${basenameOfPath(paths[0]!)} to ${addFoldersFor.name}`
          : `Added ${paths.length} folders to ${addFoldersFor.name}`,
      );
      onClose();
    } catch (err) {
      fail(err);
    }
  };

  /** Locate one folder on a machine where the project doesn't know it yet. */
  const locate = async (targetId: string, path: string) => {
    if (!locateFolder || pending) return;
    setPending(true);
    setError(null);
    try {
      await folderActions.locate.mutateAsync({ projectId: locateFolder.project.id, folderId: locateFolder.folderId, targetId, path });
      setPending(false);
      toast.success(`${locateFolder.folderName} is on ${targetById(targetId)?.name ?? "that machine"}`);
      onClose();
    } catch (err) {
      fail(err);
    }
  };

  const addLocation = async (targetId: string, path?: string) => {
    if (!addLocationFor || !onAddLocation || pending) return;
    setPending(true);
    setError(null);
    try {
      await onAddLocation({
        projectId: addLocationFor.id,
        targetId,
        path: path?.trim() || undefined,
        clone: Boolean(addLocationFor.repoUrl?.trim()),
      });
      setPending(false);
      toast.success(`${addLocationFor.name} is on ${targetById(targetId)?.name ?? "that machine"}`);
      onClose();
    } catch (err) {
      fail(err);
    }
  };

  /* ---------------- step transitions ---------------- */

  const pickSource = (source: NewProjectSource) => {
    setDraft({ ...EMPTY_DRAFT, source });
    if (source === "github") go({ kind: "github" });
    else if (source === "git-url") go({ kind: "git-url" });
    else if (source === "folder") go({ kind: "machine", purpose: "folder" });
    else go({ kind: "machine", purpose: "empty" });
  };

  const pickMachine = (target: ExecutionTarget | "cloud", purpose: MachinePurpose) => {
    const targetId = target === "cloud" ? CLOUD_PROJECT_TARGET : target.id;
    const t = target === "cloud" ? undefined : target;
    switch (purpose) {
      case "folder":
        patch({ targetId });
        go({ kind: "folder", targetId });
        return;
      case "git-url": {
        const name = repoNameFromUrl(draft.gitUrl ?? "");
        const owner = repoOwnerFromUrl(draft.gitUrl ?? "");
        setDraft((d) => ({ ...withName(d, name), targetId, path: t ? defaultCloneDir(t, { owner, name }) : undefined }));
        go({ kind: "create" });
        return;
      }
      case "empty":
        setDraft((d) => ({ ...d, targetId, path: undefined }));
        go({ kind: "create" });
        return;
      case "location": {
        setDraft((d) => ({
          ...d,
          targetId,
          path: t && d.repo ? defaultCloneDir(t, d.repo) : t && d.gitUrl ? defaultCloneDir(t, { owner: repoOwnerFromUrl(d.gitUrl), name: repoNameFromUrl(d.gitUrl) }) : d.path,
        }));
        setDirection("back");
        setStack((s) => popToCreate(s));
        return;
      }
      case "add-location":
        if (target === "cloud" || !addLocationFor) return;
        if (addLocationFor.repoUrl?.trim()) {
          const name = repoNameFromUrl(addLocationFor.repoUrl) || addLocationFor.name;
          const owner = repoOwnerFromUrl(addLocationFor.repoUrl);
          patch({ targetId, path: defaultCloneDir(target, { owner, name }) });
          go({ kind: "clone-to", targetId });
        } else {
          patch({ targetId });
          go({ kind: "folder", targetId, addLocation: true });
        }
        return;
    }
  };

  const pickRepo = (repo: NonNullable<Draft["repo"]>) => {
    setDraft((d) => ({
      ...withName(d, repo.name),
      repo,
      targetId: cloudEnabled || !defaultMachine ? CLOUD_PROJECT_TARGET : defaultMachine.id,
      path: !cloudEnabled && defaultMachine ? defaultCloneDir(defaultMachine, repo) : undefined,
      branch: repo.defaultBranch,
    }));
    go({ kind: "create" });
  };

  /** The folder browser's pick: one folder, or several in order (the first is the primary). */
  const pickFolders = (targetId: string, paths: string[]) => {
    const first = paths[0];
    if (!first) return;
    if (locateFolder) {
      void locate(targetId, first);
      return;
    }
    if (addFoldersFor) {
      void addFolders(targetId, paths);
      return;
    }
    if (addLocationFor) {
      void addLocation(targetId, first);
      return;
    }
    setDraft((d) => ({
      ...withName(d, projectNameForPicks(paths)),
      targetId,
      path: first,
      folders: paths.length > 1 ? paths : undefined,
      branch: undefined,
    }));
    go({ kind: "create" });
  };

  // Adding folders: how many the project has room for, and what it already has on that machine.
  const existingFolders = addFoldersFor?.folders ?? [];
  const folderRoom = addFoldersFor ? Math.max(0, MAX_PROJECT_FOLDERS - Math.max(1, existingFolders.length)) : MAX_PROJECT_FOLDERS;

  /* ---------------- render ---------------- */

  const stepClass = direction === "forward" ? "ton-step-forward" : "ton-step-back";
  const machineFor = (id?: string) => (id === CLOUD_PROJECT_TARGET ? undefined : targetById(id));

  let body: React.ReactNode;
  switch (step.kind) {
    case "source":
      body = (
        <SourceStep
          machines={machines}
          onPick={pickSource}
          onClose={onClose}
          onManageGitHub={() => {
            onClose();
            nav.push("/settings/integrations/github");
          }}
        />
      );
      break;
    case "github":
      body = <GitHubStep onPick={pickRepo} onBack={back} />;
      break;
    case "git-url":
      body = (
        <GitUrlStep
          value={draft.gitUrl ?? ""}
          onChange={(gitUrl) => patch({ gitUrl })}
          onNext={() => go({ kind: "machine", purpose: "git-url" })}
          onBack={back}
        />
      );
      break;
    case "machine":
      body = (
        <MachineStep
          machines={machines}
          loading={targetsQuery.isPending}
          purpose={step.purpose}
          cloud={(step.purpose === "location" || step.purpose === "git-url") && cloudEnabled}
          selectedId={draft.targetId}
          title={
            step.purpose === "add-location" && addLocationFor
              ? `Add ${addLocationFor.name} to a machine`
              : step.purpose === "folder"
                ? "Which machine has the folders?"
                : step.purpose === "location"
                  ? "Where does it run?"
                  : step.purpose === "git-url"
                    ? "Clone onto which machine?"
                    : "Create it on which machine?"
          }
          exclude={
            step.purpose === "add-location" && addLocationFor
              ? new Set((addLocationFor.locations ?? []).map((l) => l.targetId).concat(addLocationFor.targetId ? [addLocationFor.targetId] : []))
              : undefined
          }
          onPick={(t) => pickMachine(t, step.purpose)}
          onBack={back}
          onAddDevice={() => {
            onClose();
            nav.push("/devices");
          }}
        />
      );
      break;
    case "folder": {
      const target = targetById(step.targetId);
      body = target ? (
        <FolderStep
          target={target}
          multi={!addLocationFor && !locateFolder}
          max={folderRoom}
          taken={addFoldersFor ? existingFolders.flatMap((f) => f.paths.filter((p) => p.targetId === target.id).map((p) => p.path)) : []}
          mode={locateFolder ? "locate" : addFoldersFor ? "add" : addLocationFor ? "location" : "create"}
          subject={locateFolder?.folderName ?? addFoldersFor?.name}
          initialPicks={!addFoldersFor && !locateFolder && !addLocationFor ? draft.folders : undefined}
          pending={pending}
          onPick={(paths) => pickFolders(target.id, paths)}
          onBack={back}
        />
      ) : null;
      break;
    }
    case "clone-to": {
      const target = targetById(step.targetId);
      body = (
        <CloneToStep
          projectName={addLocationFor?.name ?? draft.name}
          target={target}
          path={draft.path ?? ""}
          pending={pending}
          onPathChange={(path) => patch({ path })}
          onSubmit={() => void addLocation(step.targetId, draft.path)}
          onBack={back}
        />
      );
      break;
    }
    case "branch":
      body = (
        <BranchStep
          draft={draft}
          target={machineFor(draft.targetId)}
          onPick={(branch) => {
            patch({ branch });
            setDirection("back");
            setStack((s) => popToCreate(s));
          }}
          onBack={back}
        />
      );
      break;
    case "create":
      body = (
        <CreateStep
          draft={draft}
          target={machineFor(draft.targetId)}
          pending={pending}
          onNameChange={(name) => patch({ name, nameTouched: true })}
          onChangeLocation={() =>
            draft.source === "folder"
              ? setStack((s) => {
                  setDirection("back");
                  const idx = s.findIndex((x) => x.kind === "folder");
                  return idx >= 0 ? s.slice(0, idx + 1) : s;
                })
              : go({ kind: "machine", purpose: draft.source === "github" ? "location" : draft.source === "git-url" ? "location" : "empty" })
          }
          onChangeBranch={() => go({ kind: "branch" })}
          onSubmit={() => void create()}
          onBack={back}
        />
      );
      break;
  }

  return (
    <div className="flex min-h-0 min-w-0 flex-col max-sm:flex-1">
      <AutoHeight className="max-sm:flex-1" innerClassName="min-w-0">
        <div key={stepKey(step)} className={cn("flex min-w-0 flex-col", stepClass)}>
          {body}
        </div>
      </AutoHeight>
      {error && (
        <div role="status" className="border-t-[0.5px] border-border-1 px-4 py-2 text-caption text-muted-foreground-1">
          {error}
        </div>
      )}
    </div>
  );
});

/* -------------------------------------------------------------------------- */
/* Shared pieces                                                               */
/* -------------------------------------------------------------------------- */

export const ROW =
  "flex min-h-10 w-full min-w-0 cursor-pointer items-center gap-3 rounded-lg px-3 text-left text-label outline-none select-none max-sm:min-h-11";

export function useCursor(count: number, resetKey: unknown) {
  const [active, setActive] = React.useState(0);
  React.useEffect(() => setActive(0), [resetKey]);
  React.useEffect(() => {
    if (active > count - 1) setActive(Math.max(0, count - 1));
  }, [active, count]);
  const move = (delta: number) => {
    if (count > 0) setActive((a) => (a + delta + count) % count);
  };
  return { active, setActive, move };
}

export function useScrollActive(listRef: React.RefObject<HTMLElement | null>, active: number) {
  React.useEffect(() => {
    listRef.current?.querySelector<HTMLElement>(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }, [listRef, active]);
}

export function PaletteInput({
  icon,
  className,
  ...props
}: React.ComponentProps<"input"> & { icon?: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex h-12 shrink-0 items-center gap-2.5 border-b-[0.5px] border-border-1 px-4 max-sm:pt-[env(safe-area-inset-top)]">
      {icon}
      <input
        autoFocus
        autoComplete="off"
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
        {...props}
        className={cn(
          "h-full min-w-0 flex-1 bg-transparent text-body text-foreground outline-none placeholder:text-muted-foreground-2 max-sm:text-[16px]",
          className,
        )}
      />
    </div>
  );
}

export function SectionLabel({ children }: { children: React.ReactNode }): React.JSX.Element {
  return <div className="px-3 pt-2.5 pb-1 text-caption text-muted-foreground-2">{children}</div>;
}

export function Hint({ keys, label }: { keys: string; label: string }): React.JSX.Element {
  return (
    <span className="inline-flex items-center gap-1.5">
      <Kbd>{keys}</Kbd>
      <span>{label}</span>
    </span>
  );
}

export function PaletteFooter({
  hints,
  action,
  bare,
}: {
  hints: readonly { keys: string; label: string }[];
  action?: React.ReactNode;
  /** Only the hints and action, for a footer that holds more (Add a device's scope). */
  bare?: boolean;
}): React.JSX.Element {
  if (bare) {
    return (
      <span className="flex items-center gap-4 max-sm:w-full">
        <span className="flex items-center gap-4 max-sm:hidden">
          {hints.map((h) => (
            <Hint key={h.label} {...h} />
          ))}
        </span>
        {action}
      </span>
    );
  }
  return (
    <div className="flex h-11 shrink-0 items-center justify-end gap-4 border-t-[0.5px] border-border-1 px-4 text-caption text-muted-foreground-2 max-sm:h-auto max-sm:py-3 max-sm:pb-[max(0.75rem,env(safe-area-inset-bottom))]">
      <span className="flex items-center gap-4 max-sm:hidden">
        {hints.map((h) => (
          <Hint key={h.label} {...h} />
        ))}
      </span>
      {action}
    </div>
  );
}

function PrimaryButton({
  children,
  disabled,
  pending,
  onClick,
  shortcut = "⌘↵",
}: {
  children: React.ReactNode;
  disabled?: boolean;
  pending?: boolean;
  onClick: () => void;
  shortcut?: string;
}): React.JSX.Element {
  return (
    <button
      type="button"
      disabled={disabled || pending}
      onClick={onClick}
      // Flat (owner follow-up 2): no filled black button; the action reads like the key hints,
      // in foreground text, with a hairline that shows on hover and keyboard focus.
      className="inline-flex h-7 max-w-[60%] cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-transparent px-2 text-caption font-medium text-foreground transition-colors outline-none hover:border-border-2 hover:bg-row-hover focus-visible:border-border-2 disabled:cursor-not-allowed disabled:opacity-40 max-sm:h-10 max-sm:max-w-none max-sm:flex-1 max-sm:justify-center max-sm:border-border-2"
    >
      {pending && <SpinningLoader size={11} />}
      <span className="truncate">{children}</span>
      <Kbd className="max-sm:hidden">{shortcut}</Kbd>
    </button>
  );
}

export function listKeys(
  e: React.KeyboardEvent,
  cursor: { move: (d: number) => void },
  handlers: { enter?: () => void; modEnter?: () => void },
): void {
  if (e.key === "ArrowDown") {
    e.preventDefault();
    cursor.move(1);
  } else if (e.key === "ArrowUp") {
    e.preventDefault();
    cursor.move(-1);
  } else if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && handlers.modEnter) {
    e.preventDefault();
    handlers.modEnter();
  } else if (e.key === "Enter" && !e.nativeEvent.isComposing && handlers.enter) {
    e.preventDefault();
    handlers.enter();
  }
}

function StatusDot({ online }: { online: boolean }): React.JSX.Element {
  return <span className={cn("size-1.5 shrink-0 rounded-full", online ? "bg-success" : "bg-muted-foreground-3")} />;
}

function SkeletonRows({ count = 4, trailing = true }: { count?: number; trailing?: boolean }): React.JSX.Element {
  return (
    <div aria-hidden="true" className="flex flex-col">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className={cn(ROW, "cursor-default")}>
          <Skeleton className="size-4 rounded-sm" />
          <Skeleton className="h-3.5" style={{ width: `${[38, 26, 44, 30, 34][i % 5]}%` }} />
          {trailing && <Skeleton className="ml-auto h-3 w-20" />}
        </div>
      ))}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Source                                                                      */
/* -------------------------------------------------------------------------- */

const SOURCE_ICONS: Record<NewProjectSource, React.ReactNode> = {
  github: <GitHubLogo size={15} />,
  folder: <Monitor className="size-4" />,
  "git-url": <Link2 className="size-4" />,
  empty: <Inbox className="size-4" />,
};

function SourceStep({
  machines,
  onPick,
  onClose,
  onManageGitHub,
}: {
  machines: readonly ExecutionTarget[];
  onPick: (source: NewProjectSource) => void;
  onClose: () => void;
  onManageGitHub: () => void;
}): React.JSX.Element {
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false });
  const gh = gitHubPickerState(integration.data, integration.isLoading);
  const reposQuery = useGitHubIntegrationRepos("", undefined, { enabled: gh.kind === "ready" });
  const login = integration.data?.account?.login ?? integration.data?.installations[0]?.account;
  const [query, setQuery] = React.useState("");
  const rows = filterByLabel(
    sourceRows({
      github:
        gh.kind === "ready"
          ? { kind: "ready", login, repoCount: reposQuery.data?.length }
          : gh.kind === "install"
            ? { kind: "install", login: gh.login }
            : gh.kind === "connect"
              ? { kind: "connect" }
              : gh.kind === "unavailable"
                ? { kind: "unavailable" }
                : { kind: "loading" },
      machines,
    }),
    query,
  );
  const cursor = useCursor(rows.length, query);
  const pick = (id: NewProjectSource) => {
    if (id === "github" && (gh.kind === "connect" || gh.kind === "install" || gh.kind === "unavailable")) {
      onManageGitHub();
      return;
    }
    onPick(id);
  };

  return (
    <>
      <PaletteInput
        icon={<Search className="size-4 shrink-0 text-muted-foreground-2" />}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => listKeys(e, cursor, { enter: () => rows[cursor.active] && pick(rows[cursor.active]!.id) })}
        placeholder="Search sources"
        aria-label="Search sources"
      />
      <div role="listbox" aria-label="Where does this project live?" className="flex flex-col p-1.5">
        <SectionLabel>Where does this project live?</SectionLabel>
        {rows.map((row, i) => (
          <div
            key={row.id}
            role="option"
            aria-selected={cursor.active === i}
            data-index={i}
            onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
            onClick={() => pick(row.id)}
            className={cn(ROW, cursor.active === i && "bg-popover-hover")}
          >
            <span className="grid size-4 shrink-0 place-items-center text-muted-foreground-1">{SOURCE_ICONS[row.id]}</span>
            <span className="min-w-0 flex-1 truncate text-foreground">{row.label}</span>
            {row.id === "github" && gh.kind === "loading" ? (
              <Skeleton className="h-3 w-24" />
            ) : (
              <span className="shrink-0 truncate text-caption text-muted-foreground-2 tabular-nums">{row.hint}</span>
            )}
          </div>
        ))}
        {rows.length === 0 && <div className="px-3 py-4 text-caption text-muted-foreground-2">No source matches.</div>}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Open" },
          { keys: "Esc", label: "Close" },
        ]}
        action={
          <button type="button" onClick={onClose} className="hidden h-10 flex-1 rounded-md border border-border-2 text-caption max-sm:inline-flex max-sm:items-center max-sm:justify-center">
            Close
          </button>
        }
      />
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* GitHub                                                                      */
/* -------------------------------------------------------------------------- */

function toRepo(r: GitHubIntegrationRepo): NonNullable<Draft["repo"]> & { updatedAt?: string; private?: boolean } {
  return {
    owner: r.owner,
    name: r.name,
    fullName: r.fullName,
    cloneUrl: r.cloneUrl || `https://github.com/${r.fullName}.git`,
    defaultBranch: r.defaultBranch,
    updatedAt: r.updatedAt,
    private: r.private ?? r.isPrivate,
  };
}

function GitHubStep({
  onPick,
  onBack,
}: {
  onPick: (repo: NonNullable<Draft["repo"]>) => void;
  onBack: () => void;
}): React.JSX.Element {
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false });
  const login = integration.data?.account?.login;
  const reposQuery = useGitHubIntegrationRepos("", undefined);
  const [query, setQuery] = React.useState("");
  const listRef = React.useRef<HTMLDivElement>(null);
  const repos = React.useMemo(() => {
    const all = (reposQuery.data ?? []).map(toRepo);
    // Yours first, then by last push.
    return all.sort((a, b) => {
      if (login) {
        const am = a.owner.toLowerCase() === login.toLowerCase();
        const bm = b.owner.toLowerCase() === login.toLowerCase();
        if (am !== bm) return am ? -1 : 1;
      }
      return (Date.parse(b.updatedAt ?? "") || 0) - (Date.parse(a.updatedAt ?? "") || 0);
    });
  }, [reposQuery.data, login]);
  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    const list = q ? repos.filter((r) => r.fullName.toLowerCase().includes(q)) : repos;
    const typed = parseRepoInput(query);
    const typedRow =
      typed && !repos.some((r) => r.fullName.toLowerCase() === typed.fullName.toLowerCase())
        ? [{ owner: typed.owner, name: typed.name, fullName: typed.fullName, cloneUrl: typed.cloneUrl, typed: true as const }]
        : [];
    return [...typedRow, ...list.slice(0, 200)];
  }, [repos, query]);
  const cursor = useCursor(filtered.length, query);
  useScrollActive(listRef, cursor.active);

  return (
    <>
      <PaletteInput
        icon={<GitHubLogo size={15} className="shrink-0 text-muted-foreground-1" />}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => listKeys(e, cursor, { enter: () => filtered[cursor.active] && onPick(filtered[cursor.active]!) })}
        placeholder="Search repositories, or paste owner/repo"
        aria-label="Search repositories"
      />
      <div ref={listRef} role="listbox" aria-label="Repositories" className="no-scrollbar flex max-h-[min(360px,50dvh)] flex-col overflow-y-auto p-1.5 max-sm:max-h-none max-sm:flex-1">
        {reposQuery.isPending ? (
          <SkeletonRows count={6} />
        ) : reposQuery.isError ? (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">GitHub didn’t answer. {reposQuery.error.message}</div>
        ) : filtered.length === 0 ? (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">No repository matches.</div>
        ) : (
          filtered.map((repo, i) => (
            <div
              key={repo.fullName}
              role="option"
              aria-selected={cursor.active === i}
              data-index={i}
              onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
              onClick={() => onPick(repo)}
              className={cn(ROW, cursor.active === i && "bg-popover-hover")}
            >
              <GitHubLogo size={14} className="shrink-0 text-muted-foreground-2" />
              <span className="min-w-0 flex-1 truncate text-foreground">
                {"typed" in repo && <span className="text-muted-foreground-2">Use </span>}
                <span className="text-muted-foreground-1">{repo.owner}/</span>
                {repo.name}
              </span>
              {"updatedAt" in repo && repo.updatedAt && (
                <span className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">
                  pushed {formatRelativeTimeAgo(repo.updatedAt)}
                </span>
              )}
            </div>
          ))
        )}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Choose" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}

function MobileBack({ onBack }: { onBack: () => void }): React.JSX.Element {
  return (
    <button type="button" onClick={onBack} className="hidden h-10 flex-1 rounded-md border border-border-2 text-caption max-sm:inline-flex max-sm:items-center max-sm:justify-center">
      Back
    </button>
  );
}

/* -------------------------------------------------------------------------- */
/* Git URL                                                                     */
/* -------------------------------------------------------------------------- */

function GitUrlStep({
  value,
  onChange,
  onNext,
  onBack,
}: {
  value: string;
  onChange: (v: string) => void;
  onNext: () => void;
  onBack: () => void;
}): React.JSX.Element {
  const valid = validateGitUrl(value);
  const detected = valid ? detectGitHostFromUrl(valid) : null;
  const hostBadge =
    detected?.kind === "github" ? "GitHub" : detected?.kind === "gitlab" ? "GitLab" : detected ? "Git" : null;
  const [tried, setTried] = React.useState(false);
  const next = () => {
    setTried(true);
    if (valid) onNext();
  };
  return (
    <>
      <PaletteInput
        icon={<Link2 className="size-4 shrink-0 text-muted-foreground-2" />}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            next();
          }
        }}
        placeholder="https://gitlab.com/group/repo.git or git@host:owner/repo.git"
        aria-label="Git URL"
        className="font-mono text-label"
      />
      <div className="flex min-h-12 items-center gap-3 px-4 py-2 text-caption text-muted-foreground-2">
        {valid ? (
          <>
            <FolderGit2 className="size-4 shrink-0 text-muted-foreground-1" />
            <span className="min-w-0 flex-1 truncate text-foreground">{shortRemote(valid)}</span>
            {hostBadge && (
              <span className="shrink-0 rounded-full border-[0.5px] border-border-2 px-2 py-0.5 text-micro text-foreground">
                {hostBadge}
              </span>
            )}
            <span className="shrink-0">Next: pick destination</span>
          </>
        ) : (
          <span>{tried && value.trim() ? "That doesn’t look like a git URL." : "Paste a GitHub, GitLab, or self-hosted Git URL."}</span>
        )}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Next" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Machine chooser                                                             */
/* -------------------------------------------------------------------------- */

function MachineStep({
  machines,
  loading,
  purpose,
  cloud,
  selectedId,
  title,
  exclude,
  onPick,
  onBack,
  onAddDevice,
}: {
  machines: readonly ExecutionTarget[];
  loading: boolean;
  purpose: MachinePurpose;
  cloud: boolean;
  selectedId?: string;
  title: string;
  exclude?: ReadonlySet<string>;
  onPick: (target: ExecutionTarget | "cloud") => void;
  onBack: () => void;
  onAddDevice: () => void;
}): React.JSX.Element {
  const [query, setQuery] = React.useState("");
  const list = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return machines
      .filter((m) => !exclude?.has(m.id))
      .filter((m) => !q || m.name.toLowerCase().includes(q) || getDevboxSubtitle(m).toLowerCase().includes(q))
      // Online first; stable by name.
      .sort((a, b) => Number(b.status === "online") - Number(a.status === "online") || a.name.localeCompare(b.name));
  }, [machines, query, exclude]);
  const items: (ExecutionTarget | "cloud")[] = [...(cloud ? (["cloud"] as const) : []), ...list];
  const selectable = (it: ExecutionTarget | "cloud") => it === "cloud" || it.status === "online";
  const firstSelectable = Math.max(0, items.findIndex((it) => (it === "cloud" ? selectedId === CLOUD_PROJECT_TARGET : it.id === selectedId) && selectable(it)));
  const cursor = useCursor(items.length, query);
  React.useEffect(() => {
    cursor.setActive(firstSelectable);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const pick = (it: ExecutionTarget | "cloud" | undefined) => {
    if (it && selectable(it)) onPick(it);
  };

  return (
    <>
      <PaletteInput
        icon={<Search className="size-4 shrink-0 text-muted-foreground-2" />}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => listKeys(e, cursor, { enter: () => pick(items[cursor.active]) })}
        placeholder="Search machines"
        aria-label="Search machines"
      />
      <div role="listbox" aria-label={title} className="no-scrollbar flex max-h-[min(360px,50dvh)] flex-col overflow-y-auto p-1.5 max-sm:max-h-none max-sm:flex-1">
        <SectionLabel>{title}</SectionLabel>
        {loading ? (
          <SkeletonRows count={2} />
        ) : (
          items.map((it, i) => {
            const isCloud = it === "cloud";
            const online = isCloud || it.status === "online";
            const selected = isCloud ? selectedId === CLOUD_PROJECT_TARGET : it.id === selectedId;
            return (
              <div
                key={isCloud ? "cloud" : it.id}
                role="option"
                aria-selected={cursor.active === i}
                aria-disabled={!online || undefined}
                data-index={i}
                onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
                onClick={() => pick(it)}
                className={cn(ROW, cursor.active === i && online && "bg-popover-hover", !online && "cursor-default opacity-50")}
              >
                {isCloud ? (
                  <Cloud className="size-4 shrink-0 text-muted-foreground-1" />
                ) : (
                  <DevboxKindIcon kind={getDevboxKind(it)} className="size-4 shrink-0 text-muted-foreground-1" />
                )}
                <span className="min-w-0 flex-1 truncate">
                  <span className="text-foreground">{isCloud ? "Cloud" : it.name}</span>
                  <span className="ml-2 text-caption text-muted-foreground-3">
                    {isCloud ? "A sandbox per thread" : getDevboxSubtitle(it)}
                  </span>
                </span>
                {!isCloud && (
                  <span className="flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2">
                    <StatusDot online={online} />
                    {online ? "Online" : "Offline"}
                  </span>
                )}
                <Check className={cn("size-3.5 shrink-0 text-foreground", selected ? "opacity-100" : "opacity-0")} />
              </div>
            );
          })
        )}
        {!loading && items.length === 0 && (
          <div className="flex items-center gap-3 px-3 py-3 text-caption text-muted-foreground-2">
            <span className="flex-1">{machines.length === 0 ? "No machine yet." : "No machine matches."}</span>
          </div>
        )}
        {!loading && purpose !== "location" && (
          <button type="button" onClick={onAddDevice} className={cn(ROW, "text-muted-foreground-1 hover:bg-popover-hover hover:text-foreground")}>
            <Plus className="size-4 shrink-0" />
            <span>Add a device</span>
          </button>
        )}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Choose" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Folder browser                                                              */
/* -------------------------------------------------------------------------- */

type FolderStepMode = "create" | "add" | "location" | "locate";

function FolderStep({
  target,
  multi,
  max,
  taken,
  mode,
  subject,
  initialPicks,
  pending,
  onPick,
  onBack,
}: {
  target: ExecutionTarget;
  /** Checkboxes: several folders for one project (TON-194). Not when adding a machine or locating. */
  multi: boolean;
  /** How many folders may be ticked (10, or the room an existing project has left). */
  max: number;
  /** Folders the project already has on this machine (can't be ticked again). */
  taken: readonly string[];
  mode: FolderStepMode;
  /** The project (add) or folder (locate) name, for the action label. */
  subject?: string;
  /** Folders picked earlier (back from the Create sheet keeps them). */
  initialPicks?: readonly string[];
  pending: boolean;
  onPick: (paths: string[]) => void;
  onBack: () => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const [input, setInput] = React.useState("~/");
  const [picks, setPicks] = React.useState<string[]>(() => [...(initialPicks ?? [])]);
  const [limitHint, setLimitHint] = React.useState(false);
  const [home, setHome] = React.useState<string | undefined>();
  const listRef = React.useRef<HTMLDivElement>(null);
  const { dir, filter } = splitBrowseInput(input);
  const query = useDebouncedValue(dir, 120);
  const dirsQuery = useTargetDirs(target.id, query, 100, {
    staleTime: 15_000,
    retry: false,
    placeholderData: (prev) => prev,
  });
  React.useEffect(() => {
    if (query === "~/" && dirsQuery.data && !home) setHome(homeFromEntries(dirsQuery.data));
  }, [query, dirsQuery.data, home]);
  React.useEffect(() => {
    if (!limitHint) return;
    const t = window.setTimeout(() => setLimitHint(false), 2400);
    return () => window.clearTimeout(t);
  }, [limitHint]);

  const entries = React.useMemo(() => {
    const listed = (dirsQuery.data ?? []).filter((e) => !e.name.startsWith("."));
    return filterFolders(listed, filter);
  }, [dirsQuery.data, filter]);
  const up = parentDir(dir, home);
  // Row 0 is ".." when there is a parent.
  const rows: (DirEntry | "up")[] = [...(up ? (["up"] as const) : []), ...entries];
  const cursor = useCursor(rows.length, `${dir}\u0000${filter}`);
  useScrollActive(listRef, cursor.active);

  const offline = target.status !== "online" || (dirsQuery.error as { status?: number } | null)?.status === 503;
  const loading = dirsQuery.isPending || (dirsQuery.isFetching && query !== dir);
  const takenKeys = React.useMemo(() => new Set(taken.map((t) => folderKey(t, home))), [taken, home]);
  const isTaken = (path: string) => takenKeys.has(folderKey(path, home)) || takenKeys.has(folderKey(compactHome(path, home), home));
  const nested = React.useMemo(() => nestedPicks(picks, home), [picks, home]);
  const atLimit = picks.length >= max;
  // The native dialog lists this computer's folders: offer it only for this computer's target.
  const thisComputer = useIsThisComputer(target);
  const canNative = multi && Boolean(platform.pickDirectories) && thisComputer;

  const open = (row: DirEntry | "up" | undefined) => {
    if (!row) return;
    if (row === "up") {
      if (up) setInput(up);
      return;
    }
    setInput(asDir(compactHome(row.path, home)));
  };
  const toggle = (row: DirEntry | "up" | undefined) => {
    if (!multi || !row || row === "up" || isTaken(row.path)) return;
    const path = compactHome(row.path, home);
    const r = togglePick(picks, path, max, home);
    if (r.kind === "limit") setLimitHint(true);
    else setLimitHint(false);
    setPicks(r.picks);
  };
  const browseNative = async () => {
    if (!platform.pickDirectories) return;
    const picked = await platform.pickDirectories({ defaultPath: home ? `${home}/${dir.replace(/^~\/?/, "")}` : undefined, title: "Add folders" });
    if (picked.length === 0) return;
    const fresh = picked.map((p) => compactHome(p, home)).filter((p) => !isTaken(p));
    const r = addPicks(picks, fresh, max, home);
    setPicks(r.picks);
    setLimitHint(r.skipped > 0);
  };
  const select = () => {
    if (pending) return;
    if (picks.length > 0) {
      onPick(picks);
      return;
    }
    const row = rows[cursor.active];
    if (row && row !== "up" && filter) {
      onPick([row.path]);
      return;
    }
    // Nothing ticked or highlighted below the folder: the folder being browsed.
    onPick([dir.replace(/\/+$/, "") || "/"]);
  };

  const browsed = basenameOfPath(dir) || dir;
  const selectLabel =
    mode === "locate"
      ? `Use ${browsed} for ${subject ?? "this folder"}`
      : mode === "add"
        ? picks.length > 1
          ? `Add ${picks.length} folders`
          : `Add ${basenameOfPath(picks[0] ?? dir) || browsed}`
        : picks.length > 1
          ? `Use ${picks.length} folders`
          : picks.length === 1
            ? `Select ${basenameOfPath(picks[0]!)}`
            : `Select ${browsed}`;

  return (
    <>
      <PaletteInput
        icon={<Folder className="size-4 shrink-0 text-muted-foreground-2" />}
        value={input}
        onChange={(e) => setInput(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === " " && !filter && rows[cursor.active] && rows[cursor.active] !== "up" && multi) {
            e.preventDefault();
            toggle(rows[cursor.active]);
            return;
          }
          if (e.key === "Backspace" && !filter && up && input.endsWith("/") && input.length > 2) {
            e.preventDefault();
            setInput(up);
            return;
          }
          listKeys(e, cursor, { enter: () => open(rows[cursor.active]), modEnter: select });
        }}
        aria-label={`Folder on ${target.name}`}
        className="font-mono text-label"
      />
      {multi && picks.length > 0 && (
        <FolderPickChips
          picks={picks}
          nested={nested}
          onRemove={(p) => {
            setPicks((c) => c.filter((x) => x !== p));
            setLimitHint(false);
          }}
          onMakePrimary={(p) => setPicks((c) => makePrimaryPick(c, p))}
          primaryLabel={mode === "add" ? undefined : "Primary"}
        />
      )}
      <div className="flex items-center gap-2 px-4 pt-2.5 pb-1 text-caption text-muted-foreground-2">
        <DevboxKindIcon kind={getDevboxKind(target)} className="size-3.5 shrink-0" />
        <span className="min-w-0 truncate">
          {target.name} · {compactPath(dir.replace(/\/+$/, "") || "/") || "~"}
        </span>
        {dirsQuery.isFetching && !loading && <SpinningLoader size={10} className="shrink-0" />}
        {multi && (
          <span data-slot="folder-pick-counter" className="ml-auto shrink-0 tabular-nums text-muted-foreground-3">
            {limitHint ? `Up to ${max} ${max === 1 ? "folder" : "folders"}` : pickCounter(picks.length, max)}
          </span>
        )}
      </div>
      <div ref={listRef} role="listbox" aria-label="Folders" aria-multiselectable={multi || undefined} className="no-scrollbar flex h-[min(340px,48dvh)] flex-col overflow-y-auto p-1.5 pt-0 max-sm:h-auto max-sm:flex-1">
        {offline ? (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">{target.name} is offline.</div>
        ) : loading && !dirsQuery.data ? (
          <SkeletonRows count={7} />
        ) : dirsQuery.isError ? (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">Couldn’t list folders here. You can still type a path.</div>
        ) : (
          <>
            {rows.map((row, i) => {
              const active = cursor.active === i;
              if (row === "up") {
                return (
                  <div
                    key=".."
                    role="option"
                    aria-selected={active}
                    data-index={i}
                    onMouseMove={() => !active && cursor.setActive(i)}
                    onClick={() => open(row)}
                    className={cn(ROW, active && "bg-popover-hover")}
                  >
                    <ArrowUpLeft className="size-4 shrink-0 text-muted-foreground-2" />
                    <span className="text-foreground">..</span>
                  </div>
                );
              }
              const shown = compactHome(row.path, home);
              const already = isTaken(row.path);
              const pickIdx = picks.findIndex((p) => folderKey(p, home) === folderKey(shown, home));
              const isChecked = pickIdx >= 0;
              const blocked = !isChecked && (already || atLimit);
              const remote = shortRemote(row.remoteUrl);
              return (
                <div
                  key={row.path}
                  role="option"
                  aria-selected={active}
                  aria-checked={multi ? isChecked : undefined}
                  data-index={i}
                  onMouseMove={() => !active && cursor.setActive(i)}
                  onClick={() => open(row)}
                  className={cn(ROW, active && "bg-popover-hover")}
                >
                  {row.isGitRepo ? (
                    <FolderGit2 className="size-4 shrink-0 text-muted-foreground-1" />
                  ) : (
                    <Folder className="size-4 shrink-0 text-muted-foreground-2" />
                  )}
                  <span className="min-w-0 flex-1 truncate text-foreground">{row.name}</span>
                  <span className="max-w-[45%] shrink-0 truncate text-caption text-muted-foreground-3">
                    {already
                      ? "In this project"
                      : remote || (row.isGitRepo ? (row.branch ? `git · ${row.branch}` : "git") : "No git remote")}
                  </span>
                  {multi && (
                    <button
                      type="button"
                      role="checkbox"
                      aria-checked={isChecked}
                      aria-disabled={blocked || undefined}
                      aria-label={`Select ${row.name}`}
                      title={already ? "Already in this project" : blocked ? `Up to ${max} folders` : undefined}
                      tabIndex={-1}
                      onClick={(e) => {
                        e.stopPropagation();
                        toggle(row);
                        if (blocked && !already) setLimitHint(true);
                      }}
                      className={cn(
                        "grid size-4 shrink-0 cursor-pointer place-items-center rounded-[4px] border transition-colors max-sm:size-5",
                        isChecked ? "border-tint bg-tint text-tint-text" : "border-border-2 bg-field-bg",
                        blocked && "cursor-not-allowed opacity-40",
                      )}
                    >
                      {isChecked && <Check className="size-3" strokeWidth={2.5} />}
                    </button>
                  )}
                  <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3 sm:hidden" />
                </div>
              );
            })}
            {entries.length === 0 && (
              <div className="px-3 py-3 text-caption text-muted-foreground-2">{filter ? "No folder matches." : "No folders here."}</div>
            )}
          </>
        )}
      </div>
      <PaletteFooter
        hints={multi ? [
          { keys: "Space", label: "Tick" },
          { keys: "↵", label: "Open" },
          { keys: "Esc", label: "Back" },
        ] : [
          { keys: "↵", label: "Open" },
          { keys: "Esc", label: "Back" },
        ]}
        action={
          <>
            <MobileBack onBack={onBack} />
            {canNative && (
              <button
                type="button"
                onClick={() => void browseNative()}
                className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption text-muted-foreground-1 transition-colors outline-none hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover max-sm:hidden"
              >
                <FolderOpen className="size-3.5" />
                Browse…
              </button>
            )}
            <PrimaryButton onClick={select} pending={pending} disabled={offline}>
              {selectLabel}
            </PrimaryButton>
          </>
        }
      />
    </>
  );
}

/**
 * Whether target is the computer this desktop app runs on: the built-in Local Machine of a local
 * server, or the paired device whose node is this app's own (signed in to a remote server).
 */
function useIsThisComputer(target: ExecutionTarget): boolean {
  const platform = usePlatform();
  const [nodeId, setNodeId] = React.useState<string | null | undefined>(undefined);
  const desktopAuth = platform.desktopAuth;
  React.useEffect(() => {
    if (!desktopAuth) return;
    let alive = true;
    desktopAuth
      .getConnection()
      .then((c) => alive && setNodeId(c?.mode === "remote" ? (c.nodeId ?? null) : null))
      .catch(() => alive && setNodeId(null));
    return () => {
      alive = false;
    };
  }, [desktopAuth]);
  if (!platform.isDesktop) return false;
  if (nodeId) return target.nodeId === nodeId;
  return target.id === "local-target";
}

/**
 * The picked folders as removable chips above the list (TON-194), in selection order. The first is
 * the primary (the thread working directory) and says so; any chip can become primary from its ⋯.
 * A folder inside another picked folder carries a quiet warning.
 */
function FolderPickChips({
  picks,
  nested,
  primaryLabel,
  onRemove,
  onMakePrimary,
}: {
  picks: readonly string[];
  nested: ReadonlyMap<string, string>;
  /** Shown on the first chip; undefined when adding to a project (its primary stays). */
  primaryLabel?: string;
  onRemove: (path: string) => void;
  onMakePrimary: (path: string) => void;
}): React.JSX.Element {
  return (
    <div data-slot="folder-pick-chips" className="flex flex-wrap gap-1.5 border-b-[0.5px] border-border-1 px-4 py-2.5">
      {picks.map((p, i) => {
        const overlap = nested.get(p);
        const primary = i === 0 && Boolean(primaryLabel);
        return (
          <span
            key={p}
            data-slot="folder-pick-chip"
            title={overlap ? `Overlaps ${overlap}` : p}
            className={cn(PROPERTY_CHIP_STATIC, "h-6 max-w-[220px] gap-1 pr-0.5 pl-1.5 font-normal")}
          >
            {overlap ? (
              <AlertTriangle className="size-3 shrink-0 text-warning-fg" aria-label={`Inside ${overlap}`} />
            ) : (
              <Folder className="size-3 shrink-0 text-muted-foreground-2" />
            )}
            <span className="min-w-0 truncate">{basenameOfPath(p) || p}</span>
            {primary && <span className="shrink-0 text-micro text-muted-foreground-2">{primaryLabel}</span>}
            {primaryLabel && picks.length > 1 && !primary ? (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <button
                      type="button"
                      aria-label={`More for ${basenameOfPath(p)}`}
                      className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-[3px] text-muted-foreground-2 outline-none hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary"
                    />
                  }
                >
                  <MoreHorizontal className="size-3" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-44">
                  <DropdownMenuItem onClick={() => onMakePrimary(p)}>Make primary</DropdownMenuItem>
                  <DropdownMenuItem variant="destructive" onClick={() => onRemove(p)}>
                    Remove
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : (
              <button
                type="button"
                aria-label={`Remove ${basenameOfPath(p)}`}
                onClick={() => onRemove(p)}
                className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-[3px] text-muted-foreground-2 outline-none hover:bg-secondary hover:text-foreground"
              >
                <X className="size-3" />
              </button>
            )}
          </span>
        );
      })}
    </div>
  );
}

/** "/Users/me/dev" → "~/dev" when home is known, so the input stays short. */
function compactHome(path: string, home?: string): string {
  if (home && (path === home || path.startsWith(`${home}/`))) return `~${path.slice(home.length)}`;
  return path;
}

/* -------------------------------------------------------------------------- */
/* Clone to (add a machine to a repo project)                                  */
/* -------------------------------------------------------------------------- */

function CloneToStep({
  projectName,
  target,
  path,
  pending,
  onPathChange,
  onSubmit,
  onBack,
}: {
  projectName: string;
  target: ExecutionTarget | undefined;
  path: string;
  pending: boolean;
  onPathChange: (p: string) => void;
  onSubmit: () => void;
  onBack: () => void;
}): React.JSX.Element {
  return (
    <>
      <PaletteInput
        icon={<Folder className="size-4 shrink-0 text-muted-foreground-2" />}
        value={path}
        onChange={(e) => onPathChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            onSubmit();
          }
        }}
        aria-label="Clone into"
        className="font-mono text-label"
      />
      <div className="flex flex-col p-1.5">
        <button type="button" onClick={onSubmit} disabled={pending || !path.trim()} className={cn(ROW, "bg-popover-hover")}>
          {pending ? <SpinningLoader size={14} className="shrink-0" /> : <Plus className="size-4 shrink-0 text-muted-foreground-1" />}
          <span className="min-w-0 flex-1 truncate text-foreground">Clone {projectName} here</span>
          <span className="shrink-0 truncate text-caption text-muted-foreground-2">
            {target?.name ?? "Machine"} · {compactPath(path)}
          </span>
          <Kbd>↵</Kbd>
        </button>
        <div className="px-3 py-2 text-caption text-muted-foreground-2">An existing clone at this path is reused.</div>
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Clone" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Branch                                                                      */
/* -------------------------------------------------------------------------- */

function useDraftBranches(draft: Draft, target: ExecutionTarget | undefined) {
  const github = useGitHubBranches(draft.repo?.owner, draft.repo?.name, {
    enabled: draft.source === "github" && Boolean(draft.repo),
    staleTime: 60_000,
  });
  const folder = useTargetBranches(draft.source === "folder" ? target?.id : undefined, draft.source === "folder" ? draft.path : undefined, {
    enabled: draft.source === "folder" && Boolean(target?.id && draft.path),
    staleTime: 15_000,
    retry: false,
  });
  return draft.source === "github" ? github : folder;
}

function BranchStep({
  draft,
  target,
  onPick,
  onBack,
}: {
  draft: Draft;
  target: ExecutionTarget | undefined;
  onPick: (branch: string) => void;
  onBack: () => void;
}): React.JSX.Element {
  const branchesQuery = useDraftBranches(draft, target);
  const [query, setQuery] = React.useState(draft.branch ?? "");
  const all = branchesQuery.data?.branches ?? [];
  const q = query.trim();
  const filtered = all.filter((b) => !q || b.toLowerCase().includes(q.toLowerCase())).slice(0, 100);
  const items = q && !all.includes(q) ? [q, ...filtered] : filtered;
  const cursor = useCursor(items.length, query);
  return (
    <>
      <PaletteInput
        icon={<GitBranch className="size-4 shrink-0 text-muted-foreground-2" />}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => listKeys(e, cursor, { enter: () => items[cursor.active] && onPick(items[cursor.active]!) })}
        placeholder="Default branch"
        aria-label="Default branch"
        className="font-mono text-label"
      />
      <div role="listbox" className="no-scrollbar flex max-h-[min(300px,45dvh)] flex-col overflow-y-auto p-1.5 max-sm:max-h-none max-sm:flex-1">
        {branchesQuery.isPending && branchesQuery.fetchStatus !== "idle" ? (
          <SkeletonRows count={3} trailing={false} />
        ) : (
          items.map((b, i) => (
            <div
              key={b}
              role="option"
              aria-selected={cursor.active === i}
              data-index={i}
              onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
              onClick={() => onPick(b)}
              className={cn(ROW, cursor.active === i && "bg-popover-hover")}
            >
              <GitBranch className="size-4 shrink-0 text-muted-foreground-2" />
              <span className="min-w-0 flex-1 truncate font-mono text-foreground">{b}</span>
              {!all.includes(b) && <span className="shrink-0 text-caption text-muted-foreground-2">New branch</span>}
              {b === branchesQuery.data?.defaultBranch && <span className="shrink-0 text-caption text-muted-foreground-2">Default</span>}
            </div>
          ))
        )}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Choose" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Create sheet                                                                */
/* -------------------------------------------------------------------------- */

function CreateStep({
  draft,
  target,
  pending,
  onNameChange,
  onChangeLocation,
  onChangeBranch,
  onSubmit,
  onBack,
}: {
  draft: Draft;
  target: ExecutionTarget | undefined;
  pending: boolean;
  onNameChange: (name: string) => void;
  onChangeLocation: () => void;
  onChangeBranch: () => void;
  onSubmit: () => void;
  onBack: () => void;
}): React.JSX.Element {
  const branchesQuery = useDraftBranches(draft, target);
  const detected = branchesQuery.data?.current && branchesQuery.data.current !== "HEAD" ? branchesQuery.data.current : branchesQuery.data?.defaultBranch;
  const isGit =
    draft.source === "github" || draft.source === "git-url" || (draft.source === "folder" && (branchesQuery.data?.branches.length ?? 0) > 0);
  const branch = draft.branch || detected || "";
  const onCloud = draft.targetId === CLOUD_PROJECT_TARGET;
  const path =
    draft.source === "empty" ? emptyProjectDir(draft.name || "project") : draft.path ?? "";
  const name = draft.name.trim();
  const folders = draft.source === "folder" && (draft.folders?.length ?? 0) > 1 ? draft.folders! : null;
  const where = onCloud
    ? "Cloud"
    : folders
      ? `${target?.name ?? "Machine"} · ${folders.length} folders`
      : `${target?.name ?? "Machine"} · ${compactPath(path)}`;

  type Row = { id: "create" | "location" | "branch"; run: () => void };
  const rows: Row[] = [
    { id: "create", run: onSubmit },
    { id: "location", run: onChangeLocation },
    ...(isGit && draft.source !== "git-url" ? [{ id: "branch" as const, run: onChangeBranch }] : []),
  ];
  const cursor = useCursor(rows.length, "create");

  return (
    <>
      <PaletteInput
        value={draft.name}
        onChange={(e) => onNameChange(e.target.value)}
        onKeyDown={(e) =>
          listKeys(e, cursor, {
            enter: () => rows[cursor.active]?.run(),
            modEnter: onSubmit,
          })
        }
        placeholder="Project name"
        aria-label="Project name"
        className="text-title-sm font-medium"
      />
      <div className="flex flex-col p-1.5">
        <div
          role="button"
          tabIndex={-1}
          data-index={0}
          onMouseMove={() => cursor.active !== 0 && cursor.setActive(0)}
          onClick={onSubmit}
          className={cn(ROW, cursor.active === 0 && "bg-popover-hover", (!name || pending) && "opacity-60")}
        >
          {pending ? <SpinningLoader size={14} className="shrink-0" /> : <Plus className="size-4 shrink-0 text-muted-foreground-1" />}
          <span className="min-w-0 flex-1 truncate text-foreground">Create {name || "project"}</span>
          <span className="max-w-[50%] shrink-0 truncate text-caption text-muted-foreground-2">{where}</span>
          <Kbd>↵</Kbd>
        </div>
        <SectionLabel>Settings</SectionLabel>
        <div
          role="button"
          tabIndex={-1}
          data-index={1}
          onMouseMove={() => cursor.active !== 1 && cursor.setActive(1)}
          onClick={onChangeLocation}
          className={cn(ROW, cursor.active === 1 && "bg-popover-hover")}
        >
          {onCloud ? (
            <Cloud className="size-4 shrink-0 text-muted-foreground-2" />
          ) : target ? (
            <DevboxKindIcon kind={getDevboxKind(target)} className="size-4 shrink-0 text-muted-foreground-2" />
          ) : (
            <Monitor className="size-4 shrink-0 text-muted-foreground-2" />
          )}
          <span className="min-w-0 flex-1 truncate text-foreground">{folders ? "Folders" : "Location"}</span>
          <span className="max-w-[60%] shrink-0 truncate text-caption text-muted-foreground-2">
            {onCloud ? "Cloud · checked out per thread" : where}
          </span>
        </div>
        {folders && (
          <div data-slot="create-folders" className="flex flex-col gap-0.5 pb-1 pl-10 pr-3">
            {folders.map((f, i) => (
              <div key={f} className="flex h-6 min-w-0 items-center gap-2 text-caption">
                <span className="min-w-0 truncate text-foreground">{basenameOfPath(f) || f}</span>
                {i === 0 && <span className="shrink-0 text-micro text-muted-foreground-2">Primary · working directory</span>}
                <span className="ml-auto min-w-0 truncate font-mono text-micro text-muted-foreground-3">{compactPath(f)}</span>
              </div>
            ))}
          </div>
        )}
        {rows.some((r) => r.id === "branch") && (
          <div
            role="button"
            tabIndex={-1}
            data-index={2}
            onMouseMove={() => cursor.active !== 2 && cursor.setActive(2)}
            onClick={onChangeBranch}
            className={cn(ROW, cursor.active === 2 && "bg-popover-hover")}
          >
            <GitBranch className="size-4 shrink-0 text-muted-foreground-2" />
            <span className="min-w-0 flex-1 truncate text-foreground">Branch</span>
            {branchesQuery.isPending && branchesQuery.fetchStatus !== "idle" && !branch ? (
              <Skeleton className="h-3 w-16" />
            ) : (
              <span className="shrink-0 truncate font-mono text-caption text-muted-foreground-2">{branch || "Default"}</span>
            )}
          </div>
        )}
      </div>
      <PaletteFooter
        hints={[{ keys: "Esc", label: "Back" }]}
        action={
          <>
            <MobileBack onBack={onBack} />
            <PrimaryButton onClick={onSubmit} pending={pending} disabled={!name}>
              Create {name || "project"}
            </PrimaryButton>
          </>
        }
      />
    </>
  );
}
