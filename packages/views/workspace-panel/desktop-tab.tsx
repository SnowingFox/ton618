/// <reference path="./novnc.d.ts" />
import * as React from "react";
import {
  Clipboard,
  Copy,
  Eye,
  GripVertical,
  Keyboard,
  Maximize2,
  Minimize2,
  Monitor,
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
  TextShimmer,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import type RFB from "@novnc/novnc";
import {
  DESKTOP_MAX_AUTO_RECONNECTS,
  clampToolbarOffset,
  classifyDesktopError,
  desktopReconnectDelayMs,
  desktopStatusMeta,
  type DesktopErrorView,
  type DesktopPhase,
  type ToolbarOffset,
} from "./desktop-tab-model";
import { DESKTOP_PENDING_SANDBOX_ID } from "./workspace-panel-store";

export interface DesktopTabProps {
  threadId: string;
  /** Live sandbox id, or `"new"` before the thread's sandbox has woken. */
  sandboxId: string;
  /** Live sandbox record for this thread (tracks pause/kill transitions; null once ended). */
  sandbox?: CloudSandbox | null;
  /** True once the thread's live sandbox query has resolved (so `sandbox === null` means no live sandbox). */
  sandboxLoaded?: boolean;
  /** Whether the current user has edit access to the thread (false forces view-only). */
  canEdit?: boolean;
  /** Called once wake creates/resumes a sandbox so the tab re-keys to `desktop:<id>`. */
  onSandboxResolved?: (sandboxId: string) => void;
  /** Optional fullscreen expand toggle (when rendered inside a docked panel). */
  expanded?: boolean;
  onToggleExpand?: () => void;
}

const TOOLBAR_MARGIN = 12;

/**
 * Remote desktop tab (`desktop:<sandboxId>`, TON-225): wakes the thread's cloud sandbox if needed,
 * starts the on-demand XFCE + TigerVNC + websockify stack via envd, and streams it through our
 * authenticated WebSocket proxy (`/ws/cloud/sandboxes/{id}/desktop`) into a lazy-loaded noVNC
 * client. Supports view-only toggle (enforced server-side for viewers), scale-to-fit, two-way
 * clipboard helper, reconnect, and a restrained draggable Live toolbar pill.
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

  // Keep latest mutation & callback refs so the connection effect doesn't restart on identity churn.
  const wakeRef = React.useRef(wakeSandbox.mutateAsync);
  wakeRef.current = wakeSandbox.mutateAsync;
  const startRef = React.useRef(startDesktop.mutateAsync);
  startRef.current = startDesktop.mutateAsync;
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

  // Draggable floating toolbar offset from top-right corner.
  const [toolbarOffset, setToolbarOffset] = React.useState<ToolbarOffset>({ x: 0, y: 0 });
  const [draggingPill, setDraggingPill] = React.useState(false);
  const dragStartRef = React.useRef<{ pointerX: number; pointerY: number; startX: number; startY: number } | null>(
    null,
  );

  const rootRef = React.useRef<HTMLDivElement>(null);
  const canvasHostRef = React.useRef<HTMLDivElement>(null);
  const pillRef = React.useRef<HTMLDivElement>(null);
  const rfbRef = React.useRef<RFB | null>(null);
  const activeSessionSandboxRef = React.useRef<string>("");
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
  }, [effectiveViewOnly]);

  React.useEffect(() => {
    const rfb = rfbRef.current;
    if (!rfb) return;
    rfb.scaleViewport = scaleToFit;
    rfb.clipViewport = !scaleToFit;
  }, [scaleToFit]);

  // Re-clamp floating pill offset whenever the desktop viewport resizes.
  React.useEffect(() => {
    const root = rootRef.current;
    if (!root || typeof ResizeObserver === "undefined") return;
    const reclamp = () => {
      const pill = pillRef.current;
      if (!pill) return;
      setToolbarOffset((prev) =>
        clampToolbarOffset(
          prev,
          root.clientWidth,
          root.clientHeight,
          pill.offsetWidth,
          pill.offsetHeight,
          TOOLBAR_MARGIN,
        ),
      );
    };
    const ro = new ResizeObserver(reclamp);
    ro.observe(root);
    return () => ro.disconnect();
  }, []);

  // React calmly when the underlying sandbox pauses, ends, or disappears (nextThreadSandbox sets
  // `sandbox` to null when a sandbox hits idle kill or fails).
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
      setDisconnectNote(note);
      setPhase("disconnected");
    };
    if (sandboxLoaded && !sandbox && hadLiveFrameRef.current) {
      disconnectFor("Sandbox ended");
      return;
    }
    if (!sandboxMatchesSession || !sandboxState) return;
    if (sandboxState === "paused" || sandboxState === "pausing") {
      disconnectFor("Sandbox paused");
    } else if (sandboxState === "killed" || sandboxState === "killing" || sandboxState === "failed") {
      disconnectFor(sandboxState === "failed" ? "Sandbox failed" : "Sandbox ended");
    }
  }, [sandboxLoaded, sandbox, sandboxMatchesSession, sandboxState]);

  const handleReconnect = React.useCallback(() => {
    if (reconnectTimerRef.current) {
      clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
    activeSessionSandboxRef.current = "";
    reconnectAttemptsRef.current = 0;
    setErrorView(null);
    setConnectTarget(sandboxId);
    setConnectEpoch((n) => n + 1);
  }, [sandboxId]);

  // Main lifecycle: wake (if needed) -> start desktop -> lazy-load noVNC -> connect WS.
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
        // 1. Resolve a running sandbox id: if the live sandbox query shows none (e.g. after idle
        // kill) or a non-running state, wake/create a fresh sandbox instead of retrying a dead id.
        const liveRunningId = sandbox?.state === "running" ? sandbox.id : "";
        let targetSandboxId =
          liveRunningId ||
          (!sandboxLoaded && connectTarget !== DESKTOP_PENDING_SANDBOX_ID ? connectTarget : "");
        const needsWake = !targetSandboxId;

        const wakeFresh = async () => {
          if (!canEdit) {
            setErrorView({
              title: "Sandbox isn't running",
              detail: "Ask someone who can edit this thread to wake the sandbox first.",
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

        // 2. Start on-demand desktop stack inside the sandbox (idempotent). If the sandbox just
        // ended between check and start (409/404), editors automatically wake a replacement once.
        setPhase("starting");
        let session;
        try {
          session = await startRef.current({ id: targetSandboxId });
        } catch (startErr) {
          const se = startErr as { status?: number; code?: string } | null;
          const staleSandbox =
            se?.status === 409 || se?.status === 404 || se?.code === "sandbox_not_running";
          if (staleSandbox && canEdit) {
            const wokenId = await wakeFresh();
            if (!wokenId || cancelled) return;
            targetSandboxId = wokenId;
            setPhase("starting");
            session = await startRef.current({ id: targetSandboxId });
          } else {
            throw startErr;
          }
        }
        if (cancelled) return;
        if (session.viewOnly) {
          setForcedViewOnly(true);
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

        const rfb = new RFBCtor(host, wsUrl, {
          shared: true,
          wsProtocols: ["binary"],
        });
        rfb.scaleViewport = scaleToFit;
        rfb.clipViewport = !scaleToFit;
        rfb.resizeSession = false;
        rfb.viewOnly = !canEdit || session.viewOnly || userViewOnly;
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
                    detail: "The sandbox provider did not accept a WebSocket upgrade.",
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
          // Best-effort silent mirror to browser clipboard when permitted by document focus.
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
    // Intentionally excludes scaleToFit/userViewOnly (applied live on rfbRef) and sandbox state
    // transitions (handled by the dedicated sandbox lifecycle effect above).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [threadId, connectTarget, canEdit, connectEpoch]);

  // Drag handlers for the floating toolbar pill.
  const handleGripPointerDown = (e: React.PointerEvent<HTMLButtonElement>) => {
    e.preventDefault();
    e.stopPropagation();
    e.currentTarget.setPointerCapture(e.pointerId);
    setDraggingPill(true);
    dragStartRef.current = {
      pointerX: e.clientX,
      pointerY: e.clientY,
      startX: toolbarOffset.x,
      startY: toolbarOffset.y,
    };
  };

  const handleGripPointerMove = (e: React.PointerEvent<HTMLButtonElement>) => {
    const start = dragStartRef.current;
    const root = rootRef.current;
    const pill = pillRef.current;
    if (!start || !root || !pill) return;
    const next = clampToolbarOffset(
      {
        x: start.startX + (e.clientX - start.pointerX),
        y: start.startY + (e.clientY - start.pointerY),
      },
      root.clientWidth,
      root.clientHeight,
      pill.offsetWidth,
      pill.offsetHeight,
      TOOLBAR_MARGIN,
    );
    setToolbarOffset(next);
  };

  const handleGripPointerUp = (e: React.PointerEvent<HTMLButtonElement>) => {
    if (dragStartRef.current) {
      dragStartRef.current = null;
      setDraggingPill(false);
      try {
        e.currentTarget.releasePointerCapture(e.pointerId);
      } catch {
        // ignore
      }
    }
  };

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

  return (
    <div
      ref={rootRef}
      data-slot="desktop-tab"
      data-desktop-phase={phase}
      className="relative flex min-h-0 flex-1 flex-col overflow-hidden bg-surface-1 select-none"
    >
      {/* noVNC canvas mount target: always mounted so RFB attaches cleanly without layout shift */}
      <div
        ref={canvasHostRef}
        data-slot="desktop-canvas-host"
        onMouseDown={() => {
          if (clipboardOpen) setClipboardOpen(false);
        }}
        className={cn(
          "flex min-h-0 flex-1 items-center justify-center transition-opacity duration-200 motion-reduce:transition-none",
          scaleToFit ? "overflow-hidden" : "overflow-auto",
          showCanvas ? "opacity-100" : "pointer-events-none opacity-0",
        )}
      />

      {/* Connecting / Waking / Starting calm overlay (Capy desktop anatomy, ton618 visual tokens) */}
      {showConnecting && (
        <div
          data-slot="desktop-connecting"
          className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-surface-1 px-6 text-center"
        >
          <div className="flex size-12 items-center justify-center rounded-xl border-[0.5px] border-border-2 bg-card/70 text-muted-foreground-1 shadow-xs">
            <Monitor className="size-5 stroke-[1.6]" aria-hidden />
          </div>
          <div className="flex items-center gap-2 text-[13px] font-medium text-foreground">
            <DotGridLoader size={10} label={status.label} className="shrink-0 text-foreground/75" />
            <TextShimmer tone="primary">{status.label}</TextShimmer>
          </div>
          <p className="max-w-[260px] text-caption text-muted-foreground-2">
            {phase === "waking"
              ? "Starting the cloud sandbox for this thread."
              : phase === "starting"
                ? "Launching the desktop environment on demand."
                : "Opening an encrypted VNC stream."}
          </p>
        </div>
      )}

      {/* Disconnected / Error calm state */}
      {(phase === "disconnected" || phase === "error") && (
        <div
          data-slot={phase === "error" ? "desktop-error" : "desktop-disconnected"}
          className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-surface-1 px-6 text-center"
        >
          <div className="flex size-11 items-center justify-center rounded-xl border-[0.5px] border-border-2 bg-card/70 text-muted-foreground-2">
            <Monitor className="size-5 stroke-[1.6]" aria-hidden />
          </div>
          <div className="flex max-w-[300px] flex-col gap-1">
            <p className="text-[13px] font-medium text-foreground">
              {phase === "error" ? (errorView?.title ?? "Couldn't connect to desktop") : disconnectNote}
            </p>
            {phase === "error" && errorView?.detail && (
              <p className="text-caption text-muted-foreground-2">{errorView.detail}</p>
            )}
            {phase === "disconnected" && (
              <p className="text-caption text-muted-foreground-2">
                {disconnectNote === "Sandbox paused" || disconnectNote === "Sandbox ended"
                  ? "Wake the sandbox to resume the remote desktop."
                  : "Reconnect to resume viewing this sandbox desktop."}
              </p>
            )}
          </div>
          {(() => {
            const sandboxStopped =
              disconnectNote === "Sandbox paused" ||
              disconnectNote === "Sandbox ended" ||
              disconnectNote === "Sandbox failed";
            const canRetryAction =
              phase === "disconnected"
                ? canEdit || !sandboxStopped
                : errorView?.canRetry !== false;
            if (!canRetryAction) return null;
            return (
              <Button variant="outline" size="sm" onClick={handleReconnect}>
                <RefreshCw className="size-3.5" />
                {phase === "disconnected" && sandboxStopped ? "Wake & connect" : "Reconnect"}
              </Button>
            );
          })()}
        </div>
      )}

      {/* Floating top-right Live status + controls pill (draggable within viewport) */}
      {showCanvas && (
        <div
          ref={pillRef}
          data-slot="desktop-toolbar"
          style={{
            transform: `translate3d(${toolbarOffset.x}px, ${toolbarOffset.y}px, 0)`,
          }}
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
                {!effectiveViewOnly && (
                  <DropdownMenuItem
                    onClick={() => {
                      rfbRef.current?.sendCtrlAltDel();
                      toast.info("Sent Ctrl+Alt+Del");
                    }}
                  >
                    <Keyboard aria-hidden />
                    <span className="min-w-0 flex-1">Send Ctrl+Alt+Del</span>
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem onClick={handleReconnect}>
                  <RefreshCw aria-hidden />
                  <span className="min-w-0 flex-1">Reconnect</span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>

            <button
              type="button"
              aria-label="Drag desktop toolbar (double-click to reset)"
              title="Drag to move · double-click to reset"
              onPointerDown={handleGripPointerDown}
              onPointerMove={handleGripPointerMove}
              onPointerUp={handleGripPointerUp}
              onPointerCancel={handleGripPointerUp}
              onDoubleClick={() => setToolbarOffset({ x: 0, y: 0 })}
              className={cn(
                "inline-flex size-5 items-center justify-center rounded-sm text-muted-foreground-3 outline-none transition-colors hover:bg-secondary hover:text-foreground",
                draggingPill ? "cursor-grabbing text-foreground" : "cursor-grab",
              )}
            >
              <GripVertical className="size-3" />
            </button>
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
