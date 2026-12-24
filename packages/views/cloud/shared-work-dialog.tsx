import * as React from "react";
import { useCloudEndQuestion, useKillCloudSandbox, useSaveCloudSandbox, type SharedWorkUnsaved } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, toast } from "@ton618/ui";
import { EndSandboxWarning, endSeen } from "./end-sandbox-warning";

/**
 * A deletion that would close a shared sandbox while work is only there is refused (TON-430). The person can save that work
 * now, or end the sandbox, and then delete again.
 */
interface Refused {
  work: SharedWorkUnsaved;
  /** What they wanted to delete. */
  what: "thread" | "captain" | "project";
  retry: () => void;
}

let refused: Refused | null = null;
const listeners = new Set<() => void>();

export function askAboutSharedWork(next: Refused | null): void {
  refused = next;
  for (const l of listeners) l();
}

function whose({ threads, hidden }: SharedWorkUnsaved): string {
  const names = threads.map((t) => (t.title ? `"${t.title}"` : t.code || "a thread without a name"));
  if (hidden > 0) names.push(`${hidden} ${names.length > 0 ? "more" : "other"} thread${hidden === 1 ? "" : "s"}`);
  return names.length > 1 ? `${names.slice(0, -1).join(", ")} and ${names.at(-1)}` : (names[0] ?? "another thread");
}

/** Mounted once, in the app shell. */
export function SharedWorkDialogHost(): React.JSX.Element {
  const current = React.useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    () => refused,
    () => refused,
  );
  const last = React.useRef(current); // the text stays while the dialog closes
  if (current) last.current = current;
  const shown = last.current;
  const [problem, setProblem] = React.useState("");
  const save = useSaveCloudSandbox();
  const end = useKillCloudSandbox();
  const { asked, reading, ask, clear } = useCloudEndQuestion(current ? { id: current.work.sandboxId } : null, (e) => setProblem(e.message));
  const busy = save.isPending || end.isPending;
  const close = () => {
    clear();
    setProblem("");
    askAboutSharedWork(null);
  };
  const goOn = (done: string) => {
    const retry = current?.retry;
    close();
    toast.success(done);
    retry?.();
  };
  const onError = (e: Error) => {
    clear();
    setProblem(e.message);
  };
  return (
    <Dialog open={current !== null} onOpenChange={(open) => !open && !busy && close()}>
      <DialogContent forceBackdrop className="sm:max-w-[420px]" data-slot="shared-work-dialog">
        <DialogTitle className="pr-6">Save the shared sandbox first</DialogTitle>
        <DialogDescription>
          {shown && `Work of ${whose(shown.work)} is only in a sandbox that several threads share. After the ${shown.what} is deleted, nobody could get it out of there, so nothing was deleted.`}
        </DialogDescription>
        {asked && <EndSandboxWarning sandbox={asked} className="text-sm" />}
        {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
        <DialogFooter>
          <Button
            variant="destructiveGhost"
            size="sm"
            disabled={busy || reading}
            onClick={() => (asked ? end.mutate({ id: asked.id, seen: endSeen(asked) }, { onSuccess: () => goOn("Sandbox ended"), onError }) : void ask())}
          >
            {end.isPending ? "Ending…" : asked ? "Confirm: end" : "End the sandbox"}
          </Button>
          <Button
            size="sm"
            disabled={busy}
            onClick={() => {
              if (!current) return;
              setProblem("");
              clear();
              save.mutate({ id: current.work.sandboxId }, { onSuccess: () => goOn("Everything in the sandbox is saved"), onError });
            }}
          >
            {save.isPending ? "Saving…" : `Save now, then delete the ${shown?.what ?? "thread"}`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
