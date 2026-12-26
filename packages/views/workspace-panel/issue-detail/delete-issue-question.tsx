import type * as React from "react";
import type { Issue } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@ton618/ui";

/** Asks before an issue is deleted: there is no way back. */
export function DeleteIssueQuestion({ issue, open, pending, onOpenChange, onDelete }: {
  issue: Pick<Issue, "code" | "title">;
  open: boolean;
  pending: boolean;
  onOpenChange: (open: boolean) => void;
  onDelete: () => void;
}): React.JSX.Element {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-slot="delete-issue-question">
        <DialogHeader>
          <DialogTitle>Delete {issue.code}?</DialogTitle>
          <DialogDescription>“{issue.title}” can't be brought back.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button type="button" variant="destructive" size="sm" disabled={pending} onClick={onDelete}>
            {pending ? "Deleting…" : "Delete issue"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
