import * as React from "react";
import { useApi, useSaveCloudSandbox, useWhoAmI, type CloudSandbox } from "@ton618/core";
import { Notice, NoticeAction, toast } from "@ton618/ui";
import { copyHint, workLine, type WorkLine } from "./sandbox-work-line-model";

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

/**
 * The line of a sandbox and its Save. A save counts as a use when it begins, which moves the date, and one line is only there
 * after the date. So the line that was pressed stays until the answer, and after a failure as long as its question is open.
 */
function useWorkLine(sandbox: CloudSandbox | null) {
  const save = useSaveCloudSandbox();
  const [asked, setAsked] = React.useState<{ id: string; line: WorkLine; failure?: number; failed: boolean } | null>(null);
  const mine = asked && asked.id === sandbox?.id ? asked : null;
  const pushing = Boolean(mine && !mine.failed && save.isPending); // another workspace lets go of a save without an answer
  const me = useWhoAmI().data?.userId;
  const said = (pushing && mine?.line) || workLine(sandbox, Date.now(), mine?.failed);
  const line = said && { ...said, action: me && me === sandbox?.ownerUserId ? said.action : undefined }; // only its person can press
  const press = () => {
    if (!sandbox || !line) return;
    const pressed = { id: sandbox.id, line, failure: sandbox.failure, failed: false };
    setAsked(pressed);
    save.mutate(
      { id: sandbox.id, threadId: sandbox.threadId },
      {
        onSuccess: () => {
          setAsked(null);
          toast.success("Pushed");
        },
        onError: (e) => {
          setAsked({ ...pressed, failed: true });
          toast.error(e.message);
        },
      },
    );
  };
  return {
    line,
    press,
    pushing,
    /** The kept line is about an earlier problem than the one that the sandbox has now. Nobody has seen that one yet. */
    outdated: pushing && mine?.failure !== sandbox?.failure,
    /** The room for the line is settled: it is known who looks, and no Save of theirs has failed. */
    settled: Boolean(me) && !mine?.failed,
  };
}

/** Work that is only in this sandbox: one short line and one button, nothing when there is none (TON-639). */
export function SandboxWorkLine({ sandbox, className }: { sandbox: CloudSandbox; className?: string }): React.JSX.Element | null {
  const { line, settled: _, ...rest } = useWorkLine(sandbox);
  return line ? <DrawnLine key={sandbox.id} sandbox={sandbox} line={line} {...rest} className={className} /> : null;
}

/**
 * The same line in the Cloud popover, or the one about the copy that goes back to a device (notCopied: why it isn't up to date).
 * An open popover doesn't grow by itself: a line that comes, changes its kind or needs more room than the first one waits for
 * the next time. Only the answer to a Save that failed gets its room, else it would look as if the Save had worked.
 */
export function PopoverWorkLine({ sandbox, notCopied }: { sandbox: CloudSandbox | null; notCopied?: string }): React.JSX.Element | null {
  const { line, settled, ...rest } = useWorkLine(sandbox);
  const kind = line ? "work" : notCopied ? "copy" : "";
  const [said, setSaid] = React.useState(kind);
  if (said && said !== kind) setSaid("");
  const box = React.useRef<HTMLDivElement>(null);
  const room = React.useRef({ height: 0, settled: false });
  const words = line ? `${line.text} ${line.action ?? ""}` : "";
  React.useLayoutEffect(() => {
    const needs = box.current?.offsetHeight ?? 0;
    // The button comes in the same moment as the name of who looks, so the line that settles it still gets its room.
    if (!settled || !room.current.settled) room.current = { height: needs, settled };
    if (needs > room.current.height) setSaid(""); // before anybody sees it
  }, [settled, words]);
  if (!said || said !== kind) return null;
  return (
    <div ref={box} data-slot="footer-sandbox-warning" className="border-b-[0.5px] border-border-1 px-3.5 py-2.5">
      {line && sandbox ? (
        <DrawnLine key={sandbox.id} sandbox={sandbox} line={line} {...rest} />
      ) : (
        <Notice tone="neutral" hint={copyHint(notCopied)}>The newest work isn't saved.</Notice>
      )}
    </div>
  );
}

function DrawnLine({ sandbox, line, pushing, outdated, press, className }: { sandbox: CloudSandbox; line: WorkLine; pushing: boolean; outdated: boolean; press: () => void; className?: string }): React.JSX.Element {
  const drawn = React.useRef<HTMLDivElement>(null);
  useReportSeen(outdated ? { ...sandbox, failure: 0 } : sandbox, drawn);
  return (
    <div ref={drawn} data-slot="sandbox-work-line" className={className}>
      <Notice
        tone="neutral"
        hint={line.hint}
        action={
          line.action && (
            <NoticeAction disabled={pushing || sandbox.busy} onClick={press}>
              {pushing ? "Pushing" : line.action}
            </NoticeAction>
          )
        }
      >
        {line.text}
      </Notice>
    </div>
  );
}
