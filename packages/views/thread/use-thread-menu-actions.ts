import { isWorkstream, useSetThreadUnread, useUpdateThread, type Thread } from "@ton618/core";
import { copyText, toast } from "@ton618/ui";
import { undelivered } from "../common/undelivered-messages";
import { isPathnameForThread, useNavigation } from "../navigation";
import { useAfterAnswer } from "../navigation/page-at-click";
import { clearedUnreadThisVisit, markedUnreadThisVisit } from "./keep-unread";
import { threadLink } from "./thread-row-context-menu";

/** What the ⋯ menu does with a thread or a captain, wherever the menu is. */
export interface ThreadMenuActions {
  togglePin: () => void;
  toggleUnread: () => void;
  toggleArchive: () => void;
  copyLink: () => void;
  copyId: () => void;
}

export function threadNoun(thread: Pick<Thread, "isCaptain" | "captainKind">): "workstream" | "captain" | "thread" {
  return isWorkstream(thread) ? "workstream" : thread.isCaptain ? "captain" : "thread";
}

export function useThreadMenuActions(thread: Thread): ThreadMenuActions {
  const nav = useNavigation();
  const afterAnswer = useAfterAnswer();
  const update = useUpdateThread();
  const setUnread = useSetThreadUnread();
  const noun = threadNoun(thread);
  const onError = (err: Error) => toast.error(err.message);

  return {
    togglePin: () =>
      update.mutate(
        { id: thread.id, patch: { pinned: !thread.pinned } },
        { onSuccess: () => toast.success(`${thread.pinned ? "Unpinned" : "Pinned"} ${noun}`), onError },
      ),
    toggleUnread: () => {
      const unread = !thread.unread;
      // On the open thread the mark must survive the visit (see keep-unread).
      if (unread) markedUnreadThisVisit(thread.id);
      else clearedUnreadThisVisit(thread.id);
      setUnread.mutate(
        { id: thread.id, unread },
        { onSuccess: (res) => toast.success(res.unread ? "Marked as unread" : "Marked as read"), onError },
      );
    },
    toggleArchive: () => {
      const archived = !thread.archived;
      const open = isPathnameForThread(nav.pathname, thread.id);
      afterAnswer(
        update.mutateAsync({ id: thread.id, patch: { archived } }),
        {
          done: (onPage, updated) => {
            toast.success(`${noun[0]!.toUpperCase()}${noun.slice(1)} ${archived ? "archived" : "unarchived"}`, undelivered(updated));
            if (archived && open && onPage) nav.push("/new");
          },
          failed: onError,
        },
      );
    },
    copyLink: () => void copyText(threadLink(thread)).then((ok) => ok && toast.success(`Copied ${noun} link`)),
    copyId: () => void copyText(thread.id).then((ok) => ok && toast.success("Copied thread ID")),
  };
}
