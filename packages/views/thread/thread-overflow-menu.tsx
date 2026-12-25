import * as React from "react";
import {
  Archive,
  ArchiveRestore,
  Copy,
  Crown,
  FileDiff,
  FolderGit2,
  FolderTree,
  Forward,
  Hexagon,
  Lock,
  Mail,
  MailOpen,
  Minimize2,
  MoreHorizontal,
  Pencil,
  Pin,
  PinOff,
  Trash2,
  Users,
} from "lucide-react";
import { isWorkstream, useThreadAccess, useWorkstream, type Project, type Thread } from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuHint,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
  LarkLogo,
  Pressable,
  cn,
  useMenuShortcuts,
} from "@ton618/ui";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { askToDeleteCaptain } from "../captains/delete-captain-question";
import { useNavigation } from "../navigation";
import { WorkstreamLarkGroupDialog } from "../workstreams/workstream-lark-dialog";
import { MoveToDeviceSub } from "./move-to-device-menu";
import type { DiffChangeStats } from "./thread-metrics";
import { ThreadSharePopover } from "./thread-share-popover";
import { threadNoun, useThreadMenuActions, type ThreadMenuActions } from "./use-thread-menu-actions";

/** What only the page of an ordinary thread can do. A captain's menu has none of it. */
export interface ThreadMenuTools {
  project?: Project;
  diffStats: DiffChangeStats;
  hasWorkspaceFiles?: boolean;
  onToggleFileTree?: () => void;
  onRename: () => void;
  onPromoteToCaptain: () => void;
  onCompact: () => void;
  onOpenChanges: () => void;
  onDelete: () => void;
}

export interface ThreadOverflowMenuItemsProps {
  thread: Thread;
  isStreaming: boolean;
  tools?: ThreadMenuTools;
  actions: ThreadMenuActions;
  onOpenShare: () => void;
  /** A workstream's Lark group: its name, "" when none is bound yet. Undefined: no such row. */
  larkGroup?: string;
  onOpenLarkDialog: () => void;
}

/**
 * The rows of the `...` menu, in Capy's order (TON-170, TON-318): Move to a device ›, Lark group
 * (workstreams), Captain settings (captains), Pin, Mark as unread (U), Share, Copy link, then an ordinary
 * thread's own tools, a separator, Archive (A), Delete. Items hide when the caller may not do them.
 */
export function ThreadOverflowMenuItems({
  thread,
  isStreaming,
  tools,
  actions,
  onOpenShare,
  larkGroup,
  onOpenLarkDialog,
}: ThreadOverflowMenuItemsProps): React.JSX.Element {
  const nav = useNavigation();
  // TON-116: read-only viewers keep Share / Mark unread / Copy / Open; write actions hide.
  const access = useThreadAccess(thread);
  const isPrivate = thread.visibility === "private";
  const project = tools?.project;
  // A workstream belongs to its members too: it is deleted in its settings only.
  const canDelete = access.canDelete && (thread.isCaptain ? !isWorkstream(thread) : Boolean(tools));

  return (
    <>
      {access.canEdit && !thread.parentThreadId && (
        <MoveToDeviceSub thread={thread} isStreaming={isStreaming} />
      )}
      {larkGroup !== undefined && (
        <DropdownMenuItem data-slot="workstream-lark-menu-item" onClick={onOpenLarkDialog}>
          <LarkLogo size={14} className="shrink-0" aria-hidden="true" />
          <span className="min-w-0 truncate">{larkGroup ? `Lark group: ${larkGroup}` : "Bind a Lark group…"}</span>
        </DropdownMenuItem>
      )}
      {thread.isCaptain && access.canEdit && (
        <DropdownMenuItem data-slot="captain-settings-item" onClick={() => openCaptainSettings(thread.id)}>
          <Hexagon />
          <span>Captain settings</span>
        </DropdownMenuItem>
      )}
      {access.canEdit && (
        <DropdownMenuItem onClick={actions.togglePin}>
          {thread.pinned ? <PinOff /> : <Pin />}
          <span>{thread.pinned ? "Unpin" : "Pin"}</span>
        </DropdownMenuItem>
      )}
      <DropdownMenuItem onClick={actions.toggleUnread} data-slot="mark-unread-item">
        {thread.unread ? <MailOpen /> : <Mail />}
        <span>{thread.unread ? "Mark as read" : "Mark as unread"}</span>
        <DropdownMenuShortcut>U</DropdownMenuShortcut>
      </DropdownMenuItem>
      <DropdownMenuItem onClick={onOpenShare} data-slot="thread-share-menu-item">
        {isPrivate ? <Lock /> : <Users />}
        <span>Share</span>
        <DropdownMenuHint>{isPrivate ? "Private" : "Workspace"}</DropdownMenuHint>
      </DropdownMenuItem>
      <DropdownMenuItem onClick={actions.copyLink}>
        <Forward />
        <span>Copy link</span>
      </DropdownMenuItem>

      {!thread.isCaptain && tools && (
        <>
          <DropdownMenuSeparator />
          {access.canEdit && (
            <DropdownMenuItem onClick={tools.onRename}>
              <Pencil />
              <span>Rename</span>
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onClick={tools.onOpenChanges}>
            <FileDiff />
            <span className="flex-1">Review changes</span>
            {tools.diffStats.fileCount > 0 && (
              <DropdownMenuShortcut>{tools.diffStats.fileCount}</DropdownMenuShortcut>
            )}
          </DropdownMenuItem>
          {tools.hasWorkspaceFiles && tools.onToggleFileTree && (
            <DropdownMenuItem onClick={tools.onToggleFileTree}>
              <FolderTree />
              <span>Browse files</span>
            </DropdownMenuItem>
          )}
          {access.canEdit && (
            <DropdownMenuItem onClick={tools.onCompact} disabled={isStreaming}>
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
            <DropdownMenuItem onClick={tools.onPromoteToCaptain}>
              <Crown />
              <span>Promote to Captain</span>
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onClick={actions.copyId}>
            <Copy />
            <span>Copy thread ID</span>
          </DropdownMenuItem>
        </>
      )}

      {(access.canArchive || canDelete) && <DropdownMenuSeparator />}
      {access.canArchive && (
        <DropdownMenuItem onClick={actions.toggleArchive}>
          {thread.archived ? <ArchiveRestore /> : <Archive />}
          <span>{thread.archived ? "Unarchive" : "Archive"}</span>
          <DropdownMenuShortcut>A</DropdownMenuShortcut>
        </DropdownMenuItem>
      )}
      {canDelete && (
        <DropdownMenuItem
          variant="destructive"
          data-slot="delete-item"
          onClick={thread.isCaptain ? () => askToDeleteCaptain(thread) : tools?.onDelete}
        >
          <Trash2 />
          <span>Delete {threadNoun(thread)}</span>
        </DropdownMenuItem>
      )}
    </>
  );
}

export interface ThreadMenuHandle {
  /** Opens the menu at a point of the window: a right click on the row that the button belongs to. */
  openAt: (x: number, y: number) => void;
}

export interface ThreadOverflowMenuProps {
  thread: Thread;
  isStreaming: boolean;
  tools?: ThreadMenuTools;
  /** Open the Share popover on mount (screenshots, deep links). */
  shareOpen?: boolean;
  label?: string;
  triggerClassName?: string;
  ref?: React.Ref<ThreadMenuHandle>;
}

/**
 * The ⋯ button of a thread or captain with its menu, the Share popover and a workstream's Lark dialog. The top
 * bar of the page and the captain's row in the sidebar use this one (TON-498). U and A work while it is open.
 */
export function ThreadOverflowMenu({
  thread,
  isStreaming,
  tools,
  shareOpen,
  label = "Thread actions",
  triggerClassName,
  ref,
}: ThreadOverflowMenuProps): React.JSX.Element {
  // TON-116: read-only viewers keep copy/open/share actions; everything that changes the thread hides.
  const access = useThreadAccess(thread);
  const actions = useThreadMenuActions(thread);
  const workstream = isWorkstream(thread);
  const wsQuery = useWorkstream(workstream ? thread.id : undefined, {
    enabled: workstream,
    staleTime: 10_000,
  });
  const triggerRef = React.useRef<HTMLButtonElement>(null);
  const [open, setOpen] = React.useState(false);
  const [point, setPoint] = React.useState<{ x: number; y: number } | null>(null);
  const [sharePanelOpen, setSharePanelOpen] = React.useState(Boolean(shareOpen));
  const [larkDialogOpen, setLarkDialogOpen] = React.useState(false);

  React.useEffect(() => {
    if (shareOpen) setSharePanelOpen(true);
  }, [shareOpen]);

  const show = (at: { x: number; y: number } | null) => {
    setPoint(at);
    setSharePanelOpen(false);
    setOpen(true);
  };
  React.useImperativeHandle(ref, () => ({ openAt: (x, y) => show({ x, y }) }), []);
  const anchor = React.useMemo(
    () => (point ? { getBoundingClientRect: () => DOMRect.fromRect({ ...point, width: 0, height: 0 }) } : undefined),
    [point],
  );

  const chat = wsQuery.data?.chat;
  const boundLarkId = chat?.externalChatId?.trim() ?? "";
  const showLarkGroup =
    workstream && chat?.available !== false && (Boolean(boundLarkId) || Boolean(wsQuery.data?.canManageMembers ?? access.canEdit));

  useMenuShortcuts(
    open,
    [
      { key: "u", run: actions.toggleUnread },
      { key: "a", run: actions.toggleArchive, disabled: !access.canArchive },
    ],
    () => setOpen(false),
  );

  return (
    <>
      <DropdownMenu open={open} onOpenChange={(next) => (next ? show(null) : setOpen(false))}>
        <DropdownMenuTrigger
          ref={triggerRef}
          render={
            <Pressable
              type="button"
              aria-label={label}
              data-slot="thread-actions-trigger"
              data-share-open={sharePanelOpen || undefined}
              className={cn(
                "inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary aria-expanded:text-foreground",
                sharePanelOpen && "bg-secondary text-foreground",
                triggerClassName,
              )}
            />
          }
        >
          <MoreHorizontal className="size-4" />
        </DropdownMenuTrigger>
        <DropdownMenuContent
          side="bottom"
          align={point ? "start" : "end"}
          anchor={anchor}
          className="w-56"
          data-slot="thread-actions-menu"
          finalFocus={sharePanelOpen || larkDialogOpen ? false : triggerRef}
        >
          <ThreadOverflowMenuItems
            thread={thread}
            isStreaming={isStreaming}
            tools={tools}
            actions={actions}
            onOpenShare={() => setSharePanelOpen(true)}
            larkGroup={showLarkGroup ? chat?.name?.trim() || boundLarkId : undefined}
            onOpenLarkDialog={() => setLarkDialogOpen(true)}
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
