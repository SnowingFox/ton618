import * as React from "react";
import { Folder } from "lucide-react";
import type { Project, ProjectScope } from "@ton618/core";
import { GitHubLogo } from "@ton618/ui";
import { extendableList, type ListEntry } from "../common/extendable-list";
import { GitHubTab } from "./github-tab";
import type { Repository } from "./repository-tab";

/** What the tab of a source gets. */
export interface SourceTabProps {
  pending: boolean;
  /** Personal or Workspace, for the left end of the footer. */
  scope: React.ReactNode;
  /** What `scope` is set to. */
  chosenScope: ProjectScope;
  /** Without a cloud: the computer that a new project goes to, the person's own or one that they chose. */
  computerId?: string;
  /** Creates the project from a repository: in the cloud, or on `computerId`. */
  create: (repository: Repository) => void;
  /** Nothing can be created now: it isn't known yet where, or the person has to choose a computer. The dialog shows that itself. */
  blocked: boolean;
  /** For a source that creates the project itself. While it works, `pending` is true and nothing else can be chosen. */
  setPending: (pending: boolean) => void;
  /** The project is there: closes the dialog without asking. If the tab was left meanwhile, the project only comes into the lists, with a note. */
  created: (project: Project) => void;
  /**
   * Asks before Escape, a click outside or another tab leaves this one; false stays. The latest question counts, and an answer
   * only as long as its question stands: don't register a new one on each render. Returns the way back, so it fits into an effect.
   */
  askBeforeLeaving: (ask: () => boolean | Promise<boolean>) => () => void;
  /** Closes the dialog, for a way to another page. */
  close: () => void;
}

/** One code provider in New project. `id` is the one that the server gives it (useCodeProvider). */
export interface ProjectSource extends ListEntry {
  label: string;
  icon: React.ReactNode;
  Tab: React.ComponentType<SourceTabProps>;
}

/**
 * The code providers that the page knows. The dialog shows the one that the server is set up for. Another package adds its own
 * with `projectSources.add({ … })`, and RepositoryTab gives it the same list.
 */
export const projectSources = extendableList<ProjectSource>([{ id: "github", label: "GitHub", icon: <GitHubLogo />, Tab: GitHubTab }]);

export const LOCAL_FOLDER = { id: "folder", label: "Local folder", icon: <Folder /> } as const;
