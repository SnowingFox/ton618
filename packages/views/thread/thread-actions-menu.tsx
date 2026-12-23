import * as React from "react";
import {
  Archive,
  ArchiveRestore,
  Check,
  Cloud,
  Copy,
  Crown,
  FileDiff,
  FolderGit2,
  FolderTree,
  Forward,
  Hexagon,
  Laptop,
  Lock,
  Mail,
  MailOpen,
  Minimize2,
  MonitorSmartphone,
  MoreHorizontal,
  PanelRightClose,
  PanelRightOpen,
  Pencil,
  Pin,
  PinOff,
  Server,
  Trash2,
  Users,
} from "lucide-react";
import {
  isWorkstream,
  useSetThreadUnread,
  useTargets,
  useThreadAccess,
  useUpdateCaptain,
  useUpdateThread,
  useWorkstream,
  type ExecutionTarget,
  type Project,
  type PullRequestInfo,
  type Thread,
} from "@ton618/core";
import { Pressable,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuHint,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  LarkLogo,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
  useMenuShortcuts,
} from "@ton618/ui";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { clearedUnreadThisVisit, markedUnreadThisVisit } from "./keep-unread";
import { threadRoutePath, useNavigation } from "../navigation";
import { useProjectPlaces } from "../projects/use-project-places";
import type { DiffChangeStats, ThreadUsageTotals } from "./thread-metrics";
import { ThreadSharePopover } from "./thread-share-popover";
import {
  ThreadUsagePopover,
  type SubagentUsageItem,
} from "./thread-usage-popover";
import { WorkstreamHeaderPeople } from "../workstreams/workstream-header-people";
import { WorkstreamLarkGroupDialog } from "../workstreams/workstream-lark-dialog";

export type { SubagentUsageItem };

export interface ThreadTopBarActionsProps {
  thread?: Thread;
  /** Known from the route before `thread` loads so captain headers never flash a usage skeleton. */
  isCaptain?: boolean;
  project?: Project;
  /** PRs opened for this thread's branch or created during the thread. */
  pullRequests?: readonly PullRequestInfo[];
  usage: ThreadUsageTotals;
  /** Captain usage of this thread alone (the crew rows add up to `usage`). */
  ownUsage?: ThreadUsageTotals;
  usageLoading?: boolean;
  subagentUsage?: readonly SubagentUsageItem[];
  diffStats: DiffChangeStats;
  isStreaming: boolean;
  fileTreeOpen?: boolean;
  hasWorkspaceFiles?: boolean;
  onToggleFileTree?: () => void;
  workspacePanelOpen?: boolean;
  workspacePanelAttention?: boolean;
  onToggleWorkspacePanel?: () => void;
  onRename: () => void;
  onPinToggle: () => void;
  onPromoteToCaptain: () => void;
  onCompact: () => void;
  onOpenChanges: () => void;
  onArchiveToggle: () => void;
  onDelete: () => void;
  /** Open the Share popover on mount (screenshots, deep links). */
  shareOpen?: boolean;
}

/**
 * Right-side TopBar actions:
 * compact token + USD cost popover (`4.7M $0.39`) on regular threads, member avatars on
 * workstreams, `...` overflow menu (including Share) for thread operations, and the right
 * workspace panel toggle.
 */
export function ThreadTopBarActions({
  thread,
  isCaptain,
  project,
  usage,
  ownUsage,
  usageLoading,
  subagentUsage,
  diffStats,
  isStreaming,
  hasWorkspaceFiles,
  onToggleFileTree,
  workspacePanelOpen = false,
  workspacePanelAttention = false,
  onToggleWorkspacePanel,
  onRename,
  onPinToggle,
  onPromoteToCaptain,
  onCompact,
  onOpenChanges,
  onArchiveToggle,
  onDelete,
  shareOpen,
}: ThreadTopBarActionsProps): React.JSX.Element {
  const handleCopyLink = async () => {
    if (!thread) return;
    const path = threadRoutePath(thread);
    const url = typeof window !== "undefined" ? `${window.location.origin}${path}` : path;
    if (await copyText(url)) {
      toast.success(
        isWorkstream(thread)
          ? "Copied workstream link"
          : thread.isCaptain
            ? "Copied captain link"
            : "Copied thread link",
      );
    }
  };

  const handleCopyId = async () => {
    if (!thread) return;
    if (await copyText(thread.id)) {
      toast.success("Copied thread ID");
    }
  };

  const workstream = isWorkstream(thread);
  const captain = Boolean(isCaptain ?? thread?.isCaptain);

  return (
    <div className="flex items-center gap-1">
      {/* Workstreams place member avatars here; all captains (personal + workstream) move usage to the composer footer (TON-240, TON-318). */}
      {workstream && thread ? (
        <WorkstreamHeaderPeople workstreamId={thread.id} />
      ) : !captain ? (
        <ThreadUsagePopover
          thread={thread}
          usage={usage}
          ownUsage={ownUsage}
          usageLoading={usageLoading}
          subagents={subagentUsage}
        />
      ) : null}

      {/* Overflow thread operations menu (`...`), including Share (TON-170, TON-318) */}
      {thread && (
        <ThreadOverflowMenu
          key={thread.id}
          thread={thread}
          project={project}
          diffStats={diffStats}
          isStreaming={isStreaming}
          hasWorkspaceFiles={hasWorkspaceFiles}
          onToggleFileTree={onToggleFileTree}
          onRename={onRename}
          onPinToggle={onPinToggle}
          onPromoteToCaptain={onPromoteToCaptain}
          onCompact={onCompact}
          onOpenChanges={onOpenChanges}
          onArchiveToggle={onArchiveToggle}
          onDelete={onDelete}
          onCopyLink={handleCopyLink}
          onCopyId={handleCopyId}
          shareOpen={shareOpen}
        />
      )}

      {/* Persistent right workspace panel toggle (`Overview | Issues | Files | Setup`) */}
      {onToggleWorkspacePanel && (
        <Tooltip>
          <TooltipTrigger
            render={
              <Pressable
                type="button"
                onClick={onToggleWorkspacePanel}
                aria-pressed={workspacePanelOpen}
                aria-label={
                  workspacePanelOpen
                    ? "Hide workspace panel"
                    : "Show workspace panel"
                }
                data-slot="workspace-panel-toggle"
                className={cn(
                  "relative inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md outline-none transition-colors",
                  workspacePanelOpen
                    ? "bg-secondary text-foreground"
                    : "text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
                )}
              />
            }
          >
            {workspacePanelOpen ? (
              <PanelRightClose className="size-4" />
            ) : (
              <PanelRightOpen className="size-4" />
            )}
            {workspacePanelAttention && !workspacePanelOpen && (
              <span
                aria-hidden="true"
                className="absolute top-1 right-1 size-1.5 rounded-full bg-foreground ring-2 ring-panel"
              />
            )}
          </TooltipTrigger>
          <TooltipContent side="bottom">
            {workspacePanelOpen
              ? "Hide workspace panel (⌘⇧B)"
              : "Show workspace panel (⌘⇧B)"}
          </TooltipContent>
        </Tooltip>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* ⋯ menu (TON-170, Capy ref-2)                                                */
/* -------------------------------------------------------------------------- */

interface ThreadOverflowMenuProps {
  thread: Thread;
  project?: Project;
  diffStats: DiffChangeStats;
  isStreaming: boolean;
  hasWorkspaceFiles?: boolean;
  onToggleFileTree?: () => void;
  onRename: () => void;
  onPinToggle: () => void;
  onPromoteToCaptain: () => void;
  onCompact: () => void;
  onOpenChanges: () => void;
  onArchiveToggle: () => void;
  onDelete: () => void;
  onCopyLink: () => void;
  onCopyId: () => void;
  shareOpen?: boolean;
}

/** Devices a thread can move to: my devices and SSH hosts (cloud machines are not targets here). */
export function movableDevices(targets: readonly ExecutionTarget[]): ExecutionTarget[] {
  return targets.filter((t) => !t.machineId && (t.kind === "local" || t.kind === "ssh"));
}

export interface ThreadOverflowMenuItemsProps
  extends Omit<ThreadOverflowMenuProps, "shareOpen"> {
  onToggleUnread: () => void;
  onOpenShare: () => void;
  onOpenLarkDialog: () => void;
  showWorkstreamLarkItem: boolean;
  boundLarkId: string;
  boundLarkName: string;
}

/**
 * Menu rows inside the header `...` menu, in Capy's order (TON-170, TON-318): Move to a device ›,
 * Lark group (workstreams), Captain settings (captains), Pin, Mark as unread (U), Share, Copy link,
 * then the thread's own tools, a separator, Archive (A). Items hide when the caller may not do them.
 */
export function ThreadOverflowMenuItems({
  thread,
  project,
  diffStats,
  isStreaming,
  hasWorkspaceFiles,
  onToggleFileTree,
  onRename,
  onPinToggle,
  onPromoteToCaptain,
  onCompact,
  onOpenChanges,
  onArchiveToggle,
  onDelete,
  onCopyLink,
  onCopyId,
  onToggleUnread,
  onOpenShare,
  onOpenLarkDialog,
  showWorkstreamLarkItem,
  boundLarkId,
  boundLarkName,
}: ThreadOverflowMenuItemsProps): React.JSX.Element {
  const nav = useNavigation();
  // TON-116: read-only viewers keep Share / Mark unread / Copy / Open; write actions hide.
  const access = useThreadAccess(thread);
  const isPrivate = thread.visibility === "private";

  return (
    <>
      {access.canEdit && !thread.parentThreadId && (
        <MoveToDeviceSub thread={thread} isStreaming={isStreaming} />
      )}
      {showWorkstreamLarkItem && (
        <DropdownMenuItem
          data-slot="workstream-lark-menu-item"
          onClick={onOpenLarkDialog}
        >
          <LarkLogo size={14} className="shrink-0" aria-hidden="true" />
          <span className="min-w-0 truncate">
            {boundLarkId ? `Lark group: ${boundLarkName}` : "Bind a Lark group…"}
          </span>
        </DropdownMenuItem>
      )}
      {thread.isCaptain && access.canEdit && (
        <DropdownMenuItem
          data-slot="captain-settings-item"
          onClick={() => openCaptainSettings(thread.id)}
        >
          <Hexagon />
          <span>Captain settings</span>
        </DropdownMenuItem>
      )}
      {access.canEdit && (
        <DropdownMenuItem onClick={onPinToggle}>
          {thread.pinned ? <PinOff /> : <Pin />}
          <span>{thread.pinned ? "Unpin" : "Pin"}</span>
        </DropdownMenuItem>
      )}
      <DropdownMenuItem onClick={onToggleUnread} data-slot="mark-unread-item">
        {thread.unread ? <MailOpen /> : <Mail />}
        <span>{thread.unread ? "Mark as read" : "Mark as unread"}</span>
        <DropdownMenuShortcut>U</DropdownMenuShortcut>
      </DropdownMenuItem>
      <DropdownMenuItem onClick={onOpenShare} data-slot="thread-share-menu-item">
        {isPrivate ? <Lock /> : <Users />}
        <span>Share</span>
        <DropdownMenuHint>{isPrivate ? "Private" : "Workspace"}</DropdownMenuHint>
      </DropdownMenuItem>
      <DropdownMenuItem onClick={onCopyLink}>
        <Forward />
        <span>Copy link</span>
      </DropdownMenuItem>

      {!thread.isCaptain && (
        <>
          <DropdownMenuSeparator />
          {access.canEdit && (
            <DropdownMenuItem onClick={onRename}>
              <Pencil />
              <span>Rename</span>
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onClick={onOpenChanges}>
            <FileDiff />
            <span className="flex-1">Review changes</span>
            {diffStats.fileCount > 0 && (
              <DropdownMenuShortcut>{diffStats.fileCount}</DropdownMenuShortcut>
            )}
          </DropdownMenuItem>
          {hasWorkspaceFiles && onToggleFileTree && (
            <DropdownMenuItem onClick={onToggleFileTree}>
              <FolderTree />
              <span>Browse files</span>
            </DropdownMenuItem>
          )}
          {access.canEdit && (
            <DropdownMenuItem onClick={onCompact} disabled={isStreaming}>
              <Minimize2 />
              <span>Compact context</span>
            </DropdownMenuItem>
          )}
          {project && (
            <DropdownMenuItem onClick={() => nav.push(`/projects/${project.id}`)}>
              <FolderGit2 />
              <span className="truncate">Open {project.name}</span>
            </DropdownMenuItem>
          )}
          {access.canEdit && (
            <DropdownMenuItem onClick={onPromoteToCaptain}>
              <Crown />
              <span>Promote to Captain</span>
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onClick={onCopyId}>
            <Copy />
            <span>Copy thread ID</span>
          </DropdownMenuItem>
        </>
      )}

      {(access.canArchive || (access.canDelete && !thread.isCaptain)) && <DropdownMenuSeparator />}
      {access.canArchive && (
        <DropdownMenuItem onClick={onArchiveToggle}>
          {thread.archived ? <ArchiveRestore /> : <Archive />}
          <span>{thread.archived ? "Unarchive" : "Archive"}</span>
          <DropdownMenuShortcut>A</DropdownMenuShortcut>
        </DropdownMenuItem>
      )}
      {!thread.isCaptain && access.canDelete && (
        <DropdownMenuItem variant="destructive" onClick={onDelete}>
          <Trash2 />
          <span>Delete thread</span>
        </DropdownMenuItem>
      )}
    </>
  );
}

/**
 * The thread / captain ⋯ menu, in Capy's order: Move to a device ›, Captain settings (captains),
 * Pin, Mark as unread (U), Share, Copy link, then the thread's own tools, a separator, Archive (A).
 * U and A work while the menu is open. Items hide when the caller may not do them (TON-116).
 */
function ThreadOverflowMenu({
  thread,
  project,
  diffStats,
  isStreaming,
  hasWorkspaceFiles,
  onToggleFileTree,
  onRename,
  onPinToggle,
  onPromoteToCaptain,
  onCompact,
  onOpenChanges,
  onArchiveToggle,
  onDelete,
  onCopyLink,
  onCopyId,
  shareOpen,
}: ThreadOverflowMenuProps): React.JSX.Element {
  // TON-116: read-only viewers keep copy/open/share actions; everything that changes the thread hides.
  const access = useThreadAccess(thread);
  const workstream = isWorkstream(thread);
  const wsQuery = useWorkstream(workstream ? thread.id : undefined, {
    enabled: workstream,
    staleTime: 10_000,
  });
  const triggerRef = React.useRef<HTMLButtonElement>(null);
  const [open, setOpen] = React.useState(false);
  const [sharePanelOpen, setSharePanelOpen] = React.useState(Boolean(shareOpen));
  const [larkDialogOpen, setLarkDialogOpen] = React.useState(false);
  const setUnread = useSetThreadUnread();

  React.useEffect(() => {
    if (shareOpen) setSharePanelOpen(true);
  }, [shareOpen]);

  const handleMenuOpenChange = (nextOpen: boolean) => {
    setOpen(nextOpen);
    if (nextOpen) setSharePanelOpen(false);
  };

  const boundLarkId = wsQuery.data?.chat?.externalChatId?.trim() ?? "";
  const boundLarkName = wsQuery.data?.chat?.name?.trim() || boundLarkId;
  const showWorkstreamLarkItem =
    workstream &&
    wsQuery.data?.chat?.available !== false &&
    (Boolean(boundLarkId) || Boolean(wsQuery.data?.canManageMembers ?? access.canEdit));

  const toggleUnread = () => {
    const unread = !thread.unread;
    if (unread) markedUnreadThisVisit(thread.id);
    else clearedUnreadThisVisit(thread.id);
    setUnread.mutate(
      { id: thread.id, unread },
      {
        onSuccess: (res) => toast.success(res.unread ? "Marked as unread" : "Marked as read"),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  useMenuShortcuts(
    open,
    [
      { key: "u", run: toggleUnread },
      { key: "a", run: onArchiveToggle, disabled: !access.canArchive },
    ],
    () => setOpen(false),
  );

  return (
    <>
      <DropdownMenu open={open} onOpenChange={handleMenuOpenChange}>
        <DropdownMenuTrigger
          ref={triggerRef}
          render={
            <Pressable
              type="button"
              aria-label="Thread actions"
              data-slot="thread-actions-trigger"
              data-share-open={sharePanelOpen || undefined}
              className={cn(
                "inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary aria-expanded:text-foreground",
                sharePanelOpen && "bg-secondary text-foreground",
              )}
            />
          }
        >
          <MoreHorizontal className="size-4" />
        </DropdownMenuTrigger>
        <DropdownMenuContent
          side="bottom"
          align="end"
          className="w-56"
          data-slot="thread-actions-menu"
          finalFocus={sharePanelOpen || larkDialogOpen ? false : undefined}
        >
          <ThreadOverflowMenuItems
            thread={thread}
            project={project}
            diffStats={diffStats}
            isStreaming={isStreaming}
            hasWorkspaceFiles={hasWorkspaceFiles}
            onToggleFileTree={onToggleFileTree}
            onRename={onRename}
            onPinToggle={onPinToggle}
            onPromoteToCaptain={onPromoteToCaptain}
            onCompact={onCompact}
            onOpenChanges={onOpenChanges}
            onArchiveToggle={onArchiveToggle}
            onDelete={onDelete}
            onCopyLink={onCopyLink}
            onCopyId={onCopyId}
            onToggleUnread={toggleUnread}
            onOpenShare={() => setSharePanelOpen(true)}
            onOpenLarkDialog={() => setLarkDialogOpen(true)}
            showWorkstreamLarkItem={showWorkstreamLarkItem}
            boundLarkId={boundLarkId}
            boundLarkName={boundLarkName}
          />
        </DropdownMenuContent>
      </DropdownMenu>

      <ThreadSharePopover
        thread={thread}
        open={sharePanelOpen}
        onOpenChange={setSharePanelOpen}
        anchor={triggerRef}
        finalFocus={open ? false : triggerRef}
      />

      {workstream && (
        <WorkstreamLarkGroupDialog
          workstreamId={thread.id}
          workstreamName={thread.title || "Workstream"}
          open={larkDialogOpen}
          onOpenChange={setLarkDialogOpen}
        />
      )}
    </>
  );
}

/**
 * Move to a device ›: the caller's devices and SSH hosts, the current one checked. Picking one
 * moves the thread (PATCH targetId; a captain moves through its own update so its crew config is
 * untouched). Disabled while a turn runs (the server refuses with thread_running too).
 */
function MoveToDeviceSub({ thread, isStreaming }: { thread: Thread; isStreaming: boolean }): React.JSX.Element {
  const targetsQuery = useTargets();
  const updateThread = useUpdateThread();
  const updateCaptain = useUpdateCaptain();
  const devices = movableDevices(targetsQuery.data ?? []);
  const { problemAt } = useProjectPlaces(thread.projectId);
  const stays = devices.map(problemAt).find(Boolean);
  const pending = updateThread.isPending || updateCaptain.isPending;

  const move = (t: ExecutionTarget) => {
    if (t.id === thread.targetId || pending) return;
    const done = {
      onSuccess: () => toast.success(`Moved to ${t.name}`),
      onError: (err: Error) => toast.error(err.message),
    };
    if (thread.isCaptain) updateCaptain.mutate({ id: thread.id, patch: { targetId: t.id } }, done);
    else updateThread.mutate({ id: thread.id, patch: { targetId: t.id } }, done);
  };

  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger data-slot="move-to-device-item" disabled={isStreaming}>
        <MonitorSmartphone />
        <span className="flex-1">Move to a device</span>
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="w-56">
        {isStreaming ? (
          <DropdownMenuLabel>Wait for the turn to finish</DropdownMenuLabel>
        ) : targetsQuery.isLoading ? (
          <DropdownMenuLabel>Loading devices…</DropdownMenuLabel>
        ) : devices.length === 0 ? (
          <DropdownMenuLabel>No devices yet</DropdownMenuLabel>
        ) : (
          devices.map((t) => {
            const current = t.id === thread.targetId;
            const Icon = t.kind === "ssh" ? Server : Laptop;
            return (
              <DropdownMenuItem key={t.id} onClick={() => move(t)} disabled={!current && (t.status !== "online" || Boolean(problemAt(t)))}>
                <Icon />
                <span className="min-w-0 flex-1 truncate">{t.name}</span>
                {current ? (
                  <Check className="size-3.5 text-foreground" />
                ) : t.status !== "online" ? (
                  <DropdownMenuShortcut>Offline</DropdownMenuShortcut>
                ) : null}
              </DropdownMenuItem>
            );
          })
        )}
        {stays && !isStreaming && <DropdownMenuLabel data-slot="move-stays" className="whitespace-normal">{stays}.</DropdownMenuLabel>}
        {thread.isCaptain && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => openCaptainSettings(thread.id, "environment")}>
              <Cloud />
              <span>Cloud and crew settings</span>
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  );
}
