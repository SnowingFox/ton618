import * as React from "react";
import {
  Check,
  Copy,
  FileText,
  GitBranch,
  GitCommitHorizontal,
  MessageSquare,
  MessageSquarePlus,
} from "lucide-react";
import {
  usePlatform,
  type ExecutionTarget,
  type Project,
  type ProjectCommit,
  type ProjectOverview,
  type Thread,
} from "@ton618/core";
import {
  Badge,
  Button,
  DotGridLoader,
  HarnessLogo,
  Markdown,
  Pressable,
  Skeleton,
  copyText,
} from "@ton618/ui";
import { DeviceOfflineNotice } from "../common/device-offline-notice";
import {
  formatCostUsd,
  formatRelativeTime,
  getHarnessLabel,
  getThreadStatusMeta,
} from "../common/format";
import { AppLink } from "../navigation";
import { ProjectFoldersCard } from "./project-folders-card";
import { authorInitials, formatCompactAge } from "./project-ui";

function CommitRow({ commit }: { commit: ProjectCommit }): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);

  const handleCopyHash = async () => {
    if (await copyText(commit.hash)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    }
  };

  return (
    <div className="flex items-center gap-3 px-4 py-2.5 transition-colors hover:bg-row-hover">
      <span
        title={commit.authorName}
        className="grid size-6 shrink-0 place-items-center rounded-full bg-secondary text-[10px] font-semibold text-muted-foreground-1"
      >
        {authorInitials(commit.authorName)}
      </span>
      <div className="min-w-0 flex-1">
        <p className="truncate text-caption font-medium text-foreground">
          {commit.subject}
        </p>
        <p className="mt-0.5 truncate text-micro text-muted-foreground-3">
          {commit.authorName}
        </p>
      </div>
      <Pressable
        type="button"
        onClick={handleCopyHash}
        title={`Copy full commit SHA (${commit.hash})`}
        className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-1 px-2 font-mono text-[11px] text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
      >
        <span>{commit.shortHash}</span>
        {copied ? (
          <Check className="size-3 text-success" />
        ) : (
          <Copy className="size-2.5 opacity-60" />
        )}
      </Pressable>
      <span
        title={commit.authoredAt}
        className="w-10 shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums"
      >
        {formatCompactAge(commit.authoredAt)}
      </span>
    </div>
  );
}

function ProjectThreadRow({ thread }: { thread: Thread }): React.JSX.Element {
  const meta = getThreadStatusMeta(thread.status);
  return (
    <AppLink
      to={`/threads/${thread.id}`}
      className="flex items-center gap-3 px-4 py-2.5 transition-colors hover:bg-row-hover"
    >
      <span className="flex size-5 shrink-0 items-center justify-center">
        <HarnessLogo harness={thread.harness} size={14} />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="truncate text-caption font-medium text-foreground">
            {thread.title || "Untitled thread"}
          </span>
          {meta.tone === "working" && (
            <DotGridLoader size={8} label={meta.label} />
          )}
          {meta.tone === "needs-you" && (
            <Badge variant="secondary" className="text-[10px]">
              {meta.label}
            </Badge>
          )}
          {meta.tone === "error" && (
            <Badge variant="destructive" className="text-[10px]">
              {meta.label}
            </Badge>
          )}
        </div>
        <div className="mt-0.5 flex items-center gap-2 text-micro text-muted-foreground-3">
          <span>{getHarnessLabel(thread.harness)}</span>
          {thread.branch && (
            <span className="inline-flex items-center gap-0.5 font-mono">
              <GitBranch className="size-2.5" />
              {thread.branch}
            </span>
          )}
          {thread.totalCostUsd !== undefined && thread.totalCostUsd > 0 && (
            <span className="tabular-nums">{formatCostUsd(thread.totalCostUsd)}</span>
          )}
        </div>
      </div>
      <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
        {formatRelativeTime(thread.lastActivityAt)}
      </span>
    </AppLink>
  );
}

export interface ProjectReadmeTabProps {
  project: Project;
  targets: ExecutionTarget[];
  overview?: ProjectOverview;
  isLoading: boolean;
  deviceOffline: boolean;
  overviewError?: string;
  onBrowseFiles: () => void;
  onNewThread: () => void;
  /** Not for a project that stays on its computer. */
  onUseCloud?: () => void;
}

export function ProjectReadmeTab({
  project,
  targets,
  overview,
  isLoading,
  deviceOffline,
  overviewError,
  onBrowseFiles,
  onNewThread,
  onUseCloud,
}: ProjectReadmeTabProps): React.JSX.Element {
  const platform = usePlatform();

  return (
    <>
      {/* Its open dialog ends with the project it is about, and when that project gets a computer: other rules hold then. */}
      <ProjectFoldersCard key={`${project.id} ${Boolean(project.needsComputer)}`} project={project} targets={targets} />
      <div className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
        <div className="flex h-10 items-center justify-between border-b-[0.5px] border-border-1 px-5">
          <span className="font-mono text-caption text-muted-foreground-2">
            {overview?.readmePath ?? "README.md"}
          </span>
          <Pressable
            type="button"
            onClick={onBrowseFiles}
            className="cursor-pointer text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
          >
            Browse files
          </Pressable>
        </div>

        {isLoading ? (
          <div className="flex flex-col gap-3 p-6">
            <Skeleton className="h-6 w-48" />
            <Skeleton className="h-4 w-full" />
            <Skeleton className="h-4 w-5/6" />
            <Skeleton className="h-4 w-4/6" />
          </div>
        ) : overview?.readmeContent ? (
          <div className="px-6 py-5">
            <Markdown
              mode="full"
              onUrlClick={(url) => void platform.openExternal(url)}
            >
              {overview.readmeContent}
            </Markdown>
          </div>
        ) : (
          <div className="flex flex-col items-center justify-center gap-2.5 px-6 py-12 text-center">
            <FileText className="size-7 text-muted-foreground-3" />
            <p className="text-caption font-medium text-foreground">
              {deviceOffline
                ? "Your device is offline."
                : (overviewError ?? "No README found in this project")}
            </p>
            {deviceOffline ? (
              <DeviceOfflineNotice
                message={
                  onUseCloud
                    ? "Continue in cloud, or reconnect the device."
                    : "Reconnect the device to read this folder."
                }
                onUseCloud={onUseCloud}
                className="max-w-md justify-center"
              />
            ) : (
              <>
                <p className="text-micro text-muted-foreground-2">
                  Browse project files or start a new thread to explore the
                  repository.
                </p>
                <div className="mt-1 flex items-center gap-2">
                  <Button
                    size="xs"
                    variant="ghost"
                    onClick={onBrowseFiles}
                  >
                    Browse files
                  </Button>
                  <Button size="xs" variant="outline" onClick={onNewThread}>
                    New Thread
                  </Button>
                </div>
              </>
            )}
          </div>
        )}
      </div>
    </>
  );
}

export interface ProjectThreadsTabProps {
  threads: Thread[];
  onNewThread: () => void;
}

export function ProjectThreadsTab({
  threads,
  onNewThread,
}: ProjectThreadsTabProps): React.JSX.Element {
  return (
    <div className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
      <div className="flex h-10 items-center justify-between border-b-[0.5px] border-border-1 px-4">
        <span className="text-caption font-medium text-muted-foreground-1">
          {threads.length}{" "}
          {threads.length === 1 ? "thread" : "threads"}
        </span>
        <Button
          size="xs"
          variant="ghost"
          onClick={onNewThread}
        >
          <MessageSquarePlus className="size-3" />
          <span>New thread</span>
        </Button>
      </div>
      {threads.length === 0 ? (
        <div className="flex flex-col items-center justify-center gap-2 py-12 text-center">
          <MessageSquare className="size-7 text-muted-foreground-3" />
          <p className="text-caption text-muted-foreground-2">
            No threads in this project yet.
          </p>
          <Button size="xs" variant="outline" onClick={onNewThread}>
            Start first thread
          </Button>
        </div>
      ) : (
        <div className="divide-y-[0.5px] divide-border-1">
          {threads.map((thread) => (
            <ProjectThreadRow key={thread.id} thread={thread} />
          ))}
        </div>
      )}
    </div>
  );
}

export interface ProjectCommitsTabProps {
  branch?: string;
  overview?: ProjectOverview;
  isLoading: boolean;
  deviceOffline: boolean;
  overviewError?: string;
}

export function ProjectCommitsTab({
  branch,
  overview,
  isLoading,
  deviceOffline,
  overviewError,
}: ProjectCommitsTabProps): React.JSX.Element {
  return (
    <div className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
      <div className="flex h-10 items-center justify-between border-b-[0.5px] border-border-1 px-4">
        <span className="flex items-center gap-1.5 text-caption font-medium text-muted-foreground-1">
          <GitCommitHorizontal className="size-3.5 text-muted-foreground-2" />
          <span>
            Recent commits
            {branch ? ` on ${branch}` : ""}
          </span>
        </span>
        {overview?.totalCommits !== undefined &&
          overview.totalCommits > 0 && (
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              {overview.totalCommits} total
            </span>
          )}
      </div>

      {isLoading ? (
        <div className="flex flex-col gap-2.5 p-4">
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
        </div>
      ) : overview && overview.commits.length > 0 ? (
        <div className="divide-y-[0.5px] divide-border-1">
          {overview.commits.map((commit) => (
            <CommitRow key={commit.hash} commit={commit} />
          ))}
        </div>
      ) : (
        <div className="flex flex-col items-center justify-center gap-1.5 py-12 text-center">
          <GitCommitHorizontal className="size-7 text-muted-foreground-3" />
          <p className="text-caption text-muted-foreground-2">
            {overview?.isGitRepo === false
              ? "This directory is not a git repository."
              : deviceOffline
                ? "Your device is offline."
                : overviewError || "No commits found."}
          </p>
        </div>
      )}
    </div>
  );
}
