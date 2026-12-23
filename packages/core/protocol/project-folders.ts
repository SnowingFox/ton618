/** The most folders one project may have (owner 2026-12-18; the server answers 422 past it). */
export const MAX_PROJECT_FOLDERS = 10;

/** One local folder of a project (TON-194). */
export interface ProjectFolder {
  id: string;
  name: string;
  /** The thread's working directory; its paths are the project's locations. */
  primary: boolean;
  /** The repository an extra folder is a checkout of. */
  repoUrl?: string;
  /** Where the folder is on each of the caller's machines; a project machine missing here is "Not on <machine>". */
  paths: ProjectFolderPath[];
}

export interface ProjectFolderPath {
  targetId: string;
  path: string;
}
