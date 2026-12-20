/// <reference path="../css.d.ts" />
import * as React from "react";
import { copyText, readClipboardText } from "@ton618/ui";
import type { Terminal } from "@xterm/xterm";
import type { FitAddon } from "@xterm/addon-fit";
import {
  buildShellTerminalTheme,
  chunkShellInputBytes,
  classifyShellKeyEvent,
  encodeShellInputChunks,
} from "./shell-model";
import { shellSessionCache } from "./shell-session-cache";

const SHELL_FONT_FAMILY =
  '"JetBrainsMono Nerd Font Mono", "Geist Mono", ui-monospace, SFMono-Regular, Menlo, monospace';

function isDarkDocument(): boolean {
  if (typeof document === "undefined") return false;
  return document.documentElement.classList.contains("dark");
}

export interface UseShellTerminalOptions {
  containerRef: React.RefObject<HTMLDivElement | null>;
  wsRef: React.MutableRefObject<WebSocket | null>;
  readOnlyRef: React.MutableRefObject<boolean>;
  lastSizeRef: React.MutableRefObject<{ cols: number; rows: number }>;
  oscTitleRef: React.MutableRefObject<string | null>;
  sessionKey: string;
  scopeId: string | null;
  effectiveReadOnly: boolean;
  active: boolean;
  connected: boolean;
  updateTooltip: (connected: boolean) => void;
  onHasOutput: () => void;
}

/**
 * Lazy-mounts xterm.js + FitAddon + WebLinksAddon for ShellTab (shared by Cloud & Device shells),
 * syncing light/dark theme, container resizes, copy/paste, and cached scrollback replay.
 */
export function useShellTerminal({
  containerRef,
  wsRef,
  readOnlyRef,
  lastSizeRef,
  oscTitleRef,
  sessionKey,
  scopeId,
  effectiveReadOnly,
  active,
  connected,
  updateTooltip,
  onHasOutput,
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

  React.useEffect(() => {
    let disposed = false;
    let observer: ResizeObserver | null = null;
    let themeObserver: MutationObserver | null = null;
    let fitRaf: number | null = null;

    const sendResize = (cols: number, rows: number) => {
      if (cols < 1 || rows < 1) return;
      if (lastSizeRef.current.cols === cols && lastSizeRef.current.rows === rows) return;
      lastSizeRef.current = { cols, rows };
      const ws = wsRef.current;
      if (ws && ws.readyState === WebSocket.OPEN && !readOnlyRef.current) {
        try {
          ws.send(JSON.stringify({ type: "resize", cols, rows }));
        } catch {
          // Ignore send failures while reconnecting.
        }
      }
    };

    const init = async () => {
      const [{ Terminal: XTerm }, { FitAddon: XFit }, { WebLinksAddon }] = await Promise.all([
        import("@xterm/xterm"),
        import("@xterm/addon-fit"),
        import("@xterm/addon-web-links"),
        import("@xterm/xterm/css/xterm.css"),
      ]);
      if (disposed || !containerRef.current) return;

      const term = new XTerm({
        fontFamily: SHELL_FONT_FAMILY,
        fontSize: 13,
        lineHeight: 1.05,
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

      try {
        fitAddon.fit();
      } catch {
        // Container may still be 0x0 on first frame; ResizeObserver catches it.
      }
      lastSizeRef.current = { cols: term.cols || 80, rows: term.rows || 24 };

      term.attachCustomKeyEventHandler((ev) => {
        const action = classifyShellKeyEvent(ev, term.hasSelection());
        if (action === "copy") {
          const sel = term.getSelection();
          if (sel) void copyText(sel);
          return false;
        }
        if (action === "paste") {
          if (!readOnlyRef.current) {
            void readClipboardText().then((text) => {
              if (text) term.paste(text);
            });
          }
          return false;
        }
        return true;
      });

      term.onData((data) => {
        if (readOnlyRef.current) return;
        const ws = wsRef.current;
        if (!ws || ws.readyState !== WebSocket.OPEN) return;
        for (const chunk of encodeShellInputChunks(data)) {
          if (ws.readyState !== WebSocket.OPEN) break;
          ws.send(chunk);
        }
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

      if (typeof ResizeObserver !== "undefined" && containerRef.current) {
        observer = new ResizeObserver(() => {
          if (fitRaf !== null) cancelAnimationFrame(fitRaf);
          fitRaf = requestAnimationFrame(() => {
            fitRaf = null;
            const el = containerRef.current;
            if (!el || el.clientWidth === 0 || el.clientHeight === 0) return;
            try {
              fitAddon.fit();
              sendResize(term.cols, term.rows);
            } catch {
              // Ignore transient layout measurements.
            }
          });
        });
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
      observer?.disconnect();
      themeObserver?.disconnect();
      termRef.current?.dispose();
      termRef.current = null;
      fitRef.current = null;
    };
  }, [containerRef, wsRef, readOnlyRef, lastSizeRef, oscTitleRef, updateTooltip]);

  React.useEffect(() => {
    if (termRef.current) {
      termRef.current.options.disableStdin = effectiveReadOnly;
    }
  }, [effectiveReadOnly]);

  React.useEffect(() => {
    if (!active || !termReady) return;
    const raf = requestAnimationFrame(() => {
      const el = containerRef.current;
      if (!el || el.clientWidth === 0 || el.clientHeight === 0) return;
      try {
        fitRef.current?.fit();
      } catch {
        // Ignore transient fit errors.
      }
      if (connected) {
        termRef.current?.focus();
      }
    });
    return () => cancelAnimationFrame(raf);
  }, [active, termReady, connected, containerRef]);

  return { termRef, fitRef, termReady };
}
