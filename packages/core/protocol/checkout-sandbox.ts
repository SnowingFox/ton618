import type { WorkPause } from "./billing-limits";

/** The sandbox a cloud turn was set up in (ThreadCheckoutStatus.sandbox, TON-203). */
export interface CheckoutSandboxInfo {
  sandboxId: string;
  requestId: string;
  startedFrom?: "snapshot" | "template";
  resumed?: boolean;
  /** The snapshot it started from: "main @ a1b2c3d". */
  snapshotBranch?: string;
  snapshotCommit?: string;
  /** No snapshot for this repo yet; one is building in the background. */
  snapshotBuilding?: boolean;
  /** The snapshot was missing (evicted) or broken; set up from scratch. */
  snapshotUnavailable?: boolean;
  /** The restored snapshot: provider name ("ton618-acme-web-1a2b3c:main"), size and when taken. */
  snapshotName?: string;
  snapshotBytes?: number;
  snapshotAt?: string;
  /** The snapshot this start queued in the background ("Building a snapshot for main · View"). */
  snapshotBuildId?: string;
  snapshotBuildBranch?: string;
  projectId?: string;
  /** The sandbox has no project code; `noCodeReason` says why (TON-209). */
  noCode?: boolean;
  noCodeReason?: string;
  /** A person started it without the code, and it can still be had (TON-545). codeWanted: it comes with the next turn. */
  getCode?: boolean;
  codeWanted?: boolean;
  /** The folder with files from before the code came. */
  earlierFiles?: string;
  /** Side thread sharing its parent's sandbox (TON-217): parent thread code ("TH-7"). */
  sharedWithCode?: string;
  /** True when the side turn attached directly to an already-running parent sandbox. */
  sharedAttached?: boolean;
  providerLabel?: string;
  serviceName?: string;
  size?: string;
}

/** What a waiting cloud turn waits for. Of a service, only that it is busy: its numbers are the operator's. */
export interface CheckoutPlace {
  /** workspace: the memory of its plan. credits: the turn is paused, `pause` says why. */
  scope: "person" | "workspace" | "service" | "credits";
  /** How many came earlier and wait for the same. Absent on older servers. */
  ahead?: number;
  pause?: WorkPause;
  /** memory: usedMb, limitMb and needMb (what this thread wants). count: used of limit sandboxes run. */
  unit: "memory" | "count";
  usedMb?: number;
  limitMb?: number;
  needMb?: number;
  /** Absent on older servers. */
  used?: number;
  limit?: number;
  /** RFC 3339: the turn gives up then. Absent: it waits until there is room or a person stops it. */
  until?: string;
}
