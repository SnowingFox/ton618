import type { MarkdownFileClickHandler } from "./Markdown";

export interface MarkdownMemoProps {
  id?: string;
  children: string;
  mode?: string;
  className?: string;
  onUrlClick?: (url: string) => void;
  onFileClick?: MarkdownFileClickHandler;
}

/**
 * Equality used by the memoized Markdown wrappers. Handlers are part of the
 * comparison: callers pass stable `useCallback` handlers, and ignoring them
 * would leave an old closure (a stale file/url target) wired into blocks that
 * happen to render the same text.
 */
export function markdownPropsEqual(prev: MarkdownMemoProps, next: MarkdownMemoProps): boolean {
  if (prev.id && next.id && prev.id !== next.id) return false;
  return (
    prev.children === next.children &&
    prev.mode === next.mode &&
    prev.className === next.className &&
    prev.onUrlClick === next.onUrlClick &&
    prev.onFileClick === next.onFileClick
  );
}

export interface MarkdownBlockMemoProps {
  content: string;
  mode?: string;
  className?: string;
  onUrlClick?: (url: string) => void;
  onFileClick?: MarkdownFileClickHandler;
}

/** Same equality for the streaming block wrapper, whose source prop is `content`. */
export function markdownBlockPropsEqual(
  prev: MarkdownBlockMemoProps,
  next: MarkdownBlockMemoProps,
): boolean {
  return (
    prev.content === next.content &&
    prev.mode === next.mode &&
    prev.className === next.className &&
    prev.onUrlClick === next.onUrlClick &&
    prev.onFileClick === next.onFileClick
  );
}
