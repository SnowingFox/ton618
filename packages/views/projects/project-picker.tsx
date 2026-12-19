import * as React from "react";
import { Plus } from "lucide-react";
import {
  Button, SelectItem, SelectSeparator, cn } from "@ton618/ui";

/**
 * Shared pieces of every project picker (TON-139): the "Add project" row at the bottom of
 * the list and the quiet hint shown when the workspace has no projects yet. Both open
 * `AddProjectDialog`; the picker selects the new project once it is created.
 */

/** Value of the "Add project" row in a project Select. It is never stored as a selection. */
export const ADD_PROJECT_VALUE = "__add_project__";

/** Routes a project Select change: "Add project" opens the dialog, any other value is a pick. */
export function routeProjectPick(
  value: unknown,
  handlers: { onPick: (value: string) => void; onAdd: () => void },
): void {
  if (value === null || value === undefined || value === "") return;
  if (value === ADD_PROJECT_VALUE) {
    handlers.onAdd();
    return;
  }
  handlers.onPick(String(value));
}

/** Icon and label of every "Add project" row (Select footer, home project menu). */
export function AddProjectLabel(): React.JSX.Element {
  return (
    <>
      <Plus className="size-3.5 text-primary" aria-hidden="true" />
      <span className="font-medium text-primary-ink">Add project</span>
    </>
  );
}

/** Last rows of a project Select: a separator, then "Add project" (`ADD_PROJECT_VALUE`). */
export function ProjectPickerFooter(): React.JSX.Element {
  return (
    <>
      <SelectSeparator />
      <SelectItem value={ADD_PROJECT_VALUE} data-action="add-project">
        <AddProjectLabel />
      </SelectItem>
    </>
  );
}

/** Muted guidance for a workspace without projects: "No projects yet · Add project". */
export function NoProjectsHint({
  onAdd,
  lead = "No projects yet",
  className,
}: {
  onAdd: () => void;
  lead?: string;
  className?: string;
}): React.JSX.Element {
  return (
    <span
      data-slot="no-projects-hint"
      className={cn("text-micro text-muted-foreground-2", className)}
    >
      {lead}
      <span aria-hidden="true"> · </span>
      <Button variant="ghost"
        type="button"
        onClick={onAdd}
        className="cursor-pointer rounded-sm font-medium text-muted-foreground-1 underline-offset-2 transition-colors duration-150 outline-none hover:text-foreground hover:underline focus-visible:text-foreground focus-visible:underline"
      >
        Add project
      </Button>
    </span>
  );
}
