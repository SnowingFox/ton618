import * as React from "react";
import { AlertCircle, ClipboardList } from "lucide-react";
import {
  Button,
  EdgeFadeScrollArea,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Pressable,
  Textarea,
  cn,
} from "@ton618/ui";
import { countPasteLines, pasteSizeLabel } from "./clipboard-paste-model";
import {
  PASTE_ICON_SLOT,
  PASTE_TAIL_SLOT,
  type InlinePasteToken,
} from "./paste-tokens";

/**
 * Sleek neutral inline paste pill rendered inside the composer highlight backdrop (TON-609).
 * Uses the exact same glyph widths as `<Textarea>` (`PASTE_ICON_SLOT` + non-breaking label +
 * `PASTE_TAIL_SLOT`) so the caret stays 100% pixel-aligned with surrounding text.
 */
export function ComposerPasteChip({
  pasteId,
  text,
  lost,
  lostOnReload,
  tokenIndex,
  hovered,
}: {
  pasteId: string;
  text: string;
  lost?: boolean;
  lostOnReload?: boolean;
  tokenIndex: number;
  hovered: boolean;
}): React.JSX.Element {
  const withoutHead = text.startsWith(PASTE_ICON_SLOT)
    ? text.slice(PASTE_ICON_SLOT.length)
    : text;
  const hasTail = withoutHead.endsWith(PASTE_TAIL_SLOT);
  const label = hasTail ? withoutHead.slice(0, -PASTE_TAIL_SLOT.length) : withoutHead;

  return (
    <span
      data-token-index={tokenIndex}
      data-token-kind="paste"
      data-paste-id={pasteId}
      className={cn(
        "rounded-[5px] py-[1px] transition-colors duration-100 [box-decoration-break:clone]",
        lost
          ? hovered
            ? "bg-destructive/15 text-destructive"
            : "bg-destructive/10 text-destructive"
          : hovered
            ? "bg-foreground/12 text-foreground"
            : "bg-secondary/85 text-foreground",
      )}
    >
      <span className="relative text-transparent">
        {PASTE_ICON_SLOT}
        <span
          aria-hidden="true"
          className={cn(
            "absolute inset-0 flex items-center justify-center",
            lost ? "text-destructive" : "text-muted-foreground-1",
          )}
        >
          {lost ? (
            <AlertCircle strokeWidth={1.75} className="size-[13px] shrink-0" />
          ) : (
            <span className="relative inline-flex items-center justify-center">
              <ClipboardList strokeWidth={1.75} className="size-[13px] shrink-0" />
              {lostOnReload && (
                <span
                  data-slot="paste-warning-dot"
                  className="absolute -top-0.5 -right-0.5 size-1.5 rounded-full bg-warning-fg"
                />
              )}
            </span>
          )}
        </span>
      </span>
      <span>{label}</span>
      {hasTail && <span className="text-transparent">{PASTE_TAIL_SLOT}</span>}
    </span>
  );
}

interface PillBox {
  id: string;
  left: number;
  top: number;
  width: number;
  height: number;
}

/**
 * Positioned interactive hit triggers + preview Popovers aligned 1:1 over each inline paste pill
 * in `backdropRef`. Keeps typing, selection, and IME native in `<Textarea>` while making every
 * inline paste pill natively clickable, hoverable, and keyboard-accessible.
 */
export function InlinePasteOverlay({
  backdropRef,
  tokens,
  scrollTop,
  onExpand,
  onRemove,
  onHoverId,
}: {
  backdropRef: React.RefObject<HTMLDivElement | null>;
  tokens: readonly InlinePasteToken[];
  scrollTop: number;
  onExpand: (id: string) => void;
  onRemove: (id: string) => void;
  onHoverId?: (id: string | null) => void;
}): React.JSX.Element | null {
  const [boxes, setBoxes] = React.useState<PillBox[]>([]);
  const [openId, setOpenId] = React.useState<string | null>(null);

  const measure = React.useCallback(() => {
    const backdrop = backdropRef.current;
    const container = backdrop?.parentElement;
    if (!backdrop || !container || tokens.length === 0) {
      setBoxes([]);
      return;
    }
    const base = container.getBoundingClientRect();
    const next: PillBox[] = [];
    for (const tok of tokens) {
      const node = backdrop.querySelector<HTMLElement>(`[data-paste-id="${tok.id}"]`);
      if (!node) continue;
      const rect = node.getBoundingClientRect();
      if (rect.width === 0 || rect.height === 0) continue;
      next.push({
        id: tok.id,
        left: rect.left - base.left,
        top: rect.top - base.top,
        width: rect.width,
        height: rect.height,
      });
    }
    setBoxes(next);
  }, [backdropRef, tokens]);

  React.useLayoutEffect(() => {
    measure();
    const container = backdropRef.current?.parentElement;
    if (!container || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(container);
    return () => observer.disconnect();
  }, [measure, scrollTop, backdropRef]);

  React.useEffect(() => {
    if (openId && !tokens.some((t) => t.id === openId)) {
      setOpenId(null);
    }
  }, [openId, tokens]);

  if (tokens.length === 0) return null;

  return (
    <div
      data-slot="inline-paste-overlay"
      className="pointer-events-none absolute inset-0 z-20 overflow-hidden"
    >
      {tokens.map((tok) => {
        const box = boxes.find((b) => b.id === tok.id);
        const lines = countPasteLines(tok.text);
        const size = tok.lost ? "" : pasteSizeLabel(tok.text);
        const lineMeta = `${lines.toLocaleString("en-US")} ${lines === 1 ? "line" : "lines"}`;
        const ariaLabel = tok.lost
          ? `${tok.label}. Paste it again`
          : tok.lostOnReload
            ? `${tok.label} · Lost on reload`
            : tok.label;
        const tooltip = tok.lost
          ? "Not kept across reload — click to inspect or paste again to restore"
          : `${tok.label} · ${size}${tok.lostOnReload ? " · Not saved across reload" : ""}`;
        return (
          <Popover
            key={tok.id}
            open={openId === tok.id}
            onOpenChange={(open) => setOpenId(open ? tok.id : null)}
          >
            <PopoverTrigger
              render={
                <Pressable
                  type="button"
                  data-slot="pasted-card"
                  data-paste-id={tok.id}
                  data-lost={tok.lost ? "true" : undefined}
                  data-lost-on-reload={tok.lostOnReload ? "true" : undefined}
                  aria-label={ariaLabel}
                  title={tooltip}
                  onMouseEnter={() => onHoverId?.(tok.id)}
                  onMouseLeave={() => onHoverId?.(null)}
                  style={
                    box
                      ? {
                          left: box.left,
                          top: box.top,
                          width: box.width,
                          height: box.height,
                        }
                      : { left: 0, top: 0, width: 1, height: 1, opacity: 0 }
                  }
                  className="pointer-events-auto absolute cursor-pointer rounded-[5px] outline-none focus-visible:ring-1 focus-visible:ring-ring"
                />
              }
            >
              <span className="sr-only">{ariaLabel}</span>
            </PopoverTrigger>
            <PopoverContent
              side="top"
              align="start"
              aria-label={tok.label}
              data-slot="pasted-preview"
              className="w-[min(28rem,calc(100vw-1.5rem))] gap-0 overflow-hidden p-0 flat-overlay"
            >
              {tok.lost ? (
                <div className="px-3 py-2.5 text-caption text-muted-foreground-1">
                  This pasted text was too large to keep across reload. Paste it again to restore,
                  or remove this token.
                </div>
              ) : (
                <EdgeFadeScrollArea
                  slot="pasted-preview"
                  fadeClassName="from-popover"
                  hideScrollbar={false}
                  viewportClassName="max-h-[min(24rem,calc(var(--available-height)-3rem))]"
                >
                  <pre className="px-3 py-2.5 font-mono text-[11.5px] leading-[1.55] whitespace-pre-wrap wrap-anywhere text-foreground/90">
                    {tok.text}
                  </pre>
                </EdgeFadeScrollArea>
              )}
              <div className="flex shrink-0 items-center gap-1 border-t-[0.5px] border-border-1 px-2 py-1.5">
                <span className="min-w-0 flex-1 truncate pl-1 text-micro text-muted-foreground-2 tabular-nums">
                  {tok.lost ? "Not kept" : `${lineMeta} · ${size}`}
                  {tok.lostOnReload && !tok.lost && (
                    <span className="text-warning-fg"> · Lost on reload</span>
                  )}
                </span>
                {!tok.lost && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    onClick={() => {
                      setOpenId(null);
                      onExpand(tok.id);
                    }}
                  >
                    Expand into text
                  </Button>
                )}
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    setOpenId(null);
                    onRemove(tok.id);
                  }}
                  className="text-muted-foreground hover:text-destructive"
                >
                  Remove
                </Button>
              </div>
            </PopoverContent>
          </Popover>
        );
      })}
    </div>
  );
}

/**
 * Self-contained textarea with inline clipboard paste pills (used by NewThreadPalette so large
 * pastes appear inline everywhere, not only in ComposerCard).
 */
export function InlinePasteTextarea({
  inputRef,
  editorKey,
  value,
  pasteTokens,
  placeholder,
  ariaLabel,
  rows = 4,
  autoFocus,
  className,
  backdropClassName,
  onChange,
  onCopy,
  onCut,
  onPaste,
  onKeyDown,
  onExpandPaste,
  onRemovePaste,
  onNativeHistory,
}: {
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  /** Changes on scope/draft switch so the native textarea (and its undo stack) remounts. */
  editorKey?: string | number;
  value: string;
  pasteTokens: readonly InlinePasteToken[];
  placeholder?: string;
  ariaLabel?: string;
  rows?: number;
  autoFocus?: boolean;
  className?: string;
  backdropClassName?: string;
  onChange: (next: string, caret?: number) => void;
  onCopy?: React.ClipboardEventHandler<HTMLTextAreaElement>;
  onCut?: React.ClipboardEventHandler<HTMLTextAreaElement>;
  onPaste: React.ClipboardEventHandler<HTMLTextAreaElement>;
  onKeyDown: React.KeyboardEventHandler<HTMLTextAreaElement>;
  onExpandPaste: (id: string) => void;
  onRemovePaste: (id: string) => void;
  /** Native Undo/Redo handler; returns true when handled by the token history stack. */
  onNativeHistory?: (kind: "undo" | "redo", el: HTMLTextAreaElement) => boolean;
}): React.JSX.Element {
  const backdropRef = React.useRef<HTMLDivElement>(null);
  const caretKeyRef = React.useRef<string | null>(null);
  const [scrollTop, setScrollTop] = React.useState(0);
  const [hoveredPasteId, setHoveredPasteId] = React.useState<string | null>(null);
  const hasTokens = pasteTokens.length > 0;

  React.useLayoutEffect(() => {
    const el = inputRef.current;
    if (el && el.scrollTop !== scrollTop) setScrollTop(el.scrollTop);
  }, [value, inputRef, scrollTop]);

  const segments = React.useMemo(() => {
    if (!hasTokens) return [];
    const out: Array<{ kind: "text"; text: string } | { kind: "paste"; token: InlinePasteToken }> = [];
    let cursor = 0;
    for (const tok of pasteTokens) {
      if (tok.start > cursor) out.push({ kind: "text", text: value.slice(cursor, tok.start) });
      out.push({ kind: "paste", token: tok });
      cursor = tok.end;
    }
    if (cursor < value.length) out.push({ kind: "text", text: value.slice(cursor) });
    return out;
  }, [hasTokens, pasteTokens, value]);

  const snapCaret = (el: HTMLTextAreaElement) => {
    const key = caretKeyRef.current;
    caretKeyRef.current = null;
    const pos = el.selectionStart ?? 0;
    if (pos !== el.selectionEnd) return;
    const tok = pasteTokens.find((t) => pos > t.start && pos < t.end);
    if (!tok) return;
    const nextPos =
      key === "ArrowLeft"
        ? tok.start
        : key === "ArrowRight"
          ? tok.end
          : pos - tok.start < tok.end - pos
            ? tok.start
            : tok.end;
    el.setSelectionRange(nextPos, nextPos);
  };

  return (
    <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
      {hasTokens && (
        <div
          ref={backdropRef}
          aria-hidden="true"
          data-slot="composer-highlight-backdrop"
          style={{
            transform: scrollTop > 0 ? `translateY(${-scrollTop}px)` : undefined,
          }}
          className={cn(
            "pointer-events-none absolute inset-x-0 top-0 z-0 whitespace-pre-wrap break-words text-foreground",
            backdropClassName,
          )}
        >
          {segments.map((seg, idx) =>
            seg.kind === "text" ? (
              <React.Fragment key={idx}>{seg.text}</React.Fragment>
            ) : (
              <ComposerPasteChip
                key={seg.token.id}
                pasteId={seg.token.id}
                text={seg.token.display}
                lost={Boolean(seg.token.lost)}
                lostOnReload={seg.token.lostOnReload}
                tokenIndex={idx}
                hovered={hoveredPasteId === seg.token.id}
              />
            ),
          )}
          {value.endsWith("\n") ? "\u200b" : null}
        </div>
      )}

      {hasTokens && (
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
        ref={inputRef}
        autoFocus={autoFocus}
        value={value}
        onChange={(e) => {
          const inputType = (e.nativeEvent as InputEvent | undefined)?.inputType;
          if ((inputType === "historyUndo" || inputType === "historyRedo") && onNativeHistory) {
            if (onNativeHistory(inputType === "historyUndo" ? "undo" : "redo", e.currentTarget)) {
              return;
            }
          }
          onChange(e.target.value, e.target.selectionStart);
        }}
        onCopy={onCopy}
        onCut={onCut}
        onPaste={onPaste}
        onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}
        onSelect={(e) => snapCaret(e.currentTarget)}
        onKeyDown={(e) => {
          caretKeyRef.current =
            e.key === "ArrowLeft" || e.key === "ArrowRight" ? e.key : null;
          if (
            (e.key === "Backspace" || e.key === "Delete") &&
            !e.metaKey &&
            !e.ctrlKey &&
            !e.altKey &&
            !e.nativeEvent.isComposing &&
            e.currentTarget.selectionStart === e.currentTarget.selectionEnd
          ) {
            const pos = e.currentTarget.selectionStart;
            const tok = pasteTokens.find((t) =>
              e.key === "Backspace" ? t.end === pos : t.start === pos,
            );
            if (tok) {
              e.preventDefault();
              onRemovePaste(tok.id);
              return;
            }
          }
          onKeyDown(e);
        }}
        placeholder={placeholder}
        aria-label={ariaLabel}
        rows={rows}
        className={cn(
          "relative z-10",
          className,
          hasTokens &&
            "[-webkit-text-fill-color:transparent] caret-foreground [&::placeholder]:[-webkit-text-fill-color:var(--muted-foreground-2)]",
        )}
      />
    </div>
  );
}
