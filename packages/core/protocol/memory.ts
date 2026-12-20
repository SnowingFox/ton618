export type CaptainMemoryKind =
  | "decision"
  | "convention"
  | "preference"
  | "learning"
  | "fact";

export const CAPTAIN_MEMORY_KINDS: readonly CaptainMemoryKind[] = [
  "decision",
  "convention",
  "preference",
  "learning",
  "fact",
] as const;

export type CaptainMemorySource = "person" | "agent" | "import";

export interface CaptainMemory {
  id: string;
  workspaceId: string;
  captainId: string;
  kind: CaptainMemoryKind;
  text: string;
  detail?: string;
  source: CaptainMemorySource;
  sourceThreadId?: string;
  authorUserId?: string;
  authorName?: string;
  pinned: boolean;
  archived: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface CaptainMemoryCounts {
  total: number;
  active: number;
  pinned: number;
  archived: number;
  byKind: Record<CaptainMemoryKind, number>;
}

export interface CaptainMemoryListResponse {
  captainId: string;
  entries: CaptainMemory[];
  counts: CaptainMemoryCounts;
  canEdit: boolean;
  hasMore?: boolean;
  nextOffset?: number;
}

export interface CaptainMemoryMutationResponse {
  entry: CaptainMemory;
  created?: boolean;
  counts: CaptainMemoryCounts;
}

export interface CaptainMemoryDeleteResponse {
  deleted: boolean;
  id: string;
  counts: CaptainMemoryCounts;
}

export interface ListCaptainMemoryParams {
  kind?: CaptainMemoryKind;
  q?: string;
  includeArchived?: boolean;
  limit?: number;
  offset?: number;
}

export interface CreateCaptainMemoryInput {
  captainId: string;
  kind?: CaptainMemoryKind;
  text: string;
  detail?: string;
  pinned?: boolean;
  dedupe?: boolean;
  by?: string;
}

export interface UpdateCaptainMemoryInput {
  captainId: string;
  entryId: string;
  kind?: CaptainMemoryKind;
  text?: string;
  detail?: string;
  pinned?: boolean;
  archived?: boolean;
  by?: string;
}

export interface DeleteCaptainMemoryInput {
  captainId: string;
  entryId: string;
}

export function buildCaptainMemoryQuery(params?: ListCaptainMemoryParams): string {
  if (!params) return "";
  const qs = new URLSearchParams();
  if (params.kind) qs.set("kind", params.kind);
  if (params.q?.trim()) qs.set("q", params.q.trim());
  if (params.includeArchived) qs.set("includeArchived", "1");
  if (params.limit && params.limit > 0) qs.set("limit", String(params.limit));
  if (params.offset && params.offset > 0) qs.set("offset", String(params.offset));
  const raw = qs.toString();
  return raw ? `?${raw}` : "";
}

export type SharedContextWorkspaceEvent =
  | { type: "drive.updated"; threadId?: string; ts?: string }
  | { type: "memory.updated"; threadId?: string; ts?: string }
  | { type: "sandbox_preview.updated"; threadId?: string; ts?: string };
