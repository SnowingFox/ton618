import * as React from "react";
import { useAddProjectLocation, useProject, useRetryCheckout, type Thread } from "@ton618/core";
import { toast } from "@ton618/ui";
import { NewProjectDialog } from "../projects/new-project-dialog";
import { SetupFixAction } from "./setup-environment-block";

/**
 * The fix for a thread whose project isn't on its device (TON-367): the Projects page's Add a
 * machine dialog, opened in place. Once the folder is connected the refused message runs again.
 */
export function AddMachineFix({
  thread,
  label,
}: {
  thread: Pick<Thread, "id" | "projectId">;
  label: string;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const project = useProject(thread.projectId || undefined);
  const addLocation = useAddProjectLocation();
  const retry = useRetryCheckout();
  return (
    <>
      <SetupFixAction
        label={label}
        onClick={() => setOpen(true)}
        pending={!project.data || retry.isPending}
      />
      {project.data && (
        <NewProjectDialog
          open={open}
          onOpenChange={setOpen}
          addLocationFor={project.data}
          onAddLocation={async (input) => {
            await addLocation.mutateAsync(input);
            retry.mutate(thread.id, { onError: (e) => toast.error(e.message) });
          }}
        />
      )}
    </>
  );
}
