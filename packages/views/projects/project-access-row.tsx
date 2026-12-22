import * as React from "react";
import { projectPlaceProblem, useUpdateProject, type Project } from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  SettingsRow,
  toast,
} from "@ton618/ui";

/** "Access" in the settings of a project only one person sees (TON-369). Sharing it is their own
 * choice, and there is no way back. */
export function ProjectAccessRow({ project }: { project: Project }): React.JSX.Element | null {
  const update = useUpdateProject();
  const [confirm, setConfirm] = React.useState(false);
  if (!project.onlyUserId) return null;
  const deviceOnly = Boolean(projectPlaceProblem(project, "cloud"));
  const share = () =>
    update.mutate(
      { id: project.id, patch: { shared: true } },
      {
        onSuccess: () => {
          setConfirm(false);
          toast.success(`Everyone in the workspace sees ${project.name} now`);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  return (
    <>
      <SettingsRow
        data-slot="project-access"
        title="Access"
        description={
          deviceOnly
            ? `Only you see this project, and ${project.targetId ? "it runs only on its device" : "its device was removed"}. It can be shared once its Git address works.`
            : "Only you see this project. It can run in the cloud."
        }
        className="flex-col items-stretch gap-2.5 sm:flex-row sm:items-center"
        control={
          <Button type="button" variant="outline" size="sm" className="w-fit" disabled={deviceOnly} onClick={() => setConfirm(true)}>
            Share with the workspace
          </Button>
        }
      />
      <Dialog open={confirm} onOpenChange={setConfirm}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Share {project.name}?</DialogTitle>
            <DialogDescription>
              Everyone in the workspace will see the project and its issues. Your threads stay private. You can't make the project yours alone again.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button type="button" variant="primary" size="sm" disabled={update.isPending} onClick={share}>
              {update.isPending && <DotGridLoader size={9} label="Sharing" />}
              Share with the workspace
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
