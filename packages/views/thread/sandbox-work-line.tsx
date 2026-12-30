import * as React from "react";
import { useApi, useSaveCloudSandbox, useWhoAmI, type CloudSandbox } from "@ton618/core";
import { Notice, NoticeAction, toast } from "@ton618/ui";
import { workLine } from "./sandbox-work-line-model";

/** Tells the server once that the sandbox's own person had this line on the screen. A line that isn't drawn is never reported. */
function useReportSeen(
  sandbox: Pick<CloudSandbox, "id" | "ownerUserId" | "warned" | "useCount" | "failure">,
  line: React.RefObject<HTMLElement | null>,
) {
  const api = useApi();
  const me = useWhoAmI().data?.userId;
  const { id, ownerUserId, warned, useCount: use = 0, failure = 0 } = sandbox;
  React.useEffect(() => {
    const el = line.current;
    if (!el || warned || !failure || !me || me !== ownerUserId || typeof IntersectionObserver === "undefined") return;
    let onScreen = false;
    let sent = false;
    const report = () => {
      if (sent || !onScreen || document.visibilityState !== "visible") return;
      sent = true;
      // It names what they saw: the look at an earlier problem says nothing about a later one.
      api.cloudSandboxWarned({ id, use, failure }).catch(() => {
        sent = false; // the next look tries again
      });
    };
    const io = new IntersectionObserver(
      (entries) => {
        onScreen = (entries.at(-1)?.intersectionRatio ?? 0) >= 0.5;
        report();
      },
      { threshold: [0, 0.5] },
    );
    io.observe(el);
    document.addEventListener("visibilitychange", report);
    return () => {
      io.disconnect();
      document.removeEventListener("visibilitychange", report);
    };
  }, [api, failure, id, line, me, ownerUserId, use, warned]);
}

/** Work that is only in this sandbox: one short line and one button, nothing when there is none (TON-639). */
export function SandboxWorkLine({ sandbox, className }: { sandbox: CloudSandbox; className?: string }): React.JSX.Element | null {
  const line = workLine(sandbox);
  // One line for the whole sandbox: a save counts as a use when it begins, and the button has to stay pressed and show its error.
  return line ? <DrawnLine key={sandbox.id} sandbox={sandbox} line={line} className={className} /> : null;
}

function DrawnLine({ sandbox, line, className }: { sandbox: CloudSandbox; line: NonNullable<ReturnType<typeof workLine>>; className?: string }): React.JSX.Element {
  const drawn = React.useRef<HTMLDivElement>(null);
  useReportSeen(sandbox, drawn);
  const me = useWhoAmI().data?.userId;
  const save = useSaveCloudSandbox();
  const theirs = Boolean(me && me === sandbox.ownerUserId);
  return (
    <div ref={drawn} data-slot="sandbox-work-line" className={className}>
      <Notice
        tone="neutral"
        hint={line.hint}
        action={
          theirs && line.action && (
            <NoticeAction
              disabled={save.isPending || sandbox.busy}
              onClick={() =>
                save.mutate(
                  { id: sandbox.id, threadId: sandbox.threadId },
                  { onSuccess: () => toast.success("Pushed"), onError: (e) => toast.error(e.message) },
                )
              }
            >
              {save.isPending ? "Pushing" : line.action}
            </NoticeAction>
          )
        }
      >
        {line.text}
      </Notice>
    </div>
  );
}
