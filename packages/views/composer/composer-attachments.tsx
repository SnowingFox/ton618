import * as React from "react";
import {
  AlertCircle,
  Cloud,
  Crown,
  FileCode2,
  GitPullRequest,
  ImagePlus,
  ListTree,
  MessageSquare,
  Paperclip,
  RotateCcw,
  Trash2,
  UserRound,
  X,
} from "lucide-react";
import type { TurnAttachment } from "@ton618/core";
import { Dialog, DialogContent, DialogTitle, DotGridLoader, cn } from "@ton618/ui";
import { formatFileSize, type ComposerAttachmentItem } from "./attachments";
import { isMentionAttachmentKind } from "./mention-model";

/** Hidden `<input type=file>` behind a composer's "+" attach button. */
export function AttachmentFileInput({
  inputRef,
  onChange,
  slot = "composer-file-input",
}: {
  inputRef: React.RefObject<HTMLInputElement | null>;
  onChange: (event: React.ChangeEvent<HTMLInputElement>) => void;
  slot?: string;
}): React.JSX.Element {
  return (
    <input
      ref={inputRef}
      type="file"
      multiple
      accept="image/png,image/jpeg,image/gif,image/webp,*/*"
      tabIndex={-1}
      aria-hidden="true"
      data-slot={slot}
      onChange={onChange}
      className="hidden"
    />
  );
}

/** Absolute drop overlay shown while files are dragged over a composer (no layout shift). */
export function AttachmentDropOverlay({
  slot = "composer-drop-overlay",
  className,
}: {
  slot?: string;
  className?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot={slot}
      className={cn(
        "pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded-2xl border border-dashed border-foreground/30 bg-card/90 backdrop-blur-[2px]",
        className,
      )}
    >
      <div className="inline-flex items-center gap-2 rounded-full border-[0.5px] border-border-2 bg-secondary px-3.5 py-1.5 text-caption font-medium text-foreground">
        <ImagePlus className="size-4 text-muted-foreground-1" />
        <span>Drop images or files to attach</span>
      </div>
    </div>
  );
}

function isImageTileItem(item: ComposerAttachmentItem): boolean {
  return (
    item.kind === "image" &&
    (Boolean(item.previewUrl) ||
      Boolean(item.dataUrl) ||
      item.status === "processing" ||
      item.status === "error")
  );
}

export interface ComposerAttachmentStripProps {
  items: readonly ComposerAttachmentItem[];
  onRemove?: (id: string) => void;
  onRetry?: (id: string) => void;
  onPreview: (item: ComposerAttachmentItem) => void;
  slotPrefix?: string;
  className?: string;
}

/**
 * Pending attachments in a composer: 48px image thumbnails (click to preview,
 * corner button to remove, restrained progress bar while preparing, retry on error)
 * and file chips. Memoized so typing never re-renders thumbnails.
 */
export const ComposerAttachmentStrip = React.memo(function ComposerAttachmentStrip({
  items,
  onRemove,
  onRetry,
  onPreview,
  slotPrefix = "composer",
  className = "px-3.5 pt-3",
}: ComposerAttachmentStripProps): React.JSX.Element | null {
  const imageItems = items.filter(isImageTileItem);
  const nonImageItems = items.filter(
    (item) =>
      !isImageTileItem(item) &&
      item.kind !== "skill" &&
      // @mentions live inline in the text (blue tokens), not as chips.
      !isMentionAttachmentKind(item.kind),
  );
  if (imageItems.length === 0 && nonImageItems.length === 0) return null;

  return (
    <div data-slot={`${slotPrefix}-attachments`} className={cn("flex flex-col gap-2", className)}>
      {imageItems.length > 0 && (
        <div
          data-slot={`${slotPrefix}-image-thumbnails`}
          className="flex flex-wrap items-center gap-2"
        >
          {imageItems.map((item) => {
            const imgSrc = item.previewUrl || item.dataUrl;
            const isProcessing = item.status === "processing";
            const isError = item.status === "error";
            const progressPct = Math.round(Math.max(0, Math.min(1, item.progress)) * 100);

            return (
              <div
                key={item.id}
                data-slot={`${slotPrefix}-image-thumb`}
                data-status={item.status}
                title={isError ? item.error : item.name}
                className="group/thumb relative size-12 shrink-0"
              >
                <button
                  type="button"
                  onClick={() => {
                    if (imgSrc) onPreview(item);
                  }}
                  aria-label={`Preview ${item.name}`}
                  className={cn(
                    "relative block size-12 cursor-pointer overflow-hidden rounded-lg border bg-secondary outline-none transition-opacity hover:opacity-90 focus-visible:ring-1 focus-visible:ring-ring/40",
                    isError ? "border-destructive/60 bg-destructive-soft" : "border-border-2",
                  )}
                >
                  {imgSrc ? (
                    <img
                      src={imgSrc}
                      alt={item.name}
                      decoding="async"
                      className={cn(
                        "size-full object-cover transition-opacity duration-150",
                        isProcessing && "opacity-75",
                        isError && "opacity-35",
                      )}
                    />
                  ) : (
                    <span className="flex size-full items-center justify-center text-muted-foreground-2">
                      {isProcessing ? (
                        <DotGridLoader size={12} label={`Preparing ${item.name}`} />
                      ) : isError ? (
                        <AlertCircle className="size-4 text-destructive" />
                      ) : (
                        <ImagePlus className="size-4" />
                      )}
                    </span>
                  )}

                  {isProcessing && (
                    <span
                      data-slot={`${slotPrefix}-attachment-progress`}
                      role="progressbar"
                      aria-label={`Preparing ${item.name}`}
                      aria-valuemin={0}
                      aria-valuemax={100}
                      aria-valuenow={progressPct}
                      className="pointer-events-none absolute inset-x-0 bottom-0 flex h-4 items-end bg-gradient-to-t from-black/50 via-black/20 to-transparent px-1.5 pb-1.5"
                    >
                      <span className="block h-[3px] w-full overflow-hidden rounded-full bg-white/30">
                        <span
                          className="block h-full rounded-full bg-white transition-[width] duration-150 ease-out"
                          style={{ width: `${Math.max(10, progressPct)}%` }}
                        />
                      </span>
                    </span>
                  )}
                </button>

                {isError && onRetry && (
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      onRetry(item.id);
                    }}
                    aria-label={`Retry ${item.name}`}
                    title={item.error ? `${item.error} Click to retry.` : "Retry"}
                    data-slot={`${slotPrefix}-attachment-retry`}
                    className="absolute inset-0 m-auto inline-flex size-6 cursor-pointer items-center justify-center rounded-full border border-destructive/35 bg-card/95 text-destructive transition-colors hover:bg-card focus-visible:ring-1 focus-visible:ring-ring/40"
                  >
                    <RotateCcw className="size-3" />
                  </button>
                )}

                {onRemove && (
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      onRemove(item.id);
                    }}
                    aria-label={`Remove ${item.name}`}
                    className="absolute -top-1.5 -right-1.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-full border border-card bg-foreground text-background transition-opacity hover:opacity-85 focus-visible:ring-1 focus-visible:ring-ring/40"
                  >
                    <X className="size-2.5" />
                  </button>
                )}
              </div>
            );
          })}
        </div>
      )}

      {nonImageItems.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          {nonImageItems.map((item) => {
            const isProcessing = item.status === "processing";
            const isError = item.status === "error";
            const progressPct = Math.round(Math.max(0, Math.min(1, item.progress)) * 100);

            return (
              <span
                key={item.id}
                data-slot={`${slotPrefix}-file-chip`}
                data-status={item.status}
                title={isError ? item.error : item.name}
                className={cn(
                  "relative inline-flex h-6 max-w-[220px] items-center gap-1.5 overflow-hidden rounded-full border px-2 font-mono text-micro",
                  isError
                    ? "border-destructive/40 bg-destructive-soft text-destructive"
                    : "border-border-1 bg-secondary text-foreground",
                )}
              >
                {isProcessing ? (
                  <DotGridLoader
                    size={10}
                    label={`Preparing ${item.name}`}
                    className="shrink-0 text-muted-foreground-1"
                  />
                ) : isError ? (
                  <AlertCircle className="size-3 shrink-0 text-destructive" />
                ) : (
                  <AttachmentKindIcon kind={item.kind} />
                )}
                <span className="truncate">{item.name}</span>
                {!isError && item.size !== undefined && item.kind === "file" && (
                  <span className="shrink-0 text-[10px] tabular-nums text-muted-foreground-2">
                    {formatFileSize(item.size)}
                  </span>
                )}
                {isError && (
                  <span className="shrink-0 text-[10px] text-destructive/85">Failed</span>
                )}
                {isError && onRetry && (
                  <button
                    type="button"
                    onClick={() => onRetry(item.id)}
                    aria-label={`Retry ${item.name}`}
                    data-slot={`${slotPrefix}-attachment-retry`}
                    className="cursor-pointer rounded-full p-0.5 text-destructive/80 transition-colors hover:text-destructive"
                  >
                    <RotateCcw className="size-2.5" />
                  </button>
                )}
                {onRemove && (
                  <button
                    type="button"
                    onClick={() => onRemove(item.id)}
                    aria-label={`Remove ${item.name}`}
                    className={cn(
                      "ml-0.5 cursor-pointer rounded-full p-0.5",
                      isError
                        ? "text-destructive/75 hover:text-destructive"
                        : "text-muted-foreground-2 hover:text-foreground",
                    )}
                  >
                    <X className="size-2.5" />
                  </button>
                )}
                {isProcessing && (
                  <span
                    data-slot={`${slotPrefix}-attachment-progress`}
                    role="progressbar"
                    aria-label={`Preparing ${item.name}`}
                    aria-valuemin={0}
                    aria-valuemax={100}
                    aria-valuenow={progressPct}
                    className="pointer-events-none absolute inset-x-0 bottom-0 h-[2px] bg-border-1"
                  >
                    <span
                      className="block h-full bg-foreground/65 transition-[width] duration-150 ease-out"
                      style={{ width: `${Math.max(10, progressPct)}%` }}
                    />
                  </span>
                )}
              </span>
            );
          })}
        </div>
      )}
    </div>
  );
});

/** Full-size preview of a pending image attachment, with size and a Remove action. */
export const AttachmentLightbox = React.memo(function AttachmentLightbox({
  attachment,
  onClose,
  onRemove,
  slot = "composer-image-lightbox",
}: {
  attachment: ComposerAttachmentItem | TurnAttachment | null;
  onClose: () => void;
  onRemove?: (id: string) => void;
  slot?: string;
}): React.JSX.Element {
  const previewSrc =
    attachment &&
    (("previewUrl" in attachment ? attachment.previewUrl : undefined) || attachment.dataUrl);
  const isProcessing =
    attachment !== null && "status" in attachment && attachment.status === "processing";

  return (
    <Dialog
      open={attachment !== null}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) onClose();
      }}
    >
      <DialogContent
        data-slot={slot}
        className="w-fit min-w-[min(320px,92vw)] max-w-[min(92vw,960px)] gap-2 p-2 sm:max-w-[min(92vw,960px)]"
      >
        <DialogTitle className="sr-only">{attachment?.name ?? "Image preview"}</DialogTitle>
        {attachment && previewSrc && (
          <>
            <div className="flex max-h-[78dvh] items-center justify-center overflow-hidden rounded-lg bg-section">
              <img
                src={previewSrc}
                alt={attachment.name}
                decoding="async"
                className="max-h-[78dvh] w-auto max-w-full object-contain"
              />
            </div>
            <div className="flex items-center justify-between gap-2 px-1.5 pb-0.5 text-caption text-muted-foreground-1">
              <span className="min-w-0 truncate font-medium text-foreground">
                {attachment.name}
              </span>
              <div className="flex shrink-0 items-center gap-2">
                {isProcessing && (
                  <span className="inline-flex items-center gap-1 text-micro text-muted-foreground-2">
                    <DotGridLoader size={9} label="Preparing" />
                    <span>Preparing…</span>
                  </span>
                )}
                {attachment.size !== undefined && (
                  <span className="font-mono text-micro tabular-nums text-muted-foreground-2">
                    {formatFileSize(attachment.size)}
                  </span>
                )}
                {onRemove && (
                  <button
                    type="button"
                    onClick={() => {
                      const id = attachment.id;
                      onClose();
                      onRemove(id);
                    }}
                    className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-destructive"
                  >
                    <Trash2 className="size-3" />
                    <span>Remove</span>
                  </button>
                )}
              </div>
            </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
});

/** Leading icon of a composer attachment chip, by attachment kind. */
function AttachmentKindIcon({ kind }: { kind: TurnAttachment["kind"] }): React.JSX.Element {
  const cls = "size-3 shrink-0 text-muted-foreground-2";
  switch (kind) {
    case "mention":
      return <FileCode2 className={cls} />;
    case "thread":
      return <MessageSquare strokeWidth={1.75} className={cls} />;
    case "captain":
      return <Crown className={cls} />;
    case "issue":
      return <ListTree className={cls} />;
    case "pr":
      return <GitPullRequest className={cls} />;
    case "person":
      return <UserRound className={cls} />;
    case "device":
      return <Cloud className={cls} />;
    case "subagent":
      return <ListTree className={cls} />;
    default:
      return <Paperclip className={cls} />;
  }
}
