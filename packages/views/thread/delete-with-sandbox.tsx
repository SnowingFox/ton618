import * as React from "react";
import { disksInUse, sameScope, sharedWorkUnsaved, useAskAboutSharedWork, useDeleteBot, useDeleteThread, type DeletionChoice } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, toast } from "@ton618/ui";
import { useStillMounted } from "../common/use-still-mounted";

/**
 * Deleting a thread or a captain also deletes its cloud sandbox. While that one was used, the server refuses
 * (`sandbox_has_work`), and one shared dialog asks whether the work in it may go too (TON-362).
 */
interface Question {
  what: "thread" | "captain";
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

export function useDeleteAskingAboutSandbox(what: Question["what"]) {
  const thread = useDeleteThread();
  const captain = useDeleteBot();
  const mutation = what === "thread" ? thread : captain;
  const askAboutSharedWork = useAskAboutSharedWork();
  const mounted = useStillMounted();
  const remove = (id: string, onDeleted?: () => void) => {
    const stillHere = sameScope();
    // `from`: the refusal that the person acted on. Without it, this is their first try.
    const run = async (choice: DeletionChoice = {}, from?: number): Promise<void> => {
      if (!stillHere()) return;
      try {
        await mutation.mutateAsync({ id, ...choice });
      } catch (err) {
        if (!stillHere()) return;
        const used = disksInUse(err);
        const work = sharedWorkUnsaved(err);
        const text = (err as Error).message || `Couldn't delete the ${what}`;
        // A late answer asks nothing where the person is by now, and its text can name what they no longer see.
        const late = () => toast.error(`The ${what} wasn't deleted: work in its cloud sandbox isn't saved.`);
        if (from === undefined && !mounted() && (work || used)) late();
        else if (work) {
          if (!askAboutSharedWork({ work, what, problem: choice.save ? text : undefined, retry: (save, at) => run({ ...choice, save }, at) }, from)) late();
        } else if (used) {
          // Asked again when something ran in between: the answer is about exactly these disks and uses.
          if (question) late();
          else ask({ what, sandboxes: used.length, deleteBoth: () => void run({ ...choice, disks: used }) });
        } else toast.error(text);
        return;
      }
      if (!stillHere()) return;
      toast.success(what === "thread" ? "Thread deleted" : "Captain deleted");
      if (mounted()) onDeleted?.();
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
  // The text stays while the dialog closes.
  const last = React.useRef(current);
  if (current) last.current = current;
  const what = last.current?.what ?? "thread";
  const many = (last.current?.sandboxes ?? 1) > 1;
  return (
    <Dialog open={current !== null} onOpenChange={(open) => !open && ask(null)}>
      <DialogContent forceBackdrop className="sm:max-w-[380px]" data-slot="delete-sandbox-dialog">
        <DialogTitle className="pr-6">Delete the {what} and its {many ? "sandboxes" : "sandbox"}?</DialogTitle>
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
