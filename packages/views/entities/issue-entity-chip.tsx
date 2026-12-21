import * as React from "react";
import { GitPullRequest } from "lucide-react";
import {
  safeHttpUrl,
  usePlatform,
  type CaptainAvatar as CaptainAvatarValue,
  type Issue,
} from "@ton618/core";
import {
  Pressable,
  PreviewCard,
  PreviewCardContent,
  PreviewCardTrigger,
  cn,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { threadRoutePath, useOptionalNavigation } from "../navigation";
import { stripMarkdownInline } from "../projects/project-ui";
import {
  INLINE_ENTITY_CHIP_CLASS,
  shortId,
  shortRepoName,
} from "./entity-chip-styles";
import {
  IssuePriorityBars,
  IssueStatusGlyph,
  issuePriorityMeta,
  issueStatusMeta,
  resolveEffectiveIssueStatus,
} from "./issue-status-glyph";
import { ThreadEntityChip } from "./thread-entity-chip";

export interface IssueAssigneeInfo {
  id: string;
  name: string;
  isCaptain?: boolean;
  avatar?: CaptainAvatarValue | null;
  code?: string;
}

export interface IssueEntityChipProps {
  issue: Issue;
  /** Extra section at the bottom of the hover card (a wake row's message, TON-168). */
  footer?: React.ReactNode;
  assignee?: IssueAssigneeInfo;
  onSelectIssue?: (issue: Issue) => void;
  onNavigateThread?: (threadId: string, isCaptain?: boolean) => void;
  resolveThreadCode?: (threadId: string) => string | undefined;
  className?: string;
}

export interface IssueHoverCardBodyProps {
  issue: Issue;
  assignee?: IssueAssigneeInfo;
  linkedThreads: ReadonlyArray<{ threadId: string; code: string; title?: string }>;
  linkedPRs: ReadonlyArray<{ key: string; label: string; url?: string }>;
  onSelectIssue?: () => void;
  onNavigateThread: (threadId: string, isCaptain?: boolean) => void;
  onOpenExternal: (url: string) => void;
}

export function IssueHoverCardBody({
  issue,
  assignee,
  linkedThreads,
  linkedPRs,
  onSelectIssue,
  onNavigateThread,
  onOpenExternal,
}: IssueHoverCardBodyProps): React.JSX.Element {
  const effectiveStatus = resolveEffectiveIssueStatus(issue);
  const statusMeta = issueStatusMeta(effectiveStatus);
  const priorityMeta = issuePriorityMeta(issue.priority);
  const excerpt = issue.description ? stripMarkdownInline(issue.description) : "";

  const totalSub = issue.subIssueCount ?? 0;
  const doneSub = Math.min(totalSub, issue.subIssueDoneCount ?? 0);
  const subPct = totalSub > 0 ? Math.round((doneSub / totalSub) * 100) : 0;

  const footerThreads = React.useMemo(
    () =>
      assignee
        ? linkedThreads.filter((t) => t.threadId !== assignee.id)
        : linkedThreads,
    [assignee, linkedThreads],
  );
  const hasFooterMeta = Boolean(
    assignee || footerThreads.length > 0 || linkedPRs.length > 0,
  );

  return (
    <>
      <div className="flex flex-col gap-2.5 px-4 py-3.5">
        {/* Top row: [Glyph] CODE Status on left, 4-bar Priority + Label on right */}
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5 text-caption">
            <IssueStatusGlyph status={effectiveStatus} size={14} />
            <span className="shrink-0 font-mono font-medium text-muted-foreground-1 tabular-nums">
              {issue.code}
            </span>
            <span className={cn("truncate font-medium", statusMeta.textClass)}>
              {statusMeta.label}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2">
            <IssuePriorityBars priority={issue.priority} />
            <span>{priorityMeta.label}</span>
          </div>
        </div>

        {/* Title & optional 2-line description excerpt */}
        <div className="flex flex-col gap-1">
          {onSelectIssue ? (
            <Pressable
              type="button"
              onClick={onSelectIssue}
              className="cursor-pointer text-left text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground outline-none hover:underline focus-visible:ring-0"
            >
              {issue.title}
            </Pressable>
          ) : (
            <p className="text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground">
              {issue.title}
            </p>
          )}
          {excerpt && (
            <p className="line-clamp-2 text-caption leading-relaxed text-muted-foreground-1">
              {excerpt}
            </p>
          )}
        </div>

        {/* Compact sub-issue progress bar when sub-issues exist */}
        {totalSub > 0 && (
          <div className="flex items-center gap-2 pt-0.5">
            <span className="shrink-0 text-micro text-muted-foreground-2">
              Sub-issues
            </span>
            <div className="h-1 flex-1 overflow-hidden rounded-full bg-secondary">
              <div
                className={cn(
                  "h-full rounded-full transition-[width] duration-150",
                  subPct === 100 ? "bg-success" : "bg-foreground/45",
                )}
                style={{ width: `${subPct}%` }}
              />
            </div>
            <span className="shrink-0 text-micro text-muted-foreground-2 tabular-nums">
              {doneSub}/{totalSub}
            </span>
          </div>
        )}
      </div>

      {/* Bottom flat metadata row: assignee / captain + flat linked threads & PRs */}
      {hasFooterMeta && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-t-[0.5px] border-border-1/70 px-4 py-2.5 text-caption text-muted-foreground-1">
          {assignee &&
            (assignee.isCaptain ? (
              <Pressable
                type="button"
                onClick={() => onNavigateThread(assignee.id, true)}
                className="inline-flex min-w-0 max-w-[180px] cursor-pointer items-center gap-1.5 text-foreground hover:underline focus-visible:ring-0"
              >
                <CaptainAvatar
                  avatar={assignee.avatar}
                  name={assignee.name}
                  seed={assignee.id}
                  size={16}
                />
                <span className="truncate font-medium">{assignee.name}</span>
              </Pressable>
            ) : (
              <ThreadEntityChip
                variant="reference"
                className="max-w-[180px]"
                onNavigateThread={onNavigateThread}
                thread={{
                  id: assignee.id,
                  code: assignee.code,
                  title: assignee.name,
                }}
              />
            ))}
          {footerThreads.slice(0, 4).map((t) => (
            <ThreadEntityChip
              key={t.threadId}
              variant="reference"
              className="max-w-[180px]"
              onNavigateThread={onNavigateThread}
              thread={{ id: t.threadId, code: t.code, title: t.title }}
            />
          ))}
          {footerThreads.length > 4 && (
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              +{footerThreads.length - 4}
            </span>
          )}

          {linkedPRs.slice(0, 4).map((item) => {
            const safeUrl = safeHttpUrl(item.url);
            return safeUrl ? (
              <a
                key={item.key}
                href={safeUrl}
                target="_blank"
                rel="noopener noreferrer"
                onClick={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  onOpenExternal(safeUrl);
                }}
                className="inline-flex cursor-pointer items-center gap-1 font-mono text-micro text-[var(--text-link)] tabular-nums outline-none hover:underline"
              >
                <GitPullRequest
                  aria-hidden="true"
                  className="size-3 shrink-0 text-success"
                />
                <span>{item.label}</span>
              </a>
            ) : (
              <span
                key={item.key}
                className="inline-flex items-center gap-1 font-mono text-micro text-muted-foreground-1 tabular-nums"
              >
                <GitPullRequest
                  aria-hidden="true"
                  className="size-3 shrink-0 text-muted-foreground-2"
                />
                <span>{item.label}</span>
              </span>
            );
          })}
          {linkedPRs.length > 4 && (
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              +{linkedPRs.length - 4}
            </span>
          )}
        </div>
      )}
    </>
  );
}

export function IssueEntityChip({
  issue,
  footer,
  assignee,
  onSelectIssue,
  onNavigateThread,
  resolveThreadCode,
  className,
}: IssueEntityChipProps): React.JSX.Element {
  const platform = usePlatform();
  const nav = useOptionalNavigation();
  const [open, setOpen] = React.useState(false);

  const effectiveStatus = resolveEffectiveIssueStatus(issue);

  const linkedThreads = React.useMemo(() => {
    const out: Array<{ threadId: string; code: string; title?: string }> = [];
    const seen = new Set<string>();
    for (const link of issue.links ?? []) {
      if (link.kind !== "thread" || !link.threadId || seen.has(link.threadId)) {
        continue;
      }
      seen.add(link.threadId);
      out.push({
        threadId: link.threadId,
        code:
          link.threadCode?.trim() ||
          resolveThreadCode?.(link.threadId) ||
          shortId(link.threadId),
        title: link.threadTitle,
      });
    }
    if (issue.assignedThreadId && !seen.has(issue.assignedThreadId)) {
      out.push({
        threadId: issue.assignedThreadId,
        code:
          resolveThreadCode?.(issue.assignedThreadId) ||
          shortId(issue.assignedThreadId),
      });
    }
    return out;
  }, [issue.links, issue.assignedThreadId, resolveThreadCode]);

  const linkedPRs = React.useMemo(() => {
    const out: Array<{ key: string; label: string; url?: string }> = [];
    const seen = new Set<string>();
    for (const link of issue.links ?? []) {
      if (link.kind !== "pr") continue;
      if (!link.prNumber && !link.prUrl) continue;
      const repoShort = shortRepoName(link.repo);
      const label =
        link.prNumber !== undefined
          ? repoShort
            ? `${repoShort}#${link.prNumber}`
            : `#${link.prNumber}`
          : "PR";
      const safeUrl = safeHttpUrl(link.prUrl);
      const key = safeUrl || `${link.repo ?? ""}#${link.prNumber ?? link.id}`;
      if (seen.has(key)) continue;
      seen.add(key);
      out.push({ key, label, url: safeUrl ?? undefined });
    }
    return out;
  }, [issue.links]);

  const handleSelect = (e?: React.MouseEvent) => {
    e?.preventDefault();
    e?.stopPropagation();
    setOpen(false);
    onSelectIssue?.(issue);
  };

  const navigateThread = (threadId: string, isCaptain?: boolean) => {
    setOpen(false);
    if (onNavigateThread) {
      onNavigateThread(threadId, isCaptain);
    } else if (nav) {
      nav.push(threadRoutePath({ id: threadId, isCaptain }));
    }
  };

  const handleOpenExternal = (url: string) => {
    setOpen(false);
    const safeUrl = safeHttpUrl(url);
    if (safeUrl) void platform.openExternal(safeUrl);
  };

  return (
    <PreviewCard open={open} onOpenChange={setOpen}>
      <PreviewCardTrigger
        delay={220}
        closeDelay={160}
        render={
          <Pressable
            type="button"
            data-slot="issue-entity-chip"
            data-issue-code={issue.code}
            data-issue-status={effectiveStatus}
            onClick={handleSelect}
            className={cn(INLINE_ENTITY_CHIP_CLASS, className)}
          />
        }
      >
        <IssueStatusGlyph status={effectiveStatus} size={13} />
        <span data-chip-label className="self-baseline tabular-nums">
          {issue.code}
        </span>
      </PreviewCardTrigger>
      <PreviewCardContent
        side="top"
        align="start"
        sideOffset={8}
        className="w-[320px] overflow-hidden p-0"
      >
        <IssueHoverCardBody
          issue={issue}
          assignee={assignee}
          linkedThreads={linkedThreads}
          linkedPRs={linkedPRs}
          onSelectIssue={onSelectIssue ? () => handleSelect() : undefined}
          onNavigateThread={navigateThread}
          onOpenExternal={handleOpenExternal}
        />
        {footer}
      </PreviewCardContent>
    </PreviewCard>
  );
}
