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
  /** Something else to know after a change of the address. */
  note?: string;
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
