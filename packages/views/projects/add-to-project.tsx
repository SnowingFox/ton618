import * as React from "react";
import { useProjectFolderActions, useTargets, type ExecutionTarget, type Project } from "@ton618/core";
import { AutoHeight, cn } from "@ton618/ui";
import { isMachineTarget } from "../devboxes/devbox-utils";
import { useNavigation } from "../navigation";
import { CloneToStep } from "./clone-to-step";
import { MachineStep } from "./machine-step";
import { FolderStep } from "./new-project-folder-step";
import { basenameOfPath, popStep, pushStep, repoNameFromUrl, repoOwnerFromUrl, stepKey, type AddToProjectStep } from "./new-project-model";
import { defaultCloneDir } from "./new-project-palette";
import { MAX_PROJECT_FOLDERS } from "./project-folders-model";
import { projectNotice } from "./project-notices";
import { useStepWork } from "./use-step-work";

export interface LocateFolderTarget {
  project: Project;
  folderId: string;
  folderName: string;
  targetId: string;
}

export interface AddToProjectHandle {
  back: () => void;
}

interface AddToProjectProps {
  defaultTargetId?: string | null;
  /** Another computer for this project. */
  addLocationFor: Project | null;
  onAddLocation?: (input: { projectId: string; targetId: string; path?: string; clone?: boolean }) => Promise<unknown>;
  /** More folders for this project (TON-194). */
  addFoldersFor: Project | null;
  folderTargetId?: string;
  /** One folder on a computer where the project doesn't know it yet. */
  locateFolder: LocateFolderTarget | null;
  onClose: () => void;
}

function firstStep({ addFoldersFor, folderTargetId, locateFolder }: AddToProjectProps): AddToProjectStep {
  if (locateFolder) return { kind: "folder", targetId: locateFolder.targetId };
  if (addFoldersFor && folderTargetId) return { kind: "folder", targetId: folderTargetId };
  return { kind: "machine" };
}

/** Adds a computer or folders to a project that is there, step by step: computer, then folder or clone. Esc goes one step back. */
export const AddToProject = React.forwardRef<AddToProjectHandle, AddToProjectProps>(function AddToProject(props, ref) {
  const { defaultTargetId, addLocationFor, onAddLocation, addFoldersFor, locateFolder, onClose } = props;
  const nav = useNavigation();
  const targets = useTargets();
  const folderActions = useProjectFolderActions();
  // My devices and SSH hosts (the server hides those of others). A cloud machine is no place to keep a project.
  const machines = React.useMemo(() => (targets.data ?? []).filter((t) => !isMachineTarget(t)), [targets.data]);
  const [stack, setStack] = React.useState<AddToProjectStep[]>(() => [firstStep(props)]);
  const [direction, setDirection] = React.useState<"forward" | "back">("forward");
  const [clonePath, setClonePath] = React.useState("");
  const step = stack[stack.length - 1]!;
  const { pending, error, clearError, start } = useStepWork(stepKey(step));

  const go = (next: AddToProjectStep) => {
    clearError();
    setDirection("forward");
    setStack((s) => pushStep(s, next));
  };
  const back = () => {
    clearError();
    setDirection("back");
    const before = popStep(stack);
    if (before) setStack(before);
    else onClose();
  };
  React.useImperativeHandle(ref, () => ({ back }));

  const run = async (what: () => Promise<unknown>, done: string, failed: string) => {
    if (pending) return;
    const work = start();
    try {
      await what();
      work.done(() => projectNotice("success", done), onClose);
    } catch (err) {
      work.failed(failed, err);
    }
  };
  const nameOf = (targetId: string) => machines.find((m) => m.id === targetId)?.name ?? "that machine";

  const addLocation = (targetId: string, path: string) => {
    if (!addLocationFor || !onAddLocation) return;
    const input = { projectId: addLocationFor.id, targetId, path: path.trim() || undefined, clone: Boolean(addLocationFor.repoUrl?.trim()) };
    void run(() => onAddLocation(input), `${addLocationFor.name} is on ${nameOf(targetId)}`, `${addLocationFor.name} wasn't added to the machine`);
  };
  const pickFolders = (targetId: string, paths: string[]) => {
    const first = paths[0];
    if (!first) return;
    if (locateFolder) {
      const input = { projectId: locateFolder.project.id, folderId: locateFolder.folderId, targetId, path: first };
      void run(() => folderActions.locate.mutateAsync(input), `${locateFolder.folderName} is on ${nameOf(targetId)}`, `${locateFolder.folderName} wasn't set`);
    } else if (addFoldersFor) {
      const added = paths.length === 1 ? basenameOfPath(first) : `${paths.length} folders`;
      const input = { projectId: addFoldersFor.id, targetId, folders: paths.map((path) => ({ path })) };
      void run(() => folderActions.add.mutateAsync(input), `Added ${added} to ${addFoldersFor.name}`, `Nothing was added to ${addFoldersFor.name}`);
    } else {
      addLocation(targetId, first);
    }
  };
  const pickMachine = (target: ExecutionTarget) => {
    const address = addLocationFor?.repoUrl?.trim();
    if (!addLocationFor || !address) return go({ kind: "folder", targetId: target.id });
    setClonePath(defaultCloneDir(target, { owner: repoOwnerFromUrl(address), name: repoNameFromUrl(address) || addLocationFor.name }));
    go({ kind: "clone-to", targetId: target.id });
  };

  let body: React.ReactNode = null;
  if (step.kind === "machine") {
    const has = addLocationFor && [...(addLocationFor.locations ?? []).map((l) => l.targetId), addLocationFor.targetId];
    body = (
      <MachineStep
        machines={machines}
        loading={targets.isPending}
        selectedId={defaultTargetId ?? undefined}
        title={addLocationFor ? `Add ${addLocationFor.name} to a machine` : "Which machine has the folders?"}
        exclude={has ? new Set(has) : undefined}
        onPick={pickMachine}
        onBack={back}
        onAddDevice={() => {
          onClose();
          nav.push("/devices");
        }}
      />
    );
  } else {
    const target = machines.find((m) => m.id === step.targetId);
    if (step.kind === "clone-to") {
      body = (
        <CloneToStep
          projectName={addLocationFor?.name ?? ""}
          target={target}
          path={clonePath}
          pending={pending}
          onPathChange={setClonePath}
          onSubmit={() => addLocation(step.targetId, clonePath)}
          onBack={back}
        />
      );
    } else if (target) {
      const folders = addFoldersFor?.folders ?? [];
      body = (
        <FolderStep
          target={target}
          multi={Boolean(addFoldersFor)}
          max={addFoldersFor ? Math.max(0, MAX_PROJECT_FOLDERS - Math.max(1, folders.length)) : 1}
          taken={folders.flatMap((f) => f.paths.filter((p) => p.targetId === target.id).map((p) => p.path))}
          mode={locateFolder ? "locate" : addFoldersFor ? "add" : "location"}
          subject={locateFolder?.folderName ?? addFoldersFor?.name}
          pending={pending}
          onPick={(paths) => pickFolders(target.id, paths)}
          onBack={back}
        />
      );
    }
  }
  return (
    <div className="flex min-h-0 min-w-0 flex-col max-sm:flex-1">
      <AutoHeight className="max-sm:flex-1" innerClassName="min-w-0 max-sm:flex max-sm:h-full max-sm:flex-col">
        <div key={stepKey(step)} className={cn("flex min-w-0 flex-col max-sm:min-h-0 max-sm:flex-1", direction === "forward" ? "ton-step-forward" : "ton-step-back")}>
          {body}
        </div>
      </AutoHeight>
      {error && <div role="status" className="border-t-[0.5px] border-border-1 px-4 py-2 text-caption text-muted-foreground-1">{error}</div>}
    </div>
  );
});
