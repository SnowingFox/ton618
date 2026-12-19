import * as React from "react";
import { Minus, ShieldOff } from "lucide-react";
import {
  useDecideApproval,
  useEnableTargetBypassPermissions,
  type ApprovalBlock,
  type ApprovalDecision,
} from "@galaxia/core";
import { ApprovalStack, cn, toast } from "@galaxia/ui";

export interface ApprovalTrayProps {
  threadId: string;
  targetId?: string;
  cwd?: string;
  approvals: readonly ApprovalBlock[];
  minimized: boolean;
  onMinimizedChange: (minimized: boolean) => void;
  className?: string;
}

function summarizeApprovalInput(input: Record<string, unknown>): string {
  const command =
    typeof input.command === "string"
      ? input.command
      : typeof input.cmd === "string"
        ? input.cmd
        : null;
  if (command) return command;

  const filePath =
    typeof input.file_path === "string"
      ? input.file_path
      : typeof input.filePath === "string"
        ? input.filePath
        : typeof input.path === "string"
          ? input.path
          : null;
  if (filePath) return filePath;

  const keys = Object.keys(input);
  if (keys.length === 0) return "";

  try {
    return JSON.stringify(input, null, 2);
  } catch {
    return String(input);
  }
}

/**
 * Floating `ApprovalTray` wrapped in `ApprovalStack` above the composer.
 * Restrained neutral card (zero harsh warning/red outlines), crisp monospace preview,
 * smooth card swap and stacked silhouette when multiple approvals queue up.
 */
export function ApprovalTray({
  threadId,
  targetId,
  cwd,
  approvals,
  minimized,
  onMinimizedChange,
  className,
}: ApprovalTrayProps): React.JSX.Element | null {
  const decideApproval = useDecideApproval();
  const enableBypass = useEnableTargetBypassPermissions();
  const [busyId, setBusyId] = React.useState<string | null>(null);

  if (minimized || approvals.length === 0) return null;

  const handleDecision = (
    item: ApprovalBlock,
    decision: ApprovalDecision,
  ) => {
    setBusyId(item.approvalId);
    decideApproval.mutate(
      {
        threadId,
        approvalId: item.approvalId,
        decision,
      },
      {
        onSettled: () => setBusyId(null),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <ApprovalStack
      items={approvals}
      className={className}
      renderCard={(item, _idx, total) => {
        const preview = summarizeApprovalInput(item.input);
        const disabled = busyId === item.approvalId;

        return (
          <div
            data-slot="approval-tray"
            className="rounded-2xl border-[0.5px] border-border-2 bg-card px-4 pt-3.5 pb-3 text-card-foreground shadow-composer"
          >
            {/* Header row */}
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-2">
                <span className="text-[12px] font-medium text-muted-foreground-2">
                  Approval Needed
                </span>
                <code className="truncate rounded-md bg-secondary px-1.5 py-0.5 font-mono text-[11.5px] font-medium text-foreground">
                  {item.toolName}
                </code>
                {total > 1 && (
                  <span className="text-[11px] text-muted-foreground-3 tabular-nums">
                    1 of {total}
                  </span>
                )}
              </div>

              <button
                type="button"
                onClick={() => onMinimizedChange(true)}
                aria-label="Minimize approval"
                className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
              >
                <Minus className="size-3.5" />
              </button>
            </div>

            {/* Reason + concise preview */}
            {item.reason && (
              <p className="mt-1.5 text-[13px] leading-snug text-muted-foreground-1">
                {item.reason}
              </p>
            )}

            {preview && (
              <pre
                style={{ fontFamily: "var(--font-terminal)" }}
                className="mt-2 max-h-28 overflow-auto rounded-lg border border-border-1 bg-section/50 px-3 py-2 text-[12px] leading-[17px] whitespace-pre-wrap break-all text-foreground"
              >
                {preview}
              </pre>
            )}

            {/* Action footer */}
            <div className="mt-3 flex flex-wrap items-center justify-between gap-1.5">
              {targetId && item.reason?.includes("Skip permissions was downgraded") ? (
                <button
                  type="button"
                  disabled={enableBypass.isPending}
                  onClick={() =>
                    enableBypass.mutate(
                      { targetId, cwd },
                      {
                        onSuccess: (res) => {
                          if (res.enabled) {
                            toast.success("Enabled Skip permissions for future turns");
                          } else if (res.blockedPath) {
                            toast.error(
                              `Blocked by ${res.stillBlockedBy} settings at ${res.blockedPath}`,
                            );
                          }
                        },
                        onError: (err) => toast.error(err.message),
                      },
                    )
                  }
                  className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-md px-2 text-[12px] font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground disabled:opacity-45"
                >
                  <ShieldOff className="size-3.5" />
                  <span>
                    {enableBypass.isPending ? "Enabling…" : "Enable Skip Permissions"}
                  </span>
                </button>
              ) : (
                <span />
              )}
              <div className="flex flex-wrap items-center justify-end gap-1.5">
                <button
                  type="button"
                  disabled={disabled}
                  onClick={() => handleDecision(item, "deny")}
                  className="inline-flex h-8 cursor-pointer items-center rounded-full px-3 text-[13px] font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-destructive-soft/45 hover:text-destructive disabled:opacity-45 focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  Deny
                </button>
                <button
                  type="button"
                  disabled={disabled}
                  onClick={() => handleDecision(item, "approve_for_session")}
                  className="inline-flex h-8 cursor-pointer items-center rounded-full px-3.5 text-[13px] font-medium text-muted-foreground-1 outline-none transition-colors duration-100 hover:bg-secondary hover:text-foreground disabled:opacity-45 focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  Allow for session
                </button>
                <button
                  type="button"
                  disabled={disabled}
                  onClick={() => handleDecision(item, "approve")}
                  className="inline-flex h-8 cursor-pointer items-center rounded-full border-[0.5px] border-border-3 bg-transparent px-4 text-[13px] font-medium text-foreground outline-none transition-colors duration-100 hover:bg-secondary disabled:opacity-45 focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  Allow
                </button>
              </div>
            </div>
          </div>
        );
      }}
    />
  );
}
