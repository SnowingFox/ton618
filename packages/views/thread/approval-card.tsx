import * as React from "react";
import { Check, ShieldAlert, ShieldCheck, X } from "lucide-react";
import {
  useDecideApproval,
  type ApprovalBlock,
  type ApprovalDecision,
} from "@ton618/core";
import { ApprovalStack, Badge, Button, cn, toast } from "@ton618/ui";

export interface ApprovalQueueProps {
  threadId: string;
  approvals: readonly ApprovalBlock[];
  className?: string;
}

function summarizeInput(input: Record<string, unknown>): string {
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
      : typeof input.path === "string"
        ? input.path
        : null;
  if (filePath) return filePath;

  try {
    return JSON.stringify(input, null, 2);
  } catch {
    return String(input);
  }
}

export function ApprovalQueue({
  threadId,
  approvals,
  className,
}: ApprovalQueueProps): React.JSX.Element | null {
  const decideApproval = useDecideApproval();
  const [busyId, setBusyId] = React.useState<string | null>(null);

  if (approvals.length === 0) return null;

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
        onSettled: () => setBusyId((curr) => (curr === item.approvalId ? null : curr)),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <ApprovalStack
      items={approvals}
      className={className}
      renderCard={(item, _idx, total) => {
        const preview = summarizeInput(item.input);
        const disabled = busyId === item.approvalId;

        return (
          <div
            data-slot="approval-card"
            className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card text-card-foreground shadow-card"
          >
            <div className="flex items-center justify-between gap-2 border-b-[0.5px] border-border-1 px-3.5 py-2">
              <div className="flex min-w-0 items-center gap-2">
                <ShieldAlert className="size-4 shrink-0 text-muted-foreground-1" />
                <span className="truncate text-label font-medium text-foreground">
                  Approve{" "}
                  <code className="rounded-sm bg-secondary px-1 py-0.5 font-mono text-caption">
                    {item.toolName}
                  </code>
                </span>
              </div>
              {total > 1 && (
                <Badge variant="secondary" className="tabular-nums">
                  1 of {total}
                </Badge>
              )}
            </div>

            <div className="flex flex-col gap-2 px-3.5 py-2.5">
              {item.reason && (
                <p className="text-caption text-muted-foreground-1">
                  {item.reason}
                </p>
              )}
              {preview && (
                <pre className="max-h-36 overflow-auto rounded-md border border-border-1 bg-section px-2.5 py-2 font-mono text-[12px] leading-relaxed whitespace-pre-wrap break-all text-foreground">
                  {preview}
                </pre>
              )}
            </div>

            <div className="flex flex-wrap items-center justify-end gap-1.5 border-t-[0.5px] border-border-1 px-3.5 py-2">
              <Button
                type="button"
                variant="destructiveGhost"
                size="sm"
                disabled={disabled}
                onClick={() => handleDecision(item, "deny")}
              >
                <X className="size-3.5" />
                <span>Deny</span>
              </Button>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={disabled}
                onClick={() => handleDecision(item, "approve_for_session")}
              >
                <ShieldCheck className="size-3.5" />
                <span>Allow for Session</span>
              </Button>
              <Button
                type="button"
                variant="primary"
                size="sm"
                disabled={disabled}
                onClick={() => handleDecision(item, "approve")}
              >
                <Check className="size-3.5" />
                <span>Approve</span>
              </Button>
            </div>
          </div>
        );
      }}
    />
  );
}

export function ResolvedApprovalPill({
  block,
}: {
  block: ApprovalBlock;
}): React.JSX.Element {
  const denied = block.status === "denied" || block.status === "expired";
  return (
    <div
      className={cn(
        "inline-flex min-h-6 items-center gap-1.5 text-[13px] leading-[18px]",
        denied ? "text-muted-foreground-1" : "text-muted-foreground-2",
      )}
    >
      {denied ? (
        <span className="size-1.5 shrink-0 rounded-full bg-destructive/80" />
      ) : (
        <Check className="size-3 shrink-0 text-muted-foreground-3" />
      )}
      <span>
        {block.status === "approved_for_session"
          ? `Allowed ${block.toolName} for session`
          : block.status === "approved"
            ? `Approved ${block.toolName}`
            : block.status === "expired"
              ? `Approval expired for ${block.toolName}`
              : `Denied ${block.toolName}`}
      </span>
    </div>
  );
}
