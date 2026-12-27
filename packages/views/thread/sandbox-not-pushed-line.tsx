import * as React from "react";
import { useApi, useSaveCloudSandbox, useWhoAmI, type CloudSandbox } from "@ton618/core";
import { Notice, NoticeAction, toast } from "@ton618/ui";
import { sentence } from "./cloud-problem";

/** How long before its date a sandbox gets a line again. The server only counts a look at a warning from then on. */
const WARN_BEFORE_MS = 72 * 3_600_000;

/** Its date is in the next days, or behind us. */
export function endsSoon(keepUntil: string | undefined, now = Date.now()): boolean {
  return Date.parse(keepUntil ?? "") - now <= WARN_BEFORE_MS;
}

/**
 * What this live sandbox has that is nowhere else. "waits": only its person can push it. "warn": a save failed, or files that are never saved, like .env, are only
 * here and the date is near. "quiet": such files, long before the date. "unproven": a save worked, but nothing shows that it was
 * everything, so the sandbox is never deleted by itself.
 */
export function unsavedWork(
  sandbox: Pick<CloudSandbox, "state" | "stateReason" | "keepUntil"> | null | undefined,
  now = Date.now(),
): "warn" | "waits" | "quiet" | "unproven" | null {
  if (!sandbox || !["running", "pausing", "paused", "resuming"].includes(sandbox.state)) return null;
  if (sandbox.stateReason === "not_pushed") return "warn";
  if (sandbox.stateReason === "waits_for_person") return "waits";
  if (sandbox.stateReason === "left_out") return endsSoon(sandbox.keepUntil, now) ? "warn" : "quiet";
  return sandbox.stateReason === "unproven" ? "unproven" : null;
}

/**
 * The sandbox that the line under the last turn is about. `recent`: the thread's newest ones. A lost one stays the
 * subject until something runs in the next: opening the thread already starts that one.
 */
export function idleSandboxOf(live: CloudSandbox | null | undefined, recent: readonly CloudSandbox[] = []): CloudSandbox | null {
  const before = recent.find((s) => s.id !== live?.id && s.state !== "failed");
  if (!live?.used && before?.workLost) return before;
  return live ?? recent[0] ?? null;
}

/** The date is behind us, and the sandbox is still there. */
export function isPastDate(keepUntil: string | undefined, now = Date.now()): boolean {
  return Date.parse(keepUntil ?? "") <= now;
}

/** Tells the server once that the sandbox's own person had this warning on the screen. */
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

/** The warning that work is only in the sandbox: why, and how long it is safe there (TON-377, TON-362). */
export function SandboxNotPushedLine({
  sandbox,
  className,
}: {
  sandbox: CloudSandbox;
  className?: string;
}): React.JSX.Element {
  const refused = /^not pushed: /i.test(sandbox.error ?? "");
  const leftOut = sandbox.stateReason === "left_out";
  const why = (sandbox.error ?? "").replace(/^not (pushed|saved): /i, "");
  const until = keptUntil(sandbox.keepUntil);
  const paused = sandbox.state === "paused";
  const line = React.useRef<HTMLDivElement>(null);
  useReportSeen(sandbox, line);
  return (
    <div ref={line} data-slot="sandbox-not-pushed" className={className}>
      <Notice>
        {leftOut ? "Files are only in this sandbox" : refused || !why ? "Work in the sandbox isn't pushed" : "Work in the sandbox isn't saved"}.{" "}
        {why && `${why.charAt(0).toUpperCase()}${why.slice(1)}${leftOut ? " can't be saved" : ""}. `}
        {isPastDate(sandbox.keepUntil)
          ? "It is still there, but can be deleted soon. "
          : until && `The sandbox ${paused ? "is paused and " : ""}keeps ${leftOut ? "them" : "the work"} at least until ${until}. `}
        {paused || leftOut
          ? "The next message in Cloud goes on in it and keeps it longer."
          : refused && "Take the file out of the commits, or push the branch yourself if the file may be public."}
      </Notice>
    </div>
  );
}

/**
 * Only the person themself can push this work (TON-505). Nothing failed, so the line is quiet, but it says all that a warning
 * says: what isn't pushed, from when the sandbox can be deleted, and how to keep the work. Their look counts as the warning.
 */
export function SandboxWaitsLine({ sandbox, className }: { sandbox: CloudSandbox; className?: string }): React.JSX.Element {
  const line = React.useRef<HTMLDivElement>(null);
  useReportSeen(sandbox, line);
  const me = useWhoAmI().data?.userId;
  const save = useSaveCloudSandbox();
  const theirs = Boolean(me && me === sandbox.ownerUserId);
  const until = isPastDate(sandbox.keepUntil) ? "" : keptUntil(sandbox.keepUntil);
  const why = (sandbox.error || "Work in this sandbox waits for its owner").replace(/\bin it\b/, "in this sandbox");
  return (
    <div ref={line} data-slot="sandbox-waits" className={className}>
      <Notice
        tone="neutral"
        action={
          theirs && (
            <NoticeAction
              disabled={save.isPending}
              onClick={() =>
                save.mutate(
                  { id: sandbox.id, threadId: sandbox.threadId },
                  { onSuccess: () => toast.success("Saved"), onError: (e) => toast.error(e.message) },
                )
              }
            >
              {save.isPending ? "Saving" : "Save"}
            </NoticeAction>
          )
        }
      >
        {sentence(why)} {until ? `From ${until} the sandbox can be deleted, with everything in it that isn't pushed.` : "The sandbox can be deleted soon, with everything in it that isn't pushed."}{" "}
        {theirs ? "Send a message or save it to keep the work." : "A message from its owner keeps the work."}
        {sandbox.roomRunsOut && " There is little room left for sandboxes here, so please don't wait long."}
      </Notice>
    </div>
  );
}

/** The provider lost a used sandbox: says what is gone. */
export function SandboxWorkLostLine({ savedAt, className }: { savedAt?: string; className?: string }): React.JSX.Element {
  const saved = keptUntil(savedAt);
  return (
    <div data-slot="sandbox-work-lost" className={className}>
      <Notice>
        The sandbox was lost.{" "}
        {saved
          ? `Its work was last saved on ${saved}. Everything that wasn't saved then is gone. `
          : "Its work was never saved and is gone. "}
        The next message runs in a fresh one.
      </Notice>
    </div>
  );
}

/** "Dec 29, 14:02" in the reader's time zone. */
export function keptUntil(iso: string | undefined): string {
  const at = new Date(iso ?? "");
  if (Number.isNaN(at.getTime())) return "";
  const day = at.toLocaleDateString("en-US", { month: "short", day: "numeric" });
  return `${day}, ${at.toLocaleTimeString("en-US", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })}`;
}
