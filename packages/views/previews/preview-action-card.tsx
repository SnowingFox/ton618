import * as React from "react";
import { ExternalLink, FileCode2, Globe, Trash2 } from "lucide-react";
import {
  usePlatform,
  useRevokePreview,
  useSandboxPreview,
  useShellStore,
  useThread,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  Pressable,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { getWorkspacePanelStore } from "../workspace-panel/workspace-panel-store";
import { previewTabId, resolvePreviewFrameUrl } from "../workspace-panel/preview-tab-ids";

export interface PreviewActionCardProps {
  previewId: string;
  threadId?: string;
  fallbackKind?: string;
  fallbackTitle?: string;
  fallbackPort?: number;
  fallbackFilePath?: string;
}

/**
 * Quiet hairline "Exposed a preview" card rendered inline in a thread transcript when an agent
 * invokes `ton preview expose` (TON-253). Clicking opens the preview in the right-pane Preview tab.
 */
export function PreviewActionCard({
  previewId,
  threadId,
  fallbackKind,
  fallbackTitle,
  fallbackPort,
  fallbackFilePath,
}: PreviewActionCardProps): React.JSX.Element {
  const platform = usePlatform();
  const previewQuery = useSandboxPreview(previewId, { refetchOnWindowFocus: false });
  const revokeMutation = useRevokePreview();
  const preview = previewQuery.data;
  const resolvedThreadId = preview?.threadId || threadId || "";
  const threadQuery = useThread(resolvedThreadId || undefined, { enabled: Boolean(resolvedThreadId) });
  const isBot = Boolean(threadQuery.data?.thread?.isCaptain);

  const openInRightPane = React.useCallback(() => {
    if (!resolvedThreadId) return;
    getWorkspacePanelStore().openTab(resolvedThreadId, previewTabId(previewId), { isBot });
    if (isBot) {
      useShellStore.getState().setBotWorkspacePanelOpen(resolvedThreadId, true);
    } else {
      useShellStore.getState().setWorkspacePanelOpen("thread", true);
    }
  }, [resolvedThreadId, previewId, isBot]);

  const handleRevoke = React.useCallback(
    (e: React.MouseEvent) => {
      e.stopPropagation();
      revokeMutation.mutate(
        { id: previewId, threadId: resolvedThreadId || undefined },
        {
          onSuccess: () => toast.success("Preview revoked"),
          onError: (err) => toast.error(err.message || "Couldn't revoke preview"),
        },
      );
    },
    [previewId, resolvedThreadId, revokeMutation],
  );

  if (previewQuery.isLoading && !preview) {
    return (
      <div
        className="my-2 rounded-[8px] border-[0.5px] border-border-1 bg-card px-3.5 py-2.5"
        aria-hidden="true"
        data-slot="preview-action-card-skeleton"
      >
        <Skeleton className="h-3 w-28 rounded-[3px]" />
        <div className="mt-2 flex items-center gap-2">
          <Skeleton className="size-3.5 rounded-full" />
          <Skeleton className="h-3.5 w-14 rounded-[3px]" />
          <Skeleton className="h-3.5 w-44 rounded-[3px]" />
          <Skeleton className="ml-auto h-3.5 w-16 rounded-[3px]" />
        </div>
      </div>
    );
  }

  const kind = preview?.kind ?? (fallbackKind === "html" ? "html" : "port");
  const isHtml = kind === "html";
  const port = preview?.port ?? fallbackPort;
  const filePath = preview?.filePath ?? fallbackFilePath;
  const title = preview?.title || fallbackTitle || (isHtml ? filePath || "HTML preview" : `Port ${port ?? ""}`);
  const state = preview?.state ?? (isHtml ? "awake" : "asleep");
  const isRevoked = state === "revoked" || Boolean(preview?.revokedAt);
  const frameUrl = resolvePreviewFrameUrl(previewId, kind, platform.apiBaseUrl);
  const externalHref = preview?.url && /^https?:\/\//i.test(preview.url) ? preview.url : frameUrl;

  return (
    <div
      className="group/preview-card my-2 overflow-hidden rounded-[8px] border-[0.5px] border-border-1 bg-card transition-colors duration-fast hover:border-border-2"
      data-slot="preview-action-card"
      data-preview-id={previewId}
      data-preview-state={state}
    >
      <div className="flex items-center justify-between gap-2 border-b-[0.5px] border-border-1/70 px-3.5 py-1.5">
        <span className="text-[11px] font-medium text-muted-foreground-2">
          Exposed a preview
        </span>
        <div className="flex items-center gap-0.5">
          {!isRevoked && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Open preview in new tab"
                    onClick={(e: React.MouseEvent) => {
                      e.stopPropagation();
                      window.open(externalHref, "_blank", "noopener,noreferrer");
                    }}
                    className="size-5 text-muted-foreground-3 opacity-80 hover:text-foreground hover:opacity-100"
                  >
                    <ExternalLink className="size-3" />
                  </Button>
                }
              />
              <TooltipContent>Open in new tab</TooltipContent>
            </Tooltip>
          )}
          {preview?.isOwner && !isRevoked && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Revoke preview"
                    disabled={revokeMutation.isPending}
                    onClick={handleRevoke}
                    className="size-5 text-muted-foreground-3 opacity-80 hover:text-destructive hover:opacity-100"
                  >
                    <Trash2 className="size-3" />
                  </Button>
                }
              />
              <TooltipContent>Revoke preview</TooltipContent>
            </Tooltip>
          )}
        </div>
      </div>

      <Pressable
        onClick={openInRightPane}
        disabled={!resolvedThreadId}
        className="flex w-full items-center gap-2 px-3.5 py-2.5 text-left transition-colors duration-fast hover:bg-secondary/40 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
      >
        {isHtml ? (
          <FileCode2 className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
        ) : (
          <Globe className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
        )}
        <span className="shrink-0 text-[12px] text-muted-foreground tabular-nums">
          {isHtml ? "HTML" : `Port ${port ?? ""}`}
        </span>
        <span
          className={cn(
            "min-w-0 flex-1 truncate text-[13px] font-medium text-foreground",
            isRevoked && "line-through opacity-60",
          )}
          title={title}
        >
          {title}
        </span>
        <span className="hidden shrink-0 text-[12px] text-muted-foreground-3 sm:inline">
          {isHtml ? (filePath?.split("/").pop() || "Snapshot") : "Cloud sandbox"}
        </span>
        <span
          className={cn(
            "inline-flex shrink-0 items-center gap-1 text-[12px]",
            state === "awake"
              ? "text-emerald-600 dark:text-emerald-400"
              : "text-muted-foreground-2",
          )}
        >
          {state === "waking" ? (
            <DotGridLoader size={8} label="Waking" />
          ) : (
            <span
              className={cn(
                "size-1.5 rounded-full",
                state === "awake" ? "bg-emerald-500" : "bg-muted-foreground-3",
              )}
              aria-hidden="true"
            />
          )}
          <span>
            {state === "awake"
              ? "Awake"
              : state === "waking"
                ? "Waking"
                : state === "revoked"
                  ? "Revoked"
                  : "Asleep"}
          </span>
        </span>
      </Pressable>
    </div>
  );
}
