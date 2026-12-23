/**
 * Stable ids of the cloud steps in ThreadCheckoutStatus.steps, in order: sandbox_request,
 * sandbox_start | sandbox_resume, then the injection steps (docs/cloud/CONTRACT.md "Injection").
 * `startup:<name>` repeats per startup entry.
 */
export type CheckoutSandboxStepId =
  | "sandbox_request"
  | "sandbox_start"
  | "sandbox_resume"
  | "sandbox_reuse"
  | "snapshot"
  | "agent_restart"
  | "agent_bootstrap"
  | "git_fetch"
  | "git_checkout"
  | "env_inject"
  | "harness_config"
  | "refresh"
  | "startup";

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
  scope: "person" | "workspace" | "service";
  /** memory: usedMb, limitMb and needMb (what this thread wants). count: limit, a number of sandboxes. */
  unit: "memory" | "count";
  usedMb?: number;
  limitMb?: number;
  needMb?: number;
  limit?: number;
  /** RFC 3339: the turn gives up then. */
  until: string;
}
