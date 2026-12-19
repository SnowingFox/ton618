import * as React from "react";
import { ArrowDownToLine, ClipboardList, Trash2, X } from "lucide-react";
import type { ClipboardPaste } from "@ton618/core";
import { Popover, PopoverContent, PopoverTrigger, cn } from "@ton618/ui";
import {
  formatClipboardChipLabel,
  formatClipboardMeta,
  formatClipboardTooltip,
  sliceClipboardPreview,
} from "./clipboard-pastes";

export interface ClipboardPasteChipProps {
  paste: ClipboardPaste;
  onExpand?: (paste: ClipboardPaste) => void;
  onRemove?: (id: string) => void;
  slotPrefix?: string;
}

export interface ClipboardPastePreviewPanelProps {
  paste: ClipboardPaste;
  onExpand?: (paste: ClipboardPaste) => void;
  onRemove?: (id: string) => void;
  slotPrefix?: string;
}

/** Scrollable monospace preview & actions rendered inside a clipboard chip's popover. */
export function ClipboardPastePreviewPanel({
  paste,
  onExpand,
  onRemove,
  slotPrefix = "composer",
}: ClipboardPastePreviewPanelProps): React.JSX.Element {
  const meta = formatClipboardMeta(paste);
  const preview = React.useMemo(() => sliceClipboardPreview(paste.text), [paste.text]);

  return (
    <>
      <div className="flex items-center justify-between gap-2 border-b-[0.5px] border-border-1 px-3 py-2">
        <div className="flex min-w-0 items-center gap-1.5">
          <ClipboardList
            className="size-3.5 shrink-0 text-token-clipboard"
            strokeWidth={1.75}
            aria-hidden="true"
          />
          <span className="truncate text-caption font-medium text-foreground">Clipboard</span>
        </div>
        <span
          data-slot={`${slotPrefix}-clipboard-meta`}
          className="shrink-0 font-mono text-micro tabular-nums text-muted-foreground-2"
        >
          {meta}
        </span>
      </div>

      <div className="max-h-60 overflow-auto bg-section/60 px-3 py-2.5">
        <pre
          data-slot={`${slotPrefix}-clipboard-preview`}
          className="m-0 font-mono text-[11.5px] leading-[1.55] whitespace-pre-wrap [overflow-wrap:anywhere] text-foreground/90 select-text"
        >
          {preview.text}
        </pre>
        {preview.truncated && (
          <p
            data-slot={`${slotPrefix}-clipboard-preview-truncated`}
            className="mt-2 border-t-[0.5px] border-border-1 pt-1.5 text-micro text-muted-foreground-2"
          >
            Showing first {preview.text.length.toLocaleString("en-US")} of{" "}
            {paste.charCount.toLocaleString("en-US")} characters · full text will be sent
          </p>
        )}
      </div>

      {(onExpand || onRemove) && (
        <div className="flex items-center justify-between gap-2 border-t-[0.5px] border-border-1 px-2 py-1.5">
          {onExpand ? (
            <button
              type="button"
              onClick={() => onExpand(paste)}
              data-slot={`${slotPrefix}-clipboard-expand`}
              className="inline-flex h-6 cursor-pointer items-center gap-1.5 rounded-md px-2 text-micro font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
            >
              <ArrowDownToLine className="size-3" strokeWidth={1.8} aria-hidden="true" />
              <span>Expand into input</span>
            </button>
          ) : (
            <span />
          )}

          {onRemove && (
            <button
              type="button"
              onClick={() => onRemove(paste.id)}
              data-slot={`${slotPrefix}-clipboard-popover-remove`}
              className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2 text-micro font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-destructive focus-visible:ring-1 focus-visible:ring-ring/40"
            >
              <Trash2 className="size-3" strokeWidth={1.8} aria-hidden="true" />
              <span>Remove</span>
            </button>
          )}
        </div>
      )}
    </>
  );
}

/**
 * Compact `Clipboard (N lines)` chip for a collapsed large paste (TON-220).
 * Click opens a restrained monospace preview popover with line/size metadata plus
 * `Expand into input` and `Remove`; inline `×` removes directly without opening.
 */
export const ClipboardPasteChip = React.memo(function ClipboardPasteChip({
  paste,
  onExpand,
  onRemove,
  slotPrefix = "composer",
}: ClipboardPasteChipProps): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const label = formatClipboardChipLabel(paste);
  const meta = formatClipboardMeta(paste);
  const tooltip = formatClipboardTooltip(paste);

  const handleExpand = React.useMemo(
    () =>
      onExpand
        ? (item: ClipboardPaste) => {
            setOpen(false);
            onExpand(item);
          }
        : undefined,
    [onExpand],
  );
  const handleRemove = React.useMemo(
    () =>
      onRemove
        ? (id: string) => {
            setOpen(false);
            onRemove(id);
          }
        : undefined,
    [onRemove],
  );

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <div
        role="group"
        aria-label={label}
        data-slot={`${slotPrefix}-clipboard-chip`}
        data-paste-id={paste.id}
        data-open={open || undefined}
        className={cn(
          "group/clip ton-row-enter inline-flex h-7 max-w-full shrink-0 items-center rounded-md border-[0.5px] transition-[color,background-color,border-color] duration-fast ease-out-quint",
          open
            ? "border-token-clipboard/45 bg-token-clipboard/[0.12] dark:bg-token-clipboard/[0.18]"
            : "border-token-clipboard/25 bg-token-clipboard/[0.06] hover:border-token-clipboard/35 hover:bg-token-clipboard/[0.10] dark:bg-token-clipboard/[0.11] dark:hover:bg-token-clipboard/[0.16]",
        )}
      >
        <PopoverTrigger
          render={
            <button
              type="button"
              title={tooltip}
              aria-label={`${label}, ${meta}, click to preview`}
              data-slot={`${slotPrefix}-clipboard-trigger`}
              className={cn(
                "inline-flex h-full min-w-0 cursor-pointer items-center gap-1.5 pl-2 text-[12.5px] font-medium leading-none text-token-clipboard outline-none focus-visible:ring-1 focus-visible:ring-ring/40",
                onRemove ? "rounded-l-md pr-1" : "rounded-md pr-2",
              )}
            />
          }
        >
          <ClipboardList className="size-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
          <span className="truncate tabular-nums">{label}</span>
        </PopoverTrigger>

        {handleRemove && (
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              handleRemove(paste.id);
            }}
            aria-label={`Remove ${label}`}
            title={`Remove ${label}`}
            data-slot={`${slotPrefix}-clipboard-remove`}
            className="mr-1 inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-token-clipboard/45 outline-none transition-colors duration-fast group-hover/clip:text-token-clipboard/80 group-focus-within/clip:text-token-clipboard/80 hover:bg-token-clipboard/15 hover:text-token-clipboard focus-visible:text-token-clipboard focus-visible:ring-1 focus-visible:ring-ring/40"
          >
            <X className="size-2.5" strokeWidth={2.1} aria-hidden="true" />
          </button>
        )}
      </div>

      <PopoverContent
        side="top"
        align="start"
        sideOffset={8}
        data-slot={`${slotPrefix}-clipboard-popover`}
        className="w-[min(440px,calc(100vw-24px))] gap-0 overflow-hidden p-0"
      >
        <ClipboardPastePreviewPanel
          paste={paste}
          onExpand={handleExpand}
          onRemove={handleRemove}
          slotPrefix={slotPrefix}
        />
      </PopoverContent>
    </Popover>
  );
});

export interface ClipboardPasteStripProps {
  pastes: readonly ClipboardPaste[];
  onExpand?: (paste: ClipboardPaste) => void;
  onRemove?: (id: string) => void;
  slotPrefix?: string;
  className?: string;
}

/**
 * Horizontal wrap strip of collapsed clipboard paste chips in a composer.
 * Memoized so typing in the textarea never re-renders the chips.
 */
export const ClipboardPasteStrip = React.memo(function ClipboardPasteStrip({
  pastes,
  onExpand,
  onRemove,
  slotPrefix = "composer",
  className = "px-3.5 pt-2.5",
}: ClipboardPasteStripProps): React.JSX.Element | null {
  if (pastes.length === 0) return null;

  return (
    <div
      data-slot={`${slotPrefix}-clipboard-pastes`}
      className={cn("flex flex-wrap items-center gap-1.5", className)}
    >
      {pastes.map((paste) => (
        <ClipboardPasteChip
          key={paste.id}
          paste={paste}
          onExpand={onExpand}
          onRemove={onRemove}
          slotPrefix={slotPrefix}
        />
      ))}
    </div>
  );
});
