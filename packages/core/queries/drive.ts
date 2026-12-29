import { useCallback } from "react";
import {
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  DeleteDriveEntryInput,
  DriveDeleteResponse,
  DriveEntry,
  DriveListParams,
  DriveListResponse,
  DriveStatResponse,
  DriveSummary,
  DriveUploadResponse,
  DriveVersionsResponse,
  MoveDriveEntryInput,
  RestoreDriveVersionInput,
  UploadDriveFileInput,
} from "../protocol/drive";
import { queryKeys } from "./keys";
import { dropRefusedCaptainStore } from "./thread-access-loss";

export { isCaptainRefusal } from "./thread-access-loss";

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

export function useDriveSummary(
  captainId: string | null | undefined,
  options?: QueryOptionOverrides<DriveSummary, ReturnType<typeof queryKeys.drive.summary>>,
) {
  const api = useApi();
  const id = captainId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.drive.summary(id),
    queryFn: ({ signal }) => api.getDriveSummary(id, signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

export function useDriveEntries(
  captainId: string | null | undefined,
  params?: DriveListParams,
  options?: QueryOptionOverrides<DriveListResponse, ReturnType<typeof queryKeys.drive.entries>>,
) {
  const api = useApi();
  const id = captainId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.drive.entries(id, params),
    queryFn: ({ signal }) => api.listDriveEntries(id, params, signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

/** Most entries the server sends for one folder or one search (`MaxDriveListEntries`). */
export const DRIVE_LIST_MAX = 1000;

/** The folders of a Drive that are open in a tree, each read on its own ("" is the top). */
export function useDriveFolders(captainId: string | null | undefined, paths: readonly string[], options?: { enabled?: boolean }) {
  const api = useApi();
  const id = captainId?.trim() ?? "";
  return useQueries({
    queries: paths.map((path) => ({
      queryKey: queryKeys.drive.entries(id, { path }),
      queryFn: ({ signal }: { signal: AbortSignal }) => api.listDriveEntries(id, { path }, signal),
      enabled: Boolean(id) && (options?.enabled ?? true),
    })),
  });
}

export function useDriveStat(
  captainId: string | null | undefined,
  path: string | null | undefined,
  options?: QueryOptionOverrides<DriveStatResponse, ReturnType<typeof queryKeys.drive.stat>>,
) {
  const api = useApi();
  const id = captainId?.trim() ?? "";
  const p = path?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.drive.stat(id, p),
    queryFn: ({ signal }) => api.statDriveEntry(id, p, signal),
    enabled: Boolean(id && p) && (options?.enabled ?? true),
  });
}

export function useDriveVersions(
  captainId: string | null | undefined,
  path: string | null | undefined,
  options?: QueryOptionOverrides<DriveVersionsResponse, ReturnType<typeof queryKeys.drive.versions>>,
) {
  const api = useApi();
  const id = captainId?.trim() ?? "";
  const p = path?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.drive.versions(id, p),
    queryFn: ({ signal }) => api.listDriveVersions(id, p, signal),
    enabled: Boolean(id && p) && (options?.enabled ?? true),
  });
}

export function useDriveFileText(
  captainId: string | null | undefined,
  path: string | null | undefined,
  version?: number,
  options?: QueryOptionOverrides<string, ReturnType<typeof queryKeys.drive.text>>,
) {
  const api = useApi();
  const id = captainId?.trim() ?? "";
  const p = path?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.drive.text(id, p, version),
    queryFn: async ({ signal }) => {
      const { bytes } = await api.fetchDriveFileBytes(id, p, { version, signal });
      return new TextDecoder("utf-8", { fatal: false }).decode(bytes);
    },
    enabled: Boolean(id && p) && (options?.enabled ?? true),
  });
}

/** For a file read outside of these queries (a PDF): a refusal counts for the captain's whole Drive. */
export function useDriveRefusal(captainId: string): (error: unknown) => void {
  const queryClient = useQueryClient();
  return useCallback(
    (error: unknown) => dropRefusedCaptainStore(queryClient, error, queryKeys.drive.captain(captainId)),
    [queryClient, captainId],
  );
}

export function useUploadDriveFile() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<DriveUploadResponse, Error, UploadDriveFileInput>({
    mutationFn: (input) => api.uploadDriveFile(input),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.drive.captain(input.captainId) });
    },
  });
}

export function useCreateDriveFolder() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<DriveEntry, Error, { captainId: string; path: string }>({
    mutationFn: ({ captainId, path }) => api.createDriveFolder(captainId, path),
    onSuccess: (_res, { captainId }) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.drive.captain(captainId) });
    },
  });
}

export function useMoveDriveEntry() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<DriveEntry, Error, MoveDriveEntryInput>({
    mutationFn: (input) => api.moveDriveEntry(input),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.drive.captain(input.captainId) });
    },
  });
}

export function useRestoreDriveVersion() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<DriveEntry, Error, RestoreDriveVersionInput>({
    mutationFn: (input) => api.restoreDriveVersion(input),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.drive.captain(input.captainId) });
    },
  });
}

export function useDeleteDriveEntry() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<DriveDeleteResponse, Error, DeleteDriveEntryInput>({
    mutationFn: (input) => api.deleteDriveEntry(input),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.drive.captain(input.captainId) });
    },
  });
}
