import * as React from "react";
import { AlertTriangle, FolderTree, GitBranch, Trash2 } from "lucide-react";
import {
  useDeleteTargetBranch,
  useRemoveTargetWorktree,
  useTargetWorktrees,
  useUpdateThread,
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
import { undelivered } from "../common/undelivered-messages";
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
  /**
   * Threads to archive once the worktree or branch is gone (the sidebar group's threads), so
   * the group disappears. When `worktree.path` is empty there is no linked worktree here and
   * the dialog deletes only the local branch.
   */
  archiveThreadIds?: readonly string[];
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
  archiveThreadIds,
  onDeleted,
}: DeleteWorktreeDialogProps): React.JSX.Element {
  const removeWorktree = useRemoveTargetWorktree();
  const deleteBranchMutation = useDeleteTargetBranch();
  const updateThread = useUpdateThread();
  // The group's threads may not have recorded their worktree (e.g. created on another machine
  // or by an agent's own `git worktree add`): look the branch up in the repo's worktree list.
  const needsLookup = Boolean(open && worktree && !worktree.path?.trim() && worktree.branch);
  const worktreesQuery = useTargetWorktrees(targetId, repoCwd, { enabled: needsLookup });
  const discoveredPath = React.useMemo(() => {
    if (!needsLookup) return "";
    const hit = worktreesQuery.data?.worktrees.find(
      (w) => !w.isMain && w.branch === worktree?.branch,
    );
    return hit?.path ?? "";
  }, [needsLookup, worktreesQuery.data, worktree?.branch]);
  const effectiveWorktree: WorktreeInfo | null = worktree
    ? { ...worktree, path: worktree.path?.trim() || discoveredPath }
    : null;
  const lookingUp = needsLookup && worktreesQuery.isLoading;
  /** No linked worktree on this machine: only the branch (and the group's threads) go. */
  const branchOnly = Boolean(
    effectiveWorktree && !effectiveWorktree.path && effectiveWorktree.branch && !lookingUp,
  );
  const pending = removeWorktree.isPending || deleteBranchMutation.isPending;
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

  const archiveGroupThreads = () => {
    void Promise.allSettled((archiveThreadIds ?? []).map((id) => updateThread.mutateAsync({ id, patch: { archived: true } }))).then((answers) => {
      const note = undelivered({ undeliveredMessages: answers.reduce((n, a) => n + (a.status === "fulfilled" ? (a.value.undeliveredMessages ?? 0) : 0), 0) });
      if (note) toast(note.description);
    });
  };

  const finish = (message: string) => {
    if (!effectiveWorktree) return;
    archiveGroupThreads();
    toast.success(message);
    onOpenChange(false);
    onDeleted?.(effectiveWorktree);
  };

  const handleBranchError = (err: Error) => {
    const code = (err as { code?: string }).code;
    if (code === "branch_not_merged") {
      setForce(true);
      setErrorMessage("This branch has commits that aren't merged. Turn on Force to delete it anyway.");
      return;
    }
    setErrorMessage(err.message || "Failed to delete branch");
  };

  React.useEffect(() => {
    if (open && branchOnly) setDeleteBranch(true);
  }, [open, branchOnly]);

  const handleConfirm = () => {
    if (!effectiveWorktree) return;
    setErrorMessage(null);

    if (branchOnly) {
      if (!deleteBranch) {
        // Nothing on disk to remove here: just tidy the group out of the sidebar.
        finish(`Archived ${effectiveWorktree.branch}`);
        return;
      }
      deleteBranchMutation.mutate(
        { targetId, input: { cwd: repoCwd, name: effectiveWorktree.branch!, force } },
        {
          onSuccess: () => finish(`Deleted branch ${effectiveWorktree.branch}`),
          onError: (err) => {
            // A branch that only exists on another machine is already gone here: still clean up.
            if (/not found|no such branch|does not exist/i.test(err.message)) {
              finish(`Archived ${effectiveWorktree.branch}`);
              return;
            }
            handleBranchError(err);
          },
        },
      );
      return;
    }

    removeWorktree.mutate(
      {
        targetId,
        input: {
          cwd: repoCwd,
          path: effectiveWorktree.path,
          force,
          deleteBranch,
        },
      },
      {
        onSuccess: () =>
          finish(effectiveWorktree.branch ? `Removed worktree (${effectiveWorktree.branch})` : "Removed worktree"),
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
          if (code === "worktree_not_found") {
            // Already removed outside ton618: delete the branch if asked, then clean up.
            if (deleteBranch && effectiveWorktree.branch) {
              deleteBranchMutation.mutate(
                { targetId, input: { cwd: repoCwd, name: effectiveWorktree.branch, force } },
                {
                  onSuccess: () => finish(`Deleted branch ${effectiveWorktree.branch}`),
                  onError: handleBranchError,
                },
              );
              return;
            }
            finish(effectiveWorktree.branch ? `Archived ${effectiveWorktree.branch}` : "Archived");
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
            {branchOnly ? (
              <GitBranch className="size-4 text-muted-foreground-1" />
            ) : (
              <FolderTree className="size-4 text-muted-foreground-1" />
            )}
            <span>{branchOnly ? "Delete branch" : "Remove worktree"}</span>
          </DialogTitle>
          <DialogDescription className="text-[12.5px]">
            {branchOnly
              ? `No worktree for this branch on this machine. ${
                  threadCount > 0
                    ? `${threadCount === 1 ? "Its thread is" : `Its ${threadCount} threads are`} archived and the group leaves the sidebar.`
                    : "The group leaves the sidebar."
                }`
              : `Deletes the linked worktree directory from disk. ${
                  threadCount > 0
                    ? `${threadCount === 1 ? "Its thread is" : `Its ${threadCount} threads are`} archived and the group leaves the sidebar.`
                    : "Your main repository checkout is not affected."
                }`}
          </DialogDescription>
        </DialogHeader>

        {effectiveWorktree && (
          <div className="flex flex-col gap-3 py-1">
            <div className="flex flex-col gap-1 rounded-lg border-[0.5px] border-[var(--card-hairline)] bg-secondary/45 px-3 py-2">
              {effectiveWorktree.branch && (
                <div className="flex items-center gap-1.5 font-mono text-[12px] font-medium text-foreground">
                  <GitBranch className="size-3.5 shrink-0 text-muted-foreground-2" />
                  <span className="truncate">{effectiveWorktree.branch}</span>
                </div>
              )}
              {effectiveWorktree.path ? (
                <p
                  title={effectiveWorktree.path}
                  className="truncate font-mono text-[11px] text-muted-foreground-2"
                >
                  {compactPath(effectiveWorktree.path)}
                </p>
              ) : null}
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

            {effectiveWorktree.branch && (
              <label className="flex cursor-pointer items-center justify-between gap-3 rounded-md px-1 py-0.5">
                <div className="flex flex-col">
                  <span className="text-[12.5px] font-medium text-foreground">
                    {branchOnly ? "Delete local branch" : "Also delete local branch"}
                  </span>
                  <span className="font-mono text-[11px] text-muted-foreground-2">
                    {effectiveWorktree.branch}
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
                  {branchOnly
                    ? "Delete the branch even if it has unmerged commits"
                    : "Discard uncommitted or untracked changes and unmerged commits"}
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
            disabled={pending}
          >
            Cancel
          </Button>
          <Button
            type="button"
            variant="destructive"
            size="sm"
            onClick={handleConfirm}
            disabled={isMainCheckout || pending || lookingUp || (!force && hasRunningThread)}
          >
            <Trash2 className="size-3.5" />
            <span>
              {pending
                ? branchOnly
                  ? "Deleting…"
                  : "Removing…"
                : branchOnly
                  ? deleteBranch
                    ? force
                      ? "Force delete branch"
                      : "Delete branch"
                    : "Archive group"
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
