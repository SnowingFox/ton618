import * as React from "react";
import type { TurnAttachment } from "@ton618/core";
import { AutoHeight, Textarea, cn } from "@ton618/ui";
import type { ComposerTextSegment } from "./composer-logic";
import { ComposerPasteChip, InlinePasteOverlay } from "./inline-paste-chip";
import { ComposerMentionChip } from "./mention-chip";
import { MentionHoverCard } from "./mention-hover-card";
import type { InlinePasteToken } from "./paste-tokens";

export interface ComposerEditorSurfaceProps {
  textareaRef: React.RefObject<HTMLTextAreaElement | null>;
  /** Remounts the native textarea on scope/draft changes so native undo history never crosses readers. */
  editorKey?: string | number;
  value: string;
  placeholder: string;
  autoFocus: boolean;
  attachments: readonly TurnAttachment[];
  pasteTokens?: readonly InlinePasteToken[];
  onExpandPaste?: (id: string) => void;
  onRemovePaste?: (id: string) => void;
  segments: readonly ComposerTextSegment[];
  hasHighlightedTokens: boolean;
  menusOpen: boolean;
  onChange: (event: React.ChangeEvent<HTMLTextAreaElement>) => void;
  onCopy?: React.ClipboardEventHandler<HTMLTextAreaElement>;
  onCut?: React.ClipboardEventHandler<HTMLTextAreaElement>;
  onPaste: React.ClipboardEventHandler<HTMLTextAreaElement>;
  onSelect: (el: HTMLTextAreaElement) => void;
  onKeyDown: React.KeyboardEventHandler<HTMLTextAreaElement>;
}

export function ComposerEditorSurface({
  textareaRef,
  editorKey,
  value,
  placeholder,
  autoFocus,
  attachments,
  pasteTokens = [],
  onExpandPaste,
  onRemovePaste,
  segments,
  hasHighlightedTokens,
  menusOpen,
  onChange,
  onCopy,
  onCut,
  onPaste,
  onSelect,
  onKeyDown,
}: ComposerEditorSurfaceProps): React.JSX.Element {
  const backdropRef = React.useRef<HTMLDivElement>(null);
  const [scrollTop, setScrollTop] = React.useState(0);
  const [scrollbarGutter, setScrollbarGutter] = React.useState(0);
  const [hoveredTokenIndex, setHoveredTokenIndex] = React.useState<number | null>(null);
  const [hoveredPasteId, setHoveredPasteId] = React.useState<string | null>(null);
  const [mentionHover, setMentionHover] = React.useState<{
    att: TurnAttachment;
    rect: DOMRect;
  } | null>(null);
  const mentionHoverTimer = React.useRef<number | undefined>(undefined);
  const cardHovered = React.useRef(false);

  React.useEffect(() => {
    setMentionHover(null);
  }, [value]);

  // Auto-grow textarea height smoothly; keep single line when empty so placeholder never wraps.
  React.useLayoutEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    if (!value) {
      el.style.height = "";
      setScrollTop(0);
      setScrollbarGutter(0);
      return;
    }
    const prevScroll = el.scrollTop;
    el.style.height = "auto";
    const maxPx = 240;
    el.style.height = `${Math.min(el.scrollHeight, maxPx)}px`;
    el.scrollTop = prevScroll;
    setScrollTop(el.scrollTop);
    const gutter = Math.max(0, el.offsetWidth - el.clientWidth);
    setScrollbarGutter((prev) => (prev === gutter ? prev : gutter));
  }, [value, textareaRef, editorKey]);

  React.useEffect(() => {
    if (!hasHighlightedTokens && hoveredTokenIndex !== null) {
      setHoveredTokenIndex(null);
    }
  }, [hasHighlightedTokens, hoveredTokenIndex]);

  React.useEffect(() => {
    if (autoFocus) {
      textareaRef.current?.focus();
    }
  }, [autoFocus, textareaRef]);

  React.useEffect(
    () => () => {
      window.clearTimeout(mentionHoverTimer.current);
    },
    [],
  );

  // Hit-test backdrop token rects on mousemove so hovered pure-text tokens
  // underline natively even though the transparent textarea sits on top.
  const handleTextareaMouseMove = (
    event: React.MouseEvent<HTMLTextAreaElement>,
  ) => {
    if (!hasHighlightedTokens || !backdropRef.current) {
      if (hoveredTokenIndex !== null) setHoveredTokenIndex(null);
      return;
    }
    const { clientX, clientY } = event;
    const nodes = backdropRef.current.querySelectorAll<HTMLElement>(
      "[data-token-index]",
    );
    let hit: number | null = null;
    for (const node of nodes) {
      const rects = node.getClientRects();
      for (let i = 0; i < rects.length; i++) {
        const r = rects[i];
        if (
          r &&
          clientX >= r.left &&
          clientX <= r.right &&
          clientY >= r.top &&
          clientY <= r.bottom
        ) {
          const parsed = Number(node.dataset.tokenIndex);
          if (!Number.isNaN(parsed)) hit = parsed;
          break;
        }
      }
      if (hit !== null) break;
    }
    if (hit !== hoveredTokenIndex) {
      setHoveredTokenIndex(hit);
    }
    // Hovering a blue @mention opens its card (after a short intent delay).
    const seg = hit !== null ? segments[hit] : undefined;
    window.clearTimeout(mentionHoverTimer.current);
    if (seg && seg.kind === "mention") {
      const att = attachments.find((a) => a.id === seg.attachmentId);
      const node = backdropRef.current.querySelector<HTMLElement>(
        `[data-token-index="${hit}"]`,
      );
      if (att && node) {
        const rect = node.getBoundingClientRect();
        mentionHoverTimer.current = window.setTimeout(
          () => setMentionHover({ att, rect }),
          220,
        );
        return;
      }
    }
    mentionHoverTimer.current = window.setTimeout(() => {
      if (!cardHovered.current) setMentionHover(null);
    }, 160);
  };

  return (
    <>
      {mentionHover && !menusOpen && (
        <MentionHoverCard
          attachment={mentionHover.att}
          anchor={mentionHover.rect}
          onMouseEnter={() => {
            cardHovered.current = true;
            window.clearTimeout(mentionHoverTimer.current);
          }}
          onMouseLeave={() => {
            cardHovered.current = false;
            setMentionHover(null);
          }}
        />
      )}

      {/* Editable textarea with pixel-aligned inline color/underline syntax highlight. The box
          eases to the textarea's new height as lines are added or cleared (TON-161). */}
      <AutoHeight innerClassName="relative overflow-hidden">
        {hasHighlightedTokens && (
          <div
            ref={backdropRef}
            aria-hidden="true"
            data-slot="composer-highlight-backdrop"
            style={{
              transform: scrollTop > 0 ? `translateY(${-scrollTop}px)` : undefined,
              paddingRight:
                scrollbarGutter > 0 ? `${14 + scrollbarGutter}px` : undefined,
            }}
            className="pointer-events-none absolute inset-x-0 top-0 z-0 px-3.5 pt-2.5 pb-1.5 text-[13.5px] font-normal leading-[21px] in-data-[slot=conversation-column]:text-[12.5px] whitespace-pre-wrap break-words text-foreground max-sm:px-3 max-sm:pt-2 max-sm:pb-1"
          >
            {segments.map((seg, idx) => {
              const chipAttachment =
                seg.kind === "mention"
                  ? attachments.find((a) => a.id === seg.attachmentId)
                  : undefined;
              return seg.kind === "text" ? (
                <React.Fragment key={idx}>{seg.text}</React.Fragment>
              ) : seg.kind === "paste" ? (
                <ComposerPasteChip
                  key={seg.pasteId}
                  pasteId={seg.pasteId}
                  text={seg.text}
                  lost={seg.lost}
                  lostOnReload={seg.lostOnReload}
                  tokenIndex={idx}
                  hovered={hoveredPasteId === seg.pasteId || hoveredTokenIndex === idx}
                />
              ) : seg.kind === "mention" && chipAttachment ? (
                <ComposerMentionChip
                  key={idx}
                  text={seg.text}
                  kind={seg.mentionKind}
                  attachment={chipAttachment}
                  tokenIndex={idx}
                  hovered={hoveredTokenIndex === idx}
                />
              ) : (
                <span
                  key={idx}
                  data-token-index={idx}
                  data-token-kind={seg.kind}
                  className={cn(
                    (seg.kind === "plan" || seg.kind === "outcomes") &&
                      "text-token-plan",
                    seg.kind === "btw" && "text-token-btw",
                    seg.kind === "skill" && "text-token-skill",
                    hoveredTokenIndex === idx &&
                      "underline decoration-[1.5px] underline-offset-[3px]",
                  )}
                >
                  {seg.text}
                </span>
              );
            })}
            {value.endsWith("\n") ? "​" : null}
          </div>
        )}

        {pasteTokens.length > 0 && onExpandPaste && onRemovePaste && (
          <InlinePasteOverlay
            backdropRef={backdropRef}
            tokens={pasteTokens}
            scrollTop={scrollTop}
            onExpand={onExpandPaste}
            onRemove={onRemovePaste}
            onHoverId={setHoveredPasteId}
          />
        )}

        <Textarea
          key={editorKey}
          ref={textareaRef}
          rows={1}
          value={value}
          onChange={(event) => {
            window.clearTimeout(mentionHoverTimer.current);
            setMentionHover(null);
            onChange(event);
          }}
          onCopy={onCopy}
          onCut={onCut}
          onPaste={onPaste}
          onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}
          onMouseMove={handleTextareaMouseMove}
          onMouseLeave={() => {
            if (hoveredTokenIndex !== null) setHoveredTokenIndex(null);
            window.clearTimeout(mentionHoverTimer.current);
            mentionHoverTimer.current = window.setTimeout(() => {
              if (!cardHovered.current) setMentionHover(null);
            }, 160);
          }}
          onSelect={(e) => onSelect(e.currentTarget)}
          onKeyDown={onKeyDown}
          placeholder={placeholder}
          className={cn(
            "relative z-10 block field-sizing-fixed max-h-60 min-h-[44px] w-full resize-none rounded-none border-0 bg-transparent px-3.5 pt-2.5 pb-1.5 text-[13.5px] font-normal leading-[21px] in-data-[slot=conversation-column]:text-[12.5px] text-foreground shadow-none placeholder:truncate placeholder:text-muted-foreground-2 outline-none focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0 max-sm:max-h-36 max-sm:min-h-[38px] max-sm:px-3 max-sm:pt-2 max-sm:pb-1",
            value
              ? "whitespace-pre-wrap break-words"
              : "overflow-hidden whitespace-nowrap text-ellipsis",
            hasHighlightedTokens &&
              "[-webkit-text-fill-color:transparent] caret-foreground [&::placeholder]:[-webkit-text-fill-color:var(--muted-foreground-2)]",
          )}
        />
      </AutoHeight>
    </>
  );
}
