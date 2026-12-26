import * as React from "react";
import {
  Check,
  Copy,
  ExternalLink,
  FileCode2,
  Globe,
  Minus,
  MoreHorizontal,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import {
  usePlatform,
  useRevokePreview,
  useSandboxPreview,
  useSetPreviewVisibility,
  useWakePreview,
  type SandboxPreview,
} from "@ton618/core";
import {
  Badge,
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { resolvePreviewFrameUrl } from "./preview-tab-ids";

/**
 * Strict iframe sandbox attribute matching the server's `Content-Security-Policy: sandbox ...`
 * header: explicitly omits `allow-same-origin` and `allow-top-navigation` so untrusted preview
 * documents execute in an opaque `null` origin with zero access to app cookies, storage, or APIs.
 */
const PREVIEW_IFRAME_SANDBOX =
  "allow-scripts allow-forms allow-popups allow-downloads allow-modals allow-pointer-lock";

const ZOOM_STEPS = [50, 75, 100, 125, 150] as const;

export interface PreviewTabProps {
  threadId: string;
  previewId: string;
  canEdit?: boolean;
  onClose?: () => void;
}

export function PreviewTab({
  threadId,
  previewId,
  canEdit = false,
  onClose,
}: PreviewTabProps): React.JSX.Element {
  const platform = usePlatform();
  const previewQuery = useSandboxPreview(previewId, { refetchInterval: 10_000 });
  const wakeMutation = useWakePreview();
  const revokeMutation = useRevokePreview();
  const visibilityMutation = useSetPreviewVisibility();
  const [zoom, setZoom] = React.useState<number>(100);
  const [reloadNonce, setReloadNonce] = React.useState(0);
  const [copied, setCopied] = React.useState(false);

  const preview = previewQuery.data;

  const handleCopyLink = React.useCallback(async (p: SandboxPreview) => {
    const absUrl = /^https?:\/\//i.test(p.url)
      ? p.url
      : `${window.location.origin}${p.path || `/sandbox-preview/${p.id}`}`;
    const ok = await copyText(absUrl);
    if (ok) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
      toast.success("Preview link copied");
    }
  }, []);

  const handleWake = React.useCallback(() => {
    if (!preview) return;
    wakeMutation.mutate(
      { id: preview.id, threadId },
      {
        onSuccess: () => {
          setReloadNonce((n) => n + 1);
          toast.success("Machine is awake");
        },
        onError: (err) => {
          toast.error(err.message || "Couldn't wake machine");
        },
      },
    );
  }, [preview, threadId, wakeMutation]);

  const handleRevoke = React.useCallback(() => {
    if (!preview) return;
    revokeMutation.mutate(
      { id: preview.id, threadId },
      {
        onSuccess: () => {
          toast.success("Preview revoked");
          onClose?.();
        },
        onError: (err) => {
          toast.error(err.message || "Couldn't revoke preview");
        },
      },
    );
  }, [preview, threadId, revokeMutation, onClose]);

  const handleVisibility = (visibility: SandboxPreview["visibility"]) => {
    if (!preview || visibility === "private" || visibility === preview.visibility) return;
    visibilityMutation.mutate(
      { id: preview.id, visibility },
      {
        onSuccess: () => {
          toast.success(visibility === "link" ? "Anyone with the link can open this preview" : "Only people in this thread can open this preview");
          // The page in the frame was opened with the link alone: it can load nothing more now.
          if (visibility !== "link") setReloadNonce((n) => n + 1);
        },
        onError: (err) => {
          toast.error(err.message || "Couldn't change who can open this preview");
        },
      },
    );
  };

  const stepZoom = (delta: -1 | 1) => {
    setZoom((current) => {
      const idx = ZOOM_STEPS.indexOf(current as (typeof ZOOM_STEPS)[number]);
      const baseIdx = idx === -1 ? 2 : idx;
      const nextIdx = Math.max(0, Math.min(ZOOM_STEPS.length - 1, baseIdx + delta));
      return ZOOM_STEPS[nextIdx] ?? 100;
    });
  };

  if (previewQuery.isLoading && !preview) {
    return (
      <div className="flex min-h-0 flex-1 flex-col bg-background" data-slot="preview-tab-loading">
        <div className="flex h-9 shrink-0 items-center justify-between border-b-[0.5px] border-border-1 px-3">
          <div className="flex items-center gap-2">
            <Skeleton className="size-3.5 rounded-sm" />
            <Skeleton className="h-3.5 w-36 rounded-sm" />
          </div>
          <div className="flex items-center gap-1.5">
            <Skeleton className="h-5 w-16 rounded-sm" />
            <Skeleton className="size-6 rounded-sm" />
          </div>
        </div>
        <div className="flex flex-1 items-center justify-center p-6">
          <Skeleton className="h-52 w-full max-w-md rounded-lg" />
        </div>
      </div>
    );
  }

  if (!preview) {
    return (
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 px-6 text-center">
        <Globe className="size-5 text-muted-foreground-3" aria-hidden="true" />
        <p className="text-[13px] font-medium text-foreground">Preview unavailable</p>
        <p className="max-w-xs text-[12px] text-muted-foreground-2">
          This preview could not be loaded or has been removed.
        </p>
      </div>
    );
  }

  const isHtml = preview.kind === "html";
  const isAwake = isHtml || preview.state === "awake";
  const isWaking = preview.state === "waking" || wakeMutation.isPending;
  const isRevoked = preview.state === "revoked" || Boolean(preview.revokedAt);
  const frameUrl = resolvePreviewFrameUrl(preview.id, preview.kind, platform.apiBaseUrl);
  const externalHref = /^https?:\/\//i.test(preview.url) ? preview.url : frameUrl;
  const breadcrumb = isHtml
    ? preview.filePath || "index.html"
    : `Port ${preview.port ?? ""} · ${preview.title}`;
  const canRevoke = preview.isOwner || canEdit;

  return (
    <div
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-background"
      data-slot="preview-tab"
      data-preview-id={preview.id}
      data-preview-state={preview.state}
    >
      {/* Compact toolbar matching Capy/Ton618 right-pane rhythm */}
      <div className="flex h-9 shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border-1 bg-card/60 px-2.5">
        <div className="flex min-w-0 items-center gap-1.5">
          {isHtml ? (
            <FileCode2 className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
          ) : (
            <Globe className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
          )}
          <span
            className="truncate text-[12px] font-medium text-foreground tabular-nums"
            title={breadcrumb}
          >
            {breadcrumb}
          </span>
          <PreviewStateDot state={isRevoked ? "revoked" : isWaking ? "waking" : isAwake ? "awake" : "asleep"} />
        </div>

        <div className="flex shrink-0 items-center gap-0.5">
          {isAwake && !isRevoked && (
            <>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label="Zoom out"
                disabled={zoom <= ZOOM_STEPS[0]}
                onClick={() => stepZoom(-1)}
                className="size-6 text-muted-foreground-2 hover:text-foreground"
              >
                <Minus className="size-3" />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="xs"
                aria-label="Reset zoom"
                onClick={() => setZoom(100)}
                className="h-6 min-w-[42px] px-1 text-[11px] font-medium text-muted-foreground tabular-nums hover:text-foreground"
              >
                {zoom}%
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label="Zoom in"
                disabled={zoom >= ZOOM_STEPS[ZOOM_STEPS.length - 1]}
                onClick={() => stepZoom(1)}
                className="size-6 text-muted-foreground-2 hover:text-foreground"
              >
                <Plus className="size-3" />
              </Button>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label="Reload preview"
                      onClick={() => setReloadNonce((n) => n + 1)}
                      className="size-6 text-muted-foreground-2 hover:text-foreground"
                    >
                      <RefreshCw className="size-3" />
                    </Button>
                  }
                />
                <TooltipContent>Reload preview</TooltipContent>
              </Tooltip>
            </>
          )}

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label="Copy preview link"
                  onClick={() => void handleCopyLink(preview)}
                  className="size-6 text-muted-foreground-2 hover:text-foreground"
                >
                  {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
                </Button>
              }
            />
            <TooltipContent>Copy preview link</TooltipContent>
          </Tooltip>

          {!isRevoked && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Open in new tab"
                    onClick={() => window.open(externalHref, "_blank", "noopener,noreferrer")}
                    className="size-6 text-muted-foreground-2 hover:text-foreground"
                  >
                    <ExternalLink className="size-3" />
                  </Button>
                }
              />
              <TooltipContent>Open in new tab</TooltipContent>
            </Tooltip>
          )}

          {canRevoke && !isRevoked && (
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Preview options"
                    className="size-6 text-muted-foreground-2 hover:text-foreground"
                  >
                    <MoreHorizontal className="size-3.5" />
                  </Button>
                }
              />
              <DropdownMenuContent align="end" className={isHtml ? "w-44" : "w-52"}>
                <DropdownMenuItem onClick={() => void handleCopyLink(preview)}>
                  <Copy aria-hidden />
                  <span>Copy link</span>
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                {!isHtml && (
                  <>
                    <DropdownMenuGroup>
                      <DropdownMenuLabel>Who can open it</DropdownMenuLabel>
                      <DropdownMenuRadioGroup value={preview.visibility} onValueChange={handleVisibility}>
                        {preview.visibility === "private" && (
                          <DropdownMenuRadioItem value="private">Only its owner</DropdownMenuRadioItem>
                        )}
                        <DropdownMenuRadioItem value="workspace" disabled={visibilityMutation.isPending}>
                          People in this thread
                        </DropdownMenuRadioItem>
                        <DropdownMenuRadioItem value="link" disabled={visibilityMutation.isPending}>
                          Anyone with the link
                        </DropdownMenuRadioItem>
                      </DropdownMenuRadioGroup>
                    </DropdownMenuGroup>
                    <DropdownMenuSeparator />
                  </>
                )}
                <DropdownMenuItem
                  variant="destructive"
                  disabled={revokeMutation.isPending}
                  onClick={handleRevoke}
                >
                  <Trash2 aria-hidden />
                  <span>Revoke preview</span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      </div>

      {/* Body */}
      {isRevoked ? (
        <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 px-6 text-center">
          <Badge variant="secondary">Revoked</Badge>
          <p className="text-[13px] font-medium text-foreground">This preview has been revoked</p>
          <p className="max-w-xs text-[12px] text-muted-foreground-2">
            Its link no longer serves content. Ask the agent to expose a fresh preview if needed.
          </p>
        </div>
      ) : isAwake ? (
        <div className="relative min-h-0 flex-1 overflow-auto bg-background">
          <div
            className="h-full w-full origin-top-left"
            style={
              zoom === 100
                ? undefined
                : {
                    width: `${10000 / zoom}%`,
                    height: `${10000 / zoom}%`,
                    transform: `scale(${zoom / 100})`,
                  }
            }
          >
            <iframe
              key={`${preview.id}:${reloadNonce}`}
              src={frameUrl}
              title={preview.title || "Sandbox preview"}
              sandbox={PREVIEW_IFRAME_SANDBOX}
              referrerPolicy="no-referrer"
              className="h-full w-full border-0 bg-white"
            />
          </div>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 items-center justify-center p-6">
          <div
            className="w-full max-w-[420px] rounded-[12px] border-[0.5px] border-border-1 bg-card p-6 shadow-xs"
            data-slot="preview-asleep-card"
            data-is-owner={preview.isOwner ? "true" : "false"}
          >
            <div className="mb-3 flex items-center justify-between gap-2">
              <Badge variant="secondary" className="gap-1.5 text-[11px]">
                {isWaking ? (
                  <DotGridLoader size={9} label="Waking" className="text-foreground/80" />
                ) : (
                  <span className="size-1.5 rounded-full bg-muted-foreground-3" aria-hidden="true" />
                )}
                <span>{isWaking ? "Waking machine" : "Preview is asleep"}</span>
              </Badge>
              <Globe className="size-4 text-muted-foreground-3" aria-hidden="true" />
            </div>

            <p className="text-[14px] font-semibold text-foreground">
              {preview.title || "Preview is asleep"}
            </p>
            <p className="mt-1.5 text-[13px] leading-relaxed text-muted-foreground">
              {preview.isOwner
                ? "The machine behind this preview is asleep. Starting this machine uses your workspace’s Machine minutes."
                : "The machine behind this preview is asleep. Only the owner can wake this machine."}
            </p>

            {preview.isOwner && (
              <div className="mt-4 flex items-center gap-2">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={isWaking}
                  onClick={handleWake}
                >
                  {isWaking && <DotGridLoader size={10} label="Waking" />}
                  <span>{isWaking ? "Waking machine…" : "Wake machine"}</span>
                </Button>
              </div>
            )}

            <div className="mt-4 flex items-center justify-between gap-3 border-t-[0.5px] border-border-1 pt-3 font-mono text-[11px] text-muted-foreground-3 tabular-nums">
              {preview.port ? (
                <span className="shrink-0 whitespace-nowrap">Port {preview.port}</span>
              ) : (
                <span className="shrink-0 whitespace-nowrap">Cloud sandbox</span>
              )}
              <span className="min-w-0 truncate">{preview.path}</span>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

function PreviewStateDot({
  state,
}: {
  state: "awake" | "asleep" | "waking" | "revoked";
}): React.JSX.Element {
  return (
    <span
      className={cn(
        "ml-1 inline-flex shrink-0 items-center gap-1 text-[11px] font-normal",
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
            state === "awake"
              ? "bg-emerald-500"
              : state === "revoked"
                ? "bg-muted-foreground-3/60"
                : "bg-muted-foreground-3",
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
  );
}
