/// <reference path="../css.d.ts" />
import * as React from "react";
import { Plus, RotateCw } from "lucide-react";
import {
  buildCloudSandboxWsUrl,
  buildThreadShellWsUrl,
  clearCloudThreadManuallySlept,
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
  toast,
} from "@ton618/ui";
import { ShellCloudError } from "./shell-cloud-error";
import { MACHINE_STATE_COPY, MachineConnectingState } from "./machine-state";
import {
  SHELL_WS_CLOSE_DETACH,
  closeShellSocket,
  deriveShellTabTooltip,
  parseShellServerFrame,
  resolveShellSandboxRecovery,
  shellWakeErrorCode,
  shouldOfferShellWake,
} from "./shell-model";
import {
  appendCachedShellBytes,
  shellCacheKey,
  shellSessionCache,
} from "./shell-session-cache";
import { useShellTerminal } from "./use-shell-terminal";
import type { ShellTabId } from "./workspace-panel-store";

type ShellPhase =
  | "waking"
  | "connecting"
  | "connected"
  | "reconnecting"
  | "exited"
  | "disconnected"
  | "error";

const WS_CLOSE_ACCESS_REVOKED = 4403;
const MAX_AUTO_RECONNECTS = 3;
const HEARTBEAT_INTERVAL_MS = 25_000;

export interface ShellTabProps {
  tabId: ShellTabId;
  threadId: string;
  /** "cloud" (sandbox PTY, TON-224) or "device" (daemon/local PTY, TON-246). */
  mode?: "cloud" | "device";
  /** Null while pending initial wake for a cloud thread without a live sandbox. */
  sandboxId: string | null;
  /** Live sandbox record for cloud threads (tracks pause/eviction transitions). */
  sandbox?: CloudSandbox | null;
  /** True once the thread's live sandbox query has resolved. */
  sandboxLoaded?: boolean;
  /** Paired device / local node id for device shells. */
  nodeId?: string;
  /** Whether the target device node is currently online (device shells). */
  deviceOnline?: boolean;
  /** True once the workspace nodes query has resolved (device shells). */
  deviceLoaded?: boolean;
  /** Initial working directory for tab tooltip before the shell reports ready/OSC cwd. */
  defaultCwd?: string;
  instance: number;
  /** Whether this tab is currently visible in the workspace panel. */
  active: boolean;
  /** Thread-level read-only state (viewers cannot wake, type, or resize). */
  readOnly?: boolean;
  /** Called once cloud wake resolves a sandbox id (re-keys pending or ended shell tab in place). */
  onSandboxResolved: (fromTab: ShellTabId, sandboxId: string) => void;
  /** Called when the tab tooltip should update (e.g. "Shell · /workspace"; tab label stays "Shell" / "Shell 2"). */
  onTooltipChange?: (tabId: ShellTabId, tooltip: string) => void;
  /** Open another shell tab on the same cloud sandbox. */
  onNewShell?: () => void;
  /** Register an explicit terminate hook invoked only when the user closes the tab (clicks X). */
  onRegisterTerminate?: (tabId: ShellTabId, fn: (() => void) | null) => void;
}

export function ShellTab({
  tabId,
  threadId,
  mode = "cloud",
  sandboxId,
  sandbox,
  sandboxLoaded = false,
  nodeId,
  deviceOnline = true,
  deviceLoaded = false,
  defaultCwd,
  instance,
  active,
  readOnly = false,
  onSandboxResolved,
  onTooltipChange,
  onNewShell,
  onRegisterTerminate,
}: ShellTabProps): React.JSX.Element {
  const isDevice = mode === "device";
  const scopeId = isDevice ? (nodeId?.trim() || threadId) : sandboxId;
  const fallbackCwd = defaultCwd?.trim() || (isDevice ? "" : "/workspace");

  const platform = usePlatform();
  const api = useApi();
  const { queryClient } = useCore();
  const wakeSandbox = useWakeThreadSandbox();

  const [phase, setPhase] = React.useState<ShellPhase>(scopeId ? "connecting" : "waking");
  const [statusMessage, setStatusMessage] = React.useState<string>(
    scopeId ? MACHINE_STATE_COPY.connectingShell : MACHINE_STATE_COPY.waking,
  );
  const [errorCode, setErrorCode] = React.useState<string | null>(null);
  const [errorMessage, setErrorMessage] = React.useState<string | null>(null);
  const [exitCode, setExitCode] = React.useState<number | null>(null);
  const [serverReadOnly, setServerReadOnly] = React.useState<boolean>(readOnly);
  const [hasOutput, setHasOutput] = React.useState<boolean>(false);
  const [connectSeq, setConnectSeq] = React.useState<number>(0);

  const sessionKey = shellCacheKey(threadId, tabId);
  const initialCached = React.useMemo(() => {
    const entry = shellSessionCache.get(sessionKey);
    if (!entry || !scopeId || entry.scopeId !== scopeId) return null;
    return entry;
  }, [sessionKey, scopeId]);

  const containerRef = React.useRef<HTMLDivElement>(null);
  const wsRef = React.useRef<WebSocket | null>(null);
  const pidRef = React.useRef<number | null>(initialCached?.pid ?? null);
  const cwdRef = React.useRef<string>(initialCached?.cwd ?? fallbackCwd);
  const oscTitleRef = React.useRef<string | null>(initialCached?.oscTitle ?? null);
  const readOnlyRef = React.useRef<boolean>(readOnly || serverReadOnly);
  const deviceOnlineRef = React.useRef<boolean>(deviceOnline);
  deviceOnlineRef.current = deviceOnline;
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

  const markHasOutput = React.useCallback(() => setHasOutput(true), []);

  // 1. Mount xterm.js + FitAddon + WebLinksAddon (lazy-loaded so non-shell pages pay zero cost).
  const { termRef, termReady, fitAndSync } = useShellTerminal({
    containerRef,
    wsRef,
    readOnlyRef,
    lastSizeRef,
    oscTitleRef,
    sessionKey,
    scopeId,
    effectiveReadOnly,
    active,
    connected: phase === "connected",
    updateTooltip,
    onHasOutput: markHasOutput,
  });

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
      setErrorCode(shellWakeErrorCode(err));
      setErrorMessage(err instanceof Error ? err.message : "Could not wake the cloud machine");
    } finally {
      wakeInFlightRef.current = false;
    }
  }, [readOnly, threadId, tabId, sandboxId, updateTooltip]);

  // Auto-wake pending cloud shell tabs on mount (device shells never wake a cloud sandbox).
  React.useEffect(() => {
    if (isDevice || sandboxId) return;
    void triggerWake();
  }, [isDevice, sandboxId, triggerWake]);

  // React immediately when a device goes offline mid-session.
  React.useEffect(() => {
    if (!isDevice || !deviceLoaded || deviceOnline) return;
    const currentPhase = phaseRef.current;
    if (currentPhase !== "connected" && currentPhase !== "reconnecting") return;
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
      closeShellSocket(ws, SHELL_WS_CLOSE_DETACH, "device offline");
    }
    setPhase("disconnected");
    setErrorCode("device_offline");
    setErrorMessage("Device is offline");
    updateTooltip(false);
  }, [isDevice, deviceLoaded, deviceOnline, sessionKey, updateTooltip]);

  // React immediately when the thread's live cloud sandbox ends, sleeps, or disappears.
  const sandboxState = sandbox?.state;
  const sandboxIdMatches = Boolean(sandbox && sandboxId && sandbox.id === sandboxId);
  React.useEffect(() => {
    if (isDevice || !sandboxId || !sandboxLoaded) return;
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

  // 2. WebSocket bridge connection: browser ⇄ server ⇄ envd / daemon PTY.
  React.useEffect(() => {
    if (!scopeId || !termReady) return;
    if (!isDevice && !readOnlyRef.current) clearCloudThreadManuallySlept(threadId);
    if (isDevice && deviceLoaded && !deviceOnline) {
      setPhase("disconnected");
      setErrorCode("device_offline");
      setErrorMessage("Device is offline");
      return;
    }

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

    const url = isDevice
      ? buildThreadShellWsUrl(
          platform.wsBaseUrl,
          threadId,
          { cols, rows, pid: pidRef.current ?? undefined },
          () => getAuthTokenRef.current?.(),
        )
      : buildCloudSandboxWsUrl(
          platform.wsBaseUrl,
          scopeId,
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
          appendCachedShellBytes(sessionKey, scopeId, bytes, cwdRef.current);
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
            scopeId,
            pid: pidRef.current,
            cwd: cwdRef.current,
            oscTitle: oscTitleRef.current,
            chunks: prev && prev.scopeId === scopeId ? prev.chunks : [],
            totalBytes: prev && prev.scopeId === scopeId ? prev.totalBytes : 0,
          });
          setServerReadOnly(Boolean(frame.readOnly));
          setPhase("connected");
          setErrorCode(null);
          setErrorMessage(null);
          updateTooltip(true);
          if (frame.message) termRef.current?.writeln(`\r\n\x1b[2m${frame.message}\x1b[0m`);
          requestAnimationFrame(() => {
            fitAndSync({ forceResize: !frame.readOnly });
            if (activeRef.current) termRef.current?.focus();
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
          if (frame.code === "idle_timeout" || frame.code === "node_disconnected") {
            pidRef.current = null;
            shellSessionCache.delete(sessionKey);
          }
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
        if (isDevice && !deviceOnlineRef.current) {
          pidRef.current = null;
          shellSessionCache.delete(sessionKey);
          setPhase("disconnected");
          setErrorCode("device_offline");
          setErrorMessage("Device is offline");
          return;
        }
        // If we never reached connected on initial dial, avoid spinning endlessly.
        if (reconnectAttemptRef.current === 0 && !pidRef.current && ev.code !== 1000) {
          setPhase("disconnected");
          setErrorCode("connection_closed");
          setErrorMessage(
            isDevice
              ? "Couldn't connect to the device shell."
              : "Couldn't connect to the machine shell.",
          );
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

      if (isDevice) {
        scheduleRetryOrDisconnect();
        return;
      }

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
  }, [isDevice, scopeId, threadId, termReady, connectSeq, deviceLoaded, deviceOnline, platform.wsBaseUrl, sessionKey, tabId, updateTooltip, refreshSandboxRecovery, fitAndSync]);

  const handleReconnect = React.useCallback(async () => {
    if (reconnectTimerRef.current) {
      clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
    reconnectAttemptRef.current = 0;
    if (isDevice) {
      if (phase === "exited" || phase === "error" || errorCode === "device_offline") {
        pidRef.current = null;
        shellSessionCache.delete(sessionKey);
        if (phase === "exited") termRef.current?.writeln("");
      }
      setConnectSeq((n) => n + 1);
      return;
    }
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
  }, [isDevice, sandboxId, errorCode, phase, sessionKey, tabId, triggerWake, refreshSandboxRecovery]);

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
      {/* Terminal viewport: padded outer wrapper around a zero-padding xterm mount so FitAddon measures exact drawable space without clipping the bottom row (TON-250). */}
      <div
        data-slot="shell-terminal-frame"
        onClick={() => {
          if (phase === "connected") termRef.current?.focus();
        }}
        className={cn(
          "flex min-h-0 flex-1 flex-col overflow-hidden px-3 pt-2.5 pb-3 transition-opacity duration-150 ease-out motion-reduce:transition-none",
          showCenterOverlay && !hasOutput ? "opacity-0" : "opacity-100",
        )}
      >
        <div
          ref={containerRef}
          data-slot="shell-terminal"
          className="size-full min-h-0 flex-1 overflow-hidden"
        />
      </div>

      {/* Shared waking / connecting state (UI-REVIEW A8) or calm initial error */}
      {showCenterOverlay &&
        (phase === "error" && !isDevice ? (
          <ShellCloudError
            code={errorCode}
            message={errorMessage}
            onRetry={readOnly ? undefined : () => void (sandboxId && errorCode !== "wake_failed" ? handleReconnect() : triggerWake())}
          />
        ) : phase === "error" ? (
          <div
            data-slot="shell-overlay"
            className="absolute inset-0 flex flex-col items-center justify-center gap-3 px-6 text-center"
          >
            <p className="max-w-xs text-[13px] text-muted-foreground-1">
              {errorMessage || "Couldn't open shell"}
            </p>
            {!readOnly && errorCode !== "access_revoked" && (
              <div className="flex items-center gap-2">
                <Button variant="outline" size="sm" onClick={() => void handleReconnect()}>
                  <RotateCw className="size-3.5" />
                  Retry
                </Button>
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
                  <button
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
                <button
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
              {!isDevice && (errorCode === "sandbox_ended" || errorCode === "sandbox_sleeping") ? (
                <Button variant="outline" size="sm" onClick={() => void triggerWake()}>
                  Wake machine
                </Button>
              ) : (
                <>
                  {!isDevice && shouldOfferShellWake(errorCode) && (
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
