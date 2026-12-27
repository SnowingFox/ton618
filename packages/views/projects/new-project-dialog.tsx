import * as React from "react";
import { useWorkspaceStore, type Project } from "@ton618/core";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  cn,
} from "@ton618/ui";
import { PHONE_SHEET } from "../settings/responsive";
import { AddToProject, type AddToProjectHandle, type LocateFolderTarget } from "./add-to-project";
import { CreateProject } from "./create-project";
import type { NewProjectSource } from "./new-project-model";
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
import { LastRows } from "./new-project-tabs";
import type { Leave } from "./use-leave-question";

/*
 * New project (TON-537): two tabs, the code provider and a local folder (create-project.tsx). The same dialog adds a computer or
 * folders to a project that is there (add-to-project.tsx).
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
  onCreated?: (project: Project, meta?: { cloudReady?: boolean }) => void;
  /** Opens at this tab: "folder", or the id of the code provider. */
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
  const leaveRef = React.useRef<Leave | null>(null);
  const addRef = React.useRef<AddToProjectHandle | null>(null);
  const reader = useWorkspaceStore((s) => s.scopeRevision); // it can show something private: another reader starts anew
  const lastRows = React.useRef(7);
  const adds = Boolean(addLocationFor || addFoldersFor || locateFolder);
  const close = () => onOpenChange(false);
  return (
    <Dialog
      open={open}
      onOpenChange={(next, details) => {
        if (next) onOpenChange(true);
        else if (adds && details?.reason === "escape-key" && addRef.current) addRef.current.back(); // one step back; the first one closes
        else if (!adds && leaveRef.current) leaveRef.current(close);
        else close();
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
        <LastRows.Provider value={lastRows}>
          {open &&
            (adds ? (
              <AddToProject
                key={reader}
                ref={addRef}
                defaultTargetId={defaultTargetId}
                addLocationFor={addLocationFor ?? null}
                onAddLocation={onAddLocation}
                addFoldersFor={addFoldersFor ?? null}
                folderTargetId={folderTargetId}
                locateFolder={locateFolder ?? null}
                onClose={close}
              />
            ) : (
              <CreateProject key={reader} ref={leaveRef} source={source} defaultTargetId={defaultTargetId} onClose={close} onCreated={onCreated} />
            ))}
        </LastRows.Provider>
      </DialogContent>
    </Dialog>
  );
}
