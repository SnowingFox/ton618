import * as React from "react";
import { useEnableTargetBypassPermissions, type EnableBypassPermissionsResult } from "@ton618/core";
import { Notice, NoticeAction, toast } from "@ton618/ui";
import { useThreadReadOnly } from "./thread-read-only";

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
export function BypassPermissionNotice({ targetId, cwd, message, onRetry, retrying = false }: {
  targetId?: string;
  cwd?: string;
  message?: string;
  /** Sends the turn again. Missing when it can't be, as for a message of another thread. */
  onRetry?: () => void;
  retrying?: boolean;
}): React.JSX.Element {
  const enable = useEnableTargetBypassPermissions();
  const readOnly = useThreadReadOnly();
  const [result, setResult] = React.useState<EnableBypassPermissionsResult | null>(null);
  // Somebody may have written to the thread before the setting is changed: then nothing is sent again.
  const retry = React.useRef(onRetry);
  retry.current = onRetry;

  const turnOn = () => {
    if (!targetId) return;
    enable.mutate(
      { targetId, cwd },
      {
        // Only while this line is on the page: Retry reads the settings of the composer that is open.
        onSuccess: (res) => {
          setResult(res);
          if (res.enabled) retry.current?.();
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

function Code({ children }: { children: string }): React.JSX.Element {
  return <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px] text-foreground">{children}</code>;
}
