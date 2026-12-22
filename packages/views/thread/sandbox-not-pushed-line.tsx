import * as React from "react";
import { useApi, useWhoAmI, type CloudSandbox } from "@ton618/core";
import { SetupErrorLine } from "./setup-environment-block";

/** A save or push of the work in this live sandbox failed, so the sandbox has the only copy. */
export function isSandboxNotPushed(sandbox: Pick<CloudSandbox, "state" | "stateReason"> | null | undefined): boolean {
  return sandbox?.stateReason === "not_pushed" && ["running", "pausing", "paused", "resuming"].includes(sandbox.state);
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

/** Its date has passed, but it is kept: a last save has no result yet, or its person was never told. */
export function isPastDate(keepUntil: string | undefined, now = Date.now()): boolean {
  return Date.parse(keepUntil ?? "") <= now;
}

/** What to do with a sandbox past its date: nothing new starts in it, and it is not deleted by itself. */
export const PAST_DATE = "It is kept past its date, but no new turn can start in it. End it to go on without that work.";

/**
 * Tells the server once that the sandbox's own person has seen, on the screen, that its work is not saved. Only after that,
 * and three days, may such work end at its date.
 */
function useReportSeen(sandbox: Pick<CloudSandbox, "id" | "ownerUserId" | "warned">, line: React.RefObject<HTMLElement | null>) {
  const api = useApi();
  const me = useWhoAmI().data?.userId;
  const { id, ownerUserId, warned } = sandbox;
  React.useEffect(() => {
    const el = line.current;
    if (!el || warned || !id || !me || me !== ownerUserId || typeof IntersectionObserver === "undefined") return;
    let onScreen = false;
    let sent = false;
    const report = () => {
      if (sent || !onScreen || document.visibilityState !== "visible") return;
      sent = true;
      api.cloudSandboxWarned(id).catch(() => {
        sent = false; // the next look tries again
      });
    };
    const io = new IntersectionObserver(
      (entries) => {
        onScreen = entries.at(-1)?.isIntersecting ?? false;
        report();
      },
      { threshold: 0.5 },
    );
    io.observe(el);
    document.addEventListener("visibilitychange", report);
    return () => {
      io.disconnect();
      document.removeEventListener("visibilitychange", report);
    };
  }, [api, id, line, me, ownerUserId, warned]);
}

/** Says why the work is only in the sandbox, and until when the sandbox is kept (TON-377, TON-362). */
export function SandboxNotPushedLine({
  sandbox,
  className,
}: {
  sandbox: Pick<CloudSandbox, "id" | "ownerUserId" | "warned" | "state" | "error" | "keepUntil">;
  className?: string;
}): React.JSX.Element {
  const refused = /^not pushed: /i.test(sandbox.error ?? "");
  const why = (sandbox.error ?? "").replace(/^not (pushed|saved): /i, "");
  const until = keptUntil(sandbox.keepUntil);
  const paused = sandbox.state === "paused";
  const past = isPastDate(sandbox.keepUntil);
  const line = React.useRef<HTMLDivElement>(null);
  useReportSeen(sandbox, line);
  return (
    <div ref={line} data-slot="sandbox-not-pushed" className={className}>
      <SetupErrorLine title={refused || !why ? "Work in the sandbox isn't pushed" : "Work in the sandbox isn't saved"} />
      <p className="pl-3 text-[13px] leading-[18px] break-words text-muted-foreground-2">
        {why && `${why.charAt(0).toUpperCase()}${why.slice(1)}. `}
        {past && PAST_DATE}
        {until &&
          !past &&
          (paused
            ? `The sandbox is paused and keeps the work until ${until}. `
            : `The sandbox and this work are deleted on ${until}, unless all of it is pushed before. `)}
        {past
          ? null
          : paused
            ? "The next message in Cloud wakes it."
            : refused && "Take the file out of the commits, or push the branch yourself if the file may be public."}
      </p>
    </div>
  );
}

/** The provider lost a used sandbox: says what is gone. */
export function SandboxWorkLostLine({ savedAt, className }: { savedAt?: string; className?: string }): React.JSX.Element {
  const saved = keptUntil(savedAt);
  return (
    <div data-slot="sandbox-work-lost" className={className}>
      <SetupErrorLine title="The sandbox was lost" />
      <p className="pl-3 text-[13px] leading-[18px] break-words text-muted-foreground-2">
        {saved
          ? `Its work was last saved on ${saved}. Everything that wasn't saved then is gone. `
          : "Its work was never saved and is gone. "}
        The next message runs in a fresh one.
      </p>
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
