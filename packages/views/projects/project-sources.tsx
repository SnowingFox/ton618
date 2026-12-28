import * as React from "react";
import { Inbox, Monitor } from "lucide-react";
import { useBootstrap, useGitHubBranches, useTargetBranches, type BranchList, type ExecutionTarget, type Project, type ProjectScope } from "@ton618/core";
import { GitHubLogo } from "@ton618/ui";
import { extendableList, type ListEntry } from "../common/extendable-list";
import { machinesHint, type NewProjectStep } from "./new-project-model";
import type { NewProjectDraft } from "./new-project-palette";
import { GitHubStep, useGitHubRow } from "./new-project-source-steps";

/** The right side of a source's row, and what picking it does. */
export interface SourceRowState {
  hint?: string;
  /** The hint isn't known yet. */
  loading?: boolean;
  /** It isn't set up: picking the row opens this page instead of its step. */
  setUpAt?: string;
}

export interface SourceStepProps {
  draft: NewProjectDraft;
  pending: boolean;
  /** Quiet indicator of the chosen scope (Personal or Workspace). */
  scope: React.ReactNode;
  patch: (draft: Partial<NewProjectDraft>) => void;
  /** Opens a step, also that of another source: `{ kind: "from", source: "github" }`. */
  go: (step: NewProjectStep) => void;
  /** A repository was chosen: on to the Create sheet, with its branches from useBranches. */
  pickRepo: (repo: NonNullable<NewProjectDraft["repo"]>) => void;
  /** For a source that creates the project itself: the computers to choose from, and the person's own one to begin with. */
  machines: readonly ExecutionTarget[];
  /** They aren't known yet. */
  machinesLoading: boolean;
  defaultMachine?: ExecutionTarget;
  /** What `scope` is set to. */
  chosenScope: ProjectScope;
  /** While it works on the project: `pending` is true, and `scope` can't be changed. Counts for this visit of the step only. */
  setPending: (pending: boolean) => void;
  /**
   * The project is there: closes the dialog without asking and hands the project to the page. If the step was left
   * meanwhile, the project only comes into the lists, with a note. All else that a step does after it was left is ignored.
   */
  created: (project: Project) => void;
  /**
   * Asks before Escape, Back or a click outside leaves the step; false keeps it open. The latest question counts, and an
   * answer only as long as its question stands: don't register a new one on each render. Returns the way back, so it fits
   * into an effect. created, go and pickRepo don't ask.
   */
  askBeforeLeaving: (ask: () => boolean | Promise<boolean>) => () => void;
  back: () => void;
}

/** What the Create sheet and the branch list read of a query. */
export interface SourceBranches {
  data?: BranchList;
  isPending: boolean;
  fetchStatus: "fetching" | "paused" | "idle";
}

/** Everything the New project dialog knows about one source of a project. */
export type ProjectSource = ListEntry & {
  label: string;
  icon: React.ReactNode;
  /** Only available for Personal projects (disabled with an info tooltip when Workspace is chosen). */
  personalOnly?: boolean;
  /** A hook, called for each source while the list shows, with the person's own computers. null = this source isn't offered here. */
  useRow?: (input: { machines: readonly ExecutionTarget[]; machinesLoading?: boolean }) => SourceRowState | null;
  /** A hook: the branches of what was chosen. Left out, the Create sheet has no list of them. */
  useBranches?: (draft: NewProjectDraft, target: ExecutionTarget | undefined) => SourceBranches;
} & (
    | { /** Its own step. */ Step: React.ComponentType<SourceStepProps>; opens?: undefined }
    | { /** The common step with which it begins. */ opens: NewProjectStep; Step?: undefined }
  );

/** What is on a computer is always personal, so the admin's rule against private threads takes it away. */
const useNoFolders = (): boolean => useBootstrap().data?.workspace.allowPrivateThreads === false;

/**
 * Where a new project can come from, in the order of the dialog. Another package adds a source, or puts it in the place of
 * another, with `projectSources.add({ … })`.
 */
export const projectSources = extendableList<ProjectSource>([
  {
    id: "github",
    order: 10,
    label: "GitHub repository",
    icon: <GitHubLogo size={15} />,
    useRow: useGitHubRow,
    Step: ({ pickRepo, back, scope }) => <GitHubStep onPick={pickRepo} onBack={back} scopeBadge={scope} />,
    useBranches: (draft) => useGitHubBranches(draft.repo?.owner, draft.repo?.name, { enabled: Boolean(draft.repo), staleTime: 60_000 }),
  },
  {
    id: "folder",
    order: 20,
    label: "Folder on a machine",
    icon: <Monitor className="size-4" />,
    personalOnly: true,
    useRow: ({ machines, machinesLoading }) => (useNoFolders() ? null : { hint: machinesHint(machines), loading: machinesLoading }),
    opens: { kind: "machine", purpose: "folder" },
    useBranches: (draft, target) =>
      useTargetBranches(target?.id, draft.path, { enabled: Boolean(target?.id && draft.path), staleTime: 15_000, retry: false }),
  },
  {
    id: "empty",
    order: 40,
    label: "Empty project",
    icon: <Inbox className="size-4" />,
    personalOnly: true,
    useRow: () => (useNoFolders() ? null : { hint: "No repository yet" }),
    opens: { kind: "machine", purpose: "empty" },
  },
]);

const NO_BRANCHES: SourceBranches = { isPending: false, fetchStatus: "idle" };

/** The branches of a draft. The hook belongs to its source, so whoever calls this has `key={draft.source}`. */
export function useDraftBranches(draft: NewProjectDraft, target: ExecutionTarget | undefined): SourceBranches {
  const [source] = React.useState(() => projectSources.find(draft.source)); // kept, as the dialog keeps its rows
  return source?.useBranches?.(draft, target) ?? NO_BRANCHES;
}
