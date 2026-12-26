import type {
  ExposeHtmlPreviewInput,
  ExposePortPreviewInput,
  SandboxPreview,
  SandboxPreviewListResponse,
  SandboxPreviewStatus,
  SandboxPreviewVisibility,
} from "../protocol/previews";
import { getActiveWorkspaceId, getCsrfToken } from "../stores/workspace-store";

export type PreviewRequestFn = <T>(
  path: string,
  options?: {
    method?: "GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE";
    body?: unknown;
    signal?: AbortSignal;
  },
) => Promise<T>;

export interface PreviewMultipartTransport {
  buildUrl: (path: string) => string;
  fetch: (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;
  getDefaultHeaders: () => Record<string, string>;
  getAuthToken: () => string | null | undefined;
  createError: (message: string, opts: { status: number; code?: string }) => Error;
}

const enc = (segment: string): string => encodeURIComponent(segment);

export interface SandboxPreviewsApi {
  exposePort(input: ExposePortPreviewInput, signal?: AbortSignal): Promise<SandboxPreview>;
  exposeHtml(input: ExposeHtmlPreviewInput, signal?: AbortSignal): Promise<SandboxPreview>;
  list(
    options?: { threadId?: string; includeRevoked?: boolean },
    signal?: AbortSignal,
  ): Promise<SandboxPreviewListResponse>;
  listByThread(
    threadId: string,
    options?: { includeRevoked?: boolean },
    signal?: AbortSignal,
  ): Promise<SandboxPreviewListResponse>;
  get(id: string, signal?: AbortSignal): Promise<SandboxPreview>;
  status(id: string, signal?: AbortSignal): Promise<SandboxPreviewStatus>;
  wake(id: string): Promise<SandboxPreview>;
  /** Who can open a port preview. Only for a person, never for an agent. */
  setVisibility(id: string, visibility: Exclude<SandboxPreviewVisibility, "private">): Promise<SandboxPreview>;
  revoke(id: string): Promise<SandboxPreview>;
}

export function createSandboxPreviewsApi(
  req: PreviewRequestFn,
  transport: PreviewMultipartTransport,
): SandboxPreviewsApi {
  const postMultipart = async <T>(
    path: string,
    form: FormData,
    signal?: AbortSignal,
  ): Promise<T> => {
    const headers: Record<string, string> = {
      Accept: "application/json",
      "X-Requested-With": "XMLHttpRequest",
      ...transport.getDefaultHeaders(),
    };
    delete headers["Content-Type"];
    delete headers["content-type"];
    const token = transport.getAuthToken();
    if (token) headers.Authorization = `Bearer ${token}`;
    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) headers["X-Workspace-ID"] = activeWorkspaceId;
    const csrf = getCsrfToken();
    if (csrf) headers["X-Ton618-CSRF"] = csrf;

    const response = await transport.fetch(transport.buildUrl(path), {
      method: "POST",
      headers,
      body: form,
      credentials: "include",
      signal,
    });
    if (!response.ok) {
      let code: string | undefined = response.status === 413 ? "preview_too_large" : undefined;
      let message =
        response.status === 413
          ? "HTML preview exceeds the 20 MiB limit."
          : `Request failed (${response.status})`;
      try {
        const text = await response.text();
        if (text) {
          const parsed = JSON.parse(text) as Record<string, unknown>;
          if (typeof parsed.code === "string") code = parsed.code;
          if (typeof parsed.message === "string") message = parsed.message;
          else if (typeof parsed.error === "string") message = parsed.error;
        }
      } catch {
        // non-JSON error
      }
      throw transport.createError(message, { status: response.status, code });
    }
    return (await response.json()) as T;
  };

  return {
    exposePort(input, signal) {
      return req<SandboxPreview>("/api/previews", {
        method: "POST",
        body: {
          kind: "port",
          port: input.port,
          ...(input.title ? { title: input.title } : {}),
          ...(input.visibility ? { visibility: input.visibility } : {}),
        },
        signal,
      });
    },
    exposeHtml(input, signal) {
      const form = new FormData();
      form.append("kind", "html");
      form.append("filePath", input.filePath);
      if (input.title) form.append("title", input.title);
      if (input.visibility) form.append("visibility", input.visibility);
      const fileName = input.filePath.split("/").pop() || "index.html";
      form.append("file", input.file, fileName);
      return postMultipart<SandboxPreview>("/api/previews", form, signal);
    },
    list(options = {}, signal) {
      const q = new URLSearchParams();
      if (options.threadId) q.set("threadId", options.threadId);
      if (options.includeRevoked) q.set("includeRevoked", "1");
      const qs = q.toString();
      return req<SandboxPreviewListResponse>(`/api/previews${qs ? `?${qs}` : ""}`, { signal });
    },
    listByThread(threadId, options = {}, signal) {
      const qs = options.includeRevoked ? "?includeRevoked=1" : "";
      return req<SandboxPreviewListResponse>(`/api/threads/${enc(threadId)}/previews${qs}`, {
        signal,
      });
    },
    get(id, signal) {
      return req<SandboxPreview>(`/api/previews/${enc(id)}`, { signal });
    },
    status(id, signal) {
      return req<SandboxPreviewStatus>(`/api/previews/${enc(id)}/status`, { signal });
    },
    wake(id) {
      return req<SandboxPreview>(`/api/previews/${enc(id)}/wake`, {
        method: "POST",
        body: {},
      });
    },
    setVisibility(id, visibility) {
      return req<SandboxPreview>(`/api/previews/${enc(id)}`, {
        method: "PATCH",
        body: { visibility },
      });
    },
    revoke(id) {
      return req<SandboxPreview>(`/api/previews/${enc(id)}`, {
        method: "DELETE",
      });
    },
  };
}
