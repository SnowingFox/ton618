import * as React from "react";
import { useCloudEndQuestion, useKillCloudSandbox, useSaveCloudSandbox, useSharedWorkRefusal, type SharedWorkRefusal, type SharedWorkUnsaved } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, toast } from "@ton618/ui";
import { EndSandboxWarning, endSeen } from "./end-sandbox-warning";

function whose({ threads, hidden }: SharedWorkUnsaved): string {
  const names = threads.map((t) => (t.title ? `"${t.title}"` : t.code || "a thread without a name"));
  if (hidden > 0) names.push(`${hidden} ${names.length > 0 ? "more" : "other"} thread${hidden === 1 ? "" : "s"}`);
  return names.length > 1 ? `${names.slice(0, -1).join(", ")} and ${names.at(-1)}` : (names[0] ?? "another thread");
}

/**
 * A deletion that would close a shared sandbox while work is only there is refused (TON-430). The person can save that work
 * now, or end the sandbox, and it is deleted then. Mounted once, in the app shell.
 */
export function SharedWorkDialogHost(): React.JSX.Element | null {
  const { refusal, close } = useSharedWorkRefusal();
  // Unmounted with the refusal: no text of it stays, and no late answer of its buttons deletes anything.
  return refusal && <SharedWorkDialog key={refusal.at} refusal={refusal} onClose={close} />;
}

function SharedWorkDialog({ refusal: { work, what, retry, open }, onClose }: { refusal: SharedWorkRefusal; onClose: () => void }): React.JSX.Element {
  const [problem, setProblem] = React.useState("");
  const save = useSaveCloudSandbox();
  const end = useKillCloudSandbox();
  const { asked, reading, ask, clear } = useCloudEndQuestion({ id: work.sandboxId }, (e) => setProblem(e.message));
  const busy = save.isPending || end.isPending;
  const goOn = (done: string) => {
    onClose();
    toast.success(done);
    retry();
  };
  const onError = (e: Error) => {
    clear();
    setProblem(e.message);
  };
  return (
    <Dialog open={open} onOpenChange={(next) => !next && !busy && onClose()}>
      <DialogContent forceBackdrop className="sm:max-w-[420px]" data-slot="shared-work-dialog">
        <DialogTitle className="pr-6">Save the shared sandbox first</DialogTitle>
        <DialogDescription>
          Work of {whose(work)} is only in a sandbox that several threads share. After the {what} is deleted, nobody could get it out of there, so nothing was deleted.
        </DialogDescription>
        {asked && <EndSandboxWarning sandbox={asked} className="text-sm" />}
        {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
        <DialogFooter>
          <Button
            variant="destructiveGhost"
            size="sm"
            disabled={busy || reading}
            onClick={() => {
              setProblem("");
              if (asked) end.mutate({ id: asked.id, seen: endSeen(asked) }, { onSuccess: () => goOn("Sandbox ended"), onError });
              else void ask();
            }}
          >
            {end.isPending ? "Ending…" : asked ? "Confirm: end" : "End the sandbox"}
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={() => {
              setProblem("");
              clear();
              save.mutate({ id: work.sandboxId }, { onSuccess: () => goOn("Everything in the sandbox is saved"), onError });
            }}
          >
            {save.isPending ? "Saving…" : `Save now, then delete the ${what}`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
