import type * as React from "react";
import { Notice, NoticeAction } from "@ton618/ui";

/** The terminal of a sandbox that couldn't open or wake. */
export function ShellCloudError({ code, message, onRetry }: {
  code: string | null;
  message: string | null;
  /** Missing when the viewer can't open a terminal here. */
  onRetry?: () => void;
}): React.JSX.Element {
  // Written for people, and nothing broke: they may not open one, or not any more, or this sandbox has none.
  const refused = ["read_only", "access_revoked", "no_terminal", "old_agent"].includes(code ?? "");
  const sleeping = code === "sandbox_sleeping";
  const calm = refused || sleeping;
  return (
    <div data-slot="shell-overlay" className="absolute inset-0 flex items-center justify-center">
      <Notice
        form="block"
        live
        tone={calm ? "neutral" : "error"}
        details={calm ? [] : [...(message ? [{ label: "Message", value: message }] : []), ...(code ? [{ label: "Code", value: code }] : [])]}
        action={onRetry && !refused ? <NoticeAction onClick={onRetry}>{sleeping ? "Wake" : "Try again"}</NoticeAction> : undefined}
      >
        {refused ? message : sleeping ? "The sandbox is asleep." : code === "wake_failed" ? "The sandbox couldn't wake." : "The terminal couldn't open."}
      </Notice>
    </div>
  );
}
