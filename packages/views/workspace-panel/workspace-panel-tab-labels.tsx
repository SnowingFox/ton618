import * as React from "react";
import { CircleDot, CornerDownRight, FileCode2, Globe, Workflow } from "lucide-react";
import {
  useFlow,
  useIssue,
  useSandboxPreview,
  type Flow,
} from "@ton618/core";
import { DotGridLoader, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { useWorkingSteps } from "./flow-live";
import { IssueTabLabelSkeleton } from "./issue-detail/issue-detail-skeleton";
import { IssueStatusIcon } from "./issue-primitives";
import { isLegacySideChatId, useSideChat } from "./side-chat-store";
import { ThreadTabLabel } from "./thread-tab";

export function IssueTabLabel({
  issueIdOrCode,
  onResolved,
}: {
  issueIdOrCode: string;
  onResolved: (from: string, id: string) => void;
}): React.JSX.Element {
  const query = useIssue(issueIdOrCode);
  const issue = query.data?.issue;
  const resolvedId = issue?.id;
  React.useEffect(() => {
    if (resolvedId && resolvedId !== issueIdOrCode) onResolved(issueIdOrCode, resolvedId);
  }, [resolvedId, issueIdOrCode, onResolved]);
  if (!issue) {
    if (query.error) {
      return (
        <span className="flex items-center gap-1.5">
          <CircleDot className="size-3 shrink-0 text-muted-foreground-3" aria-hidden="true" />
          <span
            data-slot="wtab-label"
            className="max-w-[140px] truncate whitespace-nowrap text-muted-foreground-3"
          >
            Issue
          </span>
        </span>
      );
    }
    return <IssueTabLabelSkeleton />;
  }
  return (
    <span className="flex items-center gap-1.5" title={`${issue.code} ${issue.title}`}>
      <IssueStatusIcon
        status={
          issue.needsYou && issue.status !== "done" && issue.status !== "cancelled"
            ? "needs_you"
            : issue.status
        }
        size={12}
      />
      <span
        data-slot="wtab-label"
        className="max-w-[140px] truncate whitespace-nowrap font-mono tabular-nums"
      >
        {issue.code}
      </span>
    </span>
  );
}

export function FlowTabLabel({ flowIdOrCode }: { flowIdOrCode: string }): React.JSX.Element {
  const query = useFlow(flowIdOrCode);
  const flow = query.data?.flow;
  if (!flow) {
    if (query.error) {
      return (
        <span className="flex items-center gap-1.5">
          <Workflow className="size-3 shrink-0 text-muted-foreground-3" aria-hidden="true" />
          <span
            data-slot="wtab-label"
            className="max-w-[140px] truncate whitespace-nowrap text-muted-foreground-3"
          >
            Flow
          </span>
        </span>
      );
    }
    return <IssueTabLabelSkeleton />;
  }
  return <FlowTabLabelLoaded flow={flow} />;
}

function FlowTabLabelLoaded({ flow }: { flow: Flow }): React.JSX.Element {
  const working = useWorkingSteps(flow).size > 0 && flow.state === "active";
  return (
    <span className="flex items-center gap-1.5" title={`${flow.code} ${flow.title}`}>
      {working ? (
        <DotGridLoader size={9} label="Working" className="shrink-0 text-foreground/75" />
      ) : (
        <Workflow className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      )}
      <span
        data-slot="wtab-label"
        className="max-w-[140px] truncate whitespace-nowrap font-mono tabular-nums"
      >
        {flow.code}
      </span>
    </span>
  );
}

export function SideTabLabel({
  threadId,
  sideId,
}: {
  threadId: string;
  sideId: string;
}): React.JSX.Element {
  if (isLegacySideChatId(sideId)) {
    return <LegacySideChatTabLabel threadId={threadId} sideId={sideId} />;
  }
  return <ThreadTabLabel pageThreadId={threadId} threadId={sideId} />;
}

function LegacySideChatTabLabel({
  threadId,
  sideId,
}: {
  threadId: string;
  sideId: string;
}): React.JSX.Element {
  const chat = useSideChat(threadId, sideId);
  const title = chat?.title || "Side chat";
  const pending = chat?.messages.some((m) => m.status === "pending") ?? false;
  return (
    <span className="flex max-w-[150px] items-center gap-1.5" title={title}>
      {pending ? (
        <DotGridLoader size={9} label="Thinking" className="shrink-0 text-foreground/75" />
      ) : (
        <CornerDownRight className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      )}
      <span data-slot="wtab-label" className="max-w-[130px] truncate whitespace-nowrap">
        {title}
      </span>
    </span>
  );
}

export function PreviewTabLabel({ previewId }: { previewId: string }): React.JSX.Element {
  const query = useSandboxPreview(previewId);
  const preview = query.data;
  if (!preview) {
    if (query.error) {
      return (
        <span className="flex items-center gap-1.5">
          <Globe className="size-3 shrink-0 text-muted-foreground-3" aria-hidden="true" />
          <span
            data-slot="wtab-label"
            className="max-w-[140px] truncate whitespace-nowrap text-muted-foreground-3"
          >
            Preview
          </span>
        </span>
      );
    }
    return <IssueTabLabelSkeleton />;
  }
  const Icon = preview.kind === "html" ? FileCode2 : Globe;
  const label =
    preview.title ||
    (preview.kind === "html" ? preview.filePath?.split("/").pop() || "HTML" : `Port ${preview.port ?? ""}`);
  const fullName = preview.filePath?.split("/").pop() || label;
  return (
    <Tooltip>
      <TooltipTrigger
        delay={250}
        render={
          <span className="flex max-w-[160px] items-center gap-1.5">
            <Icon strokeWidth={1.75} className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
            <span
              data-slot="wtab-label"
              className={cn(
                "max-w-[140px] truncate whitespace-nowrap",
                preview.kind === "html" && "italic",
              )}
            >
              {label}
            </span>
          </span>
        }
      />
      <TooltipContent side="bottom" sideOffset={6}>{fullName}</TooltipContent>
    </Tooltip>
  );
}
