import * as React from "react";
import {
  Check,
  FolderTree,
  GitBranch,
  Globe,
  Plus,
  Search,
  Trash2,
} from "lucide-react";
import {
  useTargetBranches,
  useTargetWorktrees,
  useThreads,
  type WorktreeInfo,
} from "@galaxia/core";
import { Skeleton, cn } from "@galaxia/ui";
import { compactPath } from "../common/format";
import {
  buildBranchPickerModel,
  type BranchWorktreeItem,
} from "./branch-picker-model";
import { DeleteWorktreeDialog } from "./delete-worktree-dialog";

export interface BranchPickerSelection {
  branch: string;
  /** True when the user chose to create a brand-new branch. */
  newBranch: boolean;
  /** Worktree mode by default (Orca-style); checkout-in-place is secondary. */
  mode: "worktree" | "checkout";
  /** Existing worktree path if the user picked an already-checked-out worktree. */
  worktreePath?: string;
  /** Base ref for a new branch (defaults to current branch). */
  base?: string;
}

export interface BranchPickerProps {
  targetId: string | undefined;
  cwd: string | undefined;
  currentBranch?: string;
  currentWorktreePath?: string;
  /** Disable in-place checkout while the thread has an active turn. */
  disableCheckout?: boolean;
  /** Disable selection actions while a mutation is in flight. */
  busy?: boolean;
  /**
   * "thread": switching a live thread (picking an item switches right away; new branches
   * create a worktree by default, with an optional in-place checkout button).
   * "new-thread": selecting branch/worktree for a new thread on HomePage.
   */
  context?: "thread" | "new-thread";
  onSelect: (selection: BranchPickerSelection) => void;
  onWorktreeDeleted?: (worktree: WorktreeInfo) => void;
}

/**
 * Compact, keyboard-friendly branch & worktree picker (Orca-style):
 * - Search worktrees, local branches, and remote branches
 * - Type any new name and press Enter to create a branch in a new worktree
 * - Hover any linked worktree row to delete it inline with one click + confirm
 */
export function BranchPicker({
  targetId,
  cwd,
  currentBranch,
  currentWorktreePath,
  disableCheckout = false,
  busy = false,
  context = "thread",
  onSelect,
  onWorktreeDeleted,
}: BranchPickerProps): React.JSX.Element {
  const [query, setQuery] = React.useState("");
  const [deletingItem, setDeletingItem] = React.useState<BranchWorktreeItem | null>(null);
  const inputRef = React.useRef<HTMLInputElement>(null);

  const enabled = Boolean(targetId && cwd);
  const branchesQuery = useTargetBranches(targetId, cwd, { enabled });
  const worktreesQuery = useTargetWorktrees(targetId, cwd, { enabled });
  const threadsQuery = useThreads({ targetId }, { enabled: Boolean(targetId) });

  const isLoading =
    (branchesQuery.isLoading && !branchesQuery.data) ||
    (worktreesQuery.isLoading && !worktreesQuery.data);

  const model = React.useMemo(
    () =>
      buildBranchPickerModel({
        branches: branchesQuery.data,
        worktrees: worktreesQuery.data?.worktrees,
        threads: threadsQuery.data,
        currentBranch,
        currentWorktreePath,
        query,
      }),
    [
      branchesQuery.data,
      worktreesQuery.data?.worktrees,
      threadsQuery.data,
      currentBranch,
      currentWorktreePath,
      query,
    ],
  );

  const repoCwd = worktreesQuery.data?.mainWorktree || cwd || "";
  const baseBranch = currentBranch || branchesQuery.data?.defaultBranch || "main";

  const pickExisting = (item: BranchWorktreeItem, modeOverride?: "worktree" | "checkout") => {
    if (busy) return;
    const mode =
      modeOverride ??
      (item.isMain ? "checkout" : item.worktree ? "worktree" : "worktree");
    onSelect({
      branch: item.branch,
      newBranch: false,
      mode,
      worktreePath: item.worktree?.path,
    });
  };

  const createNew = (mode: "worktree" | "checkout") => {
    if (busy || !model.canCreateBranch) return;
    onSelect({
      branch: model.canCreateBranch,
      newBranch: true,
      mode,
      base: baseBranch,
    });
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLInputElement>) => {
    event.stopPropagation();
    if (event.key !== "Enter") return;
    event.preventDefault();
    if (model.canCreateBranch) {
      createNew("worktree");
      return;
    }
    const first =
      model.worktrees[0] ?? model.localBranches[0] ?? model.remoteBranches[0];
    if (first) pickExisting(first);
  };

  return (
    <div data-slot="branch-picker" className="flex flex-col">
      {/* Search / new branch input */}
      <div className="flex items-center gap-2 border-b-[0.5px] border-border-1 px-2.5 py-2">
        <Search className="size-3.5 shrink-0 text-muted-foreground-3" />
        <input
          ref={inputRef}
          type="text"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={handleKeyDown}
          placeholder="Search or create branch…"
          aria-label="Search or create branch"
          className="h-5 min-w-0 flex-1 bg-transparent font-mono text-[12px] text-foreground placeholder:font-sans placeholder:text-muted-foreground-3 outline-none"
        />
      </div>

      {/* Scrollable list */}
      <div className="max-h-64 overflow-y-auto p-1.5">
        {isLoading ? (
          <div
            data-slot="branch-picker-skeleton"
            className="flex flex-col gap-1.5 px-1.5 py-1"
            aria-hidden="true"
          >
            <Skeleton className="h-3 w-16 rounded-[3px]" />
            <Skeleton className="h-7 w-full rounded-md" />
            <Skeleton className="h-7 w-full rounded-md" />
            <Skeleton className="h-7 w-4/5 rounded-md" />
          </div>
        ) : (
          <div className="flex flex-col gap-2">
            {/* Inline create new worktree branch */}
            {model.canCreateBranch && (
              <div className="flex flex-col gap-1">
                <button
                  type="button"
                  disabled={busy}
                  data-slot="branch-picker-create-worktree"
                  onClick={() => createNew("worktree")}
                  className="flex w-full cursor-pointer items-center gap-2 rounded-md bg-secondary/70 px-2 py-1.5 text-left text-[12px] text-foreground outline-none transition-colors hover:bg-secondary disabled:opacity-50"
                >
                  <Plus className="size-3.5 shrink-0 text-foreground" />
                  <div className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate font-mono font-medium">
                      {model.canCreateBranch}
                    </span>
                    <span className="text-[10.5px] text-muted-foreground-2">
                      New worktree from {baseBranch}
                    </span>
                  </div>
                  <FolderTree className="size-3 shrink-0 text-muted-foreground-2" />
                </button>
                {context === "thread" && (
                  <button
                    type="button"
                    disabled={busy || disableCheckout}
                    title={
                      disableCheckout
                        ? "Stop the running turn to checkout in place"
                        : `Create and checkout ${model.canCreateBranch} in place`
                    }
                    onClick={() => createNew("checkout")}
                    className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-[11px] text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/60 hover:text-foreground disabled:cursor-not-allowed disabled:opacity-45"
                  >
                    <GitBranch className="size-3 shrink-0" />
                    <span className="truncate">
                      Or checkout in place instead
                    </span>
                  </button>
                )}
              </div>
            )}

            {/* Worktrees section */}
            {model.worktrees.length > 0 && (
              <div className="flex flex-col gap-0.5">
                <div className="px-2 py-0.5 text-[10.5px] font-medium tracking-wide text-muted-foreground-3 uppercase">
                  Worktrees
                </div>
                {model.worktrees.map((item) => (
                  <div
                    key={item.worktree?.path ?? item.branch}
                    data-slot="branch-picker-worktree-row"
                    className="group/wtrow flex items-center gap-1 rounded-md hover:bg-secondary/70"
                  >
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => pickExisting(item)}
                      className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 px-2 py-1.5 text-left outline-none disabled:opacity-50"
                    >
                      {item.isMain ? (
                        <GitBranch className="size-3.5 shrink-0 text-muted-foreground-2" />
                      ) : (
                        <FolderTree className="size-3.5 shrink-0 text-muted-foreground-2" />
                      )}
                      <div className="flex min-w-0 flex-1 flex-col">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate font-mono text-[12px] font-medium text-foreground">
                            {item.branch}
                          </span>
                          {item.isMain && (
                            <span className="shrink-0 rounded-sm bg-secondary px-1 py-px text-[10px] text-muted-foreground-2">
                              main
                            </span>
                          )}
                          {item.threadCount > 0 && (
                            <span className="shrink-0 text-[10.5px] text-muted-foreground-3 tabular-nums">
                              · {item.threadCount}
                            </span>
                          )}
                        </div>
                        {item.worktree && !item.isMain && (
                          <span className="truncate font-mono text-[10.5px] text-muted-foreground-3">
                            {compactPath(item.worktree.path)}
                          </span>
                        )}
                      </div>
                      {item.isCurrent && (
                        <Check className="size-3.5 shrink-0 text-foreground" />
                      )}
                    </button>

                    {!item.isMain && item.worktree && targetId && (
                      <button
                        type="button"
                        aria-label={`Remove worktree ${item.branch}`}
                        title={
                          item.hasRunningThread
                            ? "Worktree has a running thread"
                            : "Remove worktree"
                        }
                        onClick={(e) => {
                          e.stopPropagation();
                          setDeletingItem(item);
                        }}
                        className={cn(
                          "mr-1 inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 opacity-0 outline-none transition-[opacity,color,background-color] group-hover/wtrow:opacity-100 hover:bg-destructive/10 hover:text-destructive focus-visible:opacity-100",
                        )}
                      >
                        <Trash2 className="size-3" />
                      </button>
                    )}
                  </div>
                ))}
              </div>
            )}

            {/* Local branches (without an existing worktree) */}
            {model.localBranches.length > 0 && (
              <div className="flex flex-col gap-0.5">
                <div className="px-2 py-0.5 text-[10.5px] font-medium tracking-wide text-muted-foreground-3 uppercase">
                  Branches
                </div>
                {model.localBranches.map((item) => (
                  <button
                    key={item.branch}
                    type="button"
                    disabled={busy}
                    onClick={() => pickExisting(item, "worktree")}
                    title={`Open ${item.branch} in a worktree`}
                    className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left outline-none transition-colors hover:bg-secondary/70 disabled:opacity-50"
                  >
                    <GitBranch className="size-3.5 shrink-0 text-muted-foreground-3" />
                    <span className="min-w-0 flex-1 truncate font-mono text-[12px] text-foreground/90">
                      {item.branch}
                    </span>
                    {item.isCurrent ? (
                      <Check className="size-3.5 shrink-0 text-foreground" />
                    ) : (
                      <span className="shrink-0 text-[10.5px] text-muted-foreground-3">
                        worktree
                      </span>
                    )}
                  </button>
                ))}
              </div>
            )}

            {/* Remote-only branches */}
            {model.remoteBranches.length > 0 && (
              <div className="flex flex-col gap-0.5">
                <div className="px-2 py-0.5 text-[10.5px] font-medium tracking-wide text-muted-foreground-3 uppercase">
                  Remote
                </div>
                {model.remoteBranches.map((item) => (
                  <button
                    key={`remote:${item.branch}`}
                    type="button"
                    disabled={busy}
                    onClick={() => pickExisting(item, "worktree")}
                    title={`Open remote branch ${item.branch} in a worktree`}
                    className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left outline-none transition-colors hover:bg-secondary/70 disabled:opacity-50"
                  >
                    <Globe className="size-3.5 shrink-0 text-muted-foreground-3" />
                    <span className="min-w-0 flex-1 truncate font-mono text-[12px] text-muted-foreground-1">
                      {item.branch}
                    </span>
                  </button>
                ))}
              </div>
            )}

            {!model.canCreateBranch &&
              model.worktrees.length === 0 &&
              model.localBranches.length === 0 &&
              model.remoteBranches.length === 0 && (
                <p className="px-2 py-4 text-center text-[12px] text-muted-foreground-3">
                  No matching branches. Type a name to create a new worktree.
                </p>
              )}
          </div>
        )}
      </div>

      {targetId && repoCwd && (
        <DeleteWorktreeDialog
          open={deletingItem !== null}
          onOpenChange={(next) => {
            if (!next) setDeletingItem(null);
          }}
          targetId={targetId}
          repoCwd={repoCwd}
          worktree={deletingItem?.worktree ?? null}
          threadCount={deletingItem?.threadCount ?? 0}
          hasRunningThread={deletingItem?.hasRunningThread ?? false}
          onDeleted={(wt) => {
            setDeletingItem(null);
            onWorktreeDeleted?.(wt);
          }}
        />
      )}
    </div>
  );
}
