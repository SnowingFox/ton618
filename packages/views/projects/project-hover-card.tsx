import * as React from "react";
import {
  ArrowRight,
  FolderGit2,
  GitBranch,
  MessageSquarePlus,
  Pin,
  PinOff,
  Settings,
} from "lucide-react";
import {
  useProjectOverview,
  type ExecutionTarget,
  type Project,
} from "@ton618/core";
import {
  PreviewCard,
  PreviewCardContent,
  PreviewCardTrigger,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { compactPath } from "../common/format";
import { AppLink, useNavigation } from "../navigation";
import { authorInitials, formatCompactAge, stripMarkdownInline } from "./project-ui";

export interface ProjectHoverCardProps {
  project: Project;
  target?: ExecutionTarget;
  pinned: boolean;
  onTogglePin: () => void;
  onNewThread: (project: Project) => void;
  onNavigate?: () => void;
  /** Element rendered as the hover trigger (typically the sidebar project header button). */
  children: React.ReactElement;
}

/**
 * Floating hover card for sidebar project headers.
 * Lazily fetches git summary + recent commits on first hover (cached 60s)
 * and provides direct actions: pin, new thread, settings, and "View all commits".
 */
export function ProjectHoverCard({
  project,
  target,
  pinned,
  onTogglePin,
  onNewThread,
  onNavigate,
  children,
}: ProjectHoverCardProps): React.JSX.Element {
  const nav = useNavigation();
  const [open, setOpen] = React.useState(false);

  const overviewQuery = useProjectOverview(
    project.id,
    { commitLimit: 4, summaryOnly: true },
    {
      enabled: open,
      staleTime: 60_000,
    },
  );

  const overview = overviewQuery.data;
  const description =
    project.description?.trim() ||
    (overview?.readmeExcerpt ? stripMarkdownInline(overview.readmeExcerpt) : "") ||
    compactPath(project.cwd);
  const branch = overview?.branch || project.defaultBranch;

  const openProjectPage = (tab?: string) => {
    setOpen(false);
    nav.push(tab ? `/projects/${project.id}?tab=${tab}` : `/projects/${project.id}`);
    onNavigate?.();
  };

  return (
    <PreviewCard open={open} onOpenChange={setOpen}>
      <PreviewCardTrigger delay={240} closeDelay={160} render={children} />
      <PreviewCardContent
        side="right"
        align="start"
        sideOffset={10}
        className="w-[340px] overflow-hidden p-0"
      >
        {/* Header: project identity + quick actions */}
        <div className="flex flex-col gap-1.5 px-3.5 pt-3 pb-3">
          <div className="flex items-center justify-between gap-2">
            <AppLink
              to={`/projects/${project.id}`}
              onClick={() => {
                setOpen(false);
                onNavigate?.();
              }}
              className="flex min-w-0 flex-1 items-center gap-1.5 text-label font-semibold text-foreground outline-none hover:underline"
            >
              <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-1" />
              <span className="truncate">
                {target ? (
                  <>
                    <span className="font-normal text-muted-foreground-2">
                      {target.name}/
                    </span>
                    <span>{project.name}</span>
                  </>
                ) : (
                  project.name
                )}
              </span>
            </AppLink>

            <div className="flex shrink-0 items-center gap-0.5">
              <Tooltip>
                <TooltipTrigger
                  render={
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        onTogglePin();
                      }}
                      aria-label={pinned ? "Unpin project" : "Pin project"}
                      className={cn(
                        "inline-flex size-6 cursor-pointer items-center justify-center rounded-md transition-colors hover:bg-secondary hover:text-foreground",
                        pinned ? "text-foreground" : "text-muted-foreground-2",
                      )}
                    />
                  }
                >
                  {pinned ? (
                    <PinOff className="size-3.5" />
                  ) : (
                    <Pin className="size-3.5" />
                  )}
                </TooltipTrigger>
                <TooltipContent side="top">
                  {pinned ? "Unpin project" : "Pin project"}
                </TooltipContent>
              </Tooltip>

              <Tooltip>
                <TooltipTrigger
                  render={
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        setOpen(false);
                        onNewThread(project);
                      }}
                      aria-label={`New thread in ${project.name}`}
                      className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                    />
                  }
                >
                  <MessageSquarePlus className="size-3.5" />
                </TooltipTrigger>
                <TooltipContent side="top">New thread</TooltipContent>
              </Tooltip>

              <Tooltip>
                <TooltipTrigger
                  render={
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        openProjectPage("settings");
                      }}
                      aria-label="Project settings"
                      className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                    />
                  }
                >
                  <Settings className="size-3.5" />
                </TooltipTrigger>
                <TooltipContent side="top">Project settings</TooltipContent>
              </Tooltip>
            </div>
          </div>

          <p className="line-clamp-3 text-caption leading-relaxed text-muted-foreground-1">
            {description}
          </p>

          {(branch || (overview && overview.filesCount !== undefined && overview.filesCount > 0)) && (
            <div className="mt-0.5 flex flex-wrap items-center gap-2 text-micro text-muted-foreground-3">
              {branch && (
                <span className="inline-flex items-center gap-1 font-mono">
                  <GitBranch className="size-3" />
                  <span>{branch}</span>
                  {overview?.dirty && (
                    <span
                      title="Uncommitted changes"
                      className="size-1.5 rounded-full bg-warning"
                    />
                  )}
                </span>
              )}
              {overview && overview.filesCount !== undefined && overview.filesCount > 0 && (
                <span className="tabular-nums">{overview.filesCount} files</span>
              )}
            </div>
          )}
        </div>

        {/* Recent Commits section */}
        <div className="border-t border-border-1 px-3.5 py-2.5">
          <div className="mb-2 text-[10.5px] font-medium tracking-wider text-muted-foreground-3 uppercase">
            Recent Commits
          </div>

          {overviewQuery.isLoading ? (
            <div className="flex flex-col gap-2 py-0.5">
              <Skeleton className="h-4 w-full" />
              <Skeleton className="h-4 w-4/5" />
            </div>
          ) : overview && overview.commits.length > 0 ? (
            <div className="flex flex-col gap-1.5">
              {overview.commits.slice(0, 4).map((commit) => (
                <div
                  key={commit.hash}
                  className="flex items-center gap-2 text-caption"
                >
                  <span
                    title={commit.authorName}
                    className="grid size-5 shrink-0 place-items-center rounded-full bg-secondary text-[9.5px] font-semibold text-muted-foreground-1"
                  >
                    {authorInitials(commit.authorName)}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-foreground">
                    {commit.subject}
                  </span>
                  <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                    {formatCompactAge(commit.authoredAt)}
                  </span>
                </div>
              ))}
            </div>
          ) : (
            <p className="text-micro text-muted-foreground-3">
              {overview?.error
                ? overview.error
                : overview?.isGitRepo === false
                  ? "Not a git repository"
                  : "No commits found"}
            </p>
          )}
        </div>

        {/* Footer CTA */}
        <AppLink
          to={`/projects/${project.id}?tab=commits`}
          onClick={() => {
            setOpen(false);
            onNavigate?.();
          }}
          className="flex items-center justify-between border-t border-border-1 px-3.5 py-2.5 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-row-hover hover:text-foreground"
        >
          <span>View all commits</span>
          <ArrowRight className="size-3.5" />
        </AppLink>
      </PreviewCardContent>
    </PreviewCard>
  );
}
