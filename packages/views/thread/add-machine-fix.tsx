import * as React from "react";
import { useAddProjectLocation, useProject, useRetryCheckout, type Thread } from "@ton618/core";
import { toast } from "@ton618/ui";
import { NewProjectDialog } from "../projects/new-project-dialog";
import { CheckoutFixAction } from "./checkout-fix-button";

/** Whether adding the project to addedTargetId lets a thread on threadTargetId start. */
export function retriesAfterAdding(threadTargetId: string, addedTargetId: string): boolean {
  return threadTargetId !== "" && threadTargetId === addedTargetId;
}

/**
 * The fix for a thread whose project isn't on its device (TON-367): the Projects page's Add a
 * machine dialog, opened in place. The refused message runs again only when the machine added is
 * the one this thread runs on.
 */
export function AddMachineFix({
  thread,
  label,
}: {
  thread: Pick<Thread, "id" | "projectId" | "targetId">;
  label: string;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const project = useProject(thread.projectId || undefined);
  const addLocation = useAddProjectLocation();
  const retry = useRetryCheckout();
  // The thread may move to another device while the dialog is open: compare with where it is now.
  const targetId = React.useRef(thread.targetId);
  targetId.current = thread.targetId;
  return (
    <>
      <CheckoutFixAction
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
            if (!retriesAfterAdding(targetId.current, input.targetId)) return;
            retry.mutate(thread.id, { onError: (e) => toast.error(e.message) });
          }}
        />
      )}
    </>
  );
}
