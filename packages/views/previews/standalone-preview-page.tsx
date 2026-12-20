import * as React from "react";
import { useSandboxPreviewStatus, useWakePreview } from "@ton618/core";
import { Badge, Button, DotGridLoader, Skeleton, Ton618Mark, toast } from "@ton618/ui";

const STANDALONE_PREVIEW_RE = /^\/previews\/([0-9A-Za-z_-]{16,128})\/?$/;

/** Extracts the preview token when pathname matches `/previews/:id`, else null. */
export function matchStandalonePreviewId(pathname: string): string | null {
  const match = STANDALONE_PREVIEW_RE.exec(pathname);
  return match?.[1] ?? null;
}

/**
 * Authenticated app-origin standalone page for a sleeping sandbox preview (`/previews/:id`, M-1).
 *
 * `/sandbox-preview/:id` enforces opaque-origin `PreviewSandboxCSP` on every response (including
 * redirects and errors) and never runs app-origin scripts. Top-level visits to a sleeping port
 * preview redirect here so the owner can click "Wake machine" with full session + CSRF protection
 * and automatically return to `/sandbox-preview/:id/` once awake, while non-owners see a calm
 * read-only notice with no Wake button.
 */
export function StandalonePreviewPage({ previewId }: { previewId: string }): React.JSX.Element {
  const wakeMutation = useWakePreview();

  const statusQuery = useSandboxPreviewStatus(previewId, {
    refetchInterval: 5_000,
    retry: false,
  });

  const status = statusQuery.data;

  React.useEffect(() => {
    if (status?.state === "awake") {
      const target = status.previewUrl || `/sandbox-preview/${encodeURIComponent(previewId)}/`;
      window.location.replace(target);
    }
  }, [status?.state, status?.previewUrl, previewId]);

  const handleWake = React.useCallback(() => {
    wakeMutation.mutate(
      { id: previewId },
      {
        onSuccess: () => {
          const target = status?.previewUrl || `/sandbox-preview/${encodeURIComponent(previewId)}/`;
          window.location.replace(target);
        },
        onError: (err) => {
          toast.error(err.message || "Couldn't wake this machine");
        },
      },
    );
  }, [previewId, status?.previewUrl, wakeMutation]);

  if (statusQuery.isLoading && !status) {
    return (
      <main className="flex min-h-dvh w-full items-center justify-center bg-bg p-6">
        <div
          className="w-full max-w-[460px] rounded-[12px] border-[0.5px] border-border-1 bg-card p-6 shadow-xs"
          aria-hidden="true"
          data-slot="standalone-preview-skeleton"
        >
          <div className="mb-3.5 flex items-center justify-between">
            <Skeleton className="h-5 w-28 rounded-md" />
            <Skeleton className="size-6 rounded-full" />
          </div>
          <Skeleton className="h-4 w-56 rounded-sm" />
          <Skeleton className="mt-2 h-3.5 w-full rounded-sm" />
          <Skeleton className="mt-1.5 h-3.5 w-4/5 rounded-sm" />
          <div className="mt-5 flex items-center justify-between border-t-[0.5px] border-border-1 pt-3.5">
            <Skeleton className="h-3 w-16 rounded-sm" />
            <Skeleton className="h-3 w-48 rounded-sm" />
          </div>
        </div>
      </main>
    );
  }

  if (statusQuery.isError || !status) {
    return (
      <main className="flex min-h-dvh w-full items-center justify-center bg-bg p-6">
        <div
          className="w-full max-w-[420px] rounded-[12px] border-[0.5px] border-border-1 bg-card p-6 shadow-xs"
          data-slot="standalone-preview-not-found"
        >
          <div className="mb-3 flex items-center justify-between">
            <Badge variant="secondary">Unavailable</Badge>
            <Ton618Mark size={20} className="text-muted-foreground-2" />
          </div>
          <h1 className="text-[15px] font-semibold text-foreground">Preview not found</h1>
          <p className="mt-1.5 text-[13px] leading-relaxed text-muted-foreground">
            This preview link is invalid, restricted, or has been revoked.
          </p>
        </div>
      </main>
    );
  }

  const isWaking = status.state === "waking" || wakeMutation.isPending;
  const signInHref = `/signin?return=${encodeURIComponent(`/previews/${previewId}`)}`;
  const pathLabel = `/sandbox-preview/${status.id}`;

  return (
    <main className="flex min-h-dvh w-full items-center justify-center bg-bg p-6">
      <div
        className="w-full max-w-[460px] rounded-[12px] border-[0.5px] border-border-1 bg-card p-6 shadow-xs"
        data-preview-asleep={status.id}
        data-is-owner={status.isOwner ? "true" : "false"}
      >
        <div className="mb-3.5 flex items-center justify-between gap-3">
          <Badge variant="secondary" className="gap-1.5 text-[11px]">
            {isWaking ? (
              <DotGridLoader size={9} label="Waking" className="text-foreground/80" />
            ) : (
              <span className="size-1.5 rounded-full bg-muted-foreground-3" aria-hidden="true" />
            )}
            <span>{isWaking ? "Waking machine" : "Preview is asleep"}</span>
          </Badge>
          <Ton618Mark size={22} className="shrink-0 text-muted-foreground-2" />
        </div>

        <h1 className="text-[15px] font-semibold leading-snug text-foreground">
          {status.title || "Preview is asleep"}
        </h1>
        <p className="mt-1.5 text-[13px] leading-relaxed text-muted-foreground" data-slot="preview-asleep-desc">
          {status.isOwner
            ? "The machine behind this preview is asleep. Starting this machine uses your workspace’s Machine minutes."
            : "The machine behind this preview is asleep. Only the owner can wake this machine."}
        </p>

        {status.isOwner && (
          <div className="mt-4 flex items-center gap-3">
            <Button
              type="button"
              variant="plate"
              size="default"
              disabled={isWaking}
              onClick={handleWake}
              data-slot="preview-wake-btn"
            >
              {isWaking && <DotGridLoader size={10} label="Waking" />}
              <span>{isWaking ? "Waking machine…" : "Wake machine"}</span>
            </Button>
          </div>
        )}

        {!status.isOwner && !status.signedIn && (
          <div className="mt-4">
            <a
              href={signInHref}
              className="text-[12px] text-muted-foreground underline underline-offset-4 transition-colors hover:text-foreground"
            >
              Owner? Sign in
            </a>
          </div>
        )}

        {wakeMutation.isError && (
          <p className="mt-3 text-[12px] text-destructive" role="alert">
            {wakeMutation.error?.message || "Couldn't wake this machine"}
          </p>
        )}

        <div className="mt-5 flex items-center justify-between gap-3 border-t-[0.5px] border-border-1 pt-3.5 font-mono text-[11px] text-muted-foreground-3 tabular-nums">
          {status.port ? (
            <span className="shrink-0 whitespace-nowrap">Port {status.port}</span>
          ) : (
            <span className="shrink-0 whitespace-nowrap">Cloud sandbox</span>
          )}
          <span className="min-w-0 truncate">{pathLabel}</span>
        </div>
      </div>
    </main>
  );
}
