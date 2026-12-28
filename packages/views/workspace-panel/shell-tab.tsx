/// <reference path="../css.d.ts" />
import * as React from "react";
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
import { cn, toast } from "@ton618/ui";
import { MACHINE_STATE_COPY } from "./machine-state";
import {
  SHELL_WS_CLOSE_DETACH,
  closeShellSocket,
  deriveShellTabTooltip,
  encodeShellInputChunks,
  parseShellServerFrame,
  resolveShellSandboxRecovery,
  sendShellFrame,
  shellWakeErrorCode,
} from "./shell-model";
import { askForScreen, wasScreenAskedFor } from "./screen-asks";
import { HeldInput, NOT_SENT, isTypedInput, settleHeldInput, shellReconnectDelayMs } from "./shell-held-input";
import {
  appendCachedShellBytes,
  shellCacheKey,
  shellSessionCache,
} from "./shell-session-cache";
import { ShellCenterOverlay, ShellQuickActions, ShellReconnectingPill, ShellStatusBar } from "./shell-tab-status";
import { TOO_LATE, type SleepNews } from "./sleep-news";
import { SleepPill } from "./sleep-pill";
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
/** For a computer. A sandbox's terminal goes on trying: its shell outlives a server that starts again. */
const MAX_DEVICE_RECONNECTS = 3;
/** For a sandbox that is not ready, while the tab never had a shell. */
const MAX_FIRST_TRIES = 5;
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
  const [sleepNews, setSleepNews] = React.useState<SleepNews | null>(null);
  const [holding, setHolding] = React.useState<boolean>(false);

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
  // Somebody clicked for the next connection. Every other one wakes nothing and is no input (TON-583).
  const [askedAtFirst] = React.useState(() => wasScreenAskedFor(threadId, "shell", sandboxId));
  const askedRef = React.useRef<boolean>(askedAtFirst);
  const chosenRef = React.useRef<boolean>(true);
  const keepsShellRef = React.useRef<boolean>(initialCached?.keepsShell ?? false);
  const shellNumberRef = React.useRef<number>(0); // counts up whenever a shell is gone
  const hadShellRef = React.useRef<boolean>(Boolean(initialCached?.pid));
  const wokenByKeyRef = React.useRef<boolean>(false);
  const takesInputRef = React.useRef<boolean>(false);
  const [held] = React.useState(() => new HeldInput());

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
  const phaseRef = React.useRef<ShellPhase>(phase);
  phaseRef.current = phase;
  const asleep = !isDevice && errorCode === "sandbox_sleeping" && (phase === "disconnected" || phase === "error");
  const asleepRef = React.useRef(asleep);
  asleepRef.current = asleep;
  if (asleep && !wakeInFlightRef.current) chosenRef.current = false; // whoever wakes it from here says so
  const triggerWakeRef = React.useRef<() => Promise<void>>(async () => undefined);
  const sleepNewsRef = React.useRef(sleepNews);
  sleepNewsRef.current = sleepNews;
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

  const forgetShell = React.useCallback(() => {
    shellNumberRef.current += 1;
    pidRef.current = null;
    shellSessionCache.delete(sessionKey);
  }, [sessionKey]);

  // What is typed without a connection waits for it, and a key wakes a sandbox that sleeps.
  const handleUnsent = React.useCallback(
    (data: string) => {
      if (!isTypedInput(data)) return;
      const over = ["disconnected", "error", "exited"].includes(phaseRef.current);
      if (over && !asleepRef.current) return; // the tab says that nothing is there
      if (!held.add(data)) {
        toast.error("Too much was typed or pasted while the terminal had no connection. The last part was left out.");
        return;
      }
      setHolding(true);
      if (!asleepRef.current) return;
      wokenByKeyRef.current = true;
      void triggerWakeRef.current();
    },
    [held],
  );
  const sayNotSent = React.useCallback(() => void toast.info(NOT_SENT), []);
  // The tab goes away, or gets another sandbox, before there was a connection again.
  React.useEffect(
    () => () => {
      if (!manualCloseRef.current && held.matters(wokenByKeyRef.current)) toast.info(NOT_SENT);
    },
    [held],
  );
  const stayAwake = React.useCallback(() => {
    if (sleepNewsRef.current) sendShellFrame(wsRef.current, "here");
  }, []);

  // Register explicit terminate handler (used only when clicking the tab's X close button).
  React.useEffect(() => {
    const terminate = () => {
      manualCloseRef.current = true;
      shellSessionCache.delete(sessionKey);
      if (reconnectTimerRef.current) {
        clearTimeout(reconnectTimerRef.current);
        reconnectTimerRef.current = null;
      }
      if (!readOnlyRef.current) sendShellFrame(wsRef.current, "terminate");
      closeShellSocket(wsRef.current, SHELL_WS_CLOSE_DETACH, "tab closed");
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
    takesInputRef,
    lastSizeRef,
    oscTitleRef,
    sessionKey,
    scopeId,
    effectiveReadOnly,
    active,
    connected: phase === "connected",
    updateTooltip,
    onHasOutput: markHasOutput,
    onUnsent: handleUnsent,
    onKeyDown: stayAwake,
    shellNumberRef,
    onLostPaste: sayNotSent,
    chosenRef,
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
    askedRef.current = chosenRef.current = true;
    if (!keepsShellRef.current) pidRef.current = null;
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
        askForScreen(threadId, "shell", sb.id);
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
  triggerWakeRef.current = triggerWake;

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
    forgetShell();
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
  }, [isDevice, deviceLoaded, deviceOnline, forgetShell, updateTooltip]);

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
    if (ended || !keepsShellRef.current) forgetShell();
    setSleepNews(null);
    takesInputRef.current = false;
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
  }, [sandboxId, sandboxLoaded, sandbox, sandboxIdMatches, sandboxState, forgetShell, updateTooltip]);

  // Somebody or something else woke it: connect again, which is no use of it.
  const lastStateRef = React.useRef(sandboxState);
  React.useEffect(() => {
    const before = lastStateRef.current;
    lastStateRef.current = sandboxState;
    if (sandboxState !== "running" || before === "running" || !sandboxIdMatches) return;
    if (asleepRef.current && !wakeInFlightRef.current) setConnectSeq((n) => n + 1);
  }, [sandboxState, sandboxIdMatches]);

  const refreshSandboxRecovery = React.useCallback(async () => {
    const latest = await apiRef.current.getThreadSandbox(threadId);
    queryClientRef.current.setQueryData(queryKeys.cloud.thread(threadId), latest);
    return resolveShellSandboxRecovery(sandboxId, latest);
  }, [threadId, sandboxId]);

  // 2. WebSocket bridge connection: browser ⇄ server ⇄ envd / daemon PTY.
  React.useEffect(() => {
    if (!scopeId || !termReady) return;
    if (!isDevice && !readOnlyRef.current && askedRef.current) clearCloudThreadManuallySlept(threadId);
    if (isDevice && deviceLoaded && !deviceOnline) {
      setPhase("disconnected");
      setErrorCode("device_offline");
      setErrorMessage("Device is offline");
      return;
    }

    let cancelled = false;
    manualCloseRef.current = false;
    takesInputRef.current = false;
    let heartbeatTimer: ReturnType<typeof setInterval> | null = null;
    let terminalError = false;
    let processExited = false;
    let notReady = "";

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
            asked: askedRef.current ? 1 : undefined,
          },
          () => getAuthTokenRef.current?.(),
        );

    const ws = new WebSocket(url);
    ws.binaryType = "arraybuffer";
    wsRef.current = ws;

    ws.onopen = () => {
      if (cancelled) return;
      heartbeatTimer = setInterval(() => sendShellFrame(ws, "ping"), HEARTBEAT_INTERVAL_MS);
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
          askedRef.current = false;
          keepsShellRef.current = Boolean(frame.keepsShell);
          if (frame.replays) { // the server sends it all again, with what was written during the break
            termRef.current?.reset();
            shellSessionCache.delete(sessionKey);
          }
          const prev = shellSessionCache.get(sessionKey);
          shellSessionCache.set(sessionKey, {
            scopeId,
            pid: pidRef.current,
            cwd: cwdRef.current,
            oscTitle: oscTitleRef.current,
            keepsShell: keepsShellRef.current,
            chunks: prev && prev.scopeId === scopeId ? prev.chunks : [],
            totalBytes: prev && prev.scopeId === scopeId ? prev.totalBytes : 0,
          });
          setServerReadOnly(Boolean(frame.readOnly));
          setPhase("connected");
          setErrorCode(null);
          setErrorMessage(null);
          updateTooltip(true);
          const { send, note } = settleHeldInput(held, {
            reattached: Boolean(frame.reattached), hadShell: hadShellRef.current, woke: wokenByKeyRef.current, message: frame.message,
          });
          if (hadShellRef.current && !frame.reattached) shellNumberRef.current += 1;
          hadShellRef.current = true;
          wokenByKeyRef.current = false;
          takesInputRef.current = true;
          setHolding(false);
          if (note) termRef.current?.writeln(`\r\n\x1b[2m${note}\x1b[0m`);
          for (const chunk of encodeShellInputChunks(send)) ws.send(chunk);
          requestAnimationFrame(() => fitAndSync({ forceResize: !frame.readOnly }));
          break;
        }
        case "sleeps":
          setSleepNews(frame.news);
          break;
        case "exit":
          processExited = true;
          hadShellRef.current = false; // the person ended it
          forgetShell();
          setExitCode(frame.exitCode ?? 0);
          setPhase("exited");
          break;
        case "error":
          if (frame.code === "input_buffer_full") {
            toast.error(frame.message || "Terminal input buffer full — paste too large");
            break;
          }
          if (frame.code === "sandbox_not_ready" && !isDevice) {
            notReady = frame.message ?? "The sandbox is not ready."; // it soon is, so the end of this connection tries again
            break;
          }
          terminalError = true;
          if (frame.unsent) toast.info(TOO_LATE);
          if (frame.code === "sandbox_sleeping") {
            takesInputRef.current = false; // the socket is open a moment longer
            void refreshSandboxRecovery().catch(() => undefined); // so that the rest of the page says the same
          }
          if (
            frame.code === "idle_timeout" || frame.code === "node_disconnected" ||
            (frame.code === "sandbox_sleeping" && !keepsShellRef.current)
          ) {
            forgetShell();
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
      askedRef.current = false; // what follows is no click any more
      takesInputRef.current = false;
      setSleepNews(null);
      if (cancelled || manualCloseRef.current || processExited || terminalError) return;

      if (ev.code === WS_CLOSE_ACCESS_REVOKED) {
        setPhase("error");
        setErrorCode("access_revoked");
        setErrorMessage("Your session or access to this thread ended.");
        return;
      }

      const scheduleRetryOrDisconnect = (givesUp = false) => {
        if (cancelled || !mountedRef.current || manualCloseRef.current) return;
        if (isDevice && !deviceOnlineRef.current) {
          forgetShell();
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
        const firstTriesOver = notReady !== "" && !hadShellRef.current && reconnectAttemptRef.current >= MAX_FIRST_TRIES;
        if (!givesUp && !firstTriesOver && (!isDevice || reconnectAttemptRef.current < MAX_DEVICE_RECONNECTS)) {
          const delayMs = shellReconnectDelayMs(reconnectAttemptRef.current);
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
          setErrorMessage(notReady || "Connection lost");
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
            if (recovery.errorCode === "sandbox_ended" || !keepsShellRef.current) forgetShell();
            reconnectAttemptRef.current = 0;
            setPhase("disconnected");
            setErrorCode(recovery.errorCode);
            setErrorMessage(recovery.message);
            updateTooltip(false);
            return;
          }
          if (recovery.action === "rebind") {
            forgetShell();
            reconnectAttemptRef.current = 0;
            onSandboxResolvedRef.current(tabId, recovery.sandboxId);
            return;
          }
          scheduleRetryOrDisconnect();
        })
        .catch((err: unknown) => {
          const status = (err as { status?: number } | null)?.status ?? 0; // an answer, and not a server that is away
          scheduleRetryOrDisconnect(status === 401 || status === 403 || status === 404);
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
  }, [isDevice, scopeId, threadId, termReady, connectSeq, deviceLoaded, deviceOnline, platform.wsBaseUrl, sessionKey, tabId, updateTooltip, refreshSandboxRecovery, fitAndSync, forgetShell, held]);

  const handleReconnect = React.useCallback(async () => {
    if (reconnectTimerRef.current) {
      clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
    reconnectAttemptRef.current = 0;
    askedRef.current = chosenRef.current = true;
    if (isDevice) {
      if (phase === "exited" || phase === "error" || errorCode === "device_offline") {
        forgetShell();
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
      if (!keepsShellRef.current) forgetShell();
      void triggerWake();
      return;
    }
    try {
      const recovery = await refreshSandboxRecovery();
      if (!mountedRef.current) return;
      if (recovery.action === "wake_needed") {
        if (!keepsShellRef.current) forgetShell();
        void triggerWake();
        return;
      }
      if (recovery.action === "rebind") {
        forgetShell();
        askForScreen(threadId, "shell", recovery.sandboxId);
        onSandboxResolvedRef.current(tabId, recovery.sandboxId);
        return;
      }
    } catch {
      // Fall through to redialing current sandbox if status lookup itself failed transiently.
    }
    if (phase === "exited") {
      forgetShell();
      termRef.current?.writeln("");
    }
    setConnectSeq((n) => n + 1);
  }, [isDevice, sandboxId, errorCode, phase, threadId, tabId, triggerWake, refreshSandboxRecovery, forgetShell]);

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
          stayAwake();
          if (asleep && hasOutput && !effectiveReadOnly && !termRef.current?.hasSelection()) void triggerWake();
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

      {showCenterOverlay && (
        <ShellCenterOverlay
          failed={phase === "error"}
          isDevice={isDevice}
          label={statusMessage}
          code={errorCode}
          message={errorMessage}
          onRetry={
            readOnly
              ? undefined
              : () => void (isDevice || (sandboxId && errorCode !== "wake_failed") ? handleReconnect() : triggerWake())
          }
        />
      )}

      {/* Read-only pill for thread viewers */}
      {effectiveReadOnly && phase === "connected" && (
        <div
          data-slot="shell-readonly-badge"
          className="pointer-events-none absolute top-2.5 right-3 inline-flex items-center rounded-md border-[0.5px] border-border-1 bg-panel/90 px-2 py-0.5 text-[11px] font-medium text-muted-foreground-2 backdrop-blur-xs"
        >
          Read-only
        </div>
      )}

      {phase === "reconnecting" && <ShellReconnectingPill keeps={holding} />}
      {phase === "connected" && sleepNews && <SleepPill news={sleepNews} screen="shell" className="right-3 bottom-3" />}
      {phase === "connected" && !sleepNews && !effectiveReadOnly && (
        <ShellQuickActions onNewShell={onNewShell} onReconnect={() => void handleReconnect()} />
      )}
      {showBottomBar && (
        <ShellStatusBar
          exited={phase === "exited"}
          exitCode={exitCode}
          errorCode={errorCode}
          errorMessage={errorMessage}
          isDevice={isDevice}
          readOnly={readOnly}
          shellGoesOn={keepsShellRef.current}
          onWake={() => void triggerWake()}
          onReconnect={() => void handleReconnect()}
        />
      )}
    </div>
  );
}
