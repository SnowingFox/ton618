import * as React from "react";
import { Plus } from "lucide-react";
import {
  useAddProjectLocation,
  useGitHostTokens,
  useMemberProjects,
  useProjects,
  useTargets,
  useThreads,
  useWorkspaceStore,
  type Project,
} from "@ton618/core";
import { Button, FlipGroup, Skeleton } from "@ton618/ui";
import { HeaderSearch, ListEmpty, ListGroup, ListLineSkeleton, ScopeBar } from "../common/scoped-list";
import { DeviceIllustration } from "../machines/device-illustrations";
import { useNavigation } from "../navigation";
import { parseGitHubReturn } from "../settings/integrations/integrations-model";
import { useGitHubReturn } from "../settings/integrations/use-github-return";
import { TopBar } from "../shell/topbar";
import { NewProjectDialog } from "./new-project-dialog";
import { userCloudReadinessForProject } from "./new-project-model";
import { MemberProjectDrawer, ProjectDrawer } from "./project-drawer";
import { MemberProjectRow, ProjectRow, type ProjectActions } from "./project-row";
import {
  PROJECT_SCOPES,
  buildStats,
  matchesMemberProject,
  matchesProject,
  orderProjects,
  projectSections,
  type ProjectListScope,
} from "./projects-list-model";
import { useLaunchProjectThread, usePinnedProjects } from "./project-ui";

/** Projects, laid out like Devices (TON-408): yours, the workspace's, and for admins that others have some. */
export function ProjectsPage(): React.JSX.Element {
  // It remembers a project, a search and an open dialog: another person or workspace starts with none of them.
  const reader = useWorkspaceStore((s) => s.scopeRevision);
  return <ReaderProjects key={reader} />;
}

function ReaderProjects(): React.JSX.Element {
  const nav = useNavigation();
  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  const threadsQuery = useThreads({ archived: false, limit: 200 });
  const { projects: members, loading: membersLoading } = useMemberProjects();
  const gitHostTokens = useGitHostTokens({ retry: false, staleTime: 30_000 }).data;
  const addLocation = useAddProjectLocation();
  const launch = useLaunchProjectThread();
  const { pinnedSet, togglePin } = usePinnedProjects();

  const [newOpen, setNewOpen] = React.useState(false);
  const [newSource, setNewSource] = React.useState<string>();
  const [addFor, setAddFor] = React.useState<Project | null>(null);
  const [search, setSearch] = React.useState<string | null>(null);
  const [active, setActive] = React.useState<ProjectListScope>("All");
  const [selected, setSelected] = React.useState<string | null>(null);

  // newProjectPath: the dialog at a source. What GitHub answered is said first.
  const wanted = nav.searchParams.get("new");
  const fromGitHub = wanted === "github" && parseGitHubReturn(nav.searchParams) !== null;
  useGitHubReturn(fromGitHub);
  React.useEffect(() => {
    if (!wanted || fromGitHub) return;
    setNewSource(wanted);
    setNewOpen(true);
    const rest = new URLSearchParams(nav.searchParams);
    rest.delete("new");
    nav.replace(`${nav.pathname}${rest.size ? `?${rest}` : ""}${nav.hash}`);
  }, [wanted, fromGitHub, nav]);

  const projects = React.useMemo(() => (projectsQuery.data ?? []).filter((p) => !p.archived), [projectsQuery.data]);
  const targetsById = React.useMemo(() => new Map((targetsQuery.data ?? []).map((t) => [t.id, t])), [targetsQuery.data]);
  const targetName = React.useCallback((id: string) => targetsById.get(id)?.name, [targetsById]);
  const stats = React.useMemo(() => buildStats(projects, threadsQuery.data ?? []), [projects, threadsQuery.data]);
  const ordered = React.useMemo(() => orderProjects(projects, pinnedSet), [projects, pinnedSet]);

  const query = search ?? "";
  const scope = active === "Members" && members.length === 0 ? "All" : active;
  const sections = projectSections(
    ordered.filter((p) => matchesProject(p, query, targetName)),
    members.filter((p) => matchesMemberProject(p, query)),
    scope,
  );
  const loading = projectsQuery.isPending || membersLoading;
  const nothing = projects.length === 0 && members.length === 0;
  const noRows = sections.yours.length + sections.workspace.length + sections.members.length === 0;

  const actionsFor = (project: Project): ProjectActions => ({
    onOpen: (tab) => nav.push(`/projects/${project.id}${tab ? `?tab=${tab}` : ""}`),
    onNewThread: () => launch(project),
    onTogglePin: () => togglePin(project.id),
    onAddMachine: () => setAddFor(project),
  });
  const project = projects.find((p) => p.id === selected);
  const member = members.find((p) => p.id === selected);
  const close = () => setSelected(null);

  const rows = (items: readonly Project[]) => (
    <FlipGroup signature={items.map((p) => p.id).join("|")} maxItems={60} className="flex flex-col">
      {items.map((p) => (
        <div key={p.id} data-flip-key={p.id}>
          <ProjectRow
            project={p}
            cloudReady={userCloudReadinessForProject(p, gitHostTokens)}
            stats={stats.get(p.id)}
            pinned={pinnedSet.has(p.id)}
            targetName={targetName}
            onSelect={() => setSelected(p.id)}
            actions={actionsFor(p)}
          />
        </div>
      ))}
    </FlipGroup>
  );

  return (
    <div data-slot="projects-page" className="relative flex min-h-0 min-w-0 flex-1 flex-col bg-panel">
      <TopBar
        title="Projects"
        actions={
          <>
            <HeaderSearch label="Search projects" value={search} onChange={setSearch} slashOpens />
            <Button variant="ghost" size="icon-sm" aria-label="New project" data-slot="projects-new" onClick={() => setNewOpen(true)}>
              <Plus />
            </Button>
          </>
        }
      >
        {loading ? (
          <Skeleton className="size-3.5" />
        ) : (
          <span className="text-caption text-muted-foreground-2 tabular-nums">{projects.length + members.length}</span>
        )}
      </TopBar>
      <ScopeBar
        label="Project scope"
        scopes={PROJECT_SCOPES.filter((s) => s !== "Members" || members.length > 0)}
        value={scope}
        onChange={setActive}
      />
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pt-1">
        {loading ? (
          <>
            <Skeleton className="h-9 w-full" />
            {[1, 2, 3].map((i) => (
              <ListLineSkeleton key={i} />
            ))}
          </>
        ) : projectsQuery.isError ? (
          <div className="flex items-center justify-center gap-3 py-16 text-caption text-muted-foreground-2">
            Couldn’t load projects.
            <Button size="sm" variant="outline" onClick={() => void projectsQuery.refetch()}>
              Try again
            </Button>
          </div>
        ) : nothing && !query ? (
          <ListEmpty
            slot="no-project"
            art={<DeviceIllustration kind="projects" className="h-16 w-24" />}
            text="Add a folder or a repository to work in."
          >
            <Button variant="plate" size="sm" onClick={() => setNewOpen(true)}>
              <Plus /> New project
            </Button>
          </ListEmpty>
        ) : (
          <>
            <ListGroup title="Your projects" count={sections.yours.length}>
              {rows(sections.yours)}
            </ListGroup>
            <ListGroup title="Workspace projects" count={sections.workspace.length}>
              {rows(sections.workspace)}
            </ListGroup>
            <ListGroup title="Members' projects" count={sections.members.length}>
              {sections.members.map((p) => (
                <MemberProjectRow key={p.id} project={p} onSelect={() => setSelected(p.id)} />
              ))}
            </ListGroup>
            {noRows && (
              <p className="py-16 text-center text-caption text-muted-foreground-2">
                {query
                  ? "No matching projects"
                  : scope === "Your projects"
                    ? "You have no personal projects."
                    : "No projects are shared with the workspace."}
              </p>
            )}
          </>
        )}
      </div>

      <NewProjectDialog
        open={newOpen || addFor !== null}
        source={newSource}
        onOpenChange={(next) => {
          if (!next) {
            setNewOpen(false);
            setNewSource(undefined);
            setAddFor(null);
          }
        }}
        addLocationFor={addFor}
        onAddLocation={(input) => addLocation.mutateAsync(input)}
        onCreated={(created) => setSelected(created.id)}
      />
      {project && !addFor && (
        <ProjectDrawer
          key={project.id}
          project={project}
          cloudReady={userCloudReadinessForProject(project, gitHostTokens)}
          stats={stats.get(project.id)}
          pinned={pinnedSet.has(project.id)}
          targetsById={targetsById}
          actions={actionsFor(project)}
          onClose={close}
        />
      )}
      {member && <MemberProjectDrawer key={member.id} project={member} onClose={close} />}
    </div>
  );
}
