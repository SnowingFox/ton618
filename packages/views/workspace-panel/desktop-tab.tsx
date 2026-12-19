/// <reference path="./novnc.d.ts" />
import * as React from "react";
import {
  Clipboard,
  Copy,
  Eye,
  Maximize2,
  Minimize2,
  MoreHorizontal,
  RefreshCw,
  Scaling,
  Send,
  X,
} from "lucide-react";
import {
  buildCloudSandboxWsUrl,
  queryKeys,
  useApi,
  useCore,
  usePlatform,
  useResizeCloudDesktop,
  useStartCloudDesktop,
  useWakeThreadSandbox,
  type CloudSandbox,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import type RFB from "@novnc/novnc";
import {
  DESKTOP_MAX_AUTO_RECONNECTS,
  DESKTOP_RESIZE_DEBOUNCE_MS,
  clampDesktopGeometry,
  classifyDesktopError,
  desktopReconnectDelayMs,
  desktopStatusMeta,
  shouldResizeDesktop,
  type DesktopErrorView,
  type DesktopGeometry,
  type DesktopPhase,
} from "./desktop-tab-model";
import { MACHINE_STATE_COPY, MachineConnectingState } from "./machine-state";
import { DESKTOP_PENDING_SANDBOX_ID } from "./workspace-panel-store";

export interface DesktopTabProps {
  threadId: string;
  /** Live machine id, or `"new"` before the thread's machine has woken. */
  sandboxId: string;
  /** Live machine record for this thread (tracks pause/kill transitions; null once ended). */
  sandbox?: CloudSandbox | null;
  /** True once the thread's live machine query has resolved (so `sandbox === null` means no live machine). */
  sandboxLoaded?: boolean;
  /** Whether the current user has edit access to the thread (false forces view-only). */
  canEdit?: boolean;
  /** Called once wake creates/resumes a machine so the tab re-keys to `desktop:<id>`. */
  onSandboxResolved?: (sandboxId: string) => void;
  /** Optional fullscreen expand toggle (when rendered inside a docked panel). */
  expanded?: boolean;
  onToggleExpand?: () => void;
}

/**
 * Remote desktop tab (`desktop:<sandboxId>`, TON-225): wakes the thread's cloud machine if needed,
 * starts the on-demand XFCE + TigerVNC + websockify stack, and streams it through our authenticated
 * WebSocket proxy (`/ws/cloud/sandboxes/{id}/desktop`) into a lazy-loaded noVNC client.
 *
 * Follows the pane size edge-to-edge (no letterbox band on docked, fullscreen, or 390px mobile)
 * via initial geometry + RFB `resizeSession` + debounced `POST /desktop/resize` (`ton618-desktop
 * resize WxH`), keeping Scale-to-fit as the fallback when the remote cannot resize (e.g. view-only).
 */
export function DesktopTab({
  threadId,
  sandboxId,
  sandbox,
  sandboxLoaded = true,
  canEdit = true,
  onSandboxResolved,
  expanded = false,
  onToggleExpand,
}: DesktopTabProps): React.JSX.Element {
  const platform = usePlatform();
  const api = useApi();
  const { queryClient } = useCore();
  const wakeSandbox = useWakeThreadSandbox();
  const startDesktop = useStartCloudDesktop();
  const resizeDesktop = useResizeCloudDesktop();

  // Keep latest mutation & callback refs so the connection effect doesn't restart on identity churn.
  const wakeRef = React.useRef(wakeSandbox.mutateAsync);
  wakeRef.current = wakeSandbox.mutateAsync;
  const startRef = React.useRef(startDesktop.mutateAsync);
  startRef.current = startDesktop.mutateAsync;
  const resizeRef = React.useRef(resizeDesktop.mutateAsync);
  resizeRef.current = resizeDesktop.mutateAsync;
  const resolvedRef = React.useRef(onSandboxResolved);
  resolvedRef.current = onSandboxResolved;
  const platformRef = React.useRef(platform);
  platformRef.current = platform;
  const apiRef = React.useRef(api);
  apiRef.current = api;
  const queryClientRef = React.useRef(queryClient);
  queryClientRef.current = queryClient;

  const isPendingSandbox = sandboxId === DESKTOP_PENDING_SANDBOX_ID;
  const activeSandboxId = !isPendingSandbox ? sandboxId : sandbox?.state === "running" ? sandbox.id : null;

  const [phase, setPhase] = React.useState<DesktopPhase>(() =>
    activeSandboxId && sandbox?.state === "running" ? "starting" : "waking",
  );
  const [errorView, setErrorView] = React.useState<DesktopErrorView | null>(null);
  const [disconnectNote, setDisconnectNote] = React.useState<string>("Desktop disconnected");
  const [forcedViewOnly, setForcedViewOnly] = React.useState(!canEdit);
  const [userViewOnly, setUserViewOnly] = React.useState(false);
  const [scaleToFit, setScaleToFit] = React.useState(true);
  const [desktopName, setDesktopName] = React.useState<string>("");
  const [connectEpoch, setConnectEpoch] = React.useState(0);

  // Two-way clipboard drawer state.
  const [clipboardOpen, setClipboardOpen] = React.useState(false);
  const [clipboardDraft, setClipboardDraft] = React.useState("");
  const [remoteClipboard, setRemoteClipboard] = React.useState("");

  const canvasHostRef = React.useRef<HTMLDivElement>(null);
  const rfbRef = React.useRef<RFB | null>(null);
  const activeSessionSandboxRef = React.useRef<string>("");
  const lastRemoteGeomRef = React.useRef<DesktopGeometry | null>(null);
  const resizeDebounceRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const reconnectAttemptsRef = React.useRef(0);
  const reconnectTimerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const hadLiveFrameRef = React.useRef(false);

  // When `desktop:new` resolves in place to `desktop:<id>` mid-startup, keep the running effect
  // alive rather than tearing it down and starting over.
  const [connectTarget, setConnectTarget] = React.useState(sandboxId);
  React.useEffect(() => {
    if (sandboxId === connectTarget) return;
    if (sandboxId === activeSessionSandboxRef.current) return;
    setConnectTarget(sandboxId);
  }, [sandboxId, connectTarget]);

  const effectiveViewOnly = !canEdit || forcedViewOnly || userViewOnly;

  // Keep forcedViewOnly synced with thread edit permission.
  React.useEffect(() => {
    if (!canEdit) setForcedViewOnly(true);
  }, [canEdit]);

  // Reflect live RFB options immediately without reconnecting.
  React.useEffect(() => {
    const rfb = rfbRef.current;
    if (!rfb) return;
    rfb.viewOnly = effectiveViewOnly;
    rfb.resizeSession = !effectiveViewOnly;
  }, [effectiveViewOnly]);

  React.useEffect(() => {
    const rfb = rfbRef.current;
    if (!rfb) return;
    rfb.scaleViewport = scaleToFit;
    rfb.clipViewport = !scaleToFit;
  }, [scaleToFit]);

  // Follow the pane size cleanly via debounced `ton618-desktop resize WxH` (paired with noVNC's
  // native RFB `resizeSession`), so docked panels, fullscreen, and 390px mobile fill edge-to-edge
  // with zero letterbox bands.
  React.useEffect(() => {
    const host = canvasHostRef.current;
    if (!host || typeof ResizeObserver === "undefined") return;
    if (phase !== "live" || effectiveViewOnly) return;

    const scheduleResize = () => {
      const targetId = activeSessionSandboxRef.current;
      if (!targetId) return;
      const geom = clampDesktopGeometry(host.clientWidth, host.clientHeight);
      if (!geom || !shouldResizeDesktop(lastRemoteGeomRef.current, geom)) return;
      if (resizeDebounceRef.current) clearTimeout(resizeDebounceRef.current);
      resizeDebounceRef.current = setTimeout(() => {
        resizeDebounceRef.current = null;
        const fresh = clampDesktopGeometry(host.clientWidth, host.clientHeight);
        if (!fresh || !shouldResizeDesktop(lastRemoteGeomRef.current, fresh)) return;
        lastRemoteGeomRef.current = fresh;
        void resizeRef.current({ id: targetId, width: fresh.width, height: fresh.height }).catch(() => {
          // If the remote cannot resize, scaleViewport keeps the framebuffer cleanly fitted.
        });
      }, DESKTOP_RESIZE_DEBOUNCE_MS);
    };

    const ro = new ResizeObserver(scheduleResize);
    ro.observe(host);
    scheduleResize();
    return () => {
      ro.disconnect();
      if (resizeDebounceRef.current) {
        clearTimeout(resizeDebounceRef.current);
        resizeDebounceRef.current = null;
      }
    };
  }, [phase, effectiveViewOnly]);

  // React calmly when the underlying machine pauses, ends, or disappears (nextThreadSandbox sets
  // `sandbox` to null when a machine hits idle stop or fails).
  const sandboxState = sandbox?.state;
  const sandboxMatchesSession = Boolean(
    sandbox &&
      ((!isPendingSandbox && sandbox.id === sandboxId) ||
        (activeSessionSandboxRef.current && sandbox.id === activeSessionSandboxRef.current)),
  );
  React.useEffect(() => {
    const disconnectFor = (note: string) => {
      if (reconnectTimerRef.current) {
        clearTimeout(reconnectTimerRef.current);
        reconnectTimerRef.current = null;
      }
      if (rfbRef.current) {
        try {
          rfbRef.current.disconnect();
        } catch {
          // ignore
        }
        rfbRef.current = null;
      }
      hadLiveFrameRef.current = false;
      activeSessionSandboxRef.current = "";
      lastRemoteGeomRef.current = null;
      setDisconnectNote(note);
      setPhase("disconnected");
    };
    if (sandboxLoaded && !sandbox && hadLiveFrameRef.current) {
      disconnectFor("Machine ended");
      return;
    }
    if (!sandboxMatchesSession || !sandboxState) return;
    if (sandboxState === "paused" || sandboxState === "pausing") {
      disconnectFor("Machine sleeping");
    } else if (sandboxState === "killed" || sandboxState === "killing" || sandboxState === "failed") {
      disconnectFor(sandboxState === "failed" ? "Machine unavailable" : "Machine ended");
    }
  }, [sandboxLoaded, sandbox, sandboxMatchesSession, sandboxState]);

  const handleReconnect = React.useCallback(() => {
    if (reconnectTimerRef.current) {
      clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
    activeSessionSandboxRef.current = "";
    lastRemoteGeomRef.current = null;
    reconnectAttemptsRef.current = 0;
    setErrorView(null);
    setConnectTarget(sandboxId);
    setConnectEpoch((n) => n + 1);
  }, [sandboxId]);

  // Main lifecycle: wake (if needed) -> start desktop at exact pane geometry -> lazy-load noVNC -> connect WS.
  React.useEffect(() => {
    let cancelled = false;
    const clearTimer = () => {
      if (reconnectTimerRef.current) {
        clearTimeout(reconnectTimerRef.current);
        reconnectTimerRef.current = null;
      }
    };
    const teardownRFB = () => {
      const existing = rfbRef.current;
      rfbRef.current = null;
      if (existing) {
        try {
          existing.disconnect();
        } catch {
          // ignore
        }
      }
      const host = canvasHostRef.current;
      if (host) {
        host.innerHTML = "";
      }
    };

    const run = async () => {
      clearTimer();
      teardownRFB();
      setErrorView(null);

      try {
        // 1. Resolve a running machine id: if the live query shows none (e.g. after idle stop) or
        // a non-running state, wake/start a fresh machine instead of retrying a dead id.
        const liveRunningId = sandbox?.state === "running" ? sandbox.id : "";
        let targetSandboxId =
          liveRunningId ||
          (!sandboxLoaded && connectTarget !== DESKTOP_PENDING_SANDBOX_ID ? connectTarget : "");
        const needsWake = !targetSandboxId;

        const wakeFresh = async () => {
          if (!canEdit) {
            setErrorView({
              title: "Machine isn't running",
              detail: "Ask someone who can edit this thread to wake the machine first.",
              canRetry: true,
            });
            setPhase("error");
            return null;
          }
          setPhase("waking");
          const woken = await wakeRef.current({ threadId });
          if (cancelled) return null;
          activeSessionSandboxRef.current = woken.id;
          if (woken.id && woken.id !== sandboxId) {
            resolvedRef.current?.(woken.id);
          }
          return woken.id;
        };

        if (needsWake) {
          const wokenId = await wakeFresh();
          if (!wokenId || cancelled) return;
          targetSandboxId = wokenId;
        } else {
          activeSessionSandboxRef.current = targetSandboxId;
          if (targetSandboxId !== sandboxId) {
            resolvedRef.current?.(targetSandboxId);
          }
        }

        // 2. Measure the exact pane geometry so the remote desktop launches edge-to-edge on frame 1.
        const hostEl = canvasHostRef.current;
        const paneGeom = hostEl
          ? clampDesktopGeometry(hostEl.clientWidth, hostEl.clientHeight)
          : null;

        // Start on-demand desktop stack inside the machine (idempotent). If the machine just ended
        // between check and start (409/404), editors automatically wake a replacement once.
        setPhase("starting");
        let session;
        try {
          session = await startRef.current({
            id: targetSandboxId,
            width: paneGeom?.width,
            height: paneGeom?.height,
          });
        } catch (startErr) {
          const se = startErr as { status?: number; code?: string } | null;
          const staleMachine =
            se?.status === 409 || se?.status === 404 || se?.code === "sandbox_not_running";
          if (staleMachine && canEdit) {
            const wokenId = await wakeFresh();
            if (!wokenId || cancelled) return;
            targetSandboxId = wokenId;
            setPhase("starting");
            session = await startRef.current({
              id: targetSandboxId,
              width: paneGeom?.width,
              height: paneGeom?.height,
            });
          } else {
            throw startErr;
          }
        }
        if (cancelled) return;
        if (session.viewOnly) {
          setForcedViewOnly(true);
        }
        if (session.width && session.height) {
          lastRemoteGeomRef.current = { width: session.width, height: session.height };
        }

        // If desktop was already running at a different size (e.g. reopened at 390px or docked width),
        // resize it before connecting so the initial framebuffer fills the pane with zero letterbox.
        const canResizeNow = canEdit && !session.viewOnly && !userViewOnly;
        if (canResizeNow && paneGeom && shouldResizeDesktop(lastRemoteGeomRef.current, paneGeom)) {
          try {
            const resized = await resizeRef.current({
              id: targetSandboxId,
              width: paneGeom.width,
              height: paneGeom.height,
            });
            if (cancelled) return;
            if (resized.width && resized.height) {
              lastRemoteGeomRef.current = { width: resized.width, height: resized.height };
            }
          } catch {
            // Fall back to scaleViewport when remote resize isn't supported.
          }
        }

        // 3. Connect noVNC over our authenticated WebSocket proxy.
        setPhase(hadLiveFrameRef.current ? "reconnecting" : "connecting");
        const { default: RFBCtor } = await import("@novnc/novnc");
        if (cancelled) return;
        const host = canvasHostRef.current;
        if (!host) return;
        host.innerHTML = "";

        const wsUrl = buildCloudSandboxWsUrl(
          platformRef.current.wsBaseUrl,
          targetSandboxId,
          "desktop",
          { getAuthToken: platformRef.current.getAuthToken },
        );

        const isViewOnly = !canEdit || session.viewOnly || userViewOnly;
        const rfb = new RFBCtor(host, wsUrl, {
          shared: true,
          wsProtocols: ["binary"],
        });
        rfb.scaleViewport = scaleToFit;
        rfb.clipViewport = !scaleToFit;
        rfb.resizeSession = !isViewOnly;
        rfb.viewOnly = isViewOnly;
        rfb.focusOnClick = true;
        rfb.background = "transparent";
        rfbRef.current = rfb;

        const onConnect = () => {
          if (cancelled || rfbRef.current !== rfb) return;
          reconnectAttemptsRef.current = 0;
          hadLiveFrameRef.current = true;
          setErrorView(null);
          setPhase("live");
        };

        const onDisconnect = (ev: CustomEvent<{ clean: boolean }>) => {
          if (cancelled || rfbRef.current !== rfb) return;
          rfbRef.current = null;
          if (ev.detail?.clean) {
            hadLiveFrameRef.current = false;
            setDisconnectNote("Desktop disconnected");
            setPhase("disconnected");
            return;
          }
          const scheduleRetryOrStop = () => {
            if (cancelled) return;
            const attempt = reconnectAttemptsRef.current;
            if (attempt < DESKTOP_MAX_AUTO_RECONNECTS) {
              reconnectAttemptsRef.current = attempt + 1;
              setPhase("reconnecting");
              const delay = desktopReconnectDelayMs(attempt);
              reconnectTimerRef.current = setTimeout(() => {
                if (!cancelled) setConnectEpoch((n) => n + 1);
              }, delay);
            } else {
              hadLiveFrameRef.current = false;
              setDisconnectNote("Connection lost");
              setPhase("disconnected");
            }
          };
          // If the very first WebSocket upgrade was rejected because the provider stripped Upgrade
          // (404/426 -> server marked desktop capability unavailable), surface the calm unavailable
          // state immediately instead of spinning through reconnect attempts.
          if (!hadLiveFrameRef.current) {
            void apiRef.current
              .getCloudSandbox(targetSandboxId)
              .then((detail) => {
                if (cancelled) return;
                if (detail.provider && !detail.provider.desktop) {
                  void queryClientRef.current.invalidateQueries({ queryKey: queryKeys.cloud.config() });
                  void queryClientRef.current.invalidateQueries({
                    queryKey: queryKeys.cloud.detail(targetSandboxId),
                  });
                  setErrorView({
                    title: "Desktop is not available on this provider",
                    detail: "The cloud provider did not accept a WebSocket upgrade.",
                    canRetry: false,
                  });
                  setPhase("error");
                  return;
                }
                scheduleRetryOrStop();
              })
              .catch(() => {
                scheduleRetryOrStop();
              });
            return;
          }
          scheduleRetryOrStop();
        };

        const onSecurityFailure = (ev: CustomEvent<{ status: number; reason?: string }>) => {
          if (cancelled || rfbRef.current !== rfb) return;
          hadLiveFrameRef.current = false;
          setErrorView({
            title: "Desktop session refused",
            detail: ev.detail?.reason || "Authentication failed.",
            canRetry: true,
          });
          setPhase("error");
        };

        const onDesktopName = (ev: CustomEvent<{ name: string }>) => {
          if (cancelled || rfbRef.current !== rfb) return;
          if (ev.detail?.name) setDesktopName(ev.detail.name);
        };

        const onClipboard = (ev: CustomEvent<{ text: string }>) => {
          if (cancelled || rfbRef.current !== rfb) return;
          const text = ev.detail?.text ?? "";
          setRemoteClipboard(text);
          if (text && typeof document !== "undefined" && document.hasFocus()) {
            void copyText(text);
          }
        };

        rfb.addEventListener("connect", onConnect);
        rfb.addEventListener("disconnect", onDisconnect);
        rfb.addEventListener("securityfailure", onSecurityFailure);
        rfb.addEventListener("desktopname", onDesktopName);
        rfb.addEventListener("clipboard", onClipboard);
      } catch (err) {
        if (cancelled) return;
        hadLiveFrameRef.current = false;
        setErrorView(classifyDesktopError(err));
        setPhase("error");
      }
    };

    void run();

    return () => {
      cancelled = true;
      clearTimer();
      teardownRFB();
    };
    // Intentionally excludes scaleToFit/userViewOnly (applied live on rfbRef) and machine state
    // transitions (handled by the dedicated lifecycle effect above).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [threadId, connectTarget, canEdit, connectEpoch]);

  const handleSendClipboard = () => {
    const rfb = rfbRef.current;
    if (!rfb || !clipboardDraft) return;
    if (effectiveViewOnly) {
      toast.info("Turn off View only to paste into the desktop.");
      return;
    }
    rfb.clipboardPasteFrom(clipboardDraft);
    toast.success("Sent to desktop clipboard");
    setClipboardDraft("");
    setClipboardOpen(false);
    rfb.focus({ preventScroll: true });
  };

  const handleCopyRemoteClipboard = async () => {
    if (!remoteClipboard) return;
    const ok = await copyText(remoteClipboard);
    if (ok) toast.success("Copied from desktop");
    else toast.error("Couldn't access local clipboard");
  };

  const handleOpenClipboard = () => {
    rfbRef.current?.blur();
    setClipboardOpen((prev) => !prev);
  };

  const status = desktopStatusMeta(phase, effectiveViewOnly);
  const showCanvas = phase === "live" || phase === "reconnecting";
  const showConnecting = phase === "waking" || phase === "starting" || phase === "connecting";
  const connectingLabel =
    phase === "waking" ? MACHINE_STATE_COPY.waking : MACHINE_STATE_COPY.connectingDesktop;

  return (
    <div
      data-slot="desktop-tab"
      data-desktop-phase={phase}
      className="relative flex min-h-0 flex-1 flex-col overflow-hidden bg-panel select-none"
    >
      {/* noVNC canvas mount target: fills pane edge-to-edge without letterbox bands */}
      <div
        ref={canvasHostRef}
        data-slot="desktop-canvas-host"
        onMouseDown={() => {
          if (clipboardOpen) setClipboardOpen(false);
        }}
        className={cn(
          "flex h-full min-h-0 w-full flex-1 transition-opacity duration-150 ease-out motion-reduce:transition-none",
          scaleToFit ? "overflow-hidden" : "overflow-auto",
          showCanvas ? "opacity-100" : "pointer-events-none opacity-0",
        )}
      />

      {/* Shared waking / connecting overlay (UI-REVIEW A8: loader + one line, no icon tile, no "sandbox") */}
      {showConnecting && (
        <MachineConnectingState
          label={connectingLabel}
          dataSlot="desktop-connecting"
          className="absolute inset-0 bg-panel"
        />
      )}

      {/* Disconnected / Error calm state (no icon tile, restrained one-line + action) */}
      {(phase === "disconnected" || phase === "error") && (
        <div
          data-slot={phase === "error" ? "desktop-error" : "desktop-disconnected"}
          className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-panel px-6 text-center"
        >
          <div className="flex max-w-[300px] flex-col gap-1">
            <p className="text-[13px] font-medium text-foreground">
              {phase === "error" ? (errorView?.title ?? "Couldn't connect to desktop") : disconnectNote}
            </p>
            {phase === "error" && errorView?.detail && (
              <p className="text-caption text-muted-foreground-2">{errorView.detail}</p>
            )}
          </div>
          {(() => {
            const machineStopped =
              disconnectNote === "Machine sleeping" ||
              disconnectNote === "Machine ended" ||
              disconnectNote === "Machine unavailable";
            const canRetryAction =
              phase === "disconnected"
                ? canEdit || !machineStopped
                : errorView?.canRetry !== false;
            if (!canRetryAction) return null;
            return (
              <Button variant="outline" size="sm" onClick={handleReconnect}>
                <RefreshCw className="size-3.5" />
                {phase === "disconnected" && machineStopped ? "Wake machine" : "Reconnect"}
              </Button>
            );
          })()}
        </div>
      )}

      {/* Clean floating top-right Live status + options pill (no drag handle) */}
      {showCanvas && (
        <div
          data-slot="desktop-toolbar"
          className="absolute top-3 right-3 z-20 flex flex-col items-end gap-1.5"
        >
          <div className="flex h-7 items-center gap-0.5 rounded-lg border-[0.5px] border-border-2 bg-popover/95 pl-2.5 pr-1 text-[12px] font-medium text-foreground shadow-sm backdrop-blur-sm">
            <span
              data-slot="desktop-status-badge"
              title={desktopName || undefined}
              className="flex items-center gap-1.5 pr-1 select-none"
            >
              {status.loader ? (
                <DotGridLoader size={9} label={status.label} className="shrink-0 text-foreground/75" />
              ) : (
                <span aria-hidden className={cn("size-1.5 shrink-0 rounded-full", status.dotClass)} />
              )}
              <span className="whitespace-nowrap">{status.label}</span>
            </span>

            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <button
                    type="button"
                    aria-label="Desktop options"
                    data-slot="desktop-options-trigger"
                    className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground"
                  />
                }
              >
                <MoreHorizontal className="size-3.5" />
              </DropdownMenuTrigger>
              <DropdownMenuContent side="bottom" align="end" className="w-52" data-slot="desktop-options-menu">
                <DropdownMenuCheckboxItem
                  checked={effectiveViewOnly}
                  disabled={!canEdit || forcedViewOnly}
                  onCheckedChange={(checked) => setUserViewOnly(Boolean(checked))}
                >
                  <Eye aria-hidden />
                  <span className="min-w-0 flex-1">View only</span>
                  {(!canEdit || forcedViewOnly) && (
                    <DropdownMenuShortcut className="text-[10px]">Read-only</DropdownMenuShortcut>
                  )}
                </DropdownMenuCheckboxItem>
                <DropdownMenuCheckboxItem
                  checked={scaleToFit}
                  onCheckedChange={(checked) => setScaleToFit(Boolean(checked))}
                >
                  <Scaling aria-hidden />
                  <span className="min-w-0 flex-1">Scale to fit</span>
                </DropdownMenuCheckboxItem>
                <DropdownMenuItem onClick={handleOpenClipboard}>
                  <Clipboard aria-hidden />
                  <span className="min-w-0 flex-1">Clipboard…</span>
                </DropdownMenuItem>
                {onToggleExpand && (
                  <DropdownMenuItem onClick={onToggleExpand}>
                    {expanded ? <Minimize2 aria-hidden /> : <Maximize2 aria-hidden />}
                    <span className="min-w-0 flex-1">{expanded ? "Exit full screen" : "Full screen"}</span>
                  </DropdownMenuItem>
                )}
                <DropdownMenuSeparator />
                <DropdownMenuItem onClick={handleReconnect}>
                  <RefreshCw aria-hidden />
                  <span className="min-w-0 flex-1">Reconnect</span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>

          {/* Compact inline Clipboard sync drawer */}
          {clipboardOpen && (
            <div
              data-slot="desktop-clipboard-panel"
              onMouseDown={(e) => e.stopPropagation()}
              className="flex w-[min(280px,calc(100vw-24px))] flex-col gap-2 rounded-lg border-[0.5px] border-border-2 bg-popover/98 p-2.5 text-caption shadow-md backdrop-blur-sm select-text"
            >
              <div className="flex items-center justify-between gap-2">
                <span className="font-medium text-foreground">Desktop clipboard</span>
                <button
                  type="button"
                  aria-label="Close clipboard"
                  onClick={() => setClipboardOpen(false)}
                  className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
                >
                  <X className="size-3" />
                </button>
              </div>
              {!effectiveViewOnly && (
                <div className="flex flex-col gap-1.5">
                  <textarea
                    rows={3}
                    value={clipboardDraft}
                    onChange={(e) => setClipboardDraft(e.target.value)}
                    placeholder="Paste text to send to remote desktop…"
                    className="w-full resize-none rounded-md border-[0.5px] border-border-2 bg-background px-2 py-1.5 text-[12px] text-foreground placeholder:text-muted-foreground-3 outline-none focus:border-foreground/40"
                  />
                  <div className="flex justify-end">
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={!clipboardDraft}
                      onClick={handleSendClipboard}
                    >
                      <Send className="size-3" />
                      Send to desktop
                    </Button>
                  </div>
                </div>
              )}
              <div className="flex flex-col gap-1 border-t-[0.5px] border-border-1 pt-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-micro text-muted-foreground-2">From desktop</span>
                  <button
                    type="button"
                    disabled={!remoteClipboard}
                    onClick={() => void handleCopyRemoteClipboard()}
                    className="inline-flex cursor-pointer items-center gap-1 rounded-sm px-1.5 py-0.5 text-micro text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground disabled:cursor-default disabled:opacity-40"
                  >
                    <Copy className="size-2.5" />
                    Copy
                  </button>
                </div>
                <p className="max-h-16 overflow-y-auto break-words rounded-sm bg-secondary/50 px-2 py-1 font-mono text-[11px] text-muted-foreground-1">
                  {remoteClipboard || "Copy text inside the remote desktop to see it here."}
                </p>
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
