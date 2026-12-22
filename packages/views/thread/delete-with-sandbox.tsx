import * as React from "react";
import { Ton618ApiError, useDeleteBot, useDeleteThread } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, toast } from "@ton618/ui";

/**
 * Deleting a thread or a captain also deletes its cloud sandbox. While that one was used, the server refuses
 * (`sandbox_has_work`), and one shared dialog asks whether the work in it may go too (TON-362).
 */
interface Question {
  what: "thread" | "captain";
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
  const remove = (id: string, onDeleted?: () => void) => {
    const run = (deleteSandbox: boolean) =>
      mutation.mutate(
        { id, deleteSandbox },
        {
          onSuccess: () => {
            toast.success(what === "thread" ? "Thread deleted" : "Captain deleted");
            onDeleted?.();
          },
          onError: (err) => {
            if (err instanceof Ton618ApiError && err.code === "sandbox_has_work") {
              ask({ what, deleteBoth: () => run(true) });
            } else {
              toast.error(err.message || `Couldn't delete the ${what}`);
            }
          },
        },
      );
    run(false);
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
  return (
    <Dialog open={current !== null} onOpenChange={(open) => !open && ask(null)}>
      <DialogContent forceBackdrop className="sm:max-w-[380px]" data-slot="delete-sandbox-dialog">
        <DialogTitle className="pr-6">Delete the {what} and its sandbox?</DialogTitle>
        <DialogDescription>
          The {what}'s cloud sandbox is deleted too, with all work in it that isn't pushed. This can't be undone.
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
            Delete both
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
