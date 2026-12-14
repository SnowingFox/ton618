import * as React from "react";
import {
  Cloud,
  Crown,
  FileCode2,
  GitPullRequest,
  ImagePlus,
  ListTree,
  MessageCircle,
  Paperclip,
  Trash2,
  UserRound,
  X,
} from "lucide-react";
import type { TurnAttachment } from "@ton618/core";
import { Dialog, DialogContent, DialogTitle, cn } from "@ton618/ui";
import { formatFileSize } from "./attachments";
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
      <div className="inline-flex items-center gap-2 rounded-full bg-secondary px-3.5 py-1.5 text-caption font-medium text-foreground shadow-plate">
        <ImagePlus className="size-4 text-muted-foreground-1" />
        <span>Drop images or files to attach</span>
      </div>
    </div>
  );
}

/**
 * Pending attachments in a composer: 48px image thumbnails (click to preview,
 * corner button to remove) and file/mention chips. Renders nothing when empty.
 */
export function ComposerAttachmentStrip({
  attachments,
  onRemove,
  onPreview,
  slotPrefix = "composer",
  className = "px-3.5 pt-3",
}: {
  attachments: readonly TurnAttachment[];
  onRemove?: (id: string) => void;
  onPreview: (attachment: TurnAttachment) => void;
  slotPrefix?: string;
  className?: string;
}): React.JSX.Element | null {
  const imageAttachments = attachments.filter(
    (att) => att.kind === "image" && Boolean(att.dataUrl),
  );
  const nonImageAttachments = attachments.filter(
    (att) =>
      !(att.kind === "image" && Boolean(att.dataUrl)) &&
      att.kind !== "skill" &&
      // @mentions live inline in the text (blue tokens), not as chips.
      !isMentionAttachmentKind(att.kind),
  );
  if (imageAttachments.length === 0 && nonImageAttachments.length === 0) return null;

  return (
    <div data-slot={`${slotPrefix}-attachments`} className={cn("flex flex-col gap-2", className)}>
      {imageAttachments.length > 0 && (
        <div
          data-slot={`${slotPrefix}-image-thumbnails`}
          className="flex flex-wrap items-center gap-2"
        >
          {imageAttachments.map((att) => (
            <div
              key={att.id}
              data-slot={`${slotPrefix}-image-thumb`}
              className="group/thumb relative size-12 shrink-0"
            >
              <button
                type="button"
                onClick={() => onPreview(att)}
                aria-label={`Preview ${att.name}`}
                className="block size-12 cursor-pointer overflow-hidden rounded-lg border border-border-2 bg-secondary outline-none transition-opacity hover:opacity-90 focus-visible:ring-1 focus-visible:ring-ring/40"
              >
                <img src={att.dataUrl} alt={att.name} className="size-full object-cover" />
              </button>
              {onRemove && (
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    onRemove(att.id);
                  }}
                  aria-label={`Remove ${att.name}`}
                  className="absolute -top-1.5 -right-1.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-full border border-card bg-foreground text-background shadow-plate transition-opacity hover:opacity-85 focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  <X className="size-2.5" />
                </button>
              )}
            </div>
          ))}
        </div>
      )}

      {nonImageAttachments.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          {nonImageAttachments.map((att) => (
            <span
              key={att.id}
              className="inline-flex h-6 max-w-[220px] items-center gap-1.5 rounded-full border border-border-1 bg-secondary px-2 font-mono text-micro text-foreground"
            >
              <AttachmentKindIcon kind={att.kind} />
              <span className="truncate">{att.name}</span>
              {att.size !== undefined && att.kind === "file" && (
                <span className="shrink-0 text-[10px] text-muted-foreground-2">
                  {formatFileSize(att.size)}
                </span>
              )}
              {onRemove && (
                <button
                  type="button"
                  onClick={() => onRemove(att.id)}
                  aria-label={`Remove ${att.name}`}
                  className="ml-0.5 cursor-pointer rounded-full p-0.5 text-muted-foreground-2 hover:text-foreground"
                >
                  <X className="size-2.5" />
                </button>
              )}
            </span>
          ))}
        </div>
      )}
    </div>
  );
}

/** Full-size preview of a pending image attachment, with size and a Remove action. */
export function AttachmentLightbox({
  attachment,
  onClose,
  onRemove,
  slot = "composer-image-lightbox",
}: {
  attachment: TurnAttachment | null;
  onClose: () => void;
  onRemove?: (id: string) => void;
  slot?: string;
}): React.JSX.Element {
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
        {attachment?.dataUrl && (
          <>
            <div className="flex max-h-[78dvh] items-center justify-center overflow-hidden rounded-lg bg-section">
              <img
                src={attachment.dataUrl}
                alt={attachment.name}
                className="max-h-[78dvh] w-auto max-w-full object-contain"
              />
            </div>
            <div className="flex items-center justify-between gap-2 px-1.5 pb-0.5 text-caption text-muted-foreground-1">
              <span className="min-w-0 truncate font-medium text-foreground">
                {attachment.name}
              </span>
              <div className="flex shrink-0 items-center gap-2">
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
}

/** Leading icon of a composer attachment chip, by attachment kind. */
function AttachmentKindIcon({ kind }: { kind: TurnAttachment["kind"] }): React.JSX.Element {
  const cls = "size-3 shrink-0 text-muted-foreground-2";
  switch (kind) {
    case "mention":
      return <FileCode2 className={cls} />;
    case "thread":
      return <MessageCircle className={cls} />;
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
