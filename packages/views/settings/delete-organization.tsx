import * as React from "react";
import { useDeleteWorkspace, type Workspace } from "@ton618/core";
import {
  Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Input, SettingsCard, SettingsRow,
  SettingsSection, toast,
} from "@ton618/ui";

/** The organization that a server starts with. */
const BUILT_IN_WORKSPACE = "default";

/** Why the button is off, or undefined. */
export function keepsOrganization(workspace: Pick<Workspace, "id">, workspaces: readonly Pick<Workspace, "id">[]): string | undefined {
  if (workspace.id === BUILT_IN_WORKSPACE) return "This server needs it";
  return workspaces.some((other) => other.id !== workspace.id) ? undefined : "It is your only one";
}

export function DeleteOrganizationRow({ workspace, workspaces }: {
  workspace: Workspace;
  workspaces: readonly Workspace[];
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const kept = keepsOrganization(workspace, workspaces);
  return (
    <SettingsSection title="Danger zone">
      <SettingsCard>
        <SettingsRow
          title="Delete organization"
          description={kept ?? "For everyone, with all its work"}
          control={<Button size="sm" variant="destructiveGhost" disabled={Boolean(kept)} onClick={() => setOpen(true)}>Delete</Button>}
        />
      </SettingsCard>
      <DeleteOrganizationDialog
        open={open} onOpenChange={setOpen} workspace={workspace} next={workspaces.find((other) => other.id !== workspace.id)}
      />
    </SettingsSection>
  );
}

function DeleteOrganizationDialog({ open, onOpenChange, workspace, next }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  workspace: Workspace;
  next?: Workspace;
}): React.JSX.Element {
  const remove = useDeleteWorkspace();
  const [typed, setTyped] = React.useState("");
  const [error, setError] = React.useState<string | null>(null);
  const id = React.useId();
  const change = (next: boolean) => {
    if (remove.isPending) return;
    if (!next) {
      setTyped("");
      setError(null);
    }
    onOpenChange(next);
  };
  const matches = typed.trim() === workspace.name.trim();

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent className="sm:max-w-md">
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            if (!matches || !next || remove.isPending) return;
            setError(null);
            // The page starts again with the next organization, and callbacks of mutate() would be gone with this one.
            remove.mutateAsync({ id: workspace.id, name: typed, next: next.id }).then(
              () => toast.success(`Deleted ${workspace.name}`),
              (err: Error) => setError(err.message),
            );
          }}
        >
          <DialogHeader>
            <DialogTitle>Delete {workspace.name}?</DialogTitle>
            <DialogDescription>
              Its threads, captains, projects, files, keys, paired computers and balance are gone for everyone. This can’t be undone.
            </DialogDescription>
          </DialogHeader>
          <label htmlFor={id} className="flex flex-col gap-1.5 text-label text-muted-foreground-1">
            <span>Type <span className="font-medium text-foreground">{workspace.name}</span></span>
            <Input id={id} value={typed} autoComplete="off" autoFocus onChange={(event) => setTyped(event.target.value)} />
          </label>
          {error && <p role="alert" className="text-label text-destructive">{error}</p>}
          <DialogFooter>
            <Button type="submit" variant="destructive" size="sm" disabled={!matches || remove.isPending}>
              {remove.isPending ? "Deleting…" : "Delete organization"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
