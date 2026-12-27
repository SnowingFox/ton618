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
} from "@ton618/ui";
import { projectNotices } from "./project-notices";

/** Who sees a personal project, and the way to show it to the workspace (TON-369). That is its person's
 * own choice, and one-way for now, which the question says. */
export function ProjectAccessRow({ project, title = "Access" }: { project: Project; title?: string }): React.JSX.Element | null {
  const update = useUpdateProject();
  const [confirm, setConfirm] = React.useState(false);
  if (!project.onlyUserId) return null;
  const deviceOnly = Boolean(projectPlaceProblem(project, "cloud"));
  const share = () => {
    const notice = projectNotices();
    update.mutate(
      { id: project.id, patch: { shared: true } },
      {
        onSuccess: () => {
          setConfirm(false);
          notice.success(`Everyone in the workspace sees ${project.name} now`);
        },
        onError: notice.failed,
      },
    );
  };
  return (
    <>
      <SettingsRow
        data-slot="project-access"
        title={title}
        description={
          deviceOnly && !project.shareable
            ? `Only you can open this project, and ${project.targetId ? "it runs only on its device" : "its device was removed"}. It can be shared once its Git address works.`
            : deviceOnly
              ? "Only you can open this project. The workspace can use the device it is on."
              : "Only you can open this project. It can run in the cloud."
        }
        className="flex-col items-stretch gap-2.5 sm:flex-row sm:items-center"
        control={
          <Button type="button" variant="outline" size="sm" className="w-fit" disabled={!project.shareable} onClick={() => setConfirm(true)}>
            Share with the workspace
          </Button>
        }
      />
      <Dialog open={confirm} onOpenChange={setConfirm}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Share {project.name}?</DialogTitle>
            <DialogDescription>
              Everyone in the workspace will see the project and its issues, and can work in it. For now, you can't make it personal again.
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
