import * as React from "react";
import {
  useAddCreatedProject,
  useBootstrap,
  useCodeProvider,
  useCreateProject,
  useMachinesConfig,
  useTargets,
  type CreateProjectInput,
  type Project,
  type ProjectScope,
} from "@ton618/core";
import { AutoHeight } from "@ton618/ui";
import { ScopeChoice } from "../common/scope-choice";
import { isMachineTarget } from "../devboxes/devbox-utils";
import { NewProjectFolderTab } from "./new-project-folder-tab";
import { basenameOfPath, type NewProjectSource } from "./new-project-model";
import { CLOUD_PROJECT_TARGET, defaultCloneDir } from "./new-project-palette";
import { NewProjectTabs, TabAction, TabSkeleton } from "./new-project-tabs";
import { SourceVisit } from "./new-project-source-visit";
import { projectNotice } from "./project-notices";
import { LOCAL_FOLDER, projectSources } from "./project-sources";
import type { Repository } from "./repository-tab";
import type { Leave } from "./use-leave-question";
import { useStepWork } from "./use-step-work";

const NO_PRIVATE = "This workspace doesn't allow private threads";

export interface CreateProjectProps {
  source?: NewProjectSource;
  defaultTargetId?: string | null;
  onClose: () => void;
  onCreated?: (project: Project) => void;
}

/** New project: the code provider of this server and a folder on an own computer, one tab each. A click on a row picks it, Create makes it. */
export const CreateProject = React.forwardRef<Leave, CreateProjectProps>(function CreateProject({ source, defaultTargetId, onClose, onCreated }, ref) {
  const { loading, provider } = useCodeProvider();
  const bootstrap = useBootstrap();
  const [entries] = React.useState(projectSources.all); // kept while the dialog is open: each tab brings hooks
  const personalOff = bootstrap.data?.workspace.allowPrivateThreads === false ? NO_PRIVATE : undefined;
  const own = provider ? entries.find((entry) => entry.id === provider.id) : undefined;
  // A folder is always personal, so the admin's rule against private threads takes the tab away.
  const tabs = [...(own ? [own] : []), ...(personalOff ? [] : [LOCAL_FOLDER])];
  const [chosen, setChosen] = React.useState<string | undefined>(source);
  const tab = tabs.find((t) => t.id === chosen)?.id ?? tabs[0]?.id ?? "";

  const [picked, setScope] = React.useState<ProjectScope>("personal");
  const scope: ProjectScope = personalOff ? "workspace" : picked;
  const createProject = useCreateProject();
  const addCreated = useAddCreatedProject();
  const cloud = useMachinesConfig({ retry: false }).data?.enabled ?? true;
  const targets = useTargets().data ?? [];
  const { pending, error, clearError, start } = useStepWork(tab);
  const [working, setWorking] = React.useState(false); // a source creates the project itself
  const leaveRef = React.useRef<Leave | null>(null);
  const leave = React.useCallback<Leave>((go) => (leaveRef.current ? leaveRef.current(go) : go()), []);
  React.useImperativeHandle(ref, () => leave, [leave]);

  // Only for a dialog that was left: otherwise the project itself opens, or is chosen, where the person looks.
  const say = (project: Project) => projectNotice("success", `Created ${project.name}`);
  const finish = (project: Project) => {
    onClose();
    onCreated?.(project);
  };
  const create = async (input: CreateProjectInput) => {
    if (pending) return;
    const work = start();
    try {
      const project = await createProject.mutateAsync(input);
      work.done((here) => !here && say(project), () => finish(project));
    } catch (err) {
      work.failed(`${input.name} wasn't created`, err);
    }
  };
  const fromRepository = (repo: Repository) => {
    const online = targets.filter((t) => !isMachineTarget(t) && t.status === "online");
    const computer = cloud ? undefined : (online.find((t) => t.id === defaultTargetId) ?? online.find((t) => t.isDefault) ?? online[0]);
    void create({
      name: repo.name,
      scope,
      cwd: computer ? defaultCloneDir(computer, repo) : "",
      targetId: computer?.id ?? CLOUD_PROJECT_TARGET,
      repoUrl: repo.cloneUrl,
      clone: true,
      defaultBranch: repo.defaultBranch,
    });
  };
  const fromFolder = ({ targetId, path }: { targetId: string; path: string }) =>
    void create({ name: basenameOfPath(path), scope: "personal", cwd: path, targetId });

  const frozen = pending || working;
  const change = (id: string) =>
    leave(() => {
      clearError();
      setChosen(id);
    });
  return (
    <div className="flex min-h-0 min-w-0 flex-col max-sm:flex-1">
      <NewProjectTabs tabs={tabs} value={tab} loading={loading || bootstrap.isPending} frozen={frozen} onChange={change} onClose={() => leave(onClose)} />
      <AutoHeight className="max-sm:flex-1" innerClassName="min-w-0 max-sm:flex max-sm:h-full max-sm:flex-col">
        {loading || bootstrap.isPending ? (
          <TabSkeleton />
        ) : tab === LOCAL_FOLDER.id ? (
          <NewProjectFolderTab defaultTargetId={defaultTargetId} pending={pending} onCreate={fromFolder} onLeave={onClose} />
        ) : own ? (
          <SourceVisit
            key={own.id}
            Tab={own.Tab}
            leaveRef={leaveRef}
            pending={pending}
            onWorking={setWorking}
            scope={<ScopeChoice slot="new-project-scope" value={scope} onChange={setScope} off={{ personal: personalOff }} frozen={frozen} />}
            chosenScope={scope}
            defaultTargetId={defaultTargetId}
            create={fromRepository}
            created={(project) => {
              addCreated(project);
              finish(project);
            }}
            createdLate={(project) => {
              addCreated(project);
              say(project);
            }}
            close={onClose}
          />
        ) : (
          <TabAction><p className="px-6 text-center text-caption text-muted-foreground-2">{NO_PRIVATE}, so a folder can't be added.</p></TabAction>
        )}
        {error && <div role="status" className="border-t-[0.5px] border-border-1 px-4 py-2 text-caption text-muted-foreground-1">{error}</div>}
      </AutoHeight>
    </div>
  );
});
