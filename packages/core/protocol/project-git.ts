import type { CheckoutFix } from "./targets";

/** Whether the cloud could clone a repository for the person who asks (server: protocol.ProjectGitCheck). */
export interface ProjectGitCheck {
  ok: boolean;
  /** `no_answer`: the Git host couldn't be asked, which says nothing about the person's access. */
  status: "ok" | "no_remote" | "not_cloneable" | "device_offline" | "no_access" | "no_answer";
  /** What is missing and what to do. */
  message: string;
  /** What the person can do about it from here. */
  fix?: CheckoutFix;
  /** The repository `fix` is for. It may be another folder's than the project's own. */
  address?: string;
  /** Something else to know after a change of the address. */
  note?: string;
}

/** POST /api/projects/check-folder: what adding these folders would make, before they are added. */
export interface ProjectFolderCheck {
  /** The origin of the folder `check` is about, when it has one that can be shown. */
  detected?: string;
  /** About the first folder that the cloud can't clone, else about the first one. */
  check: ProjectGitCheck;
  /** That folder, as it was sent, when there are several: one is enough to close the project. */
  folder?: string;
  /** The project would be the person's alone and stay on its device. */
  onlyYou: boolean;
  /** Why the folder can't be added at all. */
  refused?: string;
}

/** GET /api/projects/{id}/git-address. */
export interface ProjectGitAddress {
  /** The saved address (`Project.repoUrl`), "" when there is none. */
  address: string;
  /** The folder's origin when it isn't the saved address. Never saved without a person. */
  detected?: string;
  /** About `address`, or about the folder's origin while nothing is saved. */
  check: ProjectGitCheck;
  canEdit: boolean;
}
