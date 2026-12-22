import * as React from "react";
import {
  useProjects,
  useTargets,
  useThread,
  useThreadLiveStatus,
  type ExecutionTarget,
  type Issue,
} from "@ton618/core";
import {
  PreviewCard,
  PreviewCardContent,
  PreviewCardTrigger,
  cn,
} from "@ton618/ui";
import { threadRoutePath, useOptionalNavigation } from "../navigation";
import { INLINE_ENTITY_CHIP_CLASS } from "./entity-chip-styles";
import { useOpenThread } from "./open-thread-beside";
import { ThreadGlyph } from "./thread-glyph";
import {
  ThreadHoverCardBody,
  type ThreadHoverCardBodyProps,
} from "./thread-hover-card";
import {
  extractSubagentSummaries,
  getThreadCaptainKind,
  getThreadCode,
  getThreadId,
  getThreadIsCaptain,
  type ThreadReference,
} from "./thread-preview-model";

/** Keep the requested side (shift to stay visible), never jump to the side axis (TON-335). */
const HOVER_CARD_COLLISION = { side: "shift", align: "shift", fallbackAxisSide: "none" } as const;

export interface ThreadEntityChipProps {
  thread: ThreadReference;
  codeLabel?: string;
  /** Prose uses the short inline code. Rows and properties use neutral text. */
  variant?: "inline" | "reference" | "icon";
  /** A complete row can supply its own content and keep the same preview and navigation. */
  children?: React.ReactNode;
  linkProps?: Pick<
    React.ComponentProps<"a">,
    | "onClick"
    | "onMouseEnter"
    | "onMouseLeave"
    | "onFocus"
    | "onBlur"
    | "style"
  >;
  /** Omit the leading icon when the surrounding row already renders the thread glyph. */
  hideIcon?: boolean;
  issues?: readonly Issue[];
  projectName?: string;
  target?: ExecutionTarget;
  /** Only for a side effect of the click (closing a card): by default the link follows the one rule. */
  onNavigateThread?: (threadId: string, isCaptain?: boolean) => void;
  onSelectIssue?: (issue: Issue) => void;
  /** Extra section at the bottom of the hover card (a wake row's message, TON-168). */
  footer?: React.ReactNode;
  className?: string;
}

export function ThreadEntityChip({
  thread,
  codeLabel,
  variant = "inline",
  children,
  linkProps,
  hideIcon = false,
  issues,
  projectName,
  target,
  onNavigateThread,
  onSelectIssue,
  footer,
  className,
}: ThreadEntityChipProps): React.JSX.Element {
  const nav = useOptionalNavigation();
  const openThread = useOpenThread();
  const [open, setOpen] = React.useState(false);
  // The click opens the thread beside the page, so the pointer rests on this link: its card stays
  // away until the pointer comes back, or it would cover the links around it (TON-219).
  const clicked = React.useRef(false);

  const threadId = getThreadId(thread);
  const isCaptain = getThreadIsCaptain(thread);
  const captainKind = getThreadCaptainKind(thread);
  const liveStatus = useThreadLiveStatus(threadId, thread.status);
  const href = threadRoutePath({ id: threadId, isCaptain, captainKind });
  const displayCode = codeLabel?.trim() || thread.code?.trim();
  // A title without a TH code is still a named reference, even inside prose.
  const treatment =
    variant === "inline" && !displayCode ? "reference" : variant;
  const displayName =
    thread.title && thread.title !== displayCode ? thread.title : undefined;

  const handleNavigate = (e: React.MouseEvent) => {
    if (
      e.metaKey ||
      e.ctrlKey ||
      e.shiftKey ||
      e.altKey ||
      (!nav && !onNavigateThread)
    ) {
      return;
    }
    linkProps?.onClick?.(e as React.MouseEvent<HTMLAnchorElement>);
    e.preventDefault();
    e.stopPropagation();
    clicked.current = true;
    setOpen(false);
    if (onNavigateThread) {
      onNavigateThread(threadId, isCaptain);
    } else {
      openThread({ id: threadId, isCaptain, captainKind });
    }
  };

  return (
    <PreviewCard open={open} onOpenChange={(next) => setOpen(next && !clicked.current)}>
      <PreviewCardTrigger
        delay={220}
        closeDelay={160}
        render={
          <a
            {...linkProps}
            href={href}
            data-slot="thread-entity-chip"
            data-variant={treatment}
            data-thread-id={threadId}
            data-thread-status={liveStatus}
            aria-label={
              treatment === "icon"
                ? [displayCode, displayName].filter(Boolean).join(" ") ||
                  "Open thread"
                : undefined
            }
            onClick={handleNavigate}
            onMouseEnter={(e) => {
              clicked.current = false;
              linkProps?.onMouseEnter?.(e);
            }}
            onBlur={(e) => {
              clicked.current = false;
              linkProps?.onBlur?.(e);
            }}
            className={cn(
              children
                ? "outline-none hover:bg-secondary/50 focus-visible:bg-secondary/60"
                : treatment === "inline"
                  ? INLINE_ENTITY_CHIP_CLASS
                  : "inline-flex min-w-0 max-w-full cursor-pointer items-center gap-1 rounded-sm text-foreground no-underline outline-none hover:bg-secondary/70 focus-visible:bg-secondary",
              className,
            )}
          />
        }
      >
        {children ?? (
          <>
            {!hideIcon && (
              <ThreadGlyph
                threadId={threadId}
                status={thread.status}
                size={treatment === "icon" ? 14 : 12}
              />
            )}
            {treatment === "inline" ? (
              <span
                data-chip-label
                className="min-w-0 self-baseline truncate tabular-nums"
              >
                {displayCode}
              </span>
            ) : (
              treatment === "reference" && (
                <>
                  {displayCode && (
                    <span
                      data-thread-code
                      className="shrink-0 font-mono text-[0.92em] font-normal text-muted-foreground-2 tabular-nums"
                    >
                      {displayCode}
                    </span>
                  )}
                  {(displayName || !displayCode) && (
                    <span data-chip-label className="min-w-0 truncate">
                      {displayName || "Thread"}
                    </span>
                  )}
                </>
              )
            )}
          </>
        )}
      </PreviewCardTrigger>
      <PreviewCardContent
        side="top"
        align="start"
        sideOffset={8}
        // Grow in place when "Show more" opens the message (TON-335): never fall back to the
        // perpendicular axis, which threw the card to the right of its chip on a height change.
        collisionAvoidance={HOVER_CARD_COLLISION}
        className="w-[340px] overflow-hidden p-0 flat-overlay"
      >
        <ThreadPreview
          thread={thread}
          codeLabel={codeLabel}
          href={href}
          projectName={projectName}
          target={target}
          issues={issues}
          onNavigate={handleNavigate}
          onSelectIssue={
            onSelectIssue
              ? (iss) => {
                  setOpen(false);
                  onSelectIssue(iss);
                }
              : undefined
          }
        />
        {footer}
      </PreviewCardContent>
    </PreviewCard>
  );
}

/** PreviewCard mounts its contents on demand. Long lists should only subscribe to the hovered thread. */
export function ThreadPreview({
  thread,
  codeLabel,
  ...props
}: Pick<
  ThreadEntityChipProps,
  "thread" | "codeLabel" | "target" | "projectName" | "issues" | "onSelectIssue"
> & {
  href: string;
  onNavigate: ThreadHoverCardBodyProps["onNavigate"];
}) {
  const detail = useThread(getThreadId(thread), {
    staleTime: 30_000,
    limitTurns: 4,
    compactAttachments: true,
  });
  const resolved = detail.data?.thread;
  const targets = useTargets({ staleTime: 60_000, enabled: !props.target });
  const projects = useProjects({
    staleTime: 60_000,
    enabled: !props.projectName && Boolean(resolved?.projectId),
  });
  const code = getThreadCode(resolved ?? thread, codeLabel);
  const subagents = React.useMemo(
    () => extractSubagentSummaries(detail.data),
    [detail.data],
  );
  return (
    <ThreadHoverCardBody
      {...props}
      code={code}
      target={
        props.target ?? targets.data?.find((t) => t.id === resolved?.targetId)
      }
      projectName={
        props.projectName ??
        projects.data?.find((p) => p.id === resolved?.projectId)?.name
      }
      title={
        (resolved?.integrationBotId &&
          resolved.titleSource === "auto" &&
          thread.title) ||
        resolved?.title ||
        thread.title ||
        code
      }
      status={resolved?.status ?? thread.status ?? "idle"}
      isCaptain={getThreadIsCaptain(thread) || Boolean(resolved?.isCaptain)}
      fallbackTargetName={"targetName" in thread ? thread.targetName : undefined}
      rawModelKey={resolved?.modelKey ?? thread.modelKey}
      harness={resolved?.harness ?? thread.harness}
      subagents={subagents}
      subagentsLoading={detail.isLoading}
    />
  );
}
