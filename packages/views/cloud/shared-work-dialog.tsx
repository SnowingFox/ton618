import * as React from "react";
import { isThreadRefusal, useCloudEndQuestion, useKillCloudSandbox, useSharedWorkRefusal, type SharedWorkRefusal } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, toast } from "@ton618/ui";
import { CAPTAIN_CHANGED, useAgreedCaptain } from "../captains/agreed-captain";
import { onDeletionStart } from "../common/deletion-attempt";
import { deletionNotice } from "../common/deletion-notices";
import { useNavigation } from "../navigation";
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

function SharedWorkDialog({ refusal: { work, what, name: title, agreed, retry, open, at, problem: refused }, onClose }: { refusal: SharedWorkRefusal; onClose: () => void }): React.JSX.Element {
  const [problem, setProblem] = React.useState(refused ?? "");
  const [doing, setDoing] = React.useState<"save" | "end" | null>(null);
  const end = useKillCloudSandbox();
  const { asked, reading, ask, clear } = useCloudEndQuestion({ id: work.sandboxId }, (e) => {
    setProblem(e.message);
    if (isThreadRefusal(e)) deletionNotice("error", e.message); // this dialog goes with the sandbox
  });
  const busy = doing !== null || end.isPending;
  // Not every deletion says its name here. So it closes, also while it saves, when the person leaves the page or deletes something else.
  const { pathname } = useNavigation();
  const page = React.useRef(pathname);
  const close = React.useRef(onClose);
  close.current = onClose;
  React.useEffect(() => {
    if (page.current !== pathname) close.current();
  }, [pathname]);
  React.useEffect(() => onDeletionStart(() => close.current()), []);
  // Not while something runs: then its answer says what happened, and the next step looks at the captain itself.
  const now = useAgreedCaptain(open && !busy ? agreed : undefined, (why) => {
    onClose();
    if (why === "changed") deletionNotice("message", CAPTAIN_CHANGED);
  });
  const name = now?.title ?? title;
  const onError = (e: Error) => {
    clear();
    setProblem(e.message);
  };
  /** Stays open until the answer: another refusal takes the place of this one, and is a new dialog. */
  const deleteAgain = async (by: "save" | "end") => {
    setDoing(by);
    await retry(by === "save", at);
    setDoing(null);
    onClose();
  };
  return (
    <Dialog open={open} onOpenChange={(next) => !next && !busy && onClose()}>
      <DialogContent forceBackdrop className="sm:max-w-[420px]" data-slot="shared-work-dialog">
        <DialogTitle className="pr-6">Save the shared sandbox first</DialogTitle>
        <DialogDescription>
          Work of {work.threads === 1 ? "1 thread" : `${work.threads} threads`} is only in a sandbox that several threads share. After {name ?? `the ${what}`} is deleted, nobody could get it out of there, so nothing was deleted.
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
                  toast.success("Sandbox ended");
                  void deleteAgain("end");
                },
                onError,
              });
              else void ask();
            }}
          >
            {end.isPending || doing === "end" ? "Ending…" : asked ? "Confirm: end" : "End the sandbox"}
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={() => {
              setProblem("");
              clear();
              void deleteAgain("save");
            }}
          >
            {doing === "save" ? "Saving…" : `Save now, then delete the ${what}`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
