import type { CloudSandboxState } from "./cloud";

export type SandboxPreviewKind = "port" | "html";

export type SandboxPreviewVisibility = "link" | "workspace" | "private";

export type SandboxPreviewState = "awake" | "asleep" | "waking" | "revoked";

export interface SandboxPreview {
  id: string;
  workspaceId: string;
  threadId: string;
  sandboxId?: string;
  ownerUserId?: string;
  kind: SandboxPreviewKind;
  port?: number;
  filePath?: string;
  sizeBytes?: number;
  title: string;
  visibility: SandboxPreviewVisibility;
  url: string;
  path: string;
  state: SandboxPreviewState;
  sandboxState?: CloudSandboxState;
  isOwner: boolean;
  revokedAt?: string;
  createdAt: string;
  updatedAt: string;
  /** For the agent that made it, when it is not what it asked for. */
  note?: string;
}

export interface SandboxPreviewStatus {
  id: string;
  kind: SandboxPreviewKind;
  port?: number;
  filePath?: string;
  title: string;
  state: SandboxPreviewState;
  isOwner: boolean;
  signedIn: boolean;
  previewUrl: string;
}

export interface SandboxPreviewListResponse {
  previews: SandboxPreview[];
}

export interface ExposePortPreviewInput {
  port: number;
  title?: string;
  visibility?: SandboxPreviewVisibility;
}

export interface ExposeHtmlPreviewInput {
  file: Blob;
  filePath: string;
  title?: string;
  visibility?: SandboxPreviewVisibility;
}
