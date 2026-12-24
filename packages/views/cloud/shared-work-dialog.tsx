import * as React from "react";
import { useCloudEndQuestion, useKillCloudSandbox, useSharedWorkRefusal, type SharedWorkRefusal } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, toast } from "@ton618/ui";
import { EndSandboxWarning, endSeen } from "./end-sandbox-warning";

/**
 * A deletion that would close a shared sandbox while work is only there is refused (TON-430). The person can save that work
 * now, or end the sandbox, and it is deleted then. Mounted once, in the app shell.
 */
export function SharedWorkDialogHost(): React.JSX.Element | null {
  const { refusal, close } = useSharedWorkRefusal();
  // Unmounted with the refusal: no text of it stays, and no late answer of its buttons deletes anything.
  return refusal && <SharedWorkDialog key={refusal.at} refusal={refusal} onClose={() => close(refusal.at)} />;
}

function SharedWorkDialog({ refusal: { work, what, retry, open, problem: refused }, onClose }: { refusal: SharedWorkRefusal; onClose: () => void }): React.JSX.Element {
  const [problem, setProblem] = React.useState(refused ?? "");
  const [saving, setSaving] = React.useState(false);
  const end = useKillCloudSandbox();
  const { asked, reading, ask, clear } = useCloudEndQuestion({ id: work.sandboxId }, (e) => setProblem(e.message));
  const busy = saving || end.isPending;
  const onError = (e: Error) => {
    clear();
    setProblem(e.message);
  };
  return (
    <Dialog open={open} onOpenChange={(next) => !next && !busy && onClose()}>
      <DialogContent forceBackdrop className="sm:max-w-[420px]" data-slot="shared-work-dialog">
        <DialogTitle className="pr-6">Save the shared sandbox first</DialogTitle>
        <DialogDescription>
          Work of {work.threads === 1 ? "1 thread" : `${work.threads} threads`} is only in a sandbox that several threads share. After the {what} is deleted, nobody could get it out of there, so nothing was deleted.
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
              if (asked) end.mutate({ id: asked.id, seen: endSeen(asked) }, {
                onSuccess: () => {
                  onClose();
                  toast.success("Sandbox ended");
                  void retry(false);
                },
                onError,
              });
              else void ask();
            }}
          >
            {end.isPending ? "Ending…" : asked ? "Confirm: end" : "End the sandbox"}
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={async () => {
              setProblem("");
              clear();
              setSaving(true);
              await retry(true); // another refusal is a new dialog
              setSaving(false);
              onClose();
            }}
          >
            {saving ? "Saving…" : `Save now, then delete the ${what}`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
