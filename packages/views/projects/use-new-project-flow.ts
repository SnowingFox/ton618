import * as React from "react";
import {
  useAddCreatedProject,
  useBootstrap,
  useCloudConfig,
  useCreateProject,
  useMachinesConfig,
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
import { folderAccessView } from "./project-access-model";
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
  onCreated?: (project: Project, meta?: { cloudReady?: boolean }) => void;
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
  const machinesConfig = useMachinesConfig({ retry: false });
  const cloudEnabled = machinesConfig.data?.enabled ?? true;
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
    machines.find((t) => t.id === defaultTargetId && t.status === "online") ??
    machines.find((t) => t.isDefault && t.status === "online") ??
    machines.find((t) => t.status === "online");

  const [stack, setStack] = React.useState<NewProjectStep[]>(() =>
    initialStack(addLocationFor, addFoldersFor, folderTargetId, locateFolder),
  );
  const [direction, setDirection] = React.useState<"forward" | "back">(
    "forward",
  );
  const [draft, setDraft] = React.useState<NewProjectDraft>(EMPTY_DRAFT);
  const step = stack[stack.length - 1]!;
  const { pending, error, clearError, start } = useStepWork(stepKey(step));

  // Said before a folder is added: who will see it, where it runs, and why (TON-369).
  const checksFolder = step.kind === "create" && draftKind(draft) === "folder" && Boolean(draft.targetId);
  const pickedFolders = pathsOf(draft);
  const folderCheck = useProjectFolderCheck(checksFolder ? { targetId: draft.targetId!, folders: pickedFolders } : undefined);
  const workspace = useBootstrap().data?.workspace;
  const personalOff = workspace?.allowPrivateThreads === false ? "This workspace doesn't allow private threads" : undefined;
  // Who it is for (TON-408): personal unless the person says otherwise, as for a device. It is what the
  // switch shows and what Create sends, and only a click makes it the workspace's.
  const [scope, setScope] = React.useState<ProjectScope>(personalOff ? "workspace" : "personal");
  const [fellBack, setFellBack] = React.useState(false);
  const sandboxes = useCloudConfig({ enabled: checksFolder });
  const access = checksFolder
    ? folderAccessView({
        scope,
        fellBack,
        check: folderCheck.data,
        failed: folderCheck.isError,
        cloudEnabled: sandboxes.data?.enabled ?? (sandboxes.isError ? false : undefined),
      })
    : undefined;
  const scopeOff = { personal: personalOff, workspace: access?.workspaceOff };
  // A folder that can't be the workspace's takes the choice back for good, so that a later check that
  // works doesn't bring it back. Not while a project is being created: that one was already sent.
  if (scope === "workspace" && scopeOff.workspace && !personalOff && !pending) {
    setScope("personal");
    setFellBack(true);
  }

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
    setDraft((d) => {
      const newAddress = p.gitUrl !== undefined && p.gitUrl !== d.gitUrl;
      return { ...(newAddress ? choose(d, {}) : d), ...p };
    });
  const withName = (d: NewProjectDraft, name: string): NewProjectDraft =>
    d.nameTouched ? d : { ...d, name };

  const say = (project: Project, meta?: { cloudReady?: boolean }) =>
    projectNotice(
      "success",
      meta?.cloudReady === false
        ? `Created ${project.name} (devices only — enable Cloud access in Git host settings to use Cloud sandboxes)`
        : `Created ${project.name}`,
      project.onlyUserId
        ? project.repoUrl ? "Only you can open it" : "Only you can open it, and it runs only on its device"
        : undefined,
    );

  const finish = (project: Project, meta?: { cloudReady?: boolean }) => {
    onClose();
    onCreated?.(project, meta);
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
    if (!name || pending || access?.canCreate === false) return;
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
      } else if (kind === "git-url") {
        created = await createProject.mutateAsync({
          name,
          scope,
          cwd: "",
          targetId: "",
          repoUrl: d.gitUrl!.trim(),
          clone: false,
          defaultBranch: d.branch?.trim() || undefined,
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

  /** Direct machine-free Git URL project creation (TON-323): no destination step required. */
  const createFromGitUrl = async (input: {
    repoUrl: string;
    name: string;
    defaultBranch?: string;
    cloudReady?: boolean;
  }) => {
    const name = input.name.trim();
    const repoUrl = input.repoUrl.trim();
    if (!name || !repoUrl || pending) return;
    const work = start();
    try {
      const created = await createProject.mutateAsync({
        name,
        scope,
        cwd: "",
        targetId: "",
        repoUrl,
        clone: false,
        defaultBranch: input.defaultBranch?.trim() || undefined,
      });
      const meta = { cloudReady: input.cloudReady };
      work.done(() => say(created, meta), () => finish(created, meta));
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
        clone: Boolean(addLocationFor.repoUrl?.trim()),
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
      case "git-url": {
        const name = repoNameFromUrl(draft.gitUrl ?? "");
        const owner = repoOwnerFromUrl(draft.gitUrl ?? "");
        setDraft((d) =>
          choose(
            d,
            {
              gitUrl: d.gitUrl,
              branch: d.gitUrl ? d.branch : undefined,
              targetId,
              path: t && defaultCloneDir(t, { owner, name }),
            },
            name,
          ),
        );
        go({ kind: "create" });
        return;
      }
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
              : t && d.gitUrl
                ? defaultCloneDir(t, {
                    owner: repoOwnerFromUrl(d.gitUrl),
                    name: repoNameFromUrl(d.gitUrl),
                  })
                : d.path,
        }));
        setDirection("back");
        setStack((s) => popToCreate(s));
        return;
      }
      case "add-location":
        if (target === "cloud" || !addLocationFor) return;
        if (addLocationFor.repoUrl?.trim()) {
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

  const pickRepo = (repo: NonNullable<NewProjectDraft["repo"]>) => {
    const onMachine = cloudEnabled ? undefined : defaultMachine;
    setDraft((d) =>
      choose(
        d,
        {
          repo,
          targetId: onMachine?.id ?? CLOUD_PROJECT_TARGET,
          path: onMachine && defaultCloneDir(onMachine, repo),
          branch: repo.defaultBranch,
        },
        repo.name,
      ),
    );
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
        purpose: draft.repo || draft.gitUrl ? "location" : "empty",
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
    defaultMachine,
    targetsLoading: targetsQuery.isPending,
    cloudEnabled,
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
    createFromGitUrl,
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
