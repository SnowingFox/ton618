/// <reference path="../css.d.ts" />
import * as React from "react";
import { Plus, RotateCw } from "lucide-react";
import {
  buildCloudSandboxWsUrl,
  isCloudSandboxTerminal,
  queryKeys,
  useApi,
  useCore,
  usePlatform,
  useWakeThreadSandbox,
  type CloudSandbox,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  readClipboardText,
  toast,
} from "@ton618/ui";
import type { Terminal } from "@xterm/xterm";
import type { FitAddon } from "@xterm/addon-fit";
import { MACHINE_STATE_COPY, MachineConnectingState } from "./machine-state";
import {
  SHELL_WS_CLOSE_DETACH,
  buildShellTerminalTheme,
  chunkShellInputBytes,
  classifyShellKeyEvent,
  closeShellSocket,
  deriveShellTabTooltip,
  encodeShellInputChunks,
  parseShellServerFrame,
  resolveShellSandboxRecovery,
  shouldOfferShellWake,
} from "./shell-model";
import type { ShellTabId } from "./workspace-panel-store";

type ShellPhase =
  | "waking"
  | "connecting"
  | "connected"
  | "reconnecting"
  | "exited"
  | "disconnected"
  | "error";

const SHELL_FONT_FAMILY =
  '"JetBrainsMono Nerd Font Mono", "Geist Mono", ui-monospace, SFMono-Regular, Menlo, monospace';
const WS_CLOSE_ACCESS_REVOKED = 4403;
const MAX_AUTO_RECONNECTS = 3;
const HEARTBEAT_INTERVAL_MS = 25_000;
const MAX_REPLAY_BYTES = 64 * 1024;

interface CachedShellState {
  sandboxId: string;
  pid: number | null;
  cwd: string;
  oscTitle: string | null;
  chunks: Uint8Array[];
  totalBytes: number;
}

/**
 * In-memory per-tab session cache so collapsing/reopening the right panel or switching between
 * docked and mobile fullscreen layouts preserves terminal scrollback and reattaches to the same
 * remote PTY pid via ConnectPTY instead of spawning duplicate shells.
 */
const shellSessionCache = new Map<string, CachedShellState>();

function cacheKey(threadId: string, tabId: ShellTabId): string {
  return `${threadId}:${tabId}`;
}

function appendCachedBytes(key: string, sandboxId: string, bytes: Uint8Array): void {
  let entry = shellSessionCache.get(key);
  if (!entry || entry.sandboxId !== sandboxId) {
    entry = { sandboxId, pid: null, cwd: "/workspace", oscTitle: null, chunks: [], totalBytes: 0 };
    shellSessionCache.set(key, entry);
  }
  const copy = new Uint8Array(bytes);
  entry.chunks.push(copy);
  entry.totalBytes += copy.byteLength;
  while (entry.totalBytes > MAX_REPLAY_BYTES && entry.chunks.length > 1) {
    const dropped = entry.chunks.shift()!;
    entry.totalBytes -= dropped.byteLength;
  }
}

export interface ShellTabProps {
  tabId: ShellTabId;
  threadId: string;
  /** Null while pending initial wake for a thread without a live sandbox. */
  sandboxId: string | null;
  /** Live sandbox record for this thread (tracks pause/eviction transitions). */
  sandbox?: CloudSandbox | null;
  /** True once the thread's live sandbox query has resolved. */
  sandboxLoaded?: boolean;
  instance: number;
  /** Whether this tab is currently visible in the workspace panel. */
  active: boolean;
  /** Thread-level read-only state (viewers cannot wake, type, or resize). */
  readOnly?: boolean;
  /** Called once wake resolves a sandbox id (re-keys pending or ended shell tab in place). */
  onSandboxResolved: (fromTab: ShellTabId, sandboxId: string) => void;
  /** Called when the tab tooltip should update (e.g. "Shell · /workspace"; tab label stays "Shell" / "Shell 2"). */
  onTooltipChange?: (tabId: ShellTabId, tooltip: string) => void;
  /** Open another shell tab on the same thread/sandbox. */
  onNewShell?: () => void;
  /** Register an explicit terminate hook invoked only when the user closes the tab (clicks X). */
  onRegisterTerminate?: (tabId: ShellTabId, fn: (() => void) | null) => void;
}

function isDarkDocument(): boolean {
  if (typeof document === "undefined") return false;
  return document.documentElement.classList.contains("dark");
}

export function ShellTab({
  tabId,
  threadId,
  sandboxId,
  sandbox,
  sandboxLoaded = false,
  instance,
  active,
  readOnly = false,
  onSandboxResolved,
  onTooltipChange,
  onNewShell,
  onRegisterTerminate,
}: ShellTabProps): React.JSX.Element {
  const platform = usePlatform();
  const api = useApi();
  const { queryClient } = useCore();
  const wakeSandbox = useWakeThreadSandbox();

  const [phase, setPhase] = React.useState<ShellPhase>(sandboxId ? "connecting" : "waking");
  const [statusMessage, setStatusMessage] = React.useState<string>(
    sandboxId ? MACHINE_STATE_COPY.connectingShell : MACHINE_STATE_COPY.waking,
  );
  const [errorCode, setErrorCode] = React.useState<string | null>(null);
  const [errorMessage, setErrorMessage] = React.useState<string | null>(null);
  const [exitCode, setExitCode] = React.useState<number | null>(null);
  const [serverReadOnly, setServerReadOnly] = React.useState<boolean>(readOnly);
  const [hasOutput, setHasOutput] = React.useState<boolean>(false);
  const [termReady, setTermReady] = React.useState<boolean>(false);
  const [connectSeq, setConnectSeq] = React.useState<number>(0);

  const sessionKey = cacheKey(threadId, tabId);
  const initialCached = React.useMemo(() => {
    const entry = shellSessionCache.get(sessionKey);
    if (!entry || !sandboxId || entry.sandboxId !== sandboxId) return null;
    return entry;
  }, [sessionKey, sandboxId]);

  const containerRef = React.useRef<HTMLDivElement>(null);
  const termRef = React.useRef<Terminal | null>(null);
  const fitRef = React.useRef<FitAddon | null>(null);
  const wsRef = React.useRef<WebSocket | null>(null);
  const pidRef = React.useRef<number | null>(initialCached?.pid ?? null);
  const cwdRef = React.useRef<string>(initialCached?.cwd ?? "/workspace");
  const oscTitleRef = React.useRef<string | null>(initialCached?.oscTitle ?? null);
  const readOnlyRef = React.useRef<boolean>(readOnly || serverReadOnly);
  const lastSizeRef = React.useRef<{ cols: number; rows: number }>({ cols: 80, rows: 24 });
  const manualCloseRef = React.useRef<boolean>(false);
  const wakeInFlightRef = React.useRef<boolean>(false);
  const reconnectAttemptRef = React.useRef<number>(0);
  const reconnectTimerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);

  const effectiveReadOnly = readOnly || serverReadOnly;
  readOnlyRef.current = effectiveReadOnly;

  // Keep latest callbacks in refs so effects don't reconnect unnecessarily.
  const onTooltipChangeRef = React.useRef(onTooltipChange);
  onTooltipChangeRef.current = onTooltipChange;
  const onSandboxResolvedRef = React.useRef(onSandboxResolved);
  onSandboxResolvedRef.current = onSandboxResolved;
  const wakeMutateRef = React.useRef(wakeSandbox.mutateAsync);
  wakeMutateRef.current = wakeSandbox.mutateAsync;
  const getAuthTokenRef = React.useRef(platform.getAuthToken);
  getAuthTokenRef.current = platform.getAuthToken;
  const apiRef = React.useRef(api);
  apiRef.current = api;
  const queryClientRef = React.useRef(queryClient);
  queryClientRef.current = queryClient;
  const activeRef = React.useRef(active);
  activeRef.current = active;
  const phaseRef = React.useRef<ShellPhase>(phase);
  phaseRef.current = phase;
  const mountedRef = React.useRef(true);
  React.useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const updateTooltip = React.useCallback(
    (connected: boolean) => {
      onTooltipChangeRef.current?.(
        tabId,
        deriveShellTabTooltip(oscTitleRef.current, cwdRef.current, connected, instance),
      );
    },
    [tabId, instance],
  );

  // Register explicit terminate handler (used only when clicking the tab's X close button).
  React.useEffect(() => {
    const terminate = () => {
      manualCloseRef.current = true;
      shellSessionCache.delete(sessionKey);
      if (reconnectTimerRef.current) {
        clearTimeout(reconnectTimerRef.current);
        reconnectTimerRef.current = null;
      }
      const ws = wsRef.current;
      if (ws && ws.readyState === WebSocket.OPEN && !readOnlyRef.current) {
        try {
          ws.send(JSON.stringify({ type: "terminate" }));
        } catch {
          // Best-effort cleanup on close.
        }
      }
      closeShellSocket(ws, SHELL_WS_CLOSE_DETACH, "tab closed");
    };
    onRegisterTerminate?.(tabId, terminate);
    return () => {
      onRegisterTerminate?.(tabId, null);
    };
  }, [tabId, sessionKey, onRegisterTerminate]);

  // 1. Mount xterm.js + FitAddon + WebLinksAddon (lazy-loaded so non-shell pages pay zero cost).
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
        // JetBrainsMono Nerd Font Mono carries ~1.25x native cell height; 1.05 yields ~17px rows (~1.3x, UI-REVIEW A4).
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

      // Keyboard copy/paste: copy selection on Cmd+C / Ctrl+Shift+C without sending SIGINT;
      // paste on Ctrl+Shift+V (Cmd+V uses native browser paste event into xterm's textarea).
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
        const cached = shellSessionCache.get(sessionKey);
        if (cached) cached.oscTitle = title;
        updateTooltip(true);
      });

      term.onResize(({ cols, rows }) => {
        sendResize(cols, rows);
      });

      // Replay cached scrollback immediately when re-mounting across docked/fullscreen or panel toggle.
      const cached = shellSessionCache.get(sessionKey);
      if (cached && sandboxId && cached.sandboxId === sandboxId && cached.chunks.length > 0) {
        for (const chunk of cached.chunks) {
          term.write(chunk);
        }
        setHasOutput(true);
      }

      termRef.current = term;
      fitRef.current = fitAddon;
      setTermReady(true);

      // Fit on container resize (panel width drag, viewport resize).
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

      // Live light/dark theme sync.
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
  }, [updateTooltip]);

  // Keep xterm disableStdin synced with readOnly changes.
  React.useEffect(() => {
    if (termRef.current) {
      termRef.current.options.disableStdin = effectiveReadOnly;
    }
  }, [effectiveReadOnly]);

  // Refit & focus whenever this shell tab becomes active.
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
      if (phase === "connected") {
        termRef.current?.focus();
      }
    });
    return () => cancelAnimationFrame(raf);
  }, [active, termReady, phase]);

  // Trigger wake when waking a thread that has no live sandbox yet (or after an ended sandbox).
  const triggerWake = React.useCallback(async () => {
    if (readOnly) {
      setPhase("error");
      setErrorCode("read_only");
      setErrorMessage("Read-only access. Ask a thread editor to wake the machine and open a shell.");
      return;
    }
    if (wakeInFlightRef.current) return;
    wakeInFlightRef.current = true;
    pidRef.current = null;
    setPhase("waking");
    setStatusMessage(MACHINE_STATE_COPY.waking);
    setErrorCode(null);
    setErrorMessage(null);
    setExitCode(null);
    updateTooltip(false);
    try {
      const sb = await wakeMutateRef.current({ threadId });
      if (!mountedRef.current) return;
      if (sb.id === sandboxId) {
        // Wake resumed the same sandbox already bound to this tab; re-dial the WebSocket.
        reconnectAttemptRef.current = 0;
        setConnectSeq((n) => n + 1);
      } else {
        onSandboxResolvedRef.current(tabId, sb.id);
      }
    } catch (err) {
      if (!mountedRef.current) return;
      setPhase("error");
      setErrorCode("wake_failed");
      setErrorMessage(err instanceof Error ? err.message : "Could not wake the cloud machine");
    } finally {
      wakeInFlightRef.current = false;
    }
  }, [readOnly, threadId, tabId, sandboxId, updateTooltip]);

  // Auto-wake pending shell tabs on mount.
  React.useEffect(() => {
    if (sandboxId) return;
    void triggerWake();
  }, [sandboxId, triggerWake]);

  // React immediately when the thread's live sandbox ends, sleeps, or disappears (e.g. idle stop
  // or eviction pushed over cloud_sandbox.updated) instead of letting retries spin on a dead id.
  const sandboxState = sandbox?.state;
  const sandboxIdMatches = Boolean(sandbox && sandboxId && sandbox.id === sandboxId);
  React.useEffect(() => {
    if (!sandboxId || !sandboxLoaded) return;
    const currentPhase = phaseRef.current;
    if (currentPhase !== "connected" && currentPhase !== "reconnecting") return;
    const ended =
      !sandbox ||
      (sandboxIdMatches &&
        Boolean(sandboxState) &&
        (isCloudSandboxTerminal(sandboxState!) || sandboxState === "killing"));
    const sleeping =
      sandboxIdMatches && (sandboxState === "paused" || sandboxState === "pausing");
    if (!ended && !sleeping) return;
    if (reconnectTimerRef.current) {
      clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
    pidRef.current = null;
    shellSessionCache.delete(sessionKey);
    const ws = wsRef.current;
    wsRef.current = null;
    if (ws) {
      ws.onclose = null;
      closeShellSocket(ws, SHELL_WS_CLOSE_DETACH, "sandbox ended");
    }
    setPhase("disconnected");
    setErrorCode(sleeping ? "sandbox_sleeping" : "sandbox_ended");
    setErrorMessage(sleeping ? "Machine is sleeping" : "Machine ended");
    updateTooltip(false);
  }, [sandboxId, sandboxLoaded, sandbox, sandboxIdMatches, sandboxState, sessionKey, updateTooltip]);

  const refreshSandboxRecovery = React.useCallback(async () => {
    const latest = await apiRef.current.getThreadSandbox(threadId);
    queryClientRef.current.setQueryData(queryKeys.cloud.thread(threadId), latest);
    return resolveShellSandboxRecovery(sandboxId, latest);
  }, [threadId, sandboxId]);

  // 2. WebSocket bridge connection: browser ⇄ server ⇄ envd.
  React.useEffect(() => {
    if (!sandboxId || !termReady) return;

    let cancelled = false;
    manualCloseRef.current = false;
    let heartbeatTimer: ReturnType<typeof setInterval> | null = null;
    let terminalError = false;
    let processExited = false;

    const term = termRef.current;
    const cols = term?.cols || lastSizeRef.current.cols || 80;
    const rows = term?.rows || lastSizeRef.current.rows || 24;

    if (reconnectAttemptRef.current === 0) {
      setPhase("connecting");
      setStatusMessage(MACHINE_STATE_COPY.connectingShell);
      setErrorCode(null);
      setErrorMessage(null);
      setExitCode(null);
    }

    const url = buildCloudSandboxWsUrl(
      platform.wsBaseUrl,
      sandboxId,
      "shell",
      {
        cols,
        rows,
        cwd: cwdRef.current || "/workspace",
        pid: pidRef.current ?? undefined,
      },
      () => getAuthTokenRef.current?.(),
    );

    const ws = new WebSocket(url);
    ws.binaryType = "arraybuffer";
    wsRef.current = ws;

    ws.onopen = () => {
      if (cancelled) return;
      heartbeatTimer = setInterval(() => {
        if (ws.readyState === WebSocket.OPEN) {
          try {
            ws.send(JSON.stringify({ type: "ping" }));
          } catch {
            // Ignore send error; onclose handles reconnect.
          }
        }
      }, HEARTBEAT_INTERVAL_MS);
    };

    ws.onmessage = (event) => {
      if (cancelled) return;
      if (event.data instanceof ArrayBuffer) {
        const bytes = new Uint8Array(event.data);
        if (bytes.length > 0) {
          appendCachedBytes(sessionKey, sandboxId, bytes);
          termRef.current?.write(bytes);
          setHasOutput(true);
        }
        return;
      }
      if (typeof event.data !== "string") return;
      const frame = parseShellServerFrame(event.data);
      if (!frame) return;

      switch (frame.type) {
        case "status":
          setPhase(frame.stage === "waking" ? "waking" : "connecting");
          setStatusMessage(
            frame.message ||
              (frame.stage === "waking" ? MACHINE_STATE_COPY.waking : MACHINE_STATE_COPY.connectingShell),
          );
          updateTooltip(false);
          break;
        case "ready": {
          reconnectAttemptRef.current = 0;
          if (frame.pid) pidRef.current = frame.pid;
          if (frame.cwd) cwdRef.current = frame.cwd;
          const prev = shellSessionCache.get(sessionKey);
          shellSessionCache.set(sessionKey, {
            sandboxId,
            pid: pidRef.current,
            cwd: cwdRef.current,
            oscTitle: oscTitleRef.current,
            chunks: prev && prev.sandboxId === sandboxId ? prev.chunks : [],
            totalBytes: prev && prev.sandboxId === sandboxId ? prev.totalBytes : 0,
          });
          setServerReadOnly(Boolean(frame.readOnly));
          setPhase("connected");
          setErrorCode(null);
          setErrorMessage(null);
          updateTooltip(true);
          requestAnimationFrame(() => {
            try {
              fitRef.current?.fit();
            } catch {
              // Ignore fit errors if hidden.
            }
            const t = termRef.current;
            if (t && ws.readyState === WebSocket.OPEN && !frame.readOnly) {
              lastSizeRef.current = { cols: t.cols, rows: t.rows };
              ws.send(JSON.stringify({ type: "resize", cols: t.cols, rows: t.rows }));
            }
            if (activeRef.current) {
              t?.focus();
            }
          });
          break;
        }
        case "exit":
          processExited = true;
          pidRef.current = null;
          shellSessionCache.delete(sessionKey);
          setExitCode(frame.exitCode ?? 0);
          setPhase("exited");
          break;
        case "error":
          if (frame.code === "input_buffer_full") {
            toast.error(frame.message || "Terminal input buffer full — paste too large");
            break;
          }
          terminalError = true;
          setErrorCode(frame.code ?? "shell_error");
          setErrorMessage(frame.message ?? "Shell error");
          setPhase("error");
          break;
        case "pong":
          break;
      }
    };

    ws.onerror = () => {
      // onclose immediately follows onerror with close details.
    };

    ws.onclose = (ev) => {
      if (heartbeatTimer) {
        clearInterval(heartbeatTimer);
        heartbeatTimer = null;
      }
      if (wsRef.current === ws) {
        wsRef.current = null;
      }
      if (cancelled || manualCloseRef.current || processExited || terminalError) return;

      if (ev.code === WS_CLOSE_ACCESS_REVOKED) {
        setPhase("error");
        setErrorCode("access_revoked");
        setErrorMessage("Your session or access to this thread ended.");
        return;
      }

      const scheduleRetryOrDisconnect = () => {
        if (cancelled || !mountedRef.current || manualCloseRef.current) return;
        // If we never reached connected on initial dial, the machine may have ended or be unavailable.
        if (reconnectAttemptRef.current === 0 && !pidRef.current && ev.code !== 1000) {
          setPhase("disconnected");
          setErrorCode("connection_closed");
          setErrorMessage("Couldn't connect to the machine shell.");
          return;
        }
        if (reconnectAttemptRef.current < MAX_AUTO_RECONNECTS) {
          const delayMs = 1000 * Math.pow(2, reconnectAttemptRef.current);
          reconnectAttemptRef.current += 1;
          setPhase("reconnecting");
          setStatusMessage("Reconnecting…");
          reconnectTimerRef.current = setTimeout(() => {
            reconnectTimerRef.current = null;
            setConnectSeq((n) => n + 1);
          }, delayMs);
        } else {
          setPhase("disconnected");
          setErrorCode("disconnected");
          setErrorMessage("Connection lost");
        }
      };

      // Refresh the thread's live sandbox before retrying so an evicted/replaced sandbox clears
      // stale PIDs and transitions straight to wakeable/rebind instead of looping on a dead id (Finding #28).
      void refreshSandboxRecovery()
        .then((recovery) => {
          if (cancelled || !mountedRef.current || manualCloseRef.current) return;
          if (recovery.action === "wake_needed") {
            pidRef.current = null;
            shellSessionCache.delete(sessionKey);
            reconnectAttemptRef.current = 0;
            setPhase("disconnected");
            setErrorCode(recovery.errorCode);
            setErrorMessage(recovery.message);
            updateTooltip(false);
            return;
          }
          if (recovery.action === "rebind") {
            pidRef.current = null;
            shellSessionCache.delete(sessionKey);
            reconnectAttemptRef.current = 0;
            onSandboxResolvedRef.current(tabId, recovery.sandboxId);
            return;
          }
          scheduleRetryOrDisconnect();
        })
        .catch(() => {
          scheduleRetryOrDisconnect();
        });
    };

    return () => {
      cancelled = true;
      if (heartbeatTimer) clearInterval(heartbeatTimer);
      if (reconnectTimerRef.current) {
        clearTimeout(reconnectTimerRef.current);
        reconnectTimerRef.current = null;
      }
      ws.onopen = null;
      ws.onmessage = null;
      ws.onerror = null;
      ws.onclose = null;
      if (wsRef.current === ws) {
        wsRef.current = null;
      }
      closeShellSocket(ws, SHELL_WS_CLOSE_DETACH, "detached");
    };
  }, [sandboxId, termReady, connectSeq, platform.wsBaseUrl, sessionKey, tabId, updateTooltip, refreshSandboxRecovery]);

  const handleReconnect = React.useCallback(async () => {
    if (reconnectTimerRef.current) {
      clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
    reconnectAttemptRef.current = 0;
    if (
      !sandboxId ||
      errorCode === "sandbox_ended" ||
      errorCode === "sandbox_sleeping" ||
      errorCode === "wake_failed"
    ) {
      pidRef.current = null;
      shellSessionCache.delete(sessionKey);
      void triggerWake();
      return;
    }
    try {
      const recovery = await refreshSandboxRecovery();
      if (!mountedRef.current) return;
      if (recovery.action === "wake_needed") {
        pidRef.current = null;
        shellSessionCache.delete(sessionKey);
        void triggerWake();
        return;
      }
      if (recovery.action === "rebind") {
        pidRef.current = null;
        shellSessionCache.delete(sessionKey);
        onSandboxResolvedRef.current(tabId, recovery.sandboxId);
        return;
      }
    } catch {
      // Fall through to redialing current sandbox if status lookup itself failed transiently.
    }
    if (phase === "exited") {
      pidRef.current = null;
      shellSessionCache.delete(sessionKey);
      termRef.current?.writeln("");
    }
    setConnectSeq((n) => n + 1);
  }, [sandboxId, errorCode, phase, sessionKey, tabId, triggerWake, refreshSandboxRecovery]);

  const showCenterOverlay =
    phase === "waking" ||
    (phase === "connecting" && !hasOutput) ||
    (phase === "error" && !hasOutput);

  const showBottomBar =
    phase === "exited" ||
    phase === "disconnected" ||
    (phase === "error" && hasOutput);

  return (
    <div
      data-slot="shell-tab"
      data-phase={phase}
      data-readonly={effectiveReadOnly ? "true" : undefined}
      className="group/shell relative flex min-h-0 flex-1 flex-col overflow-hidden bg-panel"
    >
      {/* Terminal viewport (mounted continuously so scrollback & PTY state survive tab switches) */}
      <div
        ref={containerRef}
        data-slot="shell-terminal"
        onClick={() => {
          if (phase === "connected") termRef.current?.focus();
        }}
        className={cn(
          "min-h-0 flex-1 overflow-hidden px-3 py-2.5 transition-opacity duration-150 ease-out motion-reduce:transition-none",
          showCenterOverlay && !hasOutput ? "opacity-0" : "opacity-100",
        )}
      />

      {/* Shared waking / connecting state (UI-REVIEW A8) or calm initial error */}
      {showCenterOverlay &&
        (phase === "error" ? (
          <div
            data-slot="shell-overlay"
            className="absolute inset-0 flex flex-col items-center justify-center gap-3 px-6 text-center"
          >
            <p className="max-w-xs text-[13px] text-muted-foreground-1">
              {errorMessage || "Couldn't open shell"}
            </p>
            {!readOnly && errorCode !== "access_revoked" && (
              <div className="flex items-center gap-2">
                <Button variant="outline" size="sm" onClick={() => void triggerWake()}>
                  Wake machine
                </Button>
                {sandboxId && errorCode !== "wake_failed" && (
                  <Button variant="ghost" size="sm" onClick={() => void handleReconnect()}>
                    <RotateCw className="size-3.5" />
                    Retry
                  </Button>
                )}
              </div>
            )}
          </div>
        ) : (
          <MachineConnectingState
            label={statusMessage}
            dataSlot="shell-overlay"
            className="absolute inset-0"
          />
        ))}

      {/* Read-only pill for thread viewers */}
      {effectiveReadOnly && phase === "connected" && (
        <div
          data-slot="shell-readonly-badge"
          className="pointer-events-none absolute top-2.5 right-3 inline-flex items-center rounded-md border-[0.5px] border-border-1 bg-panel/90 px-2 py-0.5 text-[11px] font-medium text-muted-foreground-2 backdrop-blur-xs"
        >
          Read-only
        </div>
      )}

      {/* Subtle reconnecting pill */}
      {phase === "reconnecting" && (
        <div
          data-slot="shell-reconnecting-badge"
          className="pointer-events-none absolute right-3 bottom-3 inline-flex items-center gap-1.5 rounded-md border-[0.5px] border-border-1 bg-panel/95 px-2.5 py-1 text-[11.5px] text-muted-foreground-1 shadow-xs backdrop-blur-xs"
        >
          <DotGridLoader size={9} label="Reconnecting" className="text-muted-foreground-2" />
          <span>Reconnecting…</span>
        </div>
      )}

      {/* Quiet hover controls (bottom-right, never covering the top-left shell prompt) */}
      {phase === "connected" && !effectiveReadOnly && (
        <div
          data-slot="shell-quick-actions"
          className="absolute right-2.5 bottom-2.5 flex items-center gap-0.5 rounded-md border-[0.5px] border-border-1 bg-panel/90 p-0.5 opacity-0 shadow-xs backdrop-blur-xs transition-opacity duration-150 group-hover/shell:opacity-100 focus-within:opacity-100"
        >
          {onNewShell && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button variant="ghost"
                    type="button"
                    aria-label="New shell"
                    onClick={onNewShell}
                    className="inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground"
                  />
                }
              >
                <Plus className="size-3.5" />
              </TooltipTrigger>
              <TooltipContent side="top">New shell</TooltipContent>
            </Tooltip>
          )}
          <Tooltip>
            <TooltipTrigger
              render={
                <Button variant="ghost"
                  type="button"
                  aria-label="Reconnect shell"
                  onClick={() => void handleReconnect()}
                  className="inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              <RotateCw className="size-3" />
            </TooltipTrigger>
            <TooltipContent side="top">Reconnect</TooltipContent>
          </Tooltip>
        </div>
      )}

      {/* Calm bottom hairline bar on exit / disconnect / mid-session error */}
      {showBottomBar && (
        <div
          data-slot="shell-status-bar"
          className="flex h-9 shrink-0 items-center justify-between gap-2 border-t-[0.5px] border-border-1 bg-panel px-3 text-[12px] text-muted-foreground-1"
        >
          <span className="truncate">
            {phase === "exited"
              ? `Shell exited${exitCode !== null && exitCode !== 0 ? ` (code ${exitCode})` : ""}`
              : errorMessage || "Disconnected"}
          </span>
          {!readOnly && (
            <div className="flex shrink-0 items-center gap-1.5">
              {errorCode === "sandbox_ended" || errorCode === "sandbox_sleeping" ? (
                <Button variant="outline" size="sm" onClick={() => void triggerWake()}>
                  Wake machine
                </Button>
              ) : (
                <>
                  {shouldOfferShellWake(errorCode) && (
                    <Button variant="ghost" size="sm" onClick={() => void triggerWake()}>
                      Wake machine
                    </Button>
                  )}
                  <Button variant="outline" size="sm" onClick={() => void handleReconnect()}>
                    <RotateCw className="size-3" />
                    Reconnect
                  </Button>
                </>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
