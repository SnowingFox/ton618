import * as React from "react";
import { Archive, ArchiveRestore, Forward, Mail, MailOpen, Pin, PinOff, Trash2 } from "lucide-react";
import { useSetThreadUnread, useThreadAccess, useUpdateThread, type Thread } from "@ton618/core";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuTrigger,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  copyText,
  toast,
  useMenuShortcuts,
} from "@ton618/ui";
import { clearedUnreadThisVisit, markedUnreadThisVisit } from "./keep-unread";
import { undelivered } from "../common/undelivered-messages";
import { threadRoutePath } from "../navigation";
import { useAfterAnswer } from "../navigation/page-at-click";

/** `/workstreams/<id>` for workstreams, `/captains/<id>` for captains, `/threads/<id>` otherwise, on this origin. */
export function threadLink(thread: Pick<Thread, "id" | "isCaptain" | "captainKind">): string {
  const path = threadRoutePath(thread);
  return typeof window !== "undefined" ? `${window.location.origin}${path}` : path;
}

/**
 * Right-click menu for a thread row (TON-170): the ⋯ menu's row actions (Pin, Mark as unread U,
 * Copy link, Archive A, Delete), so a row and the open thread behave the same. Items hide when
 * the caller may not do them (TON-116).
 */
export function ThreadRowContextMenu({
  thread,
  onDelete,
  onArchived,
  children,
}: {
  thread: Thread;
  onDelete?: (thread: Thread) => void;
  /** After archiving (e.g. leave the page when it was the open thread). `onPage`: the person is still on the page where they did it. */
  onArchived?: (onPage: boolean) => void;
  children: React.ReactElement<Record<string, unknown>>;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const access = useThreadAccess(thread);
  const update = useUpdateThread();
  const setUnread = useSetThreadUnread();
  const afterAnswer = useAfterAnswer();

  const togglePin = () =>
    update.mutate({ id: thread.id, patch: { pinned: !thread.pinned } }, { onError: (e) => toast.error(e.message) });
  const toggleUnread = () => {
    const unread = !thread.unread;
    // If this row is the open thread, the mark must survive the visit (see keep-unread).
    if (unread) markedUnreadThisVisit(thread.id);
    else clearedUnreadThisVisit(thread.id);
    setUnread.mutate({ id: thread.id, unread }, { onError: (e) => toast.error(e.message) });
  };
  const toggleArchive = () =>
    afterAnswer(update.mutateAsync({ id: thread.id, patch: { archived: !thread.archived } }), {
      done: (onPage, updated) => {
        toast.success(thread.archived ? "Restored" : "Archived", undelivered(updated));
        if (!thread.archived) onArchived?.(onPage);
      },
      failed: (e) => toast.error(e.message),
    });
  const copyLink = async () => {
    if (await copyText(threadLink(thread))) toast.success("Copied link");
  };

  useMenuShortcuts(
    open,
    [
      { key: "u", run: toggleUnread },
      { key: "a", run: toggleArchive, disabled: !access.canArchive },
    ],
    () => setOpen(false),
  );

  return (
    <ContextMenu open={open} onOpenChange={setOpen}>
      <ContextMenuTrigger render={children} />
      <ContextMenuContent className="w-52" data-slot="thread-row-context-menu">
        {access.canEdit && (
          <DropdownMenuItem onClick={togglePin}>
            {thread.pinned ? <PinOff /> : <Pin />}
            <span>{thread.pinned ? "Unpin" : "Pin"}</span>
          </DropdownMenuItem>
        )}
        <DropdownMenuItem onClick={toggleUnread}>
          {thread.unread ? <MailOpen /> : <Mail />}
          <span>{thread.unread ? "Mark as read" : "Mark as unread"}</span>
          <DropdownMenuShortcut>U</DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={copyLink}>
          <Forward />
          <span>Copy link</span>
        </DropdownMenuItem>
        {(access.canArchive || (access.canDelete && onDelete)) && <DropdownMenuSeparator />}
        {access.canArchive && (
          <DropdownMenuItem onClick={toggleArchive}>
            {thread.archived ? <ArchiveRestore /> : <Archive />}
            <span>{thread.archived ? "Unarchive" : "Archive"}</span>
            <DropdownMenuShortcut>A</DropdownMenuShortcut>
          </DropdownMenuItem>
        )}
        {access.canDelete && onDelete && !thread.isCaptain && (
          <DropdownMenuItem variant="destructive" onClick={() => onDelete(thread)}>
            <Trash2 />
            <span>Delete thread</span>
          </DropdownMenuItem>
        )}
      </ContextMenuContent>
    </ContextMenu>
  );
}
