import * as React from "react";
import { FolderTree } from "lucide-react";
import type { Project } from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
} from "@ton618/ui";
import { sanitizeBranchName } from "../git/branch-picker-model";

export interface SidebarNewWorktreeDialogProps {
  project: Project | null;
  branch: string;
  pending: boolean;
  onBranchChange: (branch: string) => void;
  onClose: () => void;
  onSubmit: () => void;
}

export function SidebarNewWorktreeDialog({
  project,
  branch,
  pending,
  onBranchChange,
  onClose,
  onSubmit,
}: SidebarNewWorktreeDialogProps): React.JSX.Element {
  return (
    <Dialog
      open={project !== null}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogContent className="sm:max-w-[380px]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2 text-[14px]">
            <FolderTree className="size-4 text-muted-foreground-1" />
            <span>New worktree</span>
          </DialogTitle>
          <DialogDescription className="text-[12.5px]">
            Create a new branch &amp; isolated worktree in{" "}
            <span className="font-medium text-foreground">{project?.name}</span>.
          </DialogDescription>
        </DialogHeader>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            onSubmit();
          }}
          className="flex flex-col gap-3"
        >
          <Input
            autoFocus
            value={branch}
            onChange={(e) => onBranchChange(e.target.value)}
            placeholder="feat/my-branch"
            className="font-mono text-[12.5px]"
          />
          <DialogFooter className="gap-2">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={onClose}
              disabled={pending}
            >
              Cancel
            </Button>
            <Button
              variant="plate"
              type="submit"
              size="sm"
              disabled={pending || !sanitizeBranchName(branch)}
            >
              {pending ? "Creating…" : "Create worktree"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
