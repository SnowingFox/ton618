import * as React from "react";
import { Reply, X } from "lucide-react";
import { useComposerStore, type TurnReplyRef } from "@ton618/core";
import { Button, cn } from "@ton618/ui";

export const FOCUS_COMPOSER_EVENT = "ton618:focus-composer";

export interface FocusComposerDetail {
  threadId: string;
}

/** Focus the open thread composer textarea (e.g. after clicking Reply on a message). */
export function requestFocusComposer(threadId: string): void {
  if (typeof window === "undefined" || !threadId) return;
  window.dispatchEvent(
    new CustomEvent<FocusComposerDetail>(FOCUS_COMPOSER_EVENT, {
      detail: { threadId },
    }),
  );
}

/** Listen for `requestFocusComposer(threadId)` events and move focus to the end of `textareaRef`. */
export function useComposerFocusEffect(
  replyKey: string | null,
  textareaRef: React.RefObject<HTMLTextAreaElement | null>,
): void {
  React.useEffect(() => {
    if (!replyKey) return;
    const onFocusComposer = (event: Event) => {
      const target = (event as CustomEvent<FocusComposerDetail>).detail?.threadId;
      if (target !== replyKey) return;
      window.requestAnimationFrame(() => {
        const el = textareaRef.current;
        if (!el) return;
        el.focus();
        const end = el.value.length;
        el.setSelectionRange(end, end);
      });
    };
    window.addEventListener(FOCUS_COMPOSER_EVENT, onFocusComposer);
    return () => window.removeEventListener(FOCUS_COMPOSER_EVENT, onFocusComposer);
  }, [replyKey, textareaRef]);
}

/** Subscribes to per-thread `replyTo` state (or controlled override) and wires focus-on-reply. */
export function useComposerReply(
  replyKey: string | null,
  textareaRef: React.RefObject<HTMLTextAreaElement | null>,
  replyToProp?: TurnReplyRef | null,
  onClearReplyTo?: () => void,
): { replyTo: TurnReplyRef | null; clearReply: () => void } {
  const storeReplyTo = useComposerStore((s) =>
    replyKey ? (s.replyToByThread[replyKey] ?? null) : null,
  );
  const clearStoreReplyTo = useComposerStore((s) => s.clearReplyTo);
  useComposerFocusEffect(replyKey, textareaRef);
  const replyTo = replyToProp !== undefined ? replyToProp : storeReplyTo;
  const clearReply = React.useCallback(() => {
    if (onClearReplyTo) onClearReplyTo();
    else if (replyKey) clearStoreReplyTo(replyKey);
  }, [onClearReplyTo, replyKey, clearStoreReplyTo]);
  return { replyTo, clearReply };
}

const MAX_REPLY_PREVIEW_CHARS = 240;

/**
 * Extract a clean single-line text preview from a message bubble for structured replies (TON-316).
 * Strips markdown formatting markers, collapses whitespace, and clamps on code-point boundaries.
 */
export function formatReplyPreview(text: string, fallback = "Message"): string {
  const cleaned = (text ?? "")
    .replace(/```[A-Za-z0-9_-]*\s*/g, " ")
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, (_, alt: string) => alt.trim() || "Image")
    .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
    .replace(/^\s{0,3}(?:#{1,6}\s+|>\s*)/gm, "")
    .replace(/[`*_~]/g, "")
    .replace(/\s+/g, " ")
    .trim();
  if (!cleaned) return fallback;
  const chars = Array.from(cleaned);
  if (chars.length <= MAX_REPLY_PREVIEW_CHARS) return cleaned;
  return chars.slice(0, MAX_REPLY_PREVIEW_CHARS).join("").trimEnd();
}

export const REPLY_FADE_MASK_STYLE: React.CSSProperties = {
  maskImage: "linear-gradient(to right, #000 calc(100% - 28px), transparent)",
  WebkitMaskImage: "linear-gradient(to right, #000 calc(100% - 28px), transparent)",
};

/**
 * Tracks whether a single-line preview element overflows its container so the right-edge gradient
 * fade only appears when text actually truncates (short replies stay crisp).
 */
export function useOverflowFade(
  ref: React.RefObject<HTMLElement | null>,
  text: string,
): boolean {
  const [overflowing, setOverflowing] = React.useState(() => text.length > 48);

  React.useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => {
      if (el.clientWidth === 0) return;
      const next = el.scrollWidth > el.clientWidth + 1;
      setOverflowing((prev) => (prev === next ? prev : next));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [ref, text]);

  return overflowing;
}

export interface ComposerReplyShellProps {
  replyTo: TurnReplyRef;
  onClear: () => void;
  className?: string;
  children: React.ReactNode;
}

/**
 * Soft gray outer shell wrapping `ComposerCard` with a compact top Reply banner (TON-316):
 * `↩ Replying to <single-line preview with right-edge gradient fade>` + subtle `×` dismiss button.
 */
export function ComposerReplyShell({
  replyTo,
  onClear,
  className,
  children,
}: ComposerReplyShellProps): React.JSX.Element {
  const textRef = React.useRef<HTMLDivElement>(null);
  const previewText = formatReplyPreview(
    replyTo.preview,
    replyTo.senderName.trim() || "Message",
  );
  const fullText = `Replying to ${previewText}`;
  const faded = useOverflowFade(textRef, fullText);
  const tooltip = replyTo.senderName
    ? `Replying to ${replyTo.senderName}: ${previewText}`
    : fullText;

  return (
    <div
      data-slot="composer-reply-shell"
      className={cn(
        "flex flex-col rounded-[calc(var(--radius-card)+5px)] bg-secondary/85 p-1.5 pt-0 max-sm:rounded-[20px]",
        className,
      )}
    >
      <div
        data-slot="composer-reply-banner"
        className="flex min-w-0 items-center gap-1.5 px-2.5 py-1.5 text-[12.5px] leading-5"
      >
        <Reply
          className="size-3.5 shrink-0 text-muted-foreground-2"
          aria-hidden="true"
        />
        <div
          ref={textRef}
          data-slot="composer-reply-preview"
          data-faded={faded ? "true" : undefined}
          style={faded ? REPLY_FADE_MASK_STYLE : undefined}
          title={tooltip}
          className="min-w-0 flex-1 overflow-hidden whitespace-nowrap"
        >
          <span className="text-muted-foreground-1">Replying to </span>
          <span className="text-muted-foreground-2">{previewText}</span>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label="Cancel reply"
          title="Cancel reply (Esc)"
          onClick={onClear}
          className="size-5 shrink-0 text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
        >
          <X className="size-3.5" aria-hidden="true" />
        </Button>
      </div>
      {children}
    </div>
  );
}
