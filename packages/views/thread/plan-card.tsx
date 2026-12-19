import * as React from "react";
import {
  Check,
  CheckCircle2,
  Edit3,
  FileText,
  MessageSquareWarning,
  X,
} from "lucide-react";
import {
  useComposerStore,
  useDecidePlan,
  type PlanBlock,
  type PlanStatus,
} from "@ton618/core";
import { Badge, Button, Markdown, Textarea, cn, toast } from "@ton618/ui";
import { showPlanDecisionError } from "./plan-decision";
import {
  hasLeadingPlanToken,
  stripLeadingPlanToken,
} from "../composer/composer-logic";

export interface PlanCardProps {
  threadId: string;
  block: PlanBlock;
  className?: string;
}

function getPlanStatusBadge(status: PlanStatus): {
  label: string;
  variant: "default" | "secondary" | "outline" | "destructive";
  className?: string;
} {
  switch (status) {
    case "proposed":
      return {
        label: "Proposed",
        variant: "secondary",
        className: "bg-primary-soft text-primary-ink",
      };
    case "approved":
      return {
        label: "Approved",
        variant: "secondary",
        className: "bg-success/15 text-success",
      };
    case "edited_and_approved":
      return {
        label: "Edited & Approved",
        variant: "secondary",
        className: "bg-success/15 text-success",
      };
    case "changes_requested":
      return {
        label: "Changes Requested",
        variant: "secondary",
        className: "bg-secondary text-muted-foreground-1",
      };
    case "proceeding":
      return {
        label: "Proceeding",
        variant: "secondary",
        className: "bg-secondary text-muted-foreground-1",
      };
    case "superseded":
    default:
      return {
        label: "Superseded",
        variant: "outline",
        className: "text-muted-foreground-2",
      };
  }
}

export function PlanCard({
  threadId,
  block,
  className,
}: PlanCardProps): React.JSX.Element {
  const decidePlan = useDecidePlan();
  const [editing, setEditing] = React.useState(false);
  const [editedMarkdown, setEditedMarkdown] = React.useState(block.markdown);
  const [showFeedback, setShowFeedback] = React.useState(false);
  const [feedback, setFeedback] = React.useState("");

  const isProposed = block.status === "proposed";

  React.useEffect(() => {
    setEditedMarkdown(block.markdown);
    if (!isProposed) setEditing(false);
  }, [block.planId, block.markdown, isProposed]);

  const hasEdits = isProposed && editedMarkdown.trim() !== block.markdown.trim();
  const statusBadge = getPlanStatusBadge(block.status);

  const handleApprove = () => {
    const wasEdited = hasEdits;
    const composer = useComposerStore.getState();
    composer.setPlanMode(false);
    composer.setPermissionMode("bypassPermissions");
    const currentDraft = composer.draftsByThread[threadId] ?? "";
    if (hasLeadingPlanToken(currentDraft)) {
      const stripped = stripLeadingPlanToken(currentDraft);
      if (stripped.trim()) composer.setDraft(threadId, stripped);
      else composer.clearDraft(threadId);
    }
    decidePlan.mutate(
      {
        threadId,
        planId: block.planId,
        input: wasEdited
          ? {
              decision: "edit_and_approve",
              markdown: editedMarkdown,
              permissionMode: "bypassPermissions",
            }
          : {
              decision: "approve",
              permissionMode: "bypassPermissions",
            },
      },
      {
        onSuccess: () => {
          setEditing(false);
          setShowFeedback(false);
          toast.success(
            wasEdited ? "Plan updated & approved" : "Plan approved — implementing",
          );
        },
        onError: (err) => showPlanDecisionError(err),
      },
    );
  };

  const handleRequestChanges = () => {
    const trimmed = feedback.trim();
    if (!trimmed) {
      toast.error("Enter feedback describing the requested changes.");
      return;
    }
    decidePlan.mutate(
      {
        threadId,
        planId: block.planId,
        input: {
          decision: "request_changes",
          feedback: trimmed,
        },
      },
      {
        onSuccess: () => {
          setEditing(false);
          setEditedMarkdown(block.markdown);
          setShowFeedback(false);
          setFeedback("");
          toast.success("Requested changes to plan");
        },
        onError: (err) => showPlanDecisionError(err),
      },
    );
  };

  return (
    <div
      data-slot="plan-card"
      className={cn(
        "mx-[var(--ui-tool-call-card-outdent)] overflow-hidden rounded-[var(--radius-card)] border-[0.5px] bg-card text-card-foreground shadow-card",
        isProposed ? "border-border-2" : "border-card-hairline",
        className,
      )}
    >
      {/* Header */}
      <div className="flex items-center justify-between gap-2 border-b-[0.5px] border-border-1 px-3.5 py-2">
        <div className="flex min-w-0 items-center gap-2">
          <FileText className="size-4 shrink-0 text-primary-ink" />
          <span className="truncate text-label font-medium text-foreground">
            {block.title || "Implementation Plan"}
          </span>
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          {isProposed && (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => setEditing((v) => !v)}
            >
              {editing ? (
                <>
                  <X className="size-3" />
                  <span>Preview</span>
                </>
              ) : (
                <>
                  <Edit3 className="size-3" />
                  <span>Edit</span>
                </>
              )}
            </Button>
          )}
          <Badge variant={statusBadge.variant} className={statusBadge.className}>
            {statusBadge.label}
          </Badge>
        </div>
      </div>

      {/* Body */}
      <div className="px-4 py-3">
        {isProposed && editing ? (
          <Textarea
            value={editedMarkdown}
            onChange={(e) => setEditedMarkdown(e.target.value)}
            rows={12}
            className="min-h-[220px] font-mono text-caption leading-relaxed"
          />
        ) : (
          <div className="max-h-[480px] overflow-y-auto pr-1 text-[13.5px]">
            <Markdown mode="full">{isProposed ? editedMarkdown : block.markdown}</Markdown>
          </div>
        )}

        {block.feedback && (
          <div className="mt-3 rounded-lg border border-border-1 bg-section px-3 py-2 text-caption text-muted-foreground-1">
            <span className="font-medium text-foreground">Feedback: </span>
            {block.feedback}
          </div>
        )}
      </div>

      {/* Interactive decision footer when proposed */}
      {isProposed && (
        <div className="flex flex-col gap-2.5 border-t-[0.5px] border-border-1 px-3.5 py-2.5">
          {showFeedback && (
            <div className="flex flex-col gap-2">
              <Textarea
                rows={2}
                value={feedback}
                onChange={(e) => setFeedback(e.target.value)}
                placeholder="Tell the agent what to adjust in the plan…"
                autoFocus
              />
              <div className="flex items-center justify-end gap-1.5">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => setShowFeedback(false)}
                >
                  Cancel
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={decidePlan.isPending}
                  onClick={handleRequestChanges}
                >
                  Send feedback
                </Button>
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={decidePlan.isPending}
              onClick={() => setShowFeedback((v) => !v)}
            >
              <MessageSquareWarning className="size-3.5" />
              <span>Request Changes</span>
            </Button>

            <Button
              type="button"
              variant="primary"
              size="sm"
              disabled={decidePlan.isPending}
              onClick={handleApprove}
            >
              <CheckCircle2 className="size-3.5" />
              <span>
                {hasEdits ? "Save & Approve Plan" : "Approve & Implement"}
              </span>
            </Button>
          </div>
        </div>
      )}

      {!isProposed && block.status === "approved" && (
        <div className="flex items-center gap-1.5 border-t-[0.5px] border-border-1 px-3.5 py-2 text-caption text-muted-foreground-2">
          <Check className="size-3.5 text-success" />
          <span>Plan approved for implementation</span>
        </div>
      )}
    </div>
  );
}
