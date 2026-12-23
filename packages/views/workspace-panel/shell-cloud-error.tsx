import type * as React from "react";
import { Notice, NoticeAction } from "@ton618/ui";

/** The terminal of a sandbox that couldn't open or wake. */
export function ShellCloudError({ code, message, onRetry }: {
  code: string | null;
  message: string | null;
  /** Missing when the viewer can't open a terminal here. */
  onRetry?: () => void;
}): React.JSX.Element {
  // Written for people, and nothing broke: they may not open one, or not any more.
  const refused = code === "read_only" || code === "access_revoked";
  return (
    <div data-slot="shell-overlay" className="absolute inset-0 flex items-center justify-center">
      <Notice
        form="block"
        live
        tone={refused ? "neutral" : "error"}
        details={refused ? [] : [...(message ? [{ label: "Message", value: message }] : []), ...(code ? [{ label: "Code", value: code }] : [])]}
        action={onRetry && !refused ? <NoticeAction onClick={onRetry}>Try again</NoticeAction> : undefined}
      >
        {refused ? message : code === "wake_failed" ? "The sandbox couldn't wake." : "The terminal couldn't open."}
      </Notice>
    </div>
  );
}
