import * as React from "react";
import { useEnableTargetBypassPermissions, useRetryLastTurn, type EnableBypassPermissionsResult } from "@ton618/core";
import { Notice, NoticeAction, toast } from "@ton618/ui";
import { useThreadReadOnly } from "./thread-read-only";
import { errorCode } from "./use-thread-send";

const BYPASS_FAILURE_RE =
  /bypasspermissions mode is disabled|disablebypasspermissionsmode|skipdangerousmodepermissionprompt|background-bypass-unconsented|dangerously-skip-permissions.*(cannot be used|disabled|not allowed|denied|refused|prompt)|danger-full-access.*(disabled|not allowed|disallowed|denied|policy|requirements)/i;

export function isBypassPermissionError(code?: string, message?: string): boolean {
  if (code === "bypass_permissions_disabled") return true;
  return Boolean(message && BYPASS_FAILURE_RE.test(message));
}

/**
 * The agent may not skip permissions on this computer, so the turn didn't run. "Turn on" changes the setting and sends the
 * message again by itself (TON-535). What still blocks it then is a second line: only the person can change that.
 */
export function BypassPermissionNotice({ threadId, turnId, targetId, cwd, message, onRetry, retrying: clicked = false }: {
  threadId: string;
  turnId: string;
  targetId?: string;
  cwd?: string;
  message?: string;
  /** Sends the turn again. Missing when it can't be, as for a message of another thread. */
  onRetry?: () => void;
  retrying?: boolean;
}): React.JSX.Element {
  const enable = useEnableTargetBypassPermissions();
  const again = useRetryLastTurn();
  const retrying = clicked || again.isPending;
  const readOnly = useThreadReadOnly();
  const [result, setResult] = React.useState<EnableBypassPermissionsResult | null>(null);
  // Somebody may have written to the thread before the setting is changed: then nothing is sent again.
  const retry = React.useRef(onRetry);
  retry.current = onRetry;

  const runAgain = () =>
    again.mutate({ threadId, turnId }, { onError: (err) => { if (!leavesItToThem(err)) toast.error(err.message); } });
  const turnOn = () => {
    if (!targetId) return;
    enable.mutate(
      { targetId, cwd },
      {
        // Only while this line is on the page. It may not have heard yet of what was sent on another one, so the server
        // decides whether this is still the last turn. If not, or on an older server, the line and a person's Retry stay.
        onSuccess: (res) => {
          setResult(res);
          if (res.enabled && retry.current) runAgain();
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const retryAction = onRetry && !readOnly && (
    <NoticeAction onClick={onRetry} disabled={retrying}>{retrying ? "Retrying" : "Retry"}</NoticeAction>
  );
  const details = message?.trim() ? [{ label: "Message", value: message.trim() }] : [];
  if (result?.enabled) {
    return (
      <Notice
        data-slot="bypass-permission-notice"
        tone="neutral"
        live
        action={retryAction}
      >
        {onRetry ? "Skip permissions is on" : "Skip permissions is on. Send a message to go on."}
      </Notice>
    );
  }
  return (
    <div data-slot="bypass-permission-notice" className="flex min-w-0 flex-col gap-1">
      <Notice
        hint="The agent works here without asking for each step. Turning it on changes the Claude settings on this computer."
        details={details}
        live={Boolean(onRetry)}
        action={
          !targetId ? retryAction : !readOnly && (
            <NoticeAction onClick={turnOn} disabled={enable.isPending}>{enable.isPending ? "Turning on" : "Turn on"}</NoticeAction>
          )
        }
      >
        Skip permissions is off on this computer
      </Notice>
      {result?.stillBlockedBy && (
        <p role="alert" className="min-w-0 pl-3.5 text-label break-words text-muted-foreground-1">
          The {result.stillBlockedBy} settings still block it. Take <Code>permissions.disableBypassPermissionsMode</Code> out of{" "}
          <Code>{result.blockedPath || "~/.claude/settings.json"}</Code>, then turn it on.
        </p>
      )}
    </div>
  );
}

/**
 * The page doesn't run the message again by itself: something newer is in the thread, the agent has worked in the turn, turns
 * are held, or the server is older. The line and Retry are there for the person, and the page has read the thread again.
 */
function leavesItToThem(err: Error): boolean {
  return ["not_last_turn", "turn_has_more", "turns_held"].includes(errorCode(err) ?? "") || [404, 405].includes((err as { status?: number }).status ?? 0);
}

function Code({ children }: { children: string }): React.JSX.Element {
  return <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px] text-foreground">{children}</code>;
}
