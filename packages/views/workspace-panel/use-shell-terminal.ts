/// <reference path="../css.d.ts" />
import * as React from "react";
import { copyText, readClipboardText } from "@ton618/ui";
import type { Terminal } from "@xterm/xterm";
import type { FitAddon } from "@xterm/addon-fit";
import {
  SHELL_TERMINAL_FONT_FAMILY,
  SHELL_TERMINAL_FONT_SIZE,
  SHELL_TERMINAL_LINE_HEIGHT,
  buildShellTerminalTheme,
  chunkShellInputBytes,
  classifyShellKeyEvent,
  encodeShellInputChunks,
  fitShellTerminal,
  type ShellTerminalLike,
} from "./shell-model";
import { isTerminalReply } from "./shell-held-input";
import { ShellPaste } from "./shell-paste";
import { shellSessionCache } from "./shell-session-cache";

function isDarkDocument(): boolean {
  if (typeof document === "undefined") return false;
  return document.documentElement.classList.contains("dark");
}

export interface UseShellTerminalOptions {
  containerRef: React.RefObject<HTMLDivElement | null>;
  wsRef: React.MutableRefObject<WebSocket | null>;
  readOnlyRef: React.MutableRefObject<boolean>;
  /** Whether the connection has a shell yet. Before that the server takes no input. */
  takesInputRef: React.MutableRefObject<boolean>;
  lastSizeRef: React.MutableRefObject<{ cols: number; rows: number }>;
  oscTitleRef: React.MutableRefObject<string | null>;
  sessionKey: string;
  scopeId: string | null;
  effectiveReadOnly: boolean;
  active: boolean;
  connected: boolean;
  updateTooltip: (connected: boolean) => void;
  onHasOutput: () => void;
  /** Input that has no connection to go to. */
  onUnsent: (data: string) => void;
  /** Any key, also one that types nothing. */
  onKeyDown: () => void;
  /** Another number means another shell. */
  shellNumberRef: React.MutableRefObject<number>;
  /** A paste came too late for its shell. */
  onLostPaste: () => void;
  /** The next connection may take the keyboard: the tab was opened, or somebody clicked to connect. A reconnect may not. */
  chosenRef: React.MutableRefObject<boolean>;
}

/** Fields that somebody types into, and what lies over the page. */
const KEEPS_FOCUS = "input, textarea, select, [contenteditable]:not([contenteditable=false]), [role=dialog], [role=menu], [role=listbox]";

/** Whether a terminal that is ready may take the keyboard: somebody chose it, and types nowhere else by now. */
function mayTakeFocus(container: HTMLElement | null, chosen: boolean): boolean {
  const now = document.activeElement;
  return Boolean(container?.contains(now)) || (chosen && !now?.closest(KEEPS_FOCUS));
}

/**
 * Lazy-mounts xterm.js + FitAddon + WebLinksAddon for ShellTab (shared by Cloud & Device shells),
 * syncing light/dark theme, container resizes, copy/paste, and cached scrollback replay.
 */
export function useShellTerminal({
  containerRef,
  wsRef,
  readOnlyRef,
  takesInputRef,
  lastSizeRef,
  oscTitleRef,
  sessionKey,
  scopeId,
  effectiveReadOnly,
  active,
  connected,
  updateTooltip,
  onHasOutput,
  onUnsent,
  onKeyDown,
  shellNumberRef,
  onLostPaste,
  chosenRef,
}: UseShellTerminalOptions) {
  const termRef = React.useRef<Terminal | null>(null);
  const fitRef = React.useRef<FitAddon | null>(null);
  const [termReady, setTermReady] = React.useState(false);

  const scopeIdRef = React.useRef(scopeId);
  scopeIdRef.current = scopeId;
  const sessionKeyRef = React.useRef(sessionKey);
  sessionKeyRef.current = sessionKey;
  const onHasOutputRef = React.useRef(onHasOutput);
  onHasOutputRef.current = onHasOutput;
  const onUnsentRef = React.useRef(onUnsent);
  onUnsentRef.current = onUnsent;
  const onKeyDownRef = React.useRef(onKeyDown);
  onKeyDownRef.current = onKeyDown;
  const onLostPasteRef = React.useRef(onLostPaste);
  onLostPasteRef.current = onLostPaste;

  const sendResize = React.useCallback(
    (cols: number, rows: number, force = false) => {
      if (cols < 1 || rows < 1) return;
      if (!force && lastSizeRef.current.cols === cols && lastSizeRef.current.rows === rows) return;
      lastSizeRef.current = { cols, rows };
      const ws = wsRef.current;
      if (ws && ws.readyState === WebSocket.OPEN && !readOnlyRef.current) {
        try {
          ws.send(JSON.stringify({ type: "resize", cols, rows }));
        } catch {
          // Ignore send failures while reconnecting.
        }
      }
    },
    [lastSizeRef, readOnlyRef, wsRef],
  );

  const fitAndSync = React.useCallback(
    (opts?: { reMeasure?: boolean; forceResize?: boolean }) => {
      const size = fitShellTerminal(
        termRef.current as unknown as ShellTerminalLike | null,
        fitRef.current,
        containerRef.current,
        { reMeasure: opts?.reMeasure },
      );
      if (size) {
        sendResize(size.cols, size.rows, opts?.forceResize);
      } else if (opts?.forceResize && termRef.current) {
        sendResize(termRef.current.cols, termRef.current.rows, true);
      }
    },
    [containerRef, sendResize],
  );

  React.useEffect(() => {
    let disposed = false;
    let observer: ResizeObserver | null = null;
    let themeObserver: MutationObserver | null = null;
    let fitRaf: number | null = null;
    let pendingReMeasure = false;
    let onFontsLoaded: (() => void) | null = null;
    const fonts = typeof document !== "undefined" ? document.fonts : undefined;

    const init = async () => {
      const [{ Terminal: XTerm }, { FitAddon: XFit }, { WebLinksAddon }] = await Promise.all([
        import("@xterm/xterm"),
        import("@xterm/addon-fit"),
        import("@xterm/addon-web-links"),
        import("@xterm/xterm/css/xterm.css"),
      ]);
      if (disposed || !containerRef.current) return;

      const term = new XTerm({
        fontFamily: SHELL_TERMINAL_FONT_FAMILY,
        fontSize: SHELL_TERMINAL_FONT_SIZE,
        lineHeight: SHELL_TERMINAL_LINE_HEIGHT,
        letterSpacing: 0,
        cursorBlink: true,
        cursorStyle: "block",
        scrollback: 5000,
        convertEol: false,
        disableStdin: readOnlyRef.current,
        theme: buildShellTerminalTheme(isDarkDocument()),
      });
      const fitAddon = new XFit();
      const webLinksAddon = new WebLinksAddon();
      term.loadAddon(fitAddon);
      term.loadAddon(webLinksAddon);
      term.open(containerRef.current);

      const scheduleFit = (reMeasure = false) => {
        if (reMeasure) pendingReMeasure = true;
        if (fitRaf !== null) cancelAnimationFrame(fitRaf);
        fitRaf = requestAnimationFrame(() => {
          fitRaf = null;
          const shouldReMeasure = pendingReMeasure;
          pendingReMeasure = false;
          if (disposed) return;
          const size = fitShellTerminal(
            term as unknown as ShellTerminalLike,
            fitAddon,
            containerRef.current,
            { reMeasure: shouldReMeasure },
          );
          if (size) sendResize(size.cols, size.rows);
        });
      };

      fitShellTerminal(term as unknown as ShellTerminalLike, fitAddon, containerRef.current);
      lastSizeRef.current = { cols: term.cols || 80, rows: term.rows || 24 };

      const send = (data: string) => {
        const ws = wsRef.current;
        if (!ws || ws.readyState !== WebSocket.OPEN || !takesInputRef.current) return onUnsentRef.current(data);
        for (const chunk of encodeShellInputChunks(data)) {
          if (ws.readyState !== WebSocket.OPEN) break;
          ws.send(chunk);
        }
      };
      const clipboard = new ShellPaste({
        shell: () => (disposed ? -1 : shellNumberRef.current),
        read: readClipboardText,
        paste: (text) => term.paste(text),
        send,
        isReply: isTerminalReply,
        onLost: () => onLostPasteRef.current(),
      });

      term.attachCustomKeyEventHandler((ev) => {
        if (ev.type === "keydown") onKeyDownRef.current();
        const action = classifyShellKeyEvent(ev, term.hasSelection());
        if (action === "copy") {
          const sel = term.getSelection();
          if (sel) void copyText(sel);
          return false;
        }
        if (action === "paste") {
          if (!readOnlyRef.current) void clipboard.start();
          return false;
        }
        return true;
      });

      term.onData((data) => {
        if (!readOnlyRef.current) clipboard.input(data);
      });

      term.onBinary((data) => {
        if (readOnlyRef.current) return;
        const ws = wsRef.current;
        if (!ws || ws.readyState !== WebSocket.OPEN) return;
        const bytes = new Uint8Array(data.length);
        for (let i = 0; i < data.length; i += 1) {
          bytes[i] = data.charCodeAt(i) & 0xff;
        }
        for (const chunk of chunkShellInputBytes(bytes)) {
          if (ws.readyState !== WebSocket.OPEN) break;
          ws.send(chunk);
        }
      });

      term.onTitleChange((title) => {
        oscTitleRef.current = title;
        const cached = shellSessionCache.get(sessionKeyRef.current);
        if (cached) cached.oscTitle = title;
        updateTooltip(true);
      });

      term.onResize(({ cols, rows }) => {
        sendResize(cols, rows);
      });

      const cached = shellSessionCache.get(sessionKeyRef.current);
      if (cached && scopeIdRef.current && cached.scopeId === scopeIdRef.current && cached.chunks.length > 0) {
        for (const chunk of cached.chunks) {
          term.write(chunk);
        }
        onHasOutputRef.current();
      }

      termRef.current = term;
      fitRef.current = fitAddon;
      setTermReady(true);

      // Re-measure & refit once webfonts finish loading so JetBrainsMono metrics never drift.
      if (fonts) {
        onFontsLoaded = () => {
          if (!disposed) scheduleFit(true);
        };
        void fonts.ready.then(onFontsLoaded);
        fonts.addEventListener?.("loadingdone", onFontsLoaded);
      }

      if (typeof ResizeObserver !== "undefined" && containerRef.current) {
        observer = new ResizeObserver(() => scheduleFit(false));
        observer.observe(containerRef.current);
      }

      if (typeof MutationObserver !== "undefined" && typeof document !== "undefined") {
        themeObserver = new MutationObserver(() => {
          term.options.theme = buildShellTerminalTheme(isDarkDocument());
        });
        themeObserver.observe(document.documentElement, {
          attributes: true,
          attributeFilter: ["class"],
        });
      }
    };

    void init();

    return () => {
      disposed = true;
      if (fitRaf !== null) cancelAnimationFrame(fitRaf);
      if (fonts && onFontsLoaded) fonts.removeEventListener?.("loadingdone", onFontsLoaded);
      observer?.disconnect();
      themeObserver?.disconnect();
      termRef.current?.dispose();
      termRef.current = null;
      fitRef.current = null;
    };
  }, [containerRef, wsRef, readOnlyRef, takesInputRef, lastSizeRef, oscTitleRef, updateTooltip, sendResize, shellNumberRef]);

  React.useEffect(() => {
    if (termRef.current) {
      termRef.current.options.disableStdin = effectiveReadOnly;
    }
  }, [effectiveReadOnly]);

  // The only place where a terminal takes the keyboard by itself: its tab was chosen, or it has the focus anyway.
  const wasActiveRef = React.useRef(active);
  React.useEffect(() => {
    if (active && !wasActiveRef.current) chosenRef.current = true;
    wasActiveRef.current = active;
    if (!active || !termReady) return;
    const raf = requestAnimationFrame(() => {
      fitAndSync();
      if (!connected) return;
      if (mayTakeFocus(containerRef.current, chosenRef.current)) termRef.current?.focus();
      chosenRef.current = false;
    });
    return () => cancelAnimationFrame(raf);
  }, [active, termReady, connected, fitAndSync, containerRef, chosenRef]);

  return { termRef, fitRef, termReady, fitAndSync };
}
