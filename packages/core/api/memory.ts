import type { BotMemory } from "../protocol/fleet";
import {
  buildCaptainMemoryQuery,
  type CaptainMemory,
  type CaptainMemoryDeleteResponse,
  type CaptainMemoryListResponse,
  type CaptainMemoryMutationResponse,
  type CreateCaptainMemoryInput,
  type ListCaptainMemoryParams,
  type UpdateCaptainMemoryInput,
} from "../protocol/memory";

export type MemoryRequestFn = <T>(
  path: string,
  options?: {
    method?: "GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE";
    body?: unknown;
    signal?: AbortSignal;
  },
) => Promise<T>;

const enc = (segment: string): string => encodeURIComponent(segment);

export interface CaptainMemoryApi {
  list(
    captainId: string,
    params?: ListCaptainMemoryParams,
    signal?: AbortSignal,
  ): Promise<CaptainMemoryListResponse>;
  get(captainId: string, entryId: string, signal?: AbortSignal): Promise<CaptainMemory>;
  create(input: CreateCaptainMemoryInput): Promise<CaptainMemoryMutationResponse>;
  update(input: UpdateCaptainMemoryInput): Promise<CaptainMemoryMutationResponse>;
  delete(captainId: string, entryId: string): Promise<CaptainMemoryDeleteResponse>;
  getLegacy(id: string, signal?: AbortSignal): Promise<BotMemory>;
  addLegacy(id: string, fact: string, options?: { date?: string; by?: string }): Promise<BotMemory>;
}

export function createCaptainMemoryApi(req: MemoryRequestFn): CaptainMemoryApi {
  return {
    list(captainId, params, signal) {
      return req<CaptainMemoryListResponse>(
        `/api/captains/${enc(captainId)}/memory${buildCaptainMemoryQuery(params)}`,
        { signal },
      );
    },
    get(captainId, entryId, signal) {
      return req<CaptainMemory>(
        `/api/captains/${enc(captainId)}/memory/${enc(entryId)}`,
        { signal },
      );
    },
    create(input) {
      const { captainId, ...body } = input;
      return req<CaptainMemoryMutationResponse>(
        `/api/captains/${enc(captainId)}/memory`,
        { method: "POST", body },
      );
    },
    update(input) {
      const { captainId, entryId, ...body } = input;
      return req<CaptainMemoryMutationResponse>(
        `/api/captains/${enc(captainId)}/memory/${enc(entryId)}`,
        { method: "PATCH", body },
      );
    },
    delete(captainId, entryId) {
      return req<CaptainMemoryDeleteResponse>(
        `/api/captains/${enc(captainId)}/memory/${enc(entryId)}`,
        { method: "DELETE" },
      );
    },
    getLegacy(id, signal) {
      return req<BotMemory>(`/api/bots/${enc(id)}/memory`, { signal });
    },
    addLegacy(id, fact, options = {}) {
      return req<BotMemory>(`/api/bots/${enc(id)}/memory`, {
        method: "POST",
        body: { fact, date: options.date, by: options.by },
      });
    },
  };
}
