import type { SharedDriveFile } from "../protocol/thread-chat";
import {
  buildDriveFilePath,
  validateDriveCaptainId,
  validateDrivePathSegments,
  type DeleteDriveEntryInput,
  type DriveDeleteResponse,
  type DriveEntry,
  type DriveListParams,
  type DriveListResponse,
  type DriveStatResponse,
  type DriveSummary,
  type DriveUploadResponse,
  type DriveVersionsResponse,
  type MoveDriveEntryInput,
  type RestoreDriveVersionInput,
  type UploadDriveFileInput,
} from "../protocol/drive";
import {
  getActiveWorkspaceId,
  getCsrfToken,
} from "../stores/workspace-store";
import {
  type Ton618ApiTransport,
  type StripThis,
  Ton618ApiError,
  enc,
  asArray,
} from "./client-transport";

export const driveClientMethods = {
  driveFileUrl(
    this: Ton618ApiTransport,
    captainId: string,
    filePath: string,
    options?: { version?: number; sha?: string; download?: boolean },
  ): string {
    return this.buildUrl(buildDriveFilePath(captainId, filePath, options));
  },

  /** One version of a Drive file by its id, with the caller's rights now (TON-428). */
  getSharedDriveFile(this: Ton618ApiTransport, captainId: string, entryId: string, version: number, signal?: AbortSignal): Promise<SharedDriveFile> {
    return this.request<SharedDriveFile>(`/api/drive/${encodeURIComponent(captainId)}/by-id/${encodeURIComponent(entryId)}?v=${version}`, { signal });
  },

  getDriveSummary(this: Ton618ApiTransport, captainId: string, signal?: AbortSignal): Promise<DriveSummary> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    return this.request<DriveSummary>(`/api/drive/${enc(safeCaptainId)}/summary`, { signal });
  },

  async listDriveEntries(
    this: Ton618ApiTransport,
    captainId: string,
    params?: DriveListParams,
    signal?: AbortSignal,
  ): Promise<DriveListResponse> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    const cleanPath = params?.path
      ? validateDrivePathSegments(params.path, { allowEmpty: true }).join("/")
      : undefined;
    const data = await this.request<DriveListResponse>(`/api/drive/${enc(safeCaptainId)}/entries`, {
      query: {
        path: cleanPath || undefined,
        recursive: params?.recursive ? "1" : undefined,
        q: params?.q || undefined,
        limit: params?.limit,
      },
      signal,
    });
    return { ...data, entries: asArray<DriveEntry>(data?.entries) };
  },

  statDriveEntry(this: Ton618ApiTransport, captainId: string, path: string, signal?: AbortSignal): Promise<DriveStatResponse> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    const cleanPath = validateDrivePathSegments(path).join("/");
    return this.request<DriveStatResponse>(`/api/drive/${enc(safeCaptainId)}/stat`, {
      query: { path: cleanPath },
      signal,
    });
  },

  listDriveVersions(this: Ton618ApiTransport, captainId: string, path: string, signal?: AbortSignal): Promise<DriveVersionsResponse> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    const cleanPath = validateDrivePathSegments(path).join("/");
    return this.request<DriveVersionsResponse>(`/api/drive/${enc(safeCaptainId)}/versions`, {
      query: { path: cleanPath },
      signal,
    });
  },

  /** Fetch raw bytes of a Drive file (for CLI `ton drive get` and text/markdown preview). */
  async fetchDriveFileBytes(
    this: Ton618ApiTransport,
    captainId: string,
    filePath: string,
    options?: { version?: number; sha?: string; signal?: AbortSignal },
  ): Promise<{ bytes: Uint8Array; contentType: string }> {
    const url = this.buildUrl(buildDriveFilePath(captainId, filePath, { version: options?.version, sha: options?.sha }));
    const headers: Record<string, string> = {
      ...this.defaultHeaders,
    };
    const token = this.getAuthToken?.();
    if (token) headers.Authorization = `Bearer ${token}`;
    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) headers["X-Workspace-ID"] = activeWorkspaceId;
    const response = await this.fetchImpl(url, {
      method: "GET",
      headers,
      credentials: "include",
      signal: options?.signal,
    });
    if (!response.ok) {
      let code: string | undefined;
      let message = `Failed to read Drive file (${response.status})`;
      try {
        const text = await response.text();
        if (text) {
          const parsed = JSON.parse(text) as Record<string, unknown>;
          if (typeof parsed.code === "string") code = parsed.code;
          if (typeof parsed.error === "string") message = parsed.error;
          else if (typeof parsed.message === "string") message = parsed.message;
        }
      } catch {
        // Non-JSON error body
      }
      throw new Ton618ApiError(message, { status: response.status, code });
    }
    const buf = await response.arrayBuffer();
    return {
      bytes: new Uint8Array(buf),
      contentType: response.headers.get("Content-Type") || "application/octet-stream",
    };
  },

  /** Stream a file upload into a captain's Drive (multipart/form-data, up to 100 MiB). */
  async uploadDriveFile(this: Ton618ApiTransport, input: UploadDriveFileInput): Promise<DriveUploadResponse> {
    const { captainId, file, path, name, mimeType, note, onProgress, signal } = input;
    const safeCaptainId = validateDriveCaptainId(captainId);
    const normalizedPath = path
      ? `${validateDrivePathSegments(path).join("/")}${path.trim().endsWith("/") ? "/" : ""}`
      : undefined;
    const apiPath = `/api/drive/${enc(safeCaptainId)}/upload`;
    const url = this.buildUrl(apiPath);
    const filename =
      name ||
      (typeof File !== "undefined" && file instanceof File ? file.name : "") ||
      (normalizedPath ? normalizedPath.replace(/\/+$/, "").split("/").pop() || "file" : "file");

    const form = new FormData();
    if (normalizedPath) form.append("path", normalizedPath);
    const resolvedMime = mimeType || file.type;
    if (resolvedMime) form.append("mimeType", resolvedMime);
    if (note) form.append("note", note);
    form.append("file", file, filename);

    const headers: Record<string, string> = {
      Accept: "application/json",
      "X-Requested-With": "XMLHttpRequest",
      ...this.defaultHeaders,
    };
    delete headers["Content-Type"];
    delete headers["content-type"];
    const token = this.getAuthToken?.();
    if (token) headers.Authorization = `Bearer ${token}`;
    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) headers["X-Workspace-ID"] = activeWorkspaceId;
    const csrfToken = getCsrfToken();
    if (csrfToken) headers["X-Ton618-CSRF"] = csrfToken;

    if (typeof XMLHttpRequest !== "undefined" && onProgress) {
      return new Promise<DriveUploadResponse>((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        let settled = false;
        const onAbort = () => {
          if (!settled) xhr.abort();
        };
        signal?.addEventListener("abort", onAbort, { once: true });
        const done = () => signal?.removeEventListener("abort", onAbort);

        xhr.open("POST", url, true);
        xhr.withCredentials = true;
        for (const [k, v] of Object.entries(headers)) xhr.setRequestHeader(k, v);
        xhr.upload.onprogress = (ev) => {
          if (ev.lengthComputable && ev.total > 0) {
            onProgress(Math.min(0.99, ev.loaded / ev.total));
          }
        };
        xhr.onload = () => {
          if (settled) return;
          settled = true;
          done();
          const text = typeof xhr.responseText === "string" ? xhr.responseText : "";
          if (xhr.status >= 200 && xhr.status < 300) {
            try {
              onProgress(1);
              resolve(JSON.parse(text) as DriveUploadResponse);
            } catch {
              reject(new Ton618ApiError("Invalid upload response from server", { status: xhr.status }));
            }
            return;
          }
          let code: string | undefined = xhr.status === 413 ? "payload_too_large" : undefined;
          let message = xhr.status === 413 ? "File exceeds the 100 MiB Drive limit." : `Upload failed (${xhr.status})`;
          try {
            if (text) {
              const parsed = JSON.parse(text) as Record<string, unknown>;
              if (typeof parsed.code === "string") code = parsed.code;
              if (typeof parsed.error === "string") message = parsed.error;
              else if (typeof parsed.message === "string") message = parsed.message;
            }
          } catch {
            // Non-JSON error body
          }
          reject(new Ton618ApiError(message, { status: xhr.status, code }));
        };
        xhr.onerror = () => {
          if (settled) return;
          settled = true;
          done();
          reject(new Error("Upload failed — check your connection."));
        };
        xhr.onabort = () => {
          if (settled) return;
          settled = true;
          done();
          const err = new Error("Upload cancelled");
          err.name = "AbortError";
          reject(err);
        };
        xhr.send(form);
      });
    }

    const response = await this.fetchImpl(url, {
      method: "POST",
      headers,
      body: form,
      credentials: "include",
      signal,
    });
    if (!response.ok) {
      let code: string | undefined = response.status === 413 ? "payload_too_large" : undefined;
      let message = response.status === 413 ? "File exceeds the 100 MiB Drive limit." : `Upload failed (${response.status})`;
      try {
        const text = await response.text();
        if (text) {
          const parsed = JSON.parse(text) as Record<string, unknown>;
          if (typeof parsed.code === "string") code = parsed.code;
          if (typeof parsed.error === "string") message = parsed.error;
          else if (typeof parsed.message === "string") message = parsed.message;
        }
      } catch {
        // Non-JSON error body
      }
      throw new Ton618ApiError(message, { status: response.status, code });
    }
    onProgress?.(1);
    return (await response.json()) as DriveUploadResponse;
  },

  createDriveFolder(this: Ton618ApiTransport, captainId: string, path: string): Promise<DriveEntry> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    const cleanPath = validateDrivePathSegments(path).join("/");
    return this.request<DriveEntry>(`/api/drive/${enc(safeCaptainId)}/folders`, {
      method: "POST",
      body: { path: cleanPath },
    });
  },

  moveDriveEntry(this: Ton618ApiTransport, input: MoveDriveEntryInput): Promise<DriveEntry> {
    const safeCaptainId = validateDriveCaptainId(input.captainId);
    const cleanFrom = validateDrivePathSegments(input.from).join("/");
    const cleanTo = validateDrivePathSegments(input.to).join("/");
    return this.request<DriveEntry>(`/api/drive/${enc(safeCaptainId)}/move`, {
      method: "POST",
      body: { from: cleanFrom, to: cleanTo, overwrite: input.overwrite ?? false },
    });
  },

  restoreDriveVersion(this: Ton618ApiTransport, input: RestoreDriveVersionInput): Promise<DriveEntry> {
    const safeCaptainId = validateDriveCaptainId(input.captainId);
    const cleanPath = validateDrivePathSegments(input.path).join("/");
    return this.request<DriveEntry>(`/api/drive/${enc(safeCaptainId)}/restore`, {
      method: "POST",
      body: { path: cleanPath, version: input.version },
    });
  },

  deleteDriveEntry(this: Ton618ApiTransport, input: DeleteDriveEntryInput): Promise<DriveDeleteResponse> {
    const fileUrl = buildDriveFilePath(input.captainId, input.path);
    return this.request<DriveDeleteResponse>(fileUrl, {
      method: "DELETE",
      query: { recursive: input.recursive ? "1" : undefined },
    });
  },
};

export type DriveClientMethods = StripThis<typeof driveClientMethods>;
