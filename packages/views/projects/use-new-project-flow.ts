import * as React from "react";
import {
  projectPlaceProblem,
  useAddCreatedProject,
  useBootstrap,
  useCloudConfig,
  useCreateProject,
  useProjectFolderCheck,
  useProjectFolderActions,
  useTargets,
  useUpdateProject,
  type ExecutionTarget,
  type Project,
  type ProjectScope,
} from "@ton618/core";
import { isMachineTarget } from "../devboxes/devbox-utils";
import {
  basenameOfPath,
  emptyProjectDir,
  popStep,
  popToCreate,
  pushStep,
  stepKey,
  repoNameFromUrl,
  repoOwnerFromUrl,
  type MachinePurpose,
  type NewProjectStep,
} from "./new-project-model";
import { useOwnComputers } from "./own-computers";
import { ONLY_YOURS, folderAccessView } from "./project-access-model";
import {
  MAX_PROJECT_FOLDERS,
  projectNameForPicks,
} from "./project-folders-model";
import {
  CLOUD_PROJECT_TARGET,
  EMPTY_DRAFT,
  choose,
  defaultCloneDir,
  draftKind,
  type NewProjectDraft,
} from "./new-project-palette";
import type { ProjectSource } from "./project-sources";
import { projectNotice } from "./project-notices";
import { readyComputer, useRepositoryPlace } from "./repository-place";
import { useStepWork } from "./use-step-work";

export interface LocateFolderTarget {
  project: Project;
  folderId: string;
  folderName: string;
  targetId: string;
}

export interface UseNewProjectFlowParams {
  defaultTargetId?: string | null;
  addLocationFor: Project | null;
  onAddLocation?: (input: {
    projectId: string;
    targetId: string;
    path?: string;
    clone?: boolean;
  }) => Promise<unknown>;
  addFoldersFor: Project | null;
  folderTargetId?: string;
  locateFolder: LocateFolderTarget | null;
  onClose: () => void;
  onCreated?: (project: Project) => void;
}

function initialStack(
  addLocationFor: Project | null | undefined,
  addFoldersFor?: Project | null,
  folderTargetId?: string,
  locate?: LocateFolderTarget | null,
): NewProjectStep[] {
  if (locate)
    return [{ kind: "folder", targetId: locate.targetId, addLocation: true }];
  if (addFoldersFor) {
    return folderTargetId
      ? [{ kind: "folder", targetId: folderTargetId }]
      : [{ kind: "machine", purpose: "folder" }];
  }
  if (addLocationFor) return [{ kind: "machine", purpose: "add-location" }];
  return [{ kind: "source" }];
}

/** The folders of a draft, the primary first. */
const pathsOf = (d: NewProjectDraft): string[] =>
  (d.folders?.length ? d.folders : [d.path ?? ""]).map((p) => p.trim()).filter(Boolean);

export function useNewProjectFlow({
  defaultTargetId,
  addLocationFor,
  onAddLocation,
  addFoldersFor,
  folderTargetId,
  locateFolder,
  onClose,
  onCreated,
}: UseNewProjectFlowParams) {
  const targetsQuery = useTargets();
  const cloud = useCloudConfig();
  const cloudEnabled = cloud.data?.enabled ?? false;
  const own = useOwnComputers();
  const { place, retry: askPlace } = useRepositoryPlace(defaultTargetId);
  const createProject = useCreateProject();
  const addCreated = useAddCreatedProject();
  const updateProject = useUpdateProject();
  const folderActions = useProjectFolderActions();

  // Machines = my devices and devboxes (the server hides teammates' personal devices); cloud
  // machines' own targets are not places to keep a project.
  const machines = React.useMemo(
    () => (targetsQuery.data ?? []).filter((t) => !isMachineTarget(t)),
    [targetsQuery.data],
  );
  const targetById = React.useCallback(
    (id?: string) => machines.find((t) => t.id === id),
    [machines],
  );
  const defaultMachine =
    own.computers.find((t) => t.id === defaultTargetId && t.status === "online") ??
    own.computers.find((t) => t.status === "online"); // the default one stands first

  const [stack, setStack] = React.useState<NewProjectStep[]>(() =>
    initialStack(addLocationFor, addFoldersFor, folderTargetId, locateFolder),
  );
  const [direction, setDirection] = React.useState<"forward" | "back">(
    "forward",
  );
  const [draft, setDraft] = React.useState<NewProjectDraft>(EMPTY_DRAFT);
  const step = stack[stack.length - 1]!;
  const { pending, error, clearError, start } = useStepWork(stepKey(step));

  const workspace = useBootstrap().data?.workspace;
  const personalOff = workspace?.allowPrivateThreads === false ? "This workspace doesn't allow private threads" : undefined;
  // Who it is for (TON-408): personal unless the person says otherwise, as for a device. It is what the
  // switch shows and what Create sends, and only a click makes it the workspace's.
  const [picked, setScope] = React.useState<ProjectScope>("personal");
  // What is on a computer is its person's alone (TON-534), a new empty folder too.
  const onComputer = step.kind === "create" && !draft.repo;
  const scope: ProjectScope = onComputer ? "personal" : personalOff ? "workspace" : picked;
  const scopeOff = { personal: personalOff, workspace: onComputer ? ONLY_YOURS : undefined };
  /** They chose Workspace, and an empty project is personal. For a folder `access` says it. */
  const scopeNote = onComputer && draftKind(draft) === "empty" && picked === "workspace" ? `${ONLY_YOURS}.` : undefined;

  // Said before a folder is added: where it runs, and why (TON-369).
  const checksFolder = step.kind === "create" && draftKind(draft) === "folder" && Boolean(draft.targetId);
  const pickedFolders = pathsOf(draft);
  const folderCheck = useProjectFolderCheck(checksFolder ? { targetId: draft.targetId!, folders: pickedFolders } : undefined);
  const access = checksFolder
    ? folderAccessView({ wantedWorkspace: picked === "workspace", check: folderCheck.data, failed: folderCheck.isError, cloudEnabled: cloud.isPending ? undefined : cloudEnabled })
    : undefined;

  const go = (next: NewProjectStep) => {
    clearError();
    setDirection("forward");
    setStack((s) => pushStep(s, next));
  };
  const back = React.useCallback(() => {
    clearError();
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

  const patch = (p: Partial<NewProjectDraft>) =>
    setDraft((d) => ({ ...d, ...p }));
  const withName = (d: NewProjectDraft, name: string): NewProjectDraft =>
    d.nameTouched ? d : { ...d, name };

  const say = (project: Project) =>
    projectNotice(
      "success",
      `Created ${project.name}`,
      project.onlyUserId
        ? projectPlaceProblem(project, "cloud") ? "Only you can open it, and it runs only on its device" : "Only you can open it"
        : undefined,
    );

  const finish = (project: Project) => {
    onClose();
    onCreated?.(project);
  };

  /** A source created it itself. */
  const created = (project: Project) => {
    addCreated(project);
    say(project);
    finish(project);
  };

  /** The same after its step was left: the project is there, but what is open now stays as it is. */
  const createdLate = (project: Project) => {
    addCreated(project);
    say(project);
  };

  const create = async (d: NewProjectDraft = draft) => {
    const name = d.name.trim();
    if (!name || !d.targetId || pending || access?.canCreate === false) return;
    const work = start();
    try {
      const onCloud = d.targetId === CLOUD_PROJECT_TARGET;
      const kind = draftKind(d);
      let created: Project;
      if (kind === "folder") {
        const folders = pathsOf(d);
        created = await createProject.mutateAsync({
          name,
          scope,
          cwd: folders[0]!,
          targetId: d.targetId!,
          defaultBranch: d.branch?.trim() || undefined,
          ...(folders.length > 1 ? { folders } : {}),
          ...(access?.notChecked ? { notChecked: true } : {}),
        });
      } else if (kind === "empty") {
        created = await createProject.mutateAsync({
          name,
          scope,
          cwd: (d.path ?? emptyProjectDir(name)).trim(),
          targetId: d.targetId!,
          empty: true,
        });
      } else {
        const repoUrl = d.repo!.cloneUrl;
        const branch = d.branch?.trim();
        const knownBranch = d.repo?.defaultBranch;
        created = await createProject.mutateAsync({
          name,
          scope,
          cwd: onCloud ? "" : (d.path ?? "").trim(),
          targetId: onCloud ? CLOUD_PROJECT_TARGET : d.targetId!,
          repoUrl,
          clone: true,
          // A branch that doesn't exist on the remote yet is set after the clone.
          defaultBranch:
            branch && (!knownBranch || branch === knownBranch)
              ? branch
              : undefined,
        });
        if (
          branch &&
          knownBranch &&
          branch !== knownBranch &&
          created.defaultBranch !== branch &&
          work.sameReader()
        ) {
          created = await updateProject
            .mutateAsync({ id: created.id, patch: { defaultBranch: branch } })
            .catch(() => created);
        }
      }
      work.done(() => say(created), () => finish(created));
    } catch (err) {
      work.failed(`${name} wasn't created`, err);
    }
  };

  /** "+ Add folder" on the project page: more folders for an existing project (TON-194). */
  const addFolders = async (targetId: string, paths: string[]) => {
    if (!addFoldersFor || pending || paths.length === 0) return;
    const work = start();
    try {
      await folderActions.add.mutateAsync({
        projectId: addFoldersFor.id,
        targetId,
        folders: paths.map((path) => ({ path })),
      });
      const added = paths.length === 1 ? basenameOfPath(paths[0]!) : `${paths.length} folders`;
      work.done(() => projectNotice("success", `Added ${added} to ${addFoldersFor.name}`), onClose);
    } catch (err) {
      work.failed(`Nothing was added to ${addFoldersFor.name}`, err);
    }
  };

  /** Locate one folder on a machine where the project doesn't know it yet. */
  const locate = async (targetId: string, path: string) => {
    if (!locateFolder || pending) return;
    const work = start();
    try {
      await folderActions.locate.mutateAsync({
        projectId: locateFolder.project.id,
        folderId: locateFolder.folderId,
        targetId,
        path,
      });
      const machine = targetById(targetId)?.name ?? "that machine";
      work.done(() => projectNotice("success", `${locateFolder.folderName} is on ${machine}`), onClose);
    } catch (err) {
      work.failed(`${locateFolder.folderName} wasn't set`, err);
    }
  };

  const addLocation = async (targetId: string, path?: string) => {
    if (!addLocationFor || !onAddLocation || pending) return;
    const work = start();
    try {
      await onAddLocation({
        projectId: addLocationFor.id,
        targetId,
        path: path?.trim() || undefined,
        clone: Boolean(addLocationFor.repoUrl?.trim()) && !addLocationFor.needsComputer,
      });
      const machine = targetById(targetId)?.name ?? "that machine";
      work.done(() => projectNotice("success", `${addLocationFor.name} is on ${machine}`), onClose);
    } catch (err) {
      work.failed(`${addLocationFor.name} wasn't added to the machine`, err);
    }
  };

  const pickSource = ({ id, opens }: ProjectSource) => {
    setDraft({ ...EMPTY_DRAFT, source: id });
    go(opens ?? { kind: "from", source: id });
  };

  const pickMachine = (
    target: ExecutionTarget | "cloud",
    purpose: MachinePurpose,
  ) => {
    const targetId = target === "cloud" ? CLOUD_PROJECT_TARGET : target.id;
    const t = target === "cloud" ? undefined : target;
    switch (purpose) {
      case "folder":
        // Picks of this machine stay. Those of another one never cross over (M6).
        setDraft((d) =>
          d.targetId === targetId && draftKind(d) === "folder" ? d : choose(d, { targetId }),
        );
        go({ kind: "folder", targetId });
        return;
      case "empty":
        setDraft((d) => choose(d, { targetId }));
        go({ kind: "create" });
        return;
      case "location": {
        setDraft((d) => ({
          ...d,
          targetId,
          path:
            t && d.repo
              ? defaultCloneDir(t, d.repo)
              : d.path,
        }));
        if (!stack.some((s) => s.kind === "create")) return go({ kind: "create" }); // it had to be chosen first
        setDirection("back");
        setStack((s) => popToCreate(s));
        return;
      }
      case "add-location":
        if (target === "cloud" || !addLocationFor) return;
        if (addLocationFor.repoUrl?.trim() && !addLocationFor.needsComputer) {
          const name =
            repoNameFromUrl(addLocationFor.repoUrl) || addLocationFor.name;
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

  /** Where a repository goes by itself. Undefined: it isn't known yet, or the person has to choose. */
  const placeOf = (repo: NonNullable<NewProjectDraft["repo"]>): Pick<NewProjectDraft, "targetId" | "path"> => {
    const computer = readyComputer(place);
    if (computer) return { targetId: computer.id, path: defaultCloneDir(computer, repo) };
    return { targetId: place.kind === "cloud" ? CLOUD_PROJECT_TARGET : undefined, path: undefined };
  };
  const placeUnknown = place.kind === "loading";
  const pickRepo = (repo: NonNullable<NewProjectDraft["repo"]>) => {
    const where = placeOf(repo);
    setDraft((d) => choose(d, { repo, branch: repo.defaultBranch, ...where }, repo.name));
    // Somebody else's computer is never taken by itself: its owner can read the clone (TON-537).
    go(where.targetId || placeUnknown ? { kind: "create" } : { kind: "machine", purpose: "location" });
  };
  // The Create sheet was open before the server said whether there is a cloud, and which computers.
  const { repo } = draft;
  const waitsForPlace = step.kind === "create" && Boolean(repo) && !draft.targetId;
  React.useEffect(() => {
    if (!repo || !waitsForPlace || placeUnknown) return;
    const where = placeOf(repo);
    if (where.targetId) return setDraft((d) => ({ ...d, ...where }));
    // In its place: from there Escape leads to the repositories.
    setDirection("forward");
    setStack((s) => [...s.slice(0, -1), { kind: "machine", purpose: "location" }]);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the answer is there
  }, [waitsForPlace, placeUnknown]);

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
    setDraft((d) =>
      choose(d, { targetId, path: first, folders: paths.length > 1 ? paths : undefined }, projectNameForPicks(paths)),
    );
    go({ kind: "create" });
  };

  /** The project without the folder that would make it the person's alone. */
  const leaveOut = (folder: string) => {
    const rest = pathsOf(draft).filter((p) => p !== folder);
    if (rest.length === 0) return;
    clearError();
    setDraft((d) => ({
      ...withName(d, projectNameForPicks(rest)),
      path: rest[0],
      folders: rest.length > 1 ? rest : undefined,
      branch: rest[0] === pathsOf(d)[0] ? d.branch : undefined,
    }));
  };

  const pickBranch = (branch: string) => {
    patch({ branch });
    setDirection("back");
    setStack((s) => popToCreate(s));
  };

  const changeLocation = () => {
    if (draftKind(draft) === "folder") {
      setStack((s) => {
        setDirection("back");
        const idx = s.findIndex((x) => x.kind === "folder");
        return idx >= 0 ? s.slice(0, idx + 1) : s;
      });
    } else {
      go({
        kind: "machine",
        purpose: draft.repo ? "location" : "empty",
      });
    }
  };

  // Adding folders: how many the project has room for, and what it already has on that machine.
  const existingFolders = addFoldersFor?.folders ?? [];
  const folderRoom = addFoldersFor
    ? Math.max(0, MAX_PROJECT_FOLDERS - Math.max(1, existingFolders.length))
    : MAX_PROJECT_FOLDERS;

  return {
    scope,
    setScope,
    scopeOff,
    machines,
    own,
    defaultMachine,
    machinesLoading: targetsQuery.isPending || own.loading,
    cloudEnabled,
    cloudLoading: cloud.isPending,
    scopeNote,
    /** It couldn't be read where a repository can go: asks again. */
    placeFailed: place.kind === "failed" ? askPlace : undefined,
    targetById,
    step,
    direction,
    draft,
    access,
    folderCheck,
    error,
    pending,
    existingFolders,
    folderRoom,
    go,
    back,
    patch,
    create,
    created,
    createdLate,
    addLocation,
    pickSource,
    pickMachine,
    pickRepo,
    pickFolders,
    leaveOut,
    pickBranch,
    changeLocation,
  };
}
