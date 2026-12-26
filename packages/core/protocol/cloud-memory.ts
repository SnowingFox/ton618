import type { CloudSandbox } from "./cloud";
import type { CloudSharedThreads } from "./cloud-shared-threads";

/** How many sandboxes of one person run now, over all their workspaces, and how many may (TON-495). A shared one counts once. */
export interface CloudRunning {
  running: number;
  allowed: number;
}

/** GET /api/cloud/memory: what holds the caller's Cloud memory, over all their workspaces (TON-424). */
export interface CloudMemory {
  /** Everything that holds memory now. Paused sandboxes hold none. */
  usedMb: number;
  /** 0 = no cap. */
  allowedMb: number;
  /** How many of them run now, and how many may (0 = no cap, TON-495). Absent on older servers. */
  running?: number;
  allowedRunning?: number;
  sandboxes: CloudMemorySandbox[];
  /** The provider's account. Only the server's operator gets it. */
  service?: { name: string; usedMb: number; allowedMb: number; balanceMicros: number; readAt?: string };
}

export interface CloudMemorySandbox extends CloudSharedThreads, Pick<CloudSandbox, "id" | "state" | "used" | "useCount" | "failure" | "savesFirst"> {
  /** The thread's fields are missing when the caller can't open it any more. */
  threadId?: string;
  threadCode?: string;
  threadTitle?: string;
  /** The thread's. */
  projectId?: string;
  workspaceId?: string;
  size?: string;
  memoryMb: number;
  /** A turn runs there. */
  working: boolean;
  /** When this state began. */
  since?: string;
  keepUntil?: string;
}
