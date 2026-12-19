import * as React from "react";
import {
  AlertCircle,
  Cloud,
  Crown,
  File,
  FileArchive,
  FileAudio,
  FileCode2,
  FileSpreadsheet,
  FileText,
  FileVideo,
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
import { Button, Dialog, DialogContent, DialogTitle, IconButton, Input, cn } from "@ton618/ui";
import {
  formatFileSize,
  formatMiddleEllipsisFilename,
  getFileTypeLabel,
  isRetryableErrorText,
  type ComposerAttachmentItem,
} from "./attachments";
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
    <Input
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

export interface CircularProgressRingProps {
  /** Normalized progress in `[0, 1]`. */
  progress: number;
  /** Render a smooth rotating minimal arc (used at 0% or indeterminate preparing states). */
  indeterminate?: boolean;
  /** Diameter in pixels (default 18px). */
  size?: number;
  /** Stroke thickness in pixels (default 1.6px). */
  strokeWidth?: number;
  label: string;
  slot?: string;
  className?: string;
}

/**
 * Minimal thin SVG circular progress ring (Capy-style): subtle track ring + crisp foreground
 * stroke sweeping 0→100% clockwise from 12 o'clock (or smooth subtle rotation at 0%).
 */
export function CircularProgressRing({
  progress,
  indeterminate = false,
  size = 18,
  strokeWidth = 1.45,
  label,
  slot,
  className,
}: CircularProgressRingProps): React.JSX.Element {
  const clamped = Math.max(0, Math.min(1, Number.isFinite(progress) ? progress : 0));
  const pct = Math.round(clamped * 100);
  const center = size / 2;
  const radius = (size - strokeWidth) / 2;
  const circumference = 2 * Math.PI * radius;
  const isSpinning = indeterminate || pct <= 0;
  const dashOffset = circumference * (1 - clamped);

  return (
    <span
      data-slot={slot}
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={pct}
      className={cn("inline-flex shrink-0 items-center justify-center", className)}
    >
      <svg
        width={size}
        height={size}
        viewBox={`0 0 ${size} ${size}`}
        aria-hidden="true"
        className="overflow-visible"
      >
        <circle
          cx={center}
          cy={center}
          r={radius}
          fill="none"
          stroke="currentColor"
          strokeWidth={strokeWidth}
          className="text-foreground/15"
        />
        {isSpinning ? (
          <circle
            cx={center}
            cy={center}
            r={radius}
            fill="none"
            stroke="currentColor"
            strokeWidth={strokeWidth}
            strokeLinecap="round"
            strokeDasharray={`${(circumference * 0.22).toFixed(2)} ${(circumference * 0.78).toFixed(2)}`}
            style={{ transformOrigin: `${center}px ${center}px` }}
            className="animate-[spin_1.15s_linear_infinite] text-foreground/65"
          />
        ) : (
          <circle
            cx={center}
            cy={center}
            r={radius}
            fill="none"
            stroke="currentColor"
            strokeWidth={strokeWidth}
            strokeLinecap="round"
            strokeDasharray={circumference.toFixed(2)}
            strokeDashoffset={dashOffset.toFixed(2)}
            transform={`rotate(-90 ${center} ${center})`}
            className="text-foreground/80 transition-[stroke-dashoffset] duration-150 ease-out"
          />
        )}
      </svg>
    </span>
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

function formatConciseAttachmentError(error?: string): string {
  const trimmed = (error ?? "").trim();
  if (!trimmed) return "Upload failed";
  if (/95\s*mb|100\s*mb|10\s*mb|too large|payload|413|exceeds/i.test(trimmed)) return "Too large";
  if (/unsupported|not a supported|invalid\s+(?:format|mime|type)/i.test(trimmed)) {
    return "Unsupported type";
  }
  if (/too many|up to \d+ attachments/i.test(trimmed)) return "Too many files";
  if (/connection|network|offline/i.test(trimmed)) return "Network error";
  if (/\b5\d\d\b|server error|unavailable|timeout/i.test(trimmed)) return "Server error";
  if (/unauth|401|sign in/i.test(trimmed)) return "Sign in required";
  if (trimmed.length <= 22) return trimmed;
  return "Upload failed";
}

function canRetryAttachmentItem(
  item: ComposerAttachmentItem,
  onRetry?: (id: string) => void,
): boolean {
  if (item.status !== "error" || !onRetry) return false;
  if (item.retryable !== undefined) return item.retryable;
  return isRetryableErrorText(item.error);
}

function formatReadyFileCaption(item: ComposerAttachmentItem): string {
  const sizeText = formatFileSize(item.size);
  const typeLabel = item.kind === "file" ? getFileTypeLabel(item.name, item.mimeType) : undefined;
  if (sizeText && typeLabel) return `${sizeText} · ${typeLabel}`;
  return sizeText || typeLabel || "Ready";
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
 * Pending attachments in a composer (shared by main ComposerCard and SideChatTab):
 * - Flat monochrome Capy-style file cards with left soft-tinted square tile (thin SVG circular
 *   progress ring while uploading, crisp file icon when ready), two tight middle lines
 *   (middle-truncated filename + `Uploading NN%` / size / concise error + Retry), and a quiet
 *   inline `×` remove button.
 * - Matching restrained image tiles with instant `blob:` preview, subtle centered circular ring
 *   while uploading (no opaque dark scrim or pill bars), and an inset corner `×` button.
 * Memoized so typing never re-renders cards or thumbnails.
 */
export const ComposerAttachmentStrip = React.memo(function ComposerAttachmentStrip({
  items,
  onRemove,
  onRetry,
  onPreview,
  slotPrefix = "composer",
  className = "px-3.5 pt-3",
}: ComposerAttachmentStripProps): React.JSX.Element | null {
  const visibleItems = items.filter(
    (item) =>
      item.kind !== "skill" &&
      // @mentions live inline in the text (blue tokens), not as attachment cards.
      !isMentionAttachmentKind(item.kind),
  );
  if (visibleItems.length === 0) return null;

  return (
    <div
      data-slot={`${slotPrefix}-attachments`}
      className={cn("flex flex-wrap items-center gap-2", className)}
    >
      {visibleItems.map((item) => {
        if (isImageTileItem(item)) {
          return (
            <ImageAttachmentTile
              key={item.id}
              item={item}
              slotPrefix={slotPrefix}
              onPreview={onPreview}
              onRemove={onRemove}
              onRetry={onRetry}
            />
          );
        }
        return (
          <FileAttachmentCard
            key={item.id}
            item={item}
            slotPrefix={slotPrefix}
            onRemove={onRemove}
            onRetry={onRetry}
          />
        );
      })}
    </div>
  );
});

function ImageAttachmentTile({
  item,
  slotPrefix,
  onPreview,
  onRemove,
  onRetry,
}: {
  item: ComposerAttachmentItem;
  slotPrefix: string;
  onPreview: (item: ComposerAttachmentItem) => void;
  onRemove?: (id: string) => void;
  onRetry?: (id: string) => void;
}): React.JSX.Element {
  const imgSrc = item.previewUrl || item.dataUrl;
  const isProcessing = item.status === "processing";
  const isError = item.status === "error";
  const canRetry = canRetryAttachmentItem(item, onRetry);
  const progressPct = Math.round(Math.max(0, Math.min(1, item.progress)) * 100);
  const progressLabel =
    item.stage === "uploading"
      ? `Uploading ${item.name} ${progressPct}%`
      : `Preparing ${item.name}`;

  return (
    <div
      data-slot={`${slotPrefix}-image-thumb`}
      data-status={item.status}
      title={isError ? item.error || item.name : item.name}
      className={cn(
        "group/thumb relative size-[56px] shrink-0 overflow-hidden rounded-lg border-[0.5px] bg-card shadow-none transition-colors",
        isError ? "border-destructive/50" : "border-border-2",
      )}
    >
      <Button
        type="button" variant="ghost" shape="square"
        onClick={() => {
          if (imgSrc) onPreview(item);
        }}
        aria-label={`Preview ${item.name}`}
        className="relative block size-full cursor-pointer overflow-hidden bg-muted/50 outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
      >
        {imgSrc ? (
          <img
            src={imgSrc}
            alt={item.name}
            decoding="async"
            className={cn(
              "size-full object-cover transition-opacity duration-150",
              isProcessing && "opacity-50",
              isError && "opacity-30",
            )}
          />
        ) : (
          <span className="flex size-full items-center justify-center text-muted-foreground-2">
            {isError ? (
              <AlertCircle className="size-4 text-destructive/85" strokeWidth={1.75} />
            ) : !isProcessing ? (
              <ImagePlus className="size-4" strokeWidth={1.6} />
            ) : null}
          </span>
        )}

        {isProcessing && (
          <span className="pointer-events-none absolute inset-0 flex items-center justify-center">
            <span className="inline-flex size-6 items-center justify-center rounded-full bg-card/85 backdrop-blur-[2px]">
              <CircularProgressRing
                progress={item.progress}
                indeterminate={item.stage !== "uploading" || progressPct === 0}
                size={15}
                strokeWidth={1.45} label={progressLabel}
                slot={`${slotPrefix}-attachment-progress`}
              />
            </span>
          </span>
        )}
      </Button>

      {canRetry ? (
        <IconButton
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            onRetry?.(item.id);
          }} label={`Retry ${item.name}`} size="icon-xs"
          title={item.error ? `${item.error} Click to retry.` : "Retry"}
          data-slot={`${slotPrefix}-attachment-retry`}
          className="absolute inset-0 m-auto inline-flex size-[22px] cursor-pointer items-center justify-center rounded-full border-[0.5px] border-destructive/40 bg-card/90 text-destructive transition-colors hover:bg-card focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
        >
          <RotateCcw className="size-2.5" strokeWidth={1.9} />
        </IconButton>
      ) : isError && imgSrc ? (
        <span
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 m-auto inline-flex size-[22px] items-center justify-center rounded-full border-[0.5px] border-destructive/35 bg-card/90 text-destructive/85"
        >
          <AlertCircle className="size-3" strokeWidth={1.85} />
        </span>
      ) : null}

      {onRemove && (
        <IconButton
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            onRemove(item.id);
          }} label={`Remove ${item.name}`} size="icon-xs"
          data-slot={`${slotPrefix}-attachment-remove`}
          className={cn(
            "absolute top-1 right-1 inline-flex size-3.5 cursor-pointer items-center justify-center rounded-full border-[0.5px] border-border-2 bg-card/90 text-muted-foreground-1 backdrop-blur-[2px] transition-all hover:bg-card hover:text-foreground focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/40",
            isProcessing || isError ? "opacity-95" : "opacity-80 group-hover/thumb:opacity-100",
          )}
        >
          <X className="size-2" strokeWidth={2.2} />
        </IconButton>
      )}
    </div>
  );
}

function FileAttachmentCard({
  item,
  slotPrefix,
  onRemove,
  onRetry,
}: {
  item: ComposerAttachmentItem;
  slotPrefix: string;
  onRemove?: (id: string) => void;
  onRetry?: (id: string) => void;
}): React.JSX.Element {
  const isProcessing = item.status === "processing";
  const isError = item.status === "error";
  const canRetry = canRetryAttachmentItem(item, onRetry);
  const progressPct = Math.round(Math.max(0, Math.min(1, item.progress)) * 100);
  const isUploading = isProcessing && item.stage === "uploading";
  const progressLabel = isUploading
    ? `Uploading ${item.name} ${progressPct}%`
    : `Preparing ${item.name}`;
  const displayName = formatMiddleEllipsisFilename(item.name, 21);

  return (
    <div
      data-slot={`${slotPrefix}-file-card`}
      data-status={item.status}
      title={isError ? item.error || item.name : item.name}
      className={cn(
        "inline-flex h-[56px] min-w-[208px] max-w-[272px] shrink-0 items-center gap-2.5 rounded-lg border-[0.5px] bg-card px-2.5 py-2 shadow-none transition-colors",
        isError ? "border-destructive/45" : "border-border-2",
      )}
    >
      {/* Left soft-tinted square tile: thin circular progress ring, file icon, or muted alert */}
      <span
        className={cn(
          "flex size-9 shrink-0 items-center justify-center rounded-md",
          isError ? "bg-destructive-soft/65" : "bg-muted/65",
        )}
      >
        {isProcessing ? (
          <CircularProgressRing
            progress={item.progress}
            indeterminate={!isUploading || progressPct === 0}
            size={18}
            strokeWidth={1.45} label={progressLabel}
            slot={`${slotPrefix}-attachment-progress`}
          />
        ) : isError ? (
          <AlertCircle className="size-4 text-destructive/85" strokeWidth={1.75} />
        ) : (
          <FileAttachmentIcon name={item.name} mimeType={item.mimeType} kind={item.kind} />
        )}
      </span>

      {/* Middle two tight lines: middle-truncated filename + status/size/error */}
      <div className="flex min-w-0 flex-1 flex-col justify-center gap-0.5">
        <span
          data-slot={`${slotPrefix}-file-name`}
          title={item.name}
          className="block truncate text-[13px] font-medium leading-[17px] text-foreground"
        >
          {displayName}
        </span>
        <div
          data-slot={`${slotPrefix}-file-status`}
          className="flex min-w-0 items-center gap-1.5 text-[11.5px] leading-[15px] tabular-nums text-muted-foreground"
        >
          {isProcessing ? (
            <span className="truncate">
              {isUploading ? `Uploading ${progressPct}%` : "Preparing…"}
            </span>
          ) : isError ? (
            <>
              <span className="min-w-0 truncate text-destructive/90" title={item.error}>
                {formatConciseAttachmentError(item.error)}
              </span>
              {canRetry && (
                <Button
                  type="button" variant="link" size="xs"
                  onClick={() => onRetry?.(item.id)}
                  aria-label={`Retry ${item.name}`}
                  data-slot={`${slotPrefix}-attachment-retry`}
                  className="shrink-0 cursor-pointer font-medium text-foreground/85 underline decoration-border-3 underline-offset-2 transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  Retry
                </Button>
              )}
            </>
          ) : (
            <span className="truncate">{formatReadyFileCaption(item)}</span>
          )}
        </div>
      </div>

      {/* Right quiet inline remove button */}
      {onRemove && (
        <IconButton
          type="button"
          onClick={() => onRemove(item.id)} label={`Remove ${item.name}`} size="icon-xs"
          data-slot={`${slotPrefix}-attachment-remove`}
          className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
        >
          <X className="size-3.5" strokeWidth={1.75} />
        </IconButton>
      )}
    </div>
  );
}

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
  const progress =
    attachment !== null && "progress" in attachment ? attachment.progress : 0;
  const stage = attachment !== null && "stage" in attachment ? attachment.stage : undefined;
  const progressPct = Math.round(Math.max(0, Math.min(1, progress)) * 100);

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
                  <span className="inline-flex items-center gap-1.5 text-micro tabular-nums text-muted-foreground-2">
                    <CircularProgressRing
                      progress={progress}
                      indeterminate={stage !== "uploading" || progressPct === 0}
                      size={12}
                      strokeWidth={1.5} label={stage === "uploading" ? `Uploading ${progressPct}%` : "Preparing"}
                    />
                    <span>{stage === "uploading" ? `Uploading ${progressPct}%` : "Preparing…"}</span>
                  </span>
                )}
                {attachment.size !== undefined && (
                  <span className="font-mono text-micro tabular-nums text-muted-foreground-2">
                    {formatFileSize(attachment.size)}
                  </span>
                )}
                {onRemove && (
                  <Button
                    type="button" variant="ghost" size="xs"
                    onClick={() => {
                      const id = attachment.id;
                      onClose();
                      onRemove(id);
                    }}
                    className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-destructive"
                  >
                    <Trash2 className="size-3" />
                    <span>Remove</span>
                  </Button>
                )}
              </div>
            </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
});

const CODE_EXTENSIONS = new Set([
  "ts",
  "tsx",
  "js",
  "jsx",
  "mjs",
  "cjs",
  "go",
  "py",
  "rs",
  "rb",
  "java",
  "kt",
  "swift",
  "c",
  "cc",
  "cpp",
  "h",
  "hpp",
  "cs",
  "php",
  "sh",
  "zsh",
  "bash",
  "sql",
  "json",
  "yaml",
  "yml",
  "toml",
  "xml",
  "html",
  "css",
  "scss",
]);

const ARCHIVE_EXTENSIONS = new Set([
  "dmg",
  "zip",
  "tar",
  "gz",
  "tgz",
  "bz2",
  "xz",
  "7z",
  "rar",
  "pkg",
  "iso",
  "deb",
  "rpm",
  "apk",
  "ipa",
]);

const TEXT_EXTENSIONS = new Set(["pdf", "txt", "md", "markdown", "doc", "docx", "rtf", "log"]);
const SPREADSHEET_EXTENSIONS = new Set(["csv", "tsv", "xls", "xlsx", "ods"]);
const VIDEO_EXTENSIONS = new Set(["mp4", "mov", "webm", "mkv", "avi", "m4v"]);
const AUDIO_EXTENSIONS = new Set(["mp3", "wav", "m4a", "flac", "ogg", "aac"]);

/** Crisp file-type icon inside the file attachment card's left square tile. */
function FileAttachmentIcon({
  name,
  mimeType,
  kind,
}: {
  name: string;
  mimeType?: string;
  kind: TurnAttachment["kind"];
}): React.JSX.Element {
  const cls = "size-4 shrink-0 text-muted-foreground-1";
  const sw = 1.65;

  if (kind !== "file") {
    switch (kind) {
      case "mention":
        return <FileCode2 className={cls} strokeWidth={sw} />;
      case "thread":
        return <MessageSquare className={cls} strokeWidth={sw} />;
      case "captain":
        return <Crown className={cls} strokeWidth={sw} />;
      case "issue":
        return <ListTree className={cls} strokeWidth={sw} />;
      case "pr":
        return <GitPullRequest className={cls} strokeWidth={sw} />;
      case "person":
        return <UserRound className={cls} strokeWidth={sw} />;
      case "device":
        return <Cloud className={cls} strokeWidth={sw} />;
      case "subagent":
        return <ListTree className={cls} strokeWidth={sw} />;
      default:
        return <Paperclip className={cls} strokeWidth={sw} />;
    }
  }

  const ext = name.split(".").pop()?.toLowerCase() ?? "";
  const mime = (mimeType ?? "").toLowerCase();

  if (ARCHIVE_EXTENSIONS.has(ext) || mime.includes("zip") || mime.includes("diskimage") || mime.includes("tar")) {
    return <FileArchive className={cls} strokeWidth={sw} />;
  }
  if (VIDEO_EXTENSIONS.has(ext) || mime.startsWith("video/")) {
    return <FileVideo className={cls} strokeWidth={sw} />;
  }
  if (AUDIO_EXTENSIONS.has(ext) || mime.startsWith("audio/")) {
    return <FileAudio className={cls} strokeWidth={sw} />;
  }
  if (SPREADSHEET_EXTENSIONS.has(ext) || mime.includes("spreadsheet") || mime === "text/csv") {
    return <FileSpreadsheet className={cls} strokeWidth={sw} />;
  }
  if (CODE_EXTENSIONS.has(ext) || mime === "application/json" || mime.includes("javascript")) {
    return <FileCode2 className={cls} strokeWidth={sw} />;
  }
  if (TEXT_EXTENSIONS.has(ext) || mime === "application/pdf" || mime.startsWith("text/")) {
    return <FileText className={cls} strokeWidth={sw} />;
  }
  return <File className={cls} strokeWidth={sw} />;
}
