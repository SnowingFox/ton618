import * as React from "react";
import { useParams, useSearchParams } from "react-router-dom";
import {
  Cloud,
  FolderGit2,
  GitBranch,
  Lock,
  MessageSquarePlus,
  Pin,
  PinOff,
  RefreshCw,
  Server,
  Settings,
} from "lucide-react";
import {
  projectPlaceProblem,
  useCloudConfig,
  useProject,
  useProjectOverview,
  useTargets,
  useThreads,
} from "@ton618/core";
import {
  Button,
  HarnessLogo,
  Skeleton,
  Tabs,
  TabsContent,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  ViewTabs,
  cn,
} from "@ton618/ui";
import { isDeviceOfflineError } from "../common/device-offline-notice";
import { compactPath, getHarnessLabel } from "../common/format";
import { useNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import { ProjectEnvironmentTab } from "./project-environment-tab";
import { ProjectFilesTab } from "./project-files-tab";
import {
  ProjectCommitsTab,
  ProjectReadmeTab,
  ProjectThreadsTab,
} from "./project-overview-tabs";
import { ProjectSettingsTab } from "./project-settings-tab";
import {
  ProjectGlyph,
  stripMarkdownInline,
  useLaunchProjectThread,
  usePinnedProjects,
} from "./project-ui";

type ProjectTab =
  | "readme"
  | "threads"
  | "commits"
  | "files"
  | "environment"
  | "settings";

const VALID_TABS = new Set<ProjectTab>([
  "readme",
  "threads",
  "commits",
  "files",
  "environment",
  "settings",
]);

function normalizeTab(raw: string | null): ProjectTab {
  if (raw && VALID_TABS.has(raw as ProjectTab)) {
    return raw as ProjectTab;
  }
  return "readme";
}

export function ProjectDetailPage(): React.JSX.Element {
  const { projectId } = useParams<{ projectId: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const nav = useNavigation();
  const launchThread = useLaunchProjectThread();
  const { pinnedSet, togglePin } = usePinnedProjects();

  const activeTab = normalizeTab(searchParams.get("tab"));
  const setTab = (next: ProjectTab) => {
    setSearchParams(
      (prev) => {
        const copy = new URLSearchParams(prev);
        if (next === "readme") copy.delete("tab");
        else copy.set("tab", next);
        return copy;
      },
      { replace: true },
    );
  };

  const projectQuery = useProject(projectId);
  const targetsQuery = useTargets();
  const cloudEnabled = useCloudConfig().data?.enabled;
  const threadsQuery = useThreads(
    projectId ? { projectId, archived: false, limit: 100 } : undefined,
    { enabled: Boolean(projectId) },
  );
  const overviewQuery = useProjectOverview(
    projectId,
    { commitLimit: 40, summaryOnly: false },
    { enabled: Boolean(projectId), staleTime: 30_000 },
  );

  // Deleted, or not this person's to see any more: the last answer isn't shown on.
  const gone = (projectQuery.error as { status?: number } | null)?.status === 404;
  const project = gone ? undefined : projectQuery.data;
  const target = React.useMemo(
    () => (targetsQuery.data ?? []).find((t) => t.id === project?.targetId),
    [targetsQuery.data, project?.targetId],
  );
  const overview = overviewQuery.data;
  // A device project whose device is offline: say so with one fix instead of the raw error.
  // Cloud projects (no targetId) never show a device error.
  const deviceOffline = Boolean(
    project?.targetId &&
      (isDeviceOfflineError(overview?.error) || isDeviceOfflineError(overviewQuery.error)),
  );
  const overviewError = deviceOffline ? undefined : overview?.error;
  const threads = threadsQuery.data ?? [];
  const pinned = Boolean(project && pinnedSet.has(project.id));

  if (projectQuery.isLoading) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <TopBar title="Project" />
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-4 px-6 py-8">
          <Skeleton className="h-12 w-72" />
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-64 w-full rounded-xl" />
        </div>
      </div>
    );
  }

  if (!project) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <TopBar title="Project not found" />
        <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 text-center">
          <FolderGit2 className="size-8 text-muted-foreground-3" />
          <p className="text-label font-medium text-foreground">
            Project not found
          </p>
          <Button size="sm" variant="outline" onClick={() => nav.push("/projects")}>
            Back to Projects
          </Button>
        </div>
      </div>
    );
  }

  const description =
    project.description?.trim() ||
    (overview?.readmeExcerpt ? stripMarkdownInline(overview.readmeExcerpt) : "") ||
    (project.targetId ? compactPath(project.cwd) : repoSlugOf(project.repoUrl));
  const branch = overview?.branch || project.defaultBranch;
  const inCloud = project.repoUrl && !projectPlaceProblem(project, "cloud") ? () => launchThread(project, { cloud: true }) : undefined;

  return (
    <div
      data-slot="project-detail-page"
      className="flex min-h-0 flex-1 flex-col"
    >
      <TopBar
        crumbs={[
          { label: "Projects", href: "/projects", onClick: () => nav.push("/projects") },
          ...(target ? [{ label: target.name }] : []),
          { label: project.name },
        ]}
        actions={
          <>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={pinned ? "Unpin project" : "Pin project"}
                    onClick={() => togglePin(project.id)}
                  />
                }
              >
                {pinned ? (
                  <PinOff className="size-3.5" />
                ) : (
                  <Pin className="size-3.5" />
                )}
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {pinned ? "Unpin project" : "Pin project"}
              </TooltipContent>
            </Tooltip>

            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label="Refresh project metadata"
                    onClick={() => void overviewQuery.refetch()}
                  />
                }
              >
                <RefreshCw
                  className={cn(
                    "size-3.5",
                    overviewQuery.isFetching && "animate-spin",
                  )}
                />
              </TooltipTrigger>
              <TooltipContent side="bottom">Refresh</TooltipContent>
            </Tooltip>

            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label="Project settings"
                    onClick={() => setTab("settings")}
                  />
                }
              >
                <Settings className="size-3.5" />
              </TooltipTrigger>
              <TooltipContent side="bottom">Project settings</TooltipContent>
            </Tooltip>

            <Button
              variant="outline"
              size="sm"
              aria-label="New Thread"
              onClick={() => launchThread(project)}
            >
              <MessageSquarePlus />
              {/* Narrow screens keep the icon only, like the Capy top bar. */}
              <span className="max-sm:hidden">New Thread</span>
            </Button>
          </>
        }
      />

      <div className="min-h-0 flex-1 overflow-y-auto px-6 py-7">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-6">
          {/* Project Hero Header */}
          <header className="flex items-start gap-3">
            <ProjectGlyph project={project} size={20} className="mt-1" />
            <div className="min-w-0 flex-1">
              <h1 className="truncate text-[20px] leading-tight font-semibold tracking-[-0.02em] text-foreground">
                {project.name}
              </h1>
              <p className="mt-1 text-caption leading-relaxed text-muted-foreground-1">
                {description}
              </p>
              <div className="mt-2.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-micro text-muted-foreground-2">
                {target ? (
                  <span className="inline-flex items-center gap-1.5">
                    <Server className="size-3 text-muted-foreground-3" />
                    <span>{target.name}</span>
                  </span>
                ) : !project.targetId ? (
                  <span className="inline-flex items-center gap-1.5">
                    <Cloud className="size-3 text-muted-foreground-3" />
                    <span>
                      {projectPlaceProblem(project, "cloud")
                        ? "Its device was removed"
                        : cloudEnabled === false
                          ? "Devices"
                          : "Devices and the cloud"}
                    </span>
                  </span>
                ) : null}
                <span className="inline-flex items-center font-mono text-muted-foreground-2">
                  {project.targetId ? compactPath(project.cwd) : repoSlugOf(project.repoUrl)}
                </span>
                {branch && (
                  <span className="inline-flex items-center gap-1 font-mono text-muted-foreground-2">
                    <GitBranch className="size-3 text-muted-foreground-3" />
                    <span>{branch}</span>
                    {overview?.dirty && (
                      <span
                        title="Uncommitted changes"
                        className="ml-0.5 size-1.5 rounded-full bg-warning"
                      />
                    )}
                  </span>
                )}
                {project.onlyUserId && (
                  <span className="inline-flex items-center gap-1.5">
                    <Lock className="size-3 text-muted-foreground-3" />
                    <span>Only you</span>
                  </span>
                )}
                {project.defaultHarness && (
                  <span className="inline-flex items-center gap-1.5">
                    <HarnessLogo harness={project.defaultHarness} size={11} />
                    <span>{getHarnessLabel(project.defaultHarness)}</span>
                  </span>
                )}
              </div>
            </div>
          </header>

          {/* Section view chips (TON-171): the panels below stay on the controlled Tabs. */}
          <Tabs
            value={activeTab}
            onValueChange={(v) => setTab(normalizeTab(String(v)))}
            className="gap-4"
          >
            <ViewTabs
              label="Project sections"
              value={activeTab}
              onValueChange={setTab}
              className="-my-1.5"
              items={[
                { id: "readme", label: "README" },
                { id: "threads", label: "Threads", count: threads.length },
                { id: "commits", label: "Commits", count: overview?.totalCommits },
                { id: "files", label: "Files", count: overview?.filesCount },
                { id: "environment", label: "Dev environment" },
                { id: "settings", label: "Settings" },
              ]}
            />

            {/* README tab */}
            <TabsContent value="readme" className="flex flex-col gap-6">
              <ProjectReadmeTab
                project={project}
                targets={targetsQuery.data ?? []}
                overview={overview}
                isLoading={overviewQuery.isLoading}
                deviceOffline={deviceOffline}
                overviewError={overviewError}
                onBrowseFiles={() => setTab("files")}
                onNewThread={() => launchThread(project)}
                onUseCloud={inCloud}
              />
            </TabsContent>

            {/* Threads tab */}
            <TabsContent value="threads">
              <ProjectThreadsTab
                threads={threads}
                onNewThread={() => launchThread(project)}
              />
            </TabsContent>

            {/* Commits tab */}
            <TabsContent value="commits">
              <ProjectCommitsTab
                branch={branch}
                overview={overview}
                isLoading={overviewQuery.isLoading}
                deviceOffline={deviceOffline}
                overviewError={overviewError}
              />
            </TabsContent>

            {/* Files tab */}
            <TabsContent value="files">
              <ProjectFilesTab
                project={project}
                initialPath={overview?.readmePath}
                onUseCloud={inCloud}
              />
            </TabsContent>

            {/* Dev environment tab (cloud machine recipe) */}
            <TabsContent value="environment">
              {activeTab === "environment" && <ProjectEnvironmentTab project={project} />}
            </TabsContent>

            {/* Settings tab */}
            <TabsContent value="settings">
              <ProjectSettingsTab
                key={project.id}
                project={project}
                onDeleted={() => nav.push("/projects")}
              />
            </TabsContent>
          </Tabs>
        </div>
      </div>
    </div>
  );
}

/** owner/name of a GitHub repo URL (the URL itself otherwise). */
function repoSlugOf(url?: string): string {
  if (!url) return "";
  const m = /github\.com[:/]([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?$/i.exec(url);
  return m ? `${m[1]}/${m[2]}` : url;
}
