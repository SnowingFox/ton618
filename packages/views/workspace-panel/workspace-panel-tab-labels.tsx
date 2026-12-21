import * as React from "react";
import { CircleDot, CornerDownRight, FileCode2, GitFork, Globe, MessagesSquare, Workflow } from "lucide-react";
import {
  useFlow,
  useIssue,
  useSandboxPreview,
  useThread,
  useThreadLiveStatus,
  type Flow,
} from "@ton618/core";
import { DotGridLoader, Skeleton } from "@ton618/ui";
import { useWorkingSteps } from "./flow-live";
import { IssueTabLabelSkeleton } from "./issue-detail/issue-detail-skeleton";
import { IssueStatusIcon } from "./issue-primitives";
import { isLegacySideChatId, useSideChat } from "./side-chat-store";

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
        <DotGridLoader size={10} label="Working" className="shrink-0 text-foreground/75" />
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
  return <SideThreadTabLabel sideThreadId={sideId} />;
}

function SideThreadTabLabel({ sideThreadId }: { sideThreadId: string }): React.JSX.Element {
  const query = useThread(sideThreadId);
  const side = query.data?.thread;
  const live = useThreadLiveStatus(sideThreadId, side?.status);
  const working = Boolean(query.data?.liveActive) || live === "running";
  const title = side && side.title && side.title !== "New Thread" ? side.title : "Untitled thread";
  return (
    <span className="flex max-w-[160px] items-center gap-1.5" title={title}>
      {working ? (
        <DotGridLoader size={9} label="Working" className="shrink-0 text-foreground/75" />
      ) : side?.captainId && !side.parentThreadId ? (
        // A crew thread opened beside its captain (TON-349).
        <MessagesSquare className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      ) : (
        <GitFork className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      )}
      {side || !query.isLoading ? (
        <span
          key={title}
          data-slot="wtab-label"
          className="animate-crossfade-in max-w-[140px] truncate whitespace-nowrap"
        >
          {title}
        </span>
      ) : (
        <Skeleton className="h-3 w-20 rounded-sm" />
      )}
    </span>
  );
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
  return (
    <span className="flex max-w-[160px] items-center gap-1.5" title={label}>
      <Icon className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      <span data-slot="wtab-label" className="max-w-[140px] truncate whitespace-nowrap">
        {label}
      </span>
    </span>
  );
}
