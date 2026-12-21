import * as React from "react";
import { useCreateWorkspace } from "@ton618/core";
import {
  Button, Dialog, DialogContent, DialogDescription, DialogFooter,
  DialogHeader, DialogTitle, Input, Label, toast,
} from "@ton618/ui";
import { submitOnModEnter } from "../common/mod-enter-submit";

export function CreateWorkspaceDialog({
  open, onOpenChange, onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated?: () => void;
}): React.JSX.Element {
  const createWorkspace = useCreateWorkspace();
  const [name, setName] = React.useState("");
  const id = React.useId();

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || createWorkspace.isPending) return;
    // Creation already activates the new workspace and resets workspace queries.
    createWorkspace.mutate(
      { name: name.trim() },
      {
        onSuccess: (created) => {
          onOpenChange(false);
          setName("");
          toast.success(`Switched to ${created.name}`);
          onCreated?.();
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[380px]">
        <DialogHeader>
          <DialogTitle className="text-label">Create workspace</DialogTitle>
          <DialogDescription className="text-caption">
            Each workspace has its own projects, members, and billing.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} onKeyDown={submitOnModEnter} className="flex flex-col gap-4">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={id}>Workspace name</Label>
            <Input
              id={id}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Acme Core"
              disabled={createWorkspace.isPending}
              autoFocus
            />
          </div>
          {/* One solid primary; × and Esc close the dialog, so there is no Cancel. */}
          <DialogFooter className="gap-2">
            <Button type="submit" variant="primary" size="sm" disabled={createWorkspace.isPending || !name.trim()}>
              {createWorkspace.isPending ? "Creating…" : "Create"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
