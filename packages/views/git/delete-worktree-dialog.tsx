import * as React from "react";
import { AlertTriangle, FolderTree, GitBranch, Trash2 } from "lucide-react";
import {
  useRemoveTargetWorktree,
  type WorktreeInfo,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Switch,
  toast,
} from "@ton618/ui";
import { compactPath } from "../common/format";

export interface DeleteWorktreeDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  targetId: string;
  /** Repository root or any directory inside the repository. */
  repoCwd: string;
  worktree: WorktreeInfo | null;
  /** Number of non-archived threads currently pointed at this worktree. */
  threadCount?: number;
  /** True if a thread in this worktree currently has an active turn. */
  hasRunningThread?: boolean;
  onDeleted?: (worktree: WorktreeInfo) => void;
}

/**
 * Orca-style lightweight delete-worktree confirmation dialog:
 * - Shows branch & worktree path
 * - Optional "Also delete local branch" toggle
 * - Auto-offers "Force remove" if git reports uncommitted changes or running threads
 */
export function DeleteWorktreeDialog({
  open,
  onOpenChange,
  targetId,
  repoCwd,
  worktree,
  threadCount = 0,
  hasRunningThread = false,
  onDeleted,
}: DeleteWorktreeDialogProps): React.JSX.Element {
  const removeWorktree = useRemoveTargetWorktree();
  const [deleteBranch, setDeleteBranch] = React.useState(false);
  const [force, setForce] = React.useState(false);
  const [errorMessage, setErrorMessage] = React.useState<string | null>(null);
  const [isMainCheckout, setIsMainCheckout] = React.useState(false);

  React.useEffect(() => {
    if (open) {
      setDeleteBranch(false);
      setForce(false);
      setErrorMessage(null);
      setIsMainCheckout(false);
    }
  }, [open, worktree?.path]);

  const handleConfirm = () => {
    if (!worktree) return;
    setErrorMessage(null);
    removeWorktree.mutate(
      {
        targetId,
        input: {
          cwd: repoCwd,
          path: worktree.path,
          force,
          deleteBranch,
        },
      },
      {
        onSuccess: () => {
          toast.success(
            worktree.branch
              ? `Removed worktree (${worktree.branch})`
              : "Removed worktree",
          );
          onOpenChange(false);
          onDeleted?.(worktree);
        },
        onError: (err) => {
          const code = (err as { code?: string }).code;
          if (code === "main_worktree") {
            setIsMainCheckout(true);
            setForce(false);
            setErrorMessage(
              "This is the repository's main checkout, not a linked worktree, so it can't be removed.",
            );
            return;
          }
          const msg = err.message || "Failed to remove worktree";
          setErrorMessage(msg);
          if (/modified|untracked|dirty|contains|force/i.test(msg)) {
            setForce(true);
          }
        },
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[420px]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2 text-[14px]">
            <FolderTree className="size-4 text-muted-foreground-1" />
            <span>Remove worktree</span>
          </DialogTitle>
          <DialogDescription className="text-[12.5px]">
            Deletes the linked worktree directory from disk.{" "}
            {threadCount > 0
              ? `${threadCount === 1 ? "1 thread" : `${threadCount} threads`} using it will fall back to the main checkout.`
              : "Your main repository checkout is not affected."}
          </DialogDescription>
        </DialogHeader>

        {worktree && (
          <div className="flex flex-col gap-3 py-1">
            <div className="flex flex-col gap-1 rounded-lg border-[0.5px] border-[var(--card-hairline)] bg-secondary/45 px-3 py-2">
              {worktree.branch && (
                <div className="flex items-center gap-1.5 font-mono text-[12px] font-medium text-foreground">
                  <GitBranch className="size-3.5 shrink-0 text-muted-foreground-2" />
                  <span className="truncate">{worktree.branch}</span>
                </div>
              )}
              <p
                title={worktree.path}
                className="truncate font-mono text-[11px] text-muted-foreground-2"
              >
                {compactPath(worktree.path)}
              </p>
            </div>

            {hasRunningThread && (
              <div className="flex items-start gap-2 rounded-lg border-[0.5px] border-destructive/30 bg-destructive/5 px-3 py-2 text-[12px] text-destructive">
                <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
                <span>
                  A thread is actively running in this worktree. Stop it first before
                  removing, or enable force removal.
                </span>
              </div>
            )}

            {worktree.branch && (
              <label className="flex cursor-pointer items-center justify-between gap-3 rounded-md px-1 py-0.5">
                <div className="flex flex-col">
                  <span className="text-[12.5px] font-medium text-foreground">
                    Also delete local branch
                  </span>
                  <span className="font-mono text-[11px] text-muted-foreground-2">
                    {worktree.branch}
                  </span>
                </div>
                <Switch
                  size="sm"
                  checked={deleteBranch}
                  onCheckedChange={(checked) => setDeleteBranch(Boolean(checked))}
                />
              </label>
            )}

            <label className="flex cursor-pointer items-center justify-between gap-3 rounded-md px-1 py-0.5">
              <div className="flex flex-col">
                <span className="text-[12.5px] font-medium text-foreground">
                  Force remove
                </span>
                <span className="text-[11px] text-muted-foreground-2">
                  Discard uncommitted or untracked changes in this worktree
                </span>
              </div>
              <Switch
                size="sm"
                checked={force}
                onCheckedChange={(checked) => setForce(Boolean(checked))}
              />
            </label>

            {errorMessage && (
              <div className="flex items-start gap-2 rounded-lg border-[0.5px] border-destructive/30 bg-destructive/5 px-3 py-2 text-[12px] text-destructive">
                <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
                <span className="break-words">{errorMessage}</span>
              </div>
            )}
          </div>
        )}

        <DialogFooter className="gap-2">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => onOpenChange(false)}
            disabled={removeWorktree.isPending}
          >
            Cancel
          </Button>
          <Button
            type="button"
            variant="destructive"
            size="sm"
            onClick={handleConfirm}
            disabled={
              isMainCheckout ||
              removeWorktree.isPending ||
              (!force && hasRunningThread)
            }
          >
            <Trash2 className="size-3.5" />
            <span>
              {removeWorktree.isPending
                ? "Removing…"
                : force
                  ? "Force remove"
                  : "Remove worktree"}
            </span>
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
