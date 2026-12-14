import * as React from "react";
import { AlertCircle, Check, ShieldOff } from "lucide-react";
import {
  useEnableTargetBypassPermissions,
  type EnableBypassPermissionsResult,
} from "@ton618/core";
import { toast } from "@ton618/ui";

const BYPASS_FAILURE_RE =
  /bypasspermissions mode is disabled|disablebypasspermissionsmode|skipdangerousmodepermissionprompt|background-bypass-unconsented|dangerously-skip-permissions.*(cannot be used|disabled|not allowed|denied|refused|prompt)|danger-full-access.*(disabled|not allowed|disallowed|denied|policy|requirements)/i;

export function isBypassPermissionError(code?: string, message?: string): boolean {
  if (code === "bypass_permissions_disabled") return true;
  return Boolean(message && BYPASS_FAILURE_RE.test(message));
}

/**
 * Friendly recovery card when dangerous skip-permissions (`bypassPermissions` /
 * `--dangerously-skip-permissions`) was rejected or blocked on a local machine.
 * Offers one-click auto-enable plus clear manual instructions when blocked by
 * project or managed settings.
 */
export function BypassPermissionNotice({
  targetId,
  cwd,
  message,
  isCloud = false,
}: {
  targetId?: string;
  cwd?: string;
  message?: string;
  /** The turn ran on a cloud machine: no local settings or terminal steps apply there. */
  isCloud?: boolean;
}): React.JSX.Element {
  const enableBypass = useEnableTargetBypassPermissions();
  const [result, setResult] = React.useState<EnableBypassPermissionsResult | null>(null);

  const handleEnable = () => {
    if (!targetId) return;
    enableBypass.mutate(
      { targetId, cwd },
      {
        onSuccess: (res) => {
          setResult(res);
          if (res.enabled) {
            toast.success("Enabled Skip permissions in Claude settings — send your next turn to continue");
          } else if (res.stillBlockedBy) {
            toast.error(`Still blocked by ${res.stillBlockedBy} settings`);
          }
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const enabled = Boolean(result?.enabled);

  return (
    <div
      data-slot="bypass-permission-notice"
      className="mx-[var(--ui-tool-call-card-outdent)] flex items-start gap-2.5 rounded-xl border border-border-1 bg-destructive-soft/30 px-3.5 py-2.5 text-caption"
    >
      {enabled ? (
        <Check className="mt-0.5 size-4 shrink-0 text-success" />
      ) : (
        <AlertCircle className="mt-0.5 size-4 shrink-0 text-destructive" />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <span className={enabled ? "font-medium text-foreground" : "font-medium text-destructive"}>
          {enabled
            ? "Skip permissions enabled"
            : "Dangerous skip-permissions is blocked on this machine"}
        </span>
        {enabled ? (
          <p className="text-foreground/85">
            Updated{" "}
            <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px]">
              {result?.configPath || "~/.claude/settings.json"}
            </code>{" "}
            with{" "}
            <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px]">
              skipDangerousModePermissionPrompt: true
            </code>
            . You can retry your message now.
          </p>
        ) : (
          <>
            <p className="text-foreground/85">
              Cloud machines enable{" "}
              <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px]">
                --dangerously-skip-permissions
              </code>{" "}
              automatically. On a local machine, Claude Code requires{" "}
              <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px]">
                &quot;skipDangerousModePermissionPrompt&quot;: true
              </code>{" "}
              in{" "}
              <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px]">
                ~/.claude/settings.json
              </code>{" "}
              and no{" "}
              <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px]">
                permissions.disableBypassPermissionsMode
              </code>{" "}
              restriction.
            </p>
            {result?.stillBlockedBy && (
              <p className="text-destructive">
                Still blocked by {result.stillBlockedBy} settings at{" "}
                <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px] text-foreground">
                  {result.blockedPath || "~/.claude/settings.json"}
                </code>
                . Remove{" "}
                <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px] text-foreground">
                  permissions.disableBypassPermissionsMode
                </code>{" "}
                there
                {isCloud ? (
                  "."
                ) : (
                  <>
                    {" "}(or run{" "}
                    <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px] text-foreground">
                      claude --dangerously-skip-permissions
                    </code>{" "}
                    once in a terminal to confirm).
                  </>
                )}
              </p>
            )}
            {message && (
              <span className="text-micro whitespace-pre-wrap break-words text-muted-foreground-2">
                {message}
              </span>
            )}
            {targetId && (
              <div className="mt-0.5 flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  disabled={enableBypass.isPending}
                  onClick={handleEnable}
                  data-slot="enable-bypass-permissions-btn"
                  className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md bg-primary px-2.5 text-[12px] font-medium text-primary-foreground outline-none transition-colors hover:bg-primary/90 disabled:opacity-50"
                >
                  <ShieldOff className="size-3.5" />
                  <span>
                    {enableBypass.isPending
                      ? "Enabling…"
                      : "Enable Skip Permissions"}
                  </span>
                </button>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
