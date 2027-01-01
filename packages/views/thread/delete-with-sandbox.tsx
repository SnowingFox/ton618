import * as React from "react";
import { disksInUse, sameScope, sharedWorkUnsaved, useAskAboutSharedWork, useCore, useDeleteBot, useDeleteThread, type AgreedDeletion, type DeletionChoice, type UndeliveredMessages } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, toast } from "@ton618/ui";
import { agreementEnd, CAPTAIN_CHANGED, captainInCache, useAgreedCaptain } from "../captains/agreed-captain";
import { onDeletionStart, useStartDeletion, type DeletionAttempt } from "../common/deletion-attempt";
import { deletionNotice } from "../common/deletion-notices";
import { undelivered } from "../common/undelivered-messages";
import { useNavigation } from "../navigation";

/**
 * Deleting a thread or a captain also deletes its cloud sandbox. While that one was used, the server refuses
 * (`sandbox_has_work`), and one shared dialog asks whether the work in it may go too (TON-362).
 */
interface Question {
  what: "thread" | "captain";
  /** Its title, when the caller knew it. */
  name?: string;
  /** What the person agreed to in the question before this one. */
  agreed?: AgreedDeletion;
  /** How many cloud sandboxes with work would go too: a captain's integration threads have their own. */
  sandboxes: number;
  deleteBoth: () => void;
}

let question: Question | null = null;
const listeners = new Set<() => void>();

function ask(next: Question | null) {
  question = next;
  for (const l of listeners) l();
}
onDeletionStart(() => ask(null));

/** What a late answer says instead of asking. Without a name, the person may no longer see what it was. */
export function notDeletedText(what: string, attempt: DeletionAttempt, name?: string): string {
  return `${name ?? `The ${attempt.isLatest() ? "" : "other "}${what}`} wasn't deleted: work in its cloud sandbox isn't saved.`;
}

export function useDeleteAskingAboutSandbox(what: Question["what"]) {
  const thread = useDeleteThread();
  const captain = useDeleteBot();
  const mutation = what === "thread" ? thread : captain;
  const askAboutSharedWork = useAskAboutSharedWork();
  const start = useStartDeletion();
  const { queryClient } = useCore();
  /**
   * `onDeleted` hears whether the person is still on the page where they deleted it. Only then may it take them elsewhere.
   * `agreed`: what they were told about a captain. When that is no longer so, nothing is sent or asked any more.
   */
  const remove = (id: string, onDeleted?: (onPage: boolean) => void, agreed?: AgreedDeletion, title?: string) => {
    const stillHere = sameScope();
    const now = () => (agreed ? captainInCache(queryClient, id) : undefined);
    const ended = () => (agreed ? agreementEnd(agreed, now()) : null);
    const attempt = start();
    const mayAsk = () => attempt.isLatest() && attempt.isShown();
    // `from`: the refusal that the person acted on. Without it, this is their first try.
    const run = async (choice: DeletionChoice = {}, from?: number): Promise<void> => {
      if (!stillHere()) return;
      const before = ended();
      if (before === "changed") deletionNotice("message", CAPTAIN_CHANGED);
      if (before) return;
      let answer: UndeliveredMessages | undefined;
      try {
        answer = await mutation.mutateAsync({ id, ...choice });
      } catch (err) {
        if (!stillHere()) return;
        const used = disksInUse(err);
        const work = sharedWorkUnsaved(err);
        const text = (err as Error).message || `Couldn't delete the ${what}`;
        const why = work || used ? ended() : null;
        if (why === "changed") return deletionNotice("message", CAPTAIN_CHANGED);
        const name = why === "gone" ? undefined : (now()?.title ?? title); // gone: maybe no longer theirs to see
        let asked = false;
        if (why) {
          // nothing is left to ask about
        } else if (work) {
          asked = mayAsk() && askAboutSharedWork({ work, what, name, agreed, problem: choice.save ? text : undefined, retry: (save, at) => run({ ...choice, save }, at) }, from);
        } else if (used && mayAsk()) {
          // Asked again when something ran in between: the answer is about exactly these disks and uses.
          ask({ what, name, agreed, sandboxes: used.length, deleteBoth: () => void run({ ...choice, disks: used }) });
          asked = true;
        }
        if (!asked) deletionNotice("error", work || used ? notDeletedText(what, attempt, name) : text);
        return;
      }
      if (!stillHere()) return;
      toast.success(what === "thread" ? "Thread deleted" : "Captain deleted", undelivered(answer));
      onDeleted?.(attempt.isOpen());
    };
    void run();
  };
  return { remove, isPending: mutation.isPending };
}

/** Mounted once, in the app shell. */
export function DeleteSandboxDialogHost(): React.JSX.Element {
  const current = React.useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    () => question,
    () => question,
  );
  const { pathname } = useNavigation();
  React.useEffect(() => ask(null), [pathname]); // it doesn't say what it deletes, so it stays on the page that shows it
  const now = useAgreedCaptain(current?.agreed, (why) => {
    ask(null);
    if (why === "changed") deletionNotice("message", CAPTAIN_CHANGED);
  });
  // The text stays while the dialog closes.
  const last = React.useRef(current);
  if (current) last.current = { ...current, name: now?.title ?? current.name };
  const what = last.current?.what ?? "thread";
  const name = last.current?.name;
  const many = (last.current?.sandboxes ?? 1) > 1;
  return (
    <Dialog open={current !== null} onOpenChange={(open) => !open && ask(null)}>
      <DialogContent forceBackdrop className="sm:max-w-[380px]" data-slot="delete-sandbox-dialog">
        <DialogTitle className="pr-6 leading-tight">Delete {name ?? `the ${what}`} and its {many ? "sandboxes" : "sandbox"}?</DialogTitle>
        <DialogDescription>
          {many
            ? `${last.current?.sandboxes} cloud sandboxes of the ${what} and its threads are deleted too, with all work in them that isn't pushed.`
            : `The ${what}'s cloud sandbox is deleted too, with all work in it that isn't pushed.`}{" "}
          This can't be undone.
        </DialogDescription>
        <DialogFooter>
          <Button
            variant="destructive"
            size="sm"
            onClick={() => {
              current?.deleteBoth();
              ask(null);
            }}
          >
            {many ? "Delete all" : "Delete both"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
