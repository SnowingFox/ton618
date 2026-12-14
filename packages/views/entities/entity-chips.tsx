import * as React from "react";
import {
  Cloud,
  ExternalLink,
  FolderGit2,
  GitBranch,
  GitPullRequest,
  Laptop,
  Layers,
  MessageSquare,
  Server,
} from "lucide-react";
import {
  usePlatform,
  useThread,
  type BackgroundTask,
  type CaptainAvatar as CaptainAvatarValue,
  type ExecutionTarget,
  type FleetThreadStatus,
  type HarnessId,
  type Issue,
  type IssuePriority,
  type IssueStatus,
  type PullRequestInfo,
  type Thread,
  type ThreadDetail,
  type ToolCallBlock,
} from "@ton618/core";
import {
  DotGridLoader,
  PreviewCard,
  PreviewCardContent,
  PreviewCardTrigger,
  Skeleton,
  cn,
  formatDuration,
  ModelLogo,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { FleetStatusGlyph } from "../captains/fleet-shared";
import { getThreadStatusMeta } from "../common/format";
import {
  formatPRReviewDecision,
  prChecksMeta,
  prStateMeta,
} from "../git/pr-badge";
import { formatPRLabel } from "../git/pr-refs";
import { useOptionalNavigation } from "../navigation";
import { stripMarkdownInline } from "../projects/project-ui";
import { formatModelDisplayName } from "../thread/thread-metrics";
import {
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskFamily,
  getTaskModel,
  isPhantomSubagentTask,
  isTaskActive,
  partitionTurnBlocks,
} from "../thread/transcript-model";

const INLINE_ENTITY_CHIP_CLASS =
  "mx-0.5 inline-flex max-w-full shrink-0 cursor-pointer items-center gap-1 rounded-[4px] px-1 py-0.5 align-baseline text-[inherit] leading-none font-medium text-[var(--text-link)] no-underline whitespace-nowrap outline-none transition-colors hover:bg-secondary/60 hover:underline decoration-[var(--text-link)]/50 underline-offset-3 focus-visible:ring-1 focus-visible:ring-ring/40";

/* ── Model brand inference ──────────────────────────────────────────────── */

/**
 * Infer a `@ton618/ui` `ProviderLogo` identifier from a raw model key (and
 * optional harness fallback). Checks model family before route prefixes so
 * e.g. `openrouter/anthropic/claude-sonnet-4-6` resolves to `anthropic`.
 */
export function inferModelBrand(
  modelKey?: string,
  harness?: HarnessId | string,
): string {
  const m = (modelKey ?? "").trim().toLowerCase();
  if (m) {
    if (
      m.includes("claude") ||
      m.includes("anthropic") ||
      m.includes("opus") ||
      m.includes("sonnet") ||
      m.includes("haiku")
    ) {
      return "anthropic";
    }
    if (
      m.includes("gpt") ||
      m.includes("openai") ||
      m.includes("codex") ||
      /\bo[1-9](?:$|[-._/\s])/.test(m)
    ) {
      return "openai";
    }
    if (m.includes("gemini") || m.includes("google")) return "google";
    if (m.includes("deepseek")) return "deepseek";
    if (m.includes("grok") || m.includes("xai") || m.includes("x-ai")) {
      return "grok";
    }
    if (m.includes("qwen") || m.includes("tongyi")) return "qwen";
    if (m.includes("kimi") || m.includes("moonshot")) return "kimi";
    if (m.includes("glm") || m.includes("zai") || m.includes("z.ai") || m.includes("zhipu")) {
      return "zai";
    }
    if (m.includes("minimax")) return "minimax";
    if (m.includes("mistral")) return "mistral";
    if (m.startsWith("cursor/") || m.includes("composer") || m.includes("muse")) {
      return "cursor";
    }
  }
  switch (harness) {
    case "claude-code":
      return "anthropic";
    case "codex":
      return "openai";
    case "opencode":
      return "opencode";
    default:
      return "custom";
  }
}

/* ── Issue status & priority metadata ───────────────────────────────────── */

interface IssueStatusMeta {
  label: string;
  textClass: string;
}

function normalizeStatus(status: IssueStatus | string | undefined): IssueStatus {
  switch (status) {
    case "needs_you":
    case "todo":
    case "in_progress":
    case "in_review":
    case "done":
    case "cancelled":
      return status;
    case "canceled":
      return "cancelled";
    default:
      return "todo";
  }
}

/** Lift open issues with `needsYou` into `"needs_you"` while keeping closed issues closed. */
export function resolveEffectiveIssueStatus(
  issue: Pick<Issue, "status" | "needsYou">,
): IssueStatus {
  const st = normalizeStatus(issue.status);
  if (st === "done" || st === "cancelled") return st;
  if (issue.needsYou || st === "needs_you") return "needs_you";
  return st;
}

export function issueStatusMeta(status: IssueStatus | string): IssueStatusMeta {
  switch (normalizeStatus(status)) {
    case "needs_you":
      return {
        label: "Needs you",
        textClass: "text-destructive",
      };
    case "in_progress":
      return {
        label: "In Progress",
        textClass: "text-warning-fg",
      };
    case "in_review":
      return {
        label: "In Review",
        textClass: "text-success",
      };
    case "done":
      return {
        label: "Done",
        textClass: "text-complete",
      };
    case "cancelled":
      return {
        label: "Cancelled",
        textClass: "text-muted-foreground-3",
      };
    case "todo":
    default:
      return {
        label: "Todo",
        textClass: "text-muted-foreground-2",
      };
  }
}

interface IssuePriorityMeta {
  priority: IssuePriority;
  label: string;
  bars: number;
}

function issuePriorityMeta(
  priority: IssuePriority | undefined,
): IssuePriorityMeta {
  switch (priority) {
    case "urgent":
      return { priority: "urgent", label: "Urgent", bars: 4 };
    case "high":
      return { priority: "high", label: "High", bars: 3 };
    case "low":
      return { priority: "low", label: "Low", bars: 1 };
    case "normal":
    default:
      return { priority: "normal", label: "Normal", bars: 2 };
  }
}

/** Four ascending priority bars (Urgent 4 in destructive, High 3, Normal 2, Low 1). */
function IssuePriorityBars({
  priority,
  className,
}: {
  priority: IssuePriority | undefined;
  className?: string;
}): React.JSX.Element {
  const meta = issuePriorityMeta(priority);
  return (
    <span
      role="img"
      aria-label={`${meta.label} priority`}
      data-slot="issue-priority-bars"
      data-priority={meta.priority}
      className={cn(
        "inline-flex h-3 w-3.5 shrink-0 items-end gap-[1.5px]",
        className,
      )}
    >
      {[0, 1, 2, 3].map((i) => (
        <span
          key={i}
          className={cn(
            "w-[2px] rounded-[1px]",
            i < meta.bars
              ? meta.priority === "urgent"
                ? "bg-destructive"
                : "bg-foreground/70"
              : "bg-border-3",
          )}
          style={{ height: `${(i + 1) * 25}%` }}
        />
      ))}
    </span>
  );
}

/* Multica 14×14 progress-ring SVG constants: CX=7, CY=7, OUTER_R=6, FILL_R=3.5 */
const GLYPH_CX = 7;
const GLYPH_CY = 7;
const GLYPH_OUTER_R = 6;
const GLYPH_FILL_R = 3.5;

/** Clockwise pie wedge from 12 o'clock on the 14×14 grid. */
function pieWedgePath(fraction: number): string {
  const startY = GLYPH_CY - GLYPH_FILL_R;
  const angle = -Math.PI / 2 + fraction * 2 * Math.PI;
  const endX = Number((GLYPH_CX + GLYPH_FILL_R * Math.cos(angle)).toFixed(3));
  const endY = Number((GLYPH_CY + GLYPH_FILL_R * Math.sin(angle)).toFixed(3));
  const largeArc = fraction > 0.5 ? 1 : 0;
  return `M ${GLYPH_CX} ${GLYPH_CY} L ${GLYPH_CX} ${startY} A ${GLYPH_FILL_R} ${GLYPH_FILL_R} 0 ${largeArc} 1 ${endX} ${endY} Z`;
}

const HALF_PIE_PATH = pieWedgePath(0.5);
const THREE_QUARTER_PIE_PATH = pieWedgePath(0.75);

/** Crisp Multica-style 14×14 progress-ring SVG glyph for all issue statuses. */
export function IssueStatusGlyph({
  status,
  size = 14,
  className,
}: {
  status: IssueStatus | string;
  size?: number;
  className?: string;
}): React.JSX.Element {
  const st = normalizeStatus(status);
  const meta = issueStatusMeta(st);
  const common = {
    width: size,
    height: size,
    viewBox: "0 0 14 14",
    fill: "none",
    "aria-hidden": true,
    "data-slot": "issue-status-glyph",
    "data-status": st,
    className: cn("shrink-0", meta.textClass, className),
  } as const;

  switch (st) {
    case "in_progress":
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
          <path d={HALF_PIE_PATH} fill="currentColor" />
        </svg>
      );
    case "in_review":
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
          <path d={THREE_QUARTER_PIE_PATH} fill="currentColor" />
        </svg>
      );
    case "done":
      return (
        <svg {...common}>
          <circle cx={GLYPH_CX} cy={GLYPH_CY} r="6.5" fill="currentColor" />
          <path
            d="M 4.4 7.2 L 6.2 9 L 9.7 5.3"
            stroke="var(--overlay-fg)"
            strokeWidth="1.6"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      );
    case "needs_you":
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
          <path
            d="M 7 3.8 V 7.2"
            stroke="currentColor"
            strokeWidth="1.7"
            strokeLinecap="round"
          />
          <circle cx="7" cy="10" r="0.95" fill="currentColor" />
        </svg>
      );
    case "cancelled":
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
          <path
            d="M 4.75 4.75 L 9.25 9.25 M 9.25 4.75 L 4.75 9.25"
            stroke="currentColor"
            strokeWidth="1.45"
            strokeLinecap="round"
          />
        </svg>
      );
    case "todo":
    default:
      return (
        <svg {...common}>
          <circle
            cx={GLYPH_CX}
            cy={GLYPH_CY}
            r={GLYPH_OUTER_R}
            stroke="currentColor"
            strokeWidth="1.4"
          />
        </svg>
      );
  }
}

function shortId(id: string): string {
  return id.length > 8 ? id.slice(0, 8) : id;
}

function shortRepoName(repo: string | undefined): string {
  if (!repo) return "";
  const slash = repo.lastIndexOf("/");
  return slash >= 0 && slash < repo.length - 1 ? repo.slice(slash + 1) : repo;
}

/* ── IssueEntityChip ────────────────────────────────────────────────────── */

export interface IssueAssigneeInfo {
  id: string;
  name: string;
  isCaptain?: boolean;
  avatar?: CaptainAvatarValue | null;
  code?: string;
}

export interface IssueEntityChipProps {
  issue: Issue;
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
            <button
              type="button"
              onClick={onSelectIssue}
              className="cursor-pointer text-left text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground outline-none hover:underline"
            >
              {issue.title}
            </button>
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
          {assignee && (
            <button
              type="button"
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                onNavigateThread(assignee.id, assignee.isCaptain);
              }}
              className="inline-flex min-w-0 max-w-[180px] cursor-pointer items-center gap-1.5 text-left text-foreground/90 outline-none transition-colors hover:text-foreground hover:underline"
            >
              {assignee.isCaptain ? (
                <CaptainAvatar
                  avatar={assignee.avatar}
                  name={assignee.name}
                  seed={assignee.id}
                  size={16}
                />
              ) : (
                <MessageSquare
                  aria-hidden="true"
                  className="size-3 shrink-0 text-muted-foreground-2"
                />
              )}
              {!assignee.isCaptain &&
                assignee.code &&
                assignee.code !== assignee.name && (
                  <span className="shrink-0 font-mono text-micro text-muted-foreground-2 tabular-nums">
                    {assignee.code}
                  </span>
                )}
              <span className="truncate font-medium">{assignee.name}</span>
            </button>
          )}

          {footerThreads.slice(0, 4).map((t) => (
            <button
              key={t.threadId}
              type="button"
              title={t.title || t.code}
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                onNavigateThread(t.threadId);
              }}
              className="inline-flex cursor-pointer items-center gap-1 font-mono text-micro text-[var(--text-link)] tabular-nums outline-none hover:underline"
            >
              <MessageSquare
                aria-hidden="true"
                className="size-3 shrink-0 text-muted-foreground-2"
              />
              <span>{t.code}</span>
            </button>
          ))}
          {footerThreads.length > 4 && (
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              +{footerThreads.length - 4}
            </span>
          )}

          {linkedPRs.slice(0, 4).map((item) =>
            item.url ? (
              <a
                key={item.key}
                href={item.url}
                target="_blank"
                rel="noreferrer"
                onClick={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  onOpenExternal(item.url!);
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
            ),
          )}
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
      const key = link.prUrl || `${link.repo ?? ""}#${link.prNumber ?? link.id}`;
      if (seen.has(key)) continue;
      seen.add(key);
      out.push({ key, label, url: link.prUrl });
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
      nav.push(isCaptain ? `/bots/${threadId}` : `/threads/${threadId}`);
    }
  };

  const handleOpenExternal = (url: string) => {
    setOpen(false);
    void platform.openExternal(url);
  };

  return (
    <PreviewCard open={open} onOpenChange={setOpen}>
      <PreviewCardTrigger
        delay={220}
        closeDelay={160}
        render={
          <button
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
        <span data-chip-label className="self-baseline tabular-nums">{issue.code}</span>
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
      </PreviewCardContent>
    </PreviewCard>
  );
}

/* ── ThreadEntityChip ───────────────────────────────────────────────────── */

function getThreadId(thread: Thread | FleetThreadStatus): string {
  return "threadId" in thread ? thread.threadId : thread.id;
}

function getThreadIsCaptain(thread: Thread | FleetThreadStatus): boolean {
  return "isCaptain" in thread ? Boolean(thread.isCaptain) : false;
}

function getThreadCode(
  thread: Thread | FleetThreadStatus,
  codeLabel?: string,
): string {
  if (codeLabel?.trim()) return codeLabel.trim();
  if (thread.code?.trim()) return thread.code.trim();
  return shortId(getThreadId(thread));
}

function getThreadInlineLabel(
  thread: Thread | FleetThreadStatus,
  codeLabel?: string,
): string {
  if (codeLabel?.trim()) return codeLabel.trim();
  if (thread.code?.trim()) return thread.code.trim();
  const title = thread.title?.trim();
  if (title && title.length <= 36) return title;
  return shortId(getThreadId(thread));
}

function resolveRuntimeIcon(
  target?: ExecutionTarget,
  fallbackName?: string,
): React.ComponentType<{ className?: string }> | null {
  if (target) {
    if (target.machineId) return Cloud;
    if (target.kind === "local") return Laptop;
    return Server;
  }
  if (!fallbackName) return null;
  if (/cloud/i.test(fallbackName)) return Cloud;
  if (/local/i.test(fallbackName)) return Laptop;
  return Server;
}

function TargetRuntimeBadge({
  target,
  fallbackName,
}: {
  target?: ExecutionTarget;
  fallbackName?: string;
}): React.JSX.Element | null {
  if (target) {
    const Icon = target.machineId
      ? Cloud
      : target.kind === "local"
        ? Laptop
        : Server;
    const defaultLabel = target.machineId
      ? "Cloud"
      : target.kind === "local"
        ? "Local"
        : target.kind;
    const label = target.name || defaultLabel;
    return (
      <span className="inline-flex min-w-0 items-center gap-1 truncate">
        <Icon className="size-3 shrink-0 text-muted-foreground-2" />
        <span className="truncate">{label}</span>
      </span>
    );
  }
  if (!fallbackName) return null;
  const Icon = /cloud/i.test(fallbackName)
    ? Cloud
    : /local/i.test(fallbackName)
      ? Laptop
      : Server;
  return (
    <span className="inline-flex min-w-0 items-center gap-1 truncate">
      <Icon className="size-3 shrink-0 text-muted-foreground-2" />
      <span className="truncate">{fallbackName}</span>
    </span>
  );
}

export interface SubagentSummaryRow {
  id: string;
  /** 1-based discovery ordinal preserved across active-first sorting. */
  index: number;
  title: string;
  model?: string;
  modelBrand: string;
  durationMs?: number;
  status: BackgroundTask["status"];
}

/** Sort active subagents first while keeping spawn order within each bucket. */
export function sortSubagentSummaries(
  rows: readonly SubagentSummaryRow[],
): SubagentSummaryRow[] {
  return [...rows].sort((a, b) => {
    const aActive = isTaskActive({ status: a.status } as BackgroundTask) ? 0 : 1;
    const bActive = isTaskActive({ status: b.status } as BackgroundTask) ? 0 : 1;
    if (aActive !== bActive) return aActive - bActive;
    return a.index - b.index;
  });
}

export function extractSubagentSummaries(
  detail: ThreadDetail | undefined,
): SubagentSummaryRow[] {
  if (!detail) return [];
  const settle = {
    turnActive: Boolean(detail.liveActive),
    turnStatus: detail.liveActive ? "running" : "completed",
  };
  const partition = partitionTurnBlocks(detail.blocks ?? [], settle);
  const seenTaskKeys = new Set<string>();
  const visitedBlockIds = new Set<string>();
  const rows: SubagentSummaryRow[] = [];
  const fallbackModel = detail.thread?.modelKey;
  const fallbackHarness = detail.thread?.harness;

  const pushTask = (task: BackgroundTask, toolCall?: ToolCallBlock) => {
    const key = task.taskId || `${task.title}:${task.startedAt}`;
    if (seenTaskKeys.has(key)) return;
    seenTaskKeys.add(key);
    const rawModel = task.model?.trim() || getTaskModel(toolCall, task, fallbackModel);
    const modelLabel = rawModel?.trim()
      ? formatModelDisplayName(rawModel)
      : undefined;
    rows.push({
      id: key,
      index: rows.length + 1,
      title: getSubagentDisplayName(task),
      model: modelLabel,
      modelBrand: inferModelBrand(rawModel, fallbackHarness),
      durationMs: getTaskDurationMs(task),
      status: task.status,
    });
  };

  const walkBlock = (blockId: string) => {
    const children = partition.subagentChildren[blockId];
    if (!children) return;
    for (const child of children) {
      if (visitedBlockIds.has(child.id)) continue;
      visitedBlockIds.add(child.id);
      const childCallId = child.task.callId ?? child.task.taskId;
      const childToolCall =
        partition.subagentToolCalls[childCallId] ??
        partition.subagentToolCalls[child.task.taskId];
      pushTask(child.task, childToolCall);
      walkBlock(child.id);
    }
  };

  for (const block of partition.subagentTasks) {
    if (visitedBlockIds.has(block.id)) continue;
    visitedBlockIds.add(block.id);
    const callId = block.task.callId ?? block.task.taskId;
    const toolCall =
      partition.subagentToolCalls[callId] ??
      partition.subagentToolCalls[block.task.taskId];
    pushTask(block.task, toolCall);
    walkBlock(block.id);
  }

  // The server only sends the top-level `tasks` list on request; the task blocks carry
  // the same tasks.
  const listedTasks =
    detail.tasks ??
    (detail.blocks ?? []).flatMap((block) => (block.kind === "task" ? [block.task] : []));
  for (const task of listedTasks) {
    if (getTaskFamily(task) !== "subagent") continue;
    if (isPhantomSubagentTask(task)) continue;
    pushTask(task);
  }

  return sortSubagentSummaries(rows);
}

export interface ThreadHoverCardBodyProps {
  code: string;
  title: string;
  href: string;
  status: Thread["status"];
  isCaptain: boolean;
  projectName?: string;
  target?: ExecutionTarget;
  fallbackTargetName?: string;
  rawModelKey?: string;
  harness?: HarnessId;
  issues?: readonly Issue[];
  subagents: readonly SubagentSummaryRow[];
  subagentsLoading: boolean;
  onNavigate: (e: React.MouseEvent) => void;
  onSelectIssue?: (issue: Issue) => void;
}

export function ThreadHoverCardBody({
  code,
  title,
  href,
  status,
  isCaptain,
  projectName,
  target,
  fallbackTargetName,
  rawModelKey,
  harness,
  issues,
  subagents,
  subagentsLoading,
  onNavigate,
  onSelectIssue,
}: ThreadHoverCardBodyProps): React.JSX.Element {
  const statusMeta = getThreadStatusMeta(status);
  const modelName = rawModelKey?.trim()
    ? formatModelDisplayName(rawModelKey)
    : undefined;
  const modelBrand = inferModelBrand(rawModelKey, harness);
  const RuntimeIcon = resolveRuntimeIcon(target, fallbackTargetName);

  const visibleSubagents = subagents.slice(0, 3);
  const hiddenSubagentCount = Math.max(0, subagents.length - 3);

  const metaItems: React.ReactNode[] = [];
  if (projectName) {
    metaItems.push(
      <span
        key="project"
        className="inline-flex min-w-0 max-w-[130px] items-center gap-1"
      >
        <FolderGit2 className="size-3 shrink-0 text-muted-foreground-2" />
        <span className="truncate">{projectName}</span>
      </span>,
    );
  }
  const runtimeBadge = (
    <TargetRuntimeBadge target={target} fallbackName={fallbackTargetName} />
  );
  if (target || fallbackTargetName) {
    metaItems.push(
      <React.Fragment key="runtime">{runtimeBadge}</React.Fragment>,
    );
  }
  if (modelName || harness) {
    metaItems.push(
      <span
        key="model"
        className="inline-flex min-w-0 items-center gap-1"
      >
        <ModelLogo
          maker={modelBrand}
          model={rawModelKey}
          size={12}
          mono
          className="shrink-0 text-muted-foreground-1"
        />
        {modelName && (
          <span className="max-w-[145px] truncate text-muted-foreground-1">
            {modelName}
          </span>
        )}
      </span>,
    );
  }

  return (
    <>
      {/* Header: subtle status + code + optional Captain tag, title, flat metadata */}
      <div className="flex flex-col gap-2 px-4 py-3.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
            <FleetStatusGlyph status={status} size={10} />
            <span className="shrink-0 font-mono font-medium text-muted-foreground-1 tabular-nums">
              {code}
            </span>
            <span aria-hidden="true" className="text-muted-foreground-3">
              ·
            </span>
            <span className="truncate">{statusMeta.label}</span>
          </div>
          {isCaptain && (
            <span className="shrink-0 text-micro font-medium text-muted-foreground-2">
              Captain
            </span>
          )}
        </div>

        <a
          href={href}
          onClick={onNavigate}
          className="line-clamp-2 text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground outline-none hover:underline"
        >
          {title}
        </a>

        {metaItems.length > 0 && (
          <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-micro text-muted-foreground-2">
            {metaItems.map((item, idx) => (
              <React.Fragment key={idx}>
                {idx > 0 && (
                  <span aria-hidden="true" className="text-muted-foreground-3">
                    ·
                  </span>
                )}
                {item}
              </React.Fragment>
            ))}
          </div>
        )}
      </div>

      {/* Issues section */}
      {issues && issues.length > 0 && (
        <div className="border-t-[0.5px] border-border-1/70 px-4 py-3">
          <div className="mb-2 text-caption font-medium text-muted-foreground-2">
            Issues
          </div>
          <div className="flex flex-col gap-1.5">
            {issues.slice(0, 4).map((iss) => {
              const issStatus = resolveEffectiveIssueStatus(iss);
              return (
                <div
                  key={iss.id}
                  className="flex items-center gap-1.5 text-caption"
                >
                  <IssueStatusGlyph status={issStatus} size={13} />
                  <span className="shrink-0 font-mono text-[11px] font-medium text-muted-foreground-2 tabular-nums">
                    {iss.code}
                  </span>
                  {onSelectIssue ? (
                    <button
                      type="button"
                      onClick={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        onSelectIssue(iss);
                      }}
                      className="min-w-0 flex-1 cursor-pointer truncate text-left text-foreground outline-none hover:underline"
                    >
                      {iss.title}
                    </button>
                  ) : (
                    <span className="min-w-0 flex-1 truncate text-foreground">
                      {iss.title}
                    </span>
                  )}
                </div>
              );
            })}
            {issues.length > 4 && (
              <span className="text-micro text-muted-foreground-3 tabular-nums">
                {issues.length - 4} more
              </span>
            )}
          </div>
        </div>
      )}

      {/* Subagents section: active first, two-line rows */}
      <div className="border-t-[0.5px] border-border-1/70 px-4 py-3">
        <div className="mb-2 flex items-center justify-between gap-2">
          <span className="text-caption font-medium text-muted-foreground-2">
            Subagents
          </span>
          {!subagentsLoading && subagents.length > 0 && (
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              {subagents.length}
            </span>
          )}
        </div>

        {subagentsLoading ? (
          <div className="flex flex-col gap-2.5 py-0.5" aria-hidden="true">
            <div className="flex flex-col gap-1">
              <Skeleton className="h-3.5 w-4/5 rounded-[3px]" />
              <Skeleton className="ml-5 h-3 w-3/5 rounded-[3px]" />
            </div>
            <div className="flex flex-col gap-1">
              <Skeleton className="h-3.5 w-3/4 rounded-[3px]" />
              <Skeleton className="ml-5 h-3 w-1/2 rounded-[3px]" />
            </div>
          </div>
        ) : visibleSubagents.length > 0 ? (
          <div className="flex flex-col gap-2">
            {visibleSubagents.map((sub) => {
              const active = isTaskActive({
                status: sub.status,
              } as BackgroundTask);
              return (
                <div
                  key={sub.id}
                  data-slot="subagent-summary-row"
                  data-subagent-status={sub.status}
                  className="flex flex-col gap-0.5"
                >
                  <div className="flex items-center gap-1.5 text-caption">
                    <span className="grid size-3.5 shrink-0 place-items-center">
                      {active ? (
                        <DotGridLoader
                          shape="sweep_3x3"
                          size={10}
                          label="Running"
                          className="text-foreground/75"
                        />
                      ) : sub.status === "error" ? (
                        <span className="size-1.5 rounded-full bg-destructive" />
                      ) : RuntimeIcon ? (
                        <RuntimeIcon className="size-3 text-muted-foreground-2" />
                      ) : (
                        <span
                          className={cn(
                            "size-1.5 rounded-full",
                            sub.status === "completed"
                              ? "bg-success"
                              : "bg-muted-foreground-3",
                          )}
                        />
                      )}
                    </span>
                    <span className="min-w-0 flex-1 truncate font-medium text-foreground">
                      {sub.title}
                    </span>
                  </div>
                  <div className="flex items-center gap-1 pl-5 text-micro text-muted-foreground-2">
                    {sub.model && (
                      <>
                        <ModelLogo
                          maker={sub.modelBrand}
                          model={sub.model}
                          size={11}
                          mono
                          className="shrink-0 text-muted-foreground-2"
                        />
                        <span className="min-w-0 truncate">{sub.model}</span>
                        <span
                          aria-hidden="true"
                          className="text-muted-foreground-3"
                        >
                          ·
                        </span>
                      </>
                    )}
                    <span className="shrink-0 tabular-nums">
                      Subagent {sub.index}
                    </span>
                    {sub.durationMs !== undefined && (
                      <>
                        <span
                          aria-hidden="true"
                          className="text-muted-foreground-3"
                        >
                          ·
                        </span>
                        <span className="shrink-0 tabular-nums">
                          {formatDuration(sub.durationMs)}
                        </span>
                      </>
                    )}
                  </div>
                </div>
              );
            })}
            {hiddenSubagentCount > 0 && (
              <span className="pl-5 text-micro text-muted-foreground-3 tabular-nums">
                {hiddenSubagentCount} more
              </span>
            )}
          </div>
        ) : (
          <p className="text-micro text-muted-foreground-3">No subagents</p>
        )}
      </div>
    </>
  );
}

export interface ThreadEntityChipProps {
  thread: Thread | FleetThreadStatus;
  codeLabel?: string;
  /** Optional custom inline text (e.g. truncated title or `TH-12 Title`); defaults to thread code. */
  label?: string;
  /** Optional explicit title shown after the code when `showTitle` is true. */
  titleLabel?: string;
  /** Render `[icon] TH-xxx <truncated title>` inline inside the blue hoverable chip. */
  showTitle?: boolean;
  /**
   * When true (default), running/waiting threads swap the canonical square icon for the live
   * status glyph. Set false when a row already renders its own live status indicator beside it
   * so the canonical square `MessageSquare` thread icon always stays visible.
   */
  showLiveStatus?: boolean;
  /** Omit the leading icon when the surrounding row already renders the thread glyph. */
  hideIcon?: boolean;
  /** Icon size in pixels (default 12). */
  iconSize?: number;
  issues?: readonly Issue[];
  projectName?: string;
  target?: ExecutionTarget;
  onNavigateThread?: (threadId: string, isCaptain?: boolean) => void;
  onSelectIssue?: (issue: Issue) => void;
  className?: string;
}

export function ThreadEntityChip({
  thread,
  codeLabel,
  label,
  titleLabel,
  showTitle = false,
  showLiveStatus = true,
  hideIcon = false,
  iconSize = 12,
  issues,
  projectName,
  target,
  onNavigateThread,
  onSelectIssue,
  className,
}: ThreadEntityChipProps): React.JSX.Element {
  const nav = useOptionalNavigation();
  const [open, setOpen] = React.useState(false);

  const threadId = getThreadId(thread);
  const detailQuery = useThread(threadId, {
    enabled: open,
    staleTime: 30_000,
    limitTurns: 4,
    compactAttachments: true,
  });

  const resolvedThread = detailQuery.data?.thread;
  const isCaptain =
    getThreadIsCaptain(thread) || Boolean(resolvedThread?.isCaptain);
  const effectiveStatus = resolvedThread?.status ?? thread.status;
  const code = getThreadCode(thread, codeLabel);
  const inlineLabel = label?.trim() || getThreadInlineLabel(thread, codeLabel);
  const title = titleLabel?.trim() || resolvedThread?.title || thread.title || code;
  const displayTitle =
    !label?.trim() && showTitle && title && title !== inlineLabel ? title : undefined;
  const harness = resolvedThread?.harness ?? thread.harness;
  const rawModelKey = resolvedThread?.modelKey ?? thread.modelKey;
  const fallbackTargetName =
    "targetName" in thread ? thread.targetName : undefined;
  const href = isCaptain ? `/bots/${threadId}` : `/threads/${threadId}`;

  const subagents = React.useMemo(
    () => extractSubagentSummaries(detailQuery.data),
    [detailQuery.data],
  );
  const subagentsLoading = Boolean(
    detailQuery.isLoading || (open && !detailQuery.data && !detailQuery.isError),
  );

  const handleNavigate = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    setOpen(false);
    if (onNavigateThread) {
      onNavigateThread(threadId, isCaptain);
    } else if (nav) {
      nav.push(href);
    }
  };

  const showLiveTriggerGlyph =
    showLiveStatus &&
    (effectiveStatus === "running" ||
      effectiveStatus === "awaiting_approval" ||
      effectiveStatus === "awaiting_plan" ||
      effectiveStatus === "awaiting_question" ||
      effectiveStatus === "error");

  return (
    <PreviewCard open={open} onOpenChange={setOpen}>
      <PreviewCardTrigger
        delay={220}
        closeDelay={160}
        render={
          <a
            href={href}
            data-slot="thread-entity-chip"
            data-thread-id={threadId}
            data-thread-status={effectiveStatus}
            onClick={handleNavigate}
            className={cn(
              INLINE_ENTITY_CHIP_CLASS,
              (showTitle || label) && "min-w-0 shrink overflow-hidden",
              className,
            )}
          />
        }
      >
        {!hideIcon &&
          (showLiveTriggerGlyph ? (
            <FleetStatusGlyph status={effectiveStatus} size={Math.max(10, iconSize - 2)} />
          ) : (
            <MessageSquare
              aria-hidden="true"
              strokeWidth={1.75}
              className="shrink-0 text-[var(--text-link)]/80"
              style={{ width: iconSize, height: iconSize }}
            />
          ))}
        <span
          data-chip-label
          className={cn(
            "self-baseline tabular-nums",
            label ? "min-w-0 truncate" : "shrink-0",
            displayTitle && "font-mono text-[0.92em]",
          )}
        >
          {inlineLabel}
        </span>
        {displayTitle && (
          <span
            data-chip-title
            className="min-w-0 truncate self-baseline font-sans font-normal"
          >
            {displayTitle}
          </span>
        )}
      </PreviewCardTrigger>
      <PreviewCardContent
        side="top"
        align="start"
        sideOffset={8}
        className="w-[340px] overflow-hidden p-0"
      >
        <ThreadHoverCardBody
          code={code}
          title={title}
          href={href}
          status={effectiveStatus}
          isCaptain={isCaptain}
          projectName={projectName}
          target={target}
          fallbackTargetName={fallbackTargetName}
          rawModelKey={rawModelKey}
          harness={harness}
          issues={issues}
          subagents={subagents}
          subagentsLoading={subagentsLoading}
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
      </PreviewCardContent>
    </PreviewCard>
  );
}

export interface ThreadLinkChipProps
  extends Omit<ThreadEntityChipProps, "thread"> {
  /** Full thread when already loaded. */
  thread?: Thread | FleetThreadStatus;
  /** Thread id (used to synthesize a minimal stub when `thread` isn't in memory; hover fetches detail). */
  threadId?: string;
}

/**
 * Unified blue clickable + hoverable thread chip that accepts either a loaded `Thread` or a
 * lightweight `(threadId, codeLabel, titleLabel)` tuple. Hovering opens the flat thread hover card.
 */
export function ThreadLinkChip({
  thread,
  threadId,
  codeLabel,
  titleLabel,
  ...rest
}: ThreadLinkChipProps): React.JSX.Element | null {
  const effectiveThread = React.useMemo<Thread | FleetThreadStatus | null>(() => {
    if (thread) return thread;
    const id = threadId?.trim();
    if (!id) return null;
    return {
      threadId: id,
      code: codeLabel?.trim() || undefined,
      title: titleLabel?.trim() || codeLabel?.trim() || "Thread",
      status: "idle",
      harness: "claude-code",
      activeTasksCount: 0,
      needsAttention: false,
      lastActivityAt: "",
      totalCostUsd: 0,
    };
  }, [thread, threadId, codeLabel, titleLabel]);

  if (!effectiveThread) {
    const fallback = [codeLabel, titleLabel].filter(Boolean).join(" ").trim();
    if (!fallback) return null;
    return (
      <span className="inline-flex min-w-0 items-center gap-1 truncate text-muted-foreground-2">
        <MessageSquare aria-hidden="true" strokeWidth={1.75} className="size-3 shrink-0" />
        <span className="truncate">{fallback}</span>
      </span>
    );
  }

  return (
    <ThreadEntityChip
      thread={effectiveThread}
      codeLabel={codeLabel}
      titleLabel={titleLabel}
      {...rest}
    />
  );
}

/* ── PREntityChip ───────────────────────────────────────────────────────── */

export interface PREntityChipProps {
  pr: PullRequestInfo;
  className?: string;
}

export interface PRHoverCardBodyProps {
  pr: PullRequestInfo;
  onOpenExternal: (e: React.MouseEvent) => void;
}

export function PRHoverCardBody({
  pr,
  onOpenExternal,
}: PRHoverCardBodyProps): React.JSX.Element {
  const { label: stateLabel, iconClass, Icon } = prStateMeta(pr.state);
  const checks = prChecksMeta(pr.checksState);
  const review = formatPRReviewDecision(pr.reviewDecision);
  const hasStack = Boolean(
    pr.stackSize && pr.stackSize >= 2 && pr.stackPosition && pr.stackPosition >= 1,
  );
  const fullRef = pr.fullRepo
    ? `${pr.fullRepo}#${pr.number}`
    : pr.repo
      ? `${pr.repo}#${pr.number}`
      : `#${pr.number}`;
  const hasLineStats = (pr.additions ?? 0) + (pr.deletions ?? 0) > 0;

  return (
    <>
      <div className="flex flex-col gap-2 px-4 py-3.5">
        {/* Header: flat state icon + label + repo#num on left, flat checks on right */}
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5 text-caption">
            <Icon className={cn("size-3.5 shrink-0", iconClass)} />
            <span className={cn("shrink-0 font-medium", iconClass)}>
              {stateLabel}
            </span>
            <span className="min-w-0 truncate font-mono text-muted-foreground-2 tabular-nums">
              {fullRef}
            </span>
          </div>
          {checks && (
            <span className="inline-flex shrink-0 items-center gap-1 text-micro">
              <span
                className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
              />
              <span className={checks.textClass}>{checks.shortLabel}</span>
            </span>
          )}
        </div>

        {/* PR title */}
        {pr.title && (
          <a
            href={pr.url}
            target="_blank"
            rel="noreferrer"
            onClick={onOpenExternal}
            className="line-clamp-2 text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground outline-none hover:underline"
          >
            {pr.title}
          </a>
        )}

        {/* Branch flow & stack layer */}
        {(pr.baseBranch || pr.headBranch || hasStack) && (
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-micro text-muted-foreground-2">
            {(pr.baseBranch || pr.headBranch) && (
              <span className="inline-flex min-w-0 items-center gap-1">
                <GitBranch className="size-3 shrink-0" />
                <span className="truncate font-mono">
                  {pr.baseBranch && pr.headBranch
                    ? `${pr.baseBranch} ← ${pr.headBranch}`
                    : pr.headBranch || pr.baseBranch}
                </span>
              </span>
            )}
            {hasStack && (
              <span className="inline-flex shrink-0 items-center gap-1 tabular-nums">
                <Layers className="size-3 shrink-0" />
                <span>
                  Layer {pr.stackPosition} of {pr.stackSize}
                </span>
              </span>
            )}
          </div>
        )}

        {/* +additions −deletions & review decision */}
        {(hasLineStats || review) && (
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-micro">
            {hasLineStats && (
              <span className="font-mono tabular-nums">
                <span className="text-success">+{pr.additions ?? 0}</span>{" "}
                <span className="text-destructive">−{pr.deletions ?? 0}</span>
              </span>
            )}
            {hasLineStats && review && (
              <span aria-hidden="true" className="text-muted-foreground-3">
                ·
              </span>
            )}
            {review && (
              <span className="font-medium text-muted-foreground-1">
                {review.label}
              </span>
            )}
          </div>
        )}
      </div>

      {/* Footer CTA */}
      <a
        href={pr.url}
        target="_blank"
        rel="noreferrer"
        onClick={onOpenExternal}
        className="group/cta flex items-center justify-between border-t-[0.5px] border-border-1/70 px-4 py-2.5 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary/45 hover:text-foreground"
      >
        <span>Open on GitHub</span>
        <ExternalLink className="size-3 transition-transform duration-150 group-hover/cta:translate-x-0.5" />
      </a>
    </>
  );
}

export function PREntityChip({
  pr,
  className,
}: PREntityChipProps): React.JSX.Element {
  const platform = usePlatform();
  const [open, setOpen] = React.useState(false);

  const { iconClass, Icon } = prStateMeta(pr.state);
  const checks = prChecksMeta(pr.checksState);
  const hasStack = Boolean(
    pr.stackSize && pr.stackSize >= 2 && pr.stackPosition && pr.stackPosition >= 1,
  );
  const stackShort = hasStack ? `${pr.stackPosition}/${pr.stackSize}` : null;
  const chipLabel = formatPRLabel(pr, false);

  const handleOpenExternal = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    setOpen(false);
    void platform.openExternal(pr.url);
  };

  return (
    <PreviewCard open={open} onOpenChange={setOpen}>
      <PreviewCardTrigger
        delay={220}
        closeDelay={160}
        render={
          <a
            href={pr.url}
            target="_blank"
            rel="noreferrer"
            data-slot="pr-entity-chip"
            data-pr-state={pr.state}
            onClick={handleOpenExternal}
            className={cn(INLINE_ENTITY_CHIP_CLASS, className)}
          />
        }
      >
        <Icon aria-hidden="true" className={cn("size-3 shrink-0", iconClass)} />
        <span data-chip-label className="self-baseline tabular-nums">{chipLabel}</span>
        {stackShort && (
          <span
            data-slot="pr-entity-stack"
            className="text-[10.5px] leading-none font-normal text-muted-foreground-2 no-underline tabular-nums"
          >
            {stackShort}
          </span>
        )}
        {checks && (
          <span
            data-slot="pr-entity-checks"
            data-checks-state={checks.state}
            aria-label={checks.label}
            className={cn("size-1.5 shrink-0 rounded-full", checks.dotClass)}
          />
        )}
      </PreviewCardTrigger>
      <PreviewCardContent
        side="top"
        align="start"
        sideOffset={8}
        className="w-[320px] overflow-hidden p-0"
      >
        <PRHoverCardBody pr={pr} onOpenExternal={handleOpenExternal} />
      </PreviewCardContent>
    </PreviewCard>
  );
}
