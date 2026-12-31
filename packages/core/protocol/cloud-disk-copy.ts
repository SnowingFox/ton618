import type { CloudThreadRef } from "./cloud";

/** One checked copy of a sandbox's /workspace on the server (TON-362). */
export interface CloudDiskCopy {
  id: string;
  at: string;
  bytes: number;
  complete: boolean;
  notSaved?: string[];
  notSavedCount?: number;
  /** Secret files in Git's history: every commit is there, but not what these had in it. */
  emptied?: string[];
  emptiedCount?: number;
  /** Why the list of the files itself may not be all. */
  doubts?: string[];
  /** Packages and caches, which are never copied. */
  installed?: string[];
  threads: CloudThreadRef[];
  /** Missing while the sandbox is there: then the copy has no date. */
  keptUntil?: string;
}
