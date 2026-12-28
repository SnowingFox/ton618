import * as React from "react";
import { useCodeProvider, useWorkspaceStore, type Project } from "@ton618/core";
import {
  AutoHeight,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  cn,
} from "@ton618/ui";
import { useNavigation } from "../navigation";
import { PHONE_SHEET } from "../settings/responsive";
import { stepKey, type NewProjectSource } from "./new-project-model";
import {
  CLOUD_PROJECT_TARGET,
  Hint,
  PaletteFooter,
  PaletteInput,
  ROW,
  SectionLabel,
  WORKBENCH_ROOT,
  basenameOf,
  defaultCloneDir,
  listKeys,
  useCursor,
  useScrollActive,
} from "./new-project-palette";
import { MachineStep, SourceStep } from "./new-project-source-steps";
import { FolderStep } from "./new-project-folder-step";
import {
  BranchStep,
  CloneToStep,
  CreateStep,
} from "./new-project-create-steps";
import { NewProjectAccessRows } from "./new-project-access-rows";
import { ScopeBadge, ScopeStep } from "./new-project-scope";
import { projectSources } from "./project-sources";
import { SourceVisit } from "./new-project-source-visit";
import type { Leave } from "./use-leave-question";
import {
  useNewProjectFlow,
  type LocateFolderTarget,
} from "./use-new-project-flow";

/*
 * New project (TON-161): one keyboard-first dialog. Source → (repository | machine → folder |
 * machine) → Create sheet. Also adds another machine to an existing project
 * (Projects page "Add a machine"). ↵ opens, Esc goes back, ⌘↵ selects / creates.
 */

export {
  CLOUD_PROJECT_TARGET,
  Hint,
  PaletteFooter,
  PaletteInput,
  ROW,
  SectionLabel,
  WORKBENCH_ROOT,
  basenameOf,
  defaultCloneDir,
  listKeys,
  useCursor,
  useScrollActive,
};

export interface NewProjectDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  defaultTargetId?: string | null;
  onCreated?: (project: Project) => void;
  /** Opens at this source instead of the list. The list stays when the source isn't offered or has to be set up first. */
  source?: NewProjectSource;
  /** Where focus goes on close (e.g. the project picker that opened it from another dialog). */
  finalFocus?: React.RefObject<HTMLElement | null>;
  /**
   * Add another machine to this project instead of creating one: opens at the machine chooser.
   * A repo project clones (or finds) it there; a folder project picks the folder on that machine.
   */
  addLocationFor?: Project | null;
  /** Adds the location (Projects page wires useAddProjectLocation here). */
  onAddLocation?: (input: {
    projectId: string;
    targetId: string;
    path?: string;
    clone?: boolean;
  }) => Promise<unknown>;
  /**
   * Add more folders to this project (TON-194, the Folders card's "+ Add folder"): opens at the
   * machine chooser (or straight at the folder browser when `folderTargetId` is set) with room for
   * the folders the project still has.
   */
  addFoldersFor?: Project | null;
  /** Machine to browse when adding folders (the project's home). */
  folderTargetId?: string;
  /** Locate one folder on a machine where it is missing ("Not on <machine>" → Locate). */
  locateFolder?: LocateFolderTarget | null;
}

/** Kept for existing callers (captain dialog, new machine, composer). */
export type AddProjectDialogProps = NewProjectDialogProps;

export function AddProjectDialog(
  props: NewProjectDialogProps,
): React.JSX.Element {
  return <NewProjectDialog {...props} />;
}

/* -------------------------------------------------------------------------- */
/* Dialog                                                                      */
/* -------------------------------------------------------------------------- */

export function NewProjectDialog({
  open,
  onOpenChange,
  defaultTargetId,
  onCreated,
  source,
  finalFocus,
  addLocationFor,
  onAddLocation,
  addFoldersFor,
  folderTargetId,
  locateFolder,
}: NewProjectDialogProps): React.JSX.Element {
  const flowRef = React.useRef<FlowHandle | null>(null);
  const reader = useWorkspaceStore((s) => s.scopeRevision); // a draft can name something private: another reader gets a new one
  return (
    <Dialog
      open={open}
      onOpenChange={(next, details) => {
        // Esc goes one step back; only the first step closes.
        if (!next && details?.reason === "escape-key" && flowRef.current) {
          flowRef.current.back();
          return;
        }
        if (!next && flowRef.current) flowRef.current.leave(() => onOpenChange(false));
        else onOpenChange(next);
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
        <DialogDescription className="sr-only">
          Choose where the project lives.
        </DialogDescription>
        {open && (
          <NewProjectFlow
            key={reader}
            ref={flowRef}
            source={source}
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

interface FlowHandle {
  back: () => void;
  leave: (go: () => void) => void;
}

interface FlowProps {
  source?: NewProjectSource;
  defaultTargetId?: string | null;
  addLocationFor: Project | null;
  onAddLocation?: NewProjectDialogProps["onAddLocation"];
  addFoldersFor: Project | null;
  folderTargetId?: string;
  locateFolder: LocateFolderTarget | null;
  onClose: () => void;
  onCreated?: (project: Project) => void;
}

const NewProjectFlow = React.forwardRef<FlowHandle, FlowProps>(
  function NewProjectFlow(
    {
      source,
      defaultTargetId,
      addLocationFor,
      onAddLocation,
      addFoldersFor,
      folderTargetId,
      locateFolder,
      onClose,
      onCreated,
    },
    ref,
  ) {
    const nav = useNavigation();
    const codeProvider = useCodeProvider();
    // Kept while the dialog is open: each source brings a hook.
    const [sources] = React.useState(projectSources.all);
    const [startAt, setStartAt] = React.useState(source);
    const hasCustomWorkspaceSource = sources.some((s) => !s.personalOnly && s.id !== "github");
    const workspaceOff =
      !hasCustomWorkspaceSource && !codeProvider.loading && !codeProvider.failed && codeProvider.provider?.id !== "github"
        ? "This server has no Git host configured for workspace projects"
        : undefined;
    const f = useNewProjectFlow({
      defaultTargetId,
      addLocationFor,
      onAddLocation,
      addFoldersFor,
      folderTargetId,
      locateFolder,
      onClose,
      onCreated,
    });
    const sourceLeave = React.useRef<Leave | null>(null); // while the own step of a source is open
    const leave = React.useCallback<Leave>((go) => (sourceLeave.current ? sourceLeave.current(go) : go()), []);
    const flowBack = f.back;
    const back = React.useCallback(() => leave(flowBack), [leave, flowBack]);
    React.useImperativeHandle(ref, () => ({ back, leave }), [back, leave]);

    const creatingNew = !addLocationFor && !addFoldersFor && !locateFolder;
    const scopeBadge = creatingNew ? <ScopeBadge scope={f.scope} /> : undefined;
    const scopeChoice = () => scopeBadge;
    const stepClass =
      f.direction === "forward" ? "ton-step-forward" : "ton-step-back";
    const machineFor = (id?: string) =>
      id === CLOUD_PROJECT_TARGET ? undefined : f.targetById(id);

    let body: React.ReactNode;
    switch (f.step.kind) {
      case "scope":
        body = (
          <ScopeStep
            value={f.scope}
            policyLoading={!f.policyKnown}
            personalOff={f.personalOff}
            workspaceOff={workspaceOff}
            onPick={f.pickScope}
            onClose={onClose}
          />
        );
        break;
      case "source":
        body = (
          <SourceStep
            sources={sources}
            startAt={startAt}
            onStarted={() => setStartAt(undefined)}
            scope={f.scope}
            scopeBadge={scopeBadge}
            machines={f.own.computers}
            machinesLoading={f.own.loading}
            onPick={f.pickSource}
            onBack={f.back}
            onClose={onClose}
            onSetUp={(path) => {
              onClose();
              nav.push(path);
            }}
          />
        );
        break;
      case "from": {
        const from = f.step.source;
        const Step = sources.find((source) => source.id === from)?.Step;
        body = Step && (
          <SourceVisit
            Step={Step}
            leaveRef={sourceLeave}
            draft={f.draft}
            pending={f.pending || f.scopeBlocked}
            scope={scopeChoice}
            machines={f.machines}
            machinesLoading={f.machinesLoading}
            defaultMachine={f.defaultMachine}
            chosenScope={f.scope}
            created={f.created}
            createdLate={f.createdLate}
            patch={f.patch}
            go={f.go}
            pickRepo={f.pickRepo}
            back={f.back}
          />
        );
        break;
      }
      case "machine": {
        const { purpose } = f.step;
        // A new folder or an empty project only on an own computer (TON-534). More for a project that is there on any.
        const onlyOwn = !addFoldersFor && (purpose === "folder" || purpose === "empty" || Boolean(addLocationFor?.needsComputer));
        // Without the devices nobody knows whose a computer is, so none is shown.
        const failed = onlyOwn && f.own.failed ? f.own.retry : undefined;
        body = (
          <MachineStep
            machines={onlyOwn ? f.own.computers : failed ? [] : f.machines}
            loading={onlyOwn ? f.own.loading : f.machinesLoading}
            failed={failed}
            purpose={purpose}
            selectedId={f.draft.targetId}
            scopeBadge={scopeBadge}
            title={
              f.step.purpose === "add-location" && addLocationFor
                ? `Add ${addLocationFor.name} to a machine`
                : f.step.purpose === "folder"
                  ? "Which machine has the folders?"
                  : "Create it on which machine?"
            }
            exclude={
              f.step.purpose === "add-location" && addLocationFor
                ? new Set(
                    (addLocationFor.locations ?? [])
                      .map((l) => l.targetId)
                      .concat(
                        addLocationFor.targetId
                          ? [addLocationFor.targetId]
                          : [],
                      ),
                  )
                : undefined
            }
            onPick={(t) =>
              f.step.kind === "machine" && f.pickMachine(t, f.step.purpose)
            }
            onBack={f.back}
            onAddDevice={() => {
              onClose();
              nav.push("/devices");
            }}
          />
        );
        break;
      }
      case "folder": {
        const target = f.targetById(f.step.targetId);
        body = target ? (
          <FolderStep
            target={target}
            multi={!addLocationFor && !locateFolder}
            gitOnly={(!addLocationFor && !locateFolder && !addFoldersFor) || Boolean(addLocationFor?.needsComputer)}
            max={f.folderRoom}
            taken={
              addFoldersFor
                ? f.existingFolders.flatMap((fld) =>
                    fld.paths
                      .filter((p) => p.targetId === target.id)
                      .map((p) => p.path),
                  )
                : []
            }
            mode={
              locateFolder
                ? "locate"
                : addFoldersFor
                  ? "add"
                  : addLocationFor
                    ? "location"
                    : "create"
            }
            subject={locateFolder?.folderName ?? addFoldersFor?.name}
            initialPicks={
              !addFoldersFor &&
              !locateFolder &&
              !addLocationFor &&
              f.draft.targetId === target.id
                ? f.draft.folders
                : undefined
            }
            scopeBadge={scopeBadge}
            pending={f.pending}
            onPick={(paths) => f.pickFolders(target.id, paths)}
            onBack={f.back}
          />
        ) : null;
        break;
      }
      case "clone-to": {
        const targetId = f.step.targetId;
        const target = f.targetById(targetId);
        body = (
          <CloneToStep
            projectName={addLocationFor?.name ?? f.draft.name}
            target={target}
            path={f.draft.path ?? ""}
            pending={f.pending}
            onPathChange={(path) => f.patch({ path })}
            onSubmit={() => void f.addLocation(targetId, f.draft.path)}
            onBack={f.back}
          />
        );
        break;
      }
      case "branch":
        body = (
          <BranchStep
            key={f.draft.source}
            draft={f.draft}
            target={machineFor(f.draft.targetId)}
            scopeBadge={scopeBadge}
            onPick={f.pickBranch}
            onBack={f.back}
          />
        );
        break;
      case "create":
        body = (
          <CreateStep
            key={f.draft.source}
            draft={f.draft}
            target={machineFor(f.draft.targetId)}
            pending={f.pending}
            scopeBadge={scopeBadge}
            canCreate={!f.scopeBlocked && (f.access ? f.access.canCreate : Boolean(f.draft.repo || f.draft.targetId))}
            access={
              f.scopeInvalid ? (
                <div role="alert" data-slot="scope-invalid-notice" className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-caption text-destructive">
                  <span>{f.personalOff}.</span>
                  {f.draft.repo && (
                    <Button type="button" variant="outline" size="xs" onClick={() => f.setScope("workspace")}>
                      Switch to Workspace
                    </Button>
                  )}
                </div>
              ) : f.access ? (
                <NewProjectAccessRows
                  view={f.access}
                  address={f.folderCheck.data?.detected}
                  checking={f.folderCheck.isFetching}
                  onRecheck={() => void f.folderCheck.refetch()}
                  onLeaveOut={f.leaveOut}
                  onLeave={onClose}
                />
              ) : undefined
            }
            onNameChange={(name) => f.patch({ name, nameTouched: true })}
            onChangeLocation={f.changeLocation}
            onChangeBranch={() => f.go({ kind: "branch" })}
            onSubmit={() => void f.create()}
            onBack={f.back}
          />
        );
        break;
    }

    return (
      <div className="flex min-h-0 min-w-0 flex-col max-sm:flex-1">
        <AutoHeight className="max-sm:flex-1" innerClassName="min-w-0">
          <div
            key={stepKey(f.step)}
            className={cn("flex min-w-0 flex-col", stepClass)}
          >
            {body}
          </div>
        </AutoHeight>
        {f.error && (
          <div
            role="status"
            className="border-t-[0.5px] border-border-1 px-4 py-2 text-caption text-muted-foreground-1"
          >
            {f.error}
          </div>
        )}
      </div>
    );
  },
);
