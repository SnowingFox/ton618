import * as React from "react";
import { X } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import {
  clampDevToolTop,
  shouldShowDevTool,
  startDevToolRequestLog,
  useAuthMe,
  useAuthProviders,
  useDevToolStore,
} from "@ton618/core";
import { Button, IconButton } from "@ton618/ui";
import { DEVTOOL_STYLE, MOCK_SESSION_STYLE } from "./devtool-style";
import {
  AppFolder,
  FlowsFolder,
  MockSignInFolder,
  PageFolder,
  RequestsFolder,
  SessionFolder,
  ToolsFolder,
} from "./folders";
import type { DevToolPage, DevToolPlatform } from "./types";

/** Movement past this many pixels is a drag, and a drag is not a click. */
const DRAG_THRESHOLD_PX = 4;

export interface DevToolProps {
  kind: "web" | "desktop";
  /** `import.meta.env.DEV` of the shell: Vite dev builds always show the devtool. */
  viteDev: boolean;
  /** Build identity shown in the App folder. */
  build?: string;
  apiBaseUrl: string;
}

/**
 * The DEV pill on the right edge and its panel (after Multica's devtool). Mount once per
 * shell inside the router but outside AuthGate, so it also works on /signin. Renders nothing
 * unless this is a Vite dev build or the server reports developer mock sign-in (devAuth), so a
 * production build against a real server never shows it. Also owns the MOCK SESSION marker.
 */
export function DevTool({ kind, viteDev, build, apiBaseUrl }: DevToolProps): React.JSX.Element | null {
  const providers = useAuthProviders({ retry: false });
  const devAuth = providers.data?.devAuth === true;
  const visible = shouldShowDevTool({ viteDev, serverDevAuth: providers.data?.devAuth });

  React.useEffect(() => {
    if (!visible) return;
    return startDevToolRequestLog();
  }, [visible]);

  if (!visible) return null;
  return (
    <>
      {devAuth ? <MockSessionMarker /> : null}
      <DevToolPanel
        platform={{ kind, build: build ?? (viteDev ? "vite dev" : "production build"), apiBaseUrl }}
      />
    </>
  );
}

/**
 * Unmistakable but small: a 2px muted-amber strip across the top and a compact
 * "MOCK SESSION" tab, whenever the signed-in user is a developer mock user.
 */
export function MockSessionMarker(): React.JSX.Element | null {
  const me = useAuthMe({ retry: false });
  if (!me.data?.isMock) return null;
  return (
    <div className="tdt" data-testid="mock-session-marker">
      <style>{MOCK_SESSION_STYLE}</style>
      <div className="tdt-mock-strip" aria-hidden="true" />
      <div className="tdt-mock-badge" role="status" title={`Developer mock sign-in: ${me.data.email ?? ""}`}>
        MOCK SESSION
      </div>
    </div>
  );
}

function DevToolPanel({ platform }: { platform: DevToolPlatform }): React.JSX.Element {
  const open = useDevToolStore((state) => state.open);
  const top = useDevToolStore((state) => state.top);
  const me = useAuthMe({ retry: false });
  const location = useLocation();
  const navigate = useNavigate();
  const drag = React.useRef<{ pointerId: number; startY: number; startTop: number; moved: boolean } | null>(null);
  // A drag ends with a click event; this swallows that one click.
  const suppressClick = React.useRef(false);

  React.useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") useDevToolStore.getState().setOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);

  const route = `${location.pathname}${location.search}${location.hash}`;
  const page: DevToolPage = {
    route,
    url:
      platform.kind === "web" && typeof window !== "undefined"
        ? window.location.href
        : `${platform.apiBaseUrl}${route}`,
    navigate: (to) => {
      // Web: a full load starts the new identity clean (query cache, sockets). The desktop
      // shell uses in-memory routers per tab.
      if (platform.kind === "web" && typeof window !== "undefined") {
        window.location.assign(to);
      } else {
        navigate(to);
      }
    },
  };

  const dragTop = (clientY: number) => {
    const current = drag.current;
    if (!current) return top;
    return clampDevToolTop(current.startTop + (clientY - current.startY) / Math.max(1, window.innerHeight));
  };

  return (
    <div className="tdt" data-testid="devtool">
      <style>{DEVTOOL_STYLE}</style>
      <Button
        type="button"
        variant="ghost"
        className="tdt-pill"
        data-testid="devtool-pill"
        style={{ top: `${top * 100}%` }}
        aria-expanded={open}
        aria-label="Developer tools"
        title={me.data?.isMock ? "Developer tools · mock session (drag to move)" : "Developer tools (drag to move)"}
        onPointerDown={(event) => {
          if (event.button !== 0) return;
          drag.current = { pointerId: event.pointerId, startY: event.clientY, startTop: top, moved: false };
          try {
            event.currentTarget.setPointerCapture?.(event.pointerId);
          } catch {
            // Some environments have no pointer capture.
          }
        }}
        onPointerMove={(event) => {
          const current = drag.current;
          if (!current || current.pointerId !== event.pointerId) return;
          if (!current.moved && Math.abs(event.clientY - current.startY) < DRAG_THRESHOLD_PX) return;
          current.moved = true;
          // Move the node directly while dragging; the store writes once on release.
          event.currentTarget.style.top = `${dragTop(event.clientY) * 100}%`;
        }}
        onPointerUp={(event) => {
          const current = drag.current;
          if (!current || current.pointerId !== event.pointerId) return;
          const next = dragTop(event.clientY);
          drag.current = null;
          if (current.moved) {
            suppressClick.current = true;
            useDevToolStore.getState().setTop(next);
          }
        }}
        onPointerCancel={() => {
          drag.current = null;
        }}
        onClick={() => {
          if (suppressClick.current) {
            suppressClick.current = false;
            return;
          }
          useDevToolStore.getState().toggleOpen();
        }}
      >
        {me.data?.isMock ? <span className="tdt-pill-dot" aria-hidden="true" /> : null}
        DEV
      </Button>
      {open ? (
        <div className="tdt-panel" role="dialog" aria-label="Developer tools" data-testid="devtool-panel">
          <div className="tdt-header">
            <span className="tdt-header-title">TON 618 · DevTool</span>
            <IconButton
              size="icon-sm"
              label="Close developer tools"
              className="tdt-icon-button"
              onClick={() => useDevToolStore.getState().setOpen(false)}
            >
              <X aria-hidden="true" size={14} />
            </IconButton>
          </div>
          <div className="tdt-scroll">
            <AppFolder platform={platform} />
            <PageFolder page={page} />
            <SessionFolder page={page} />
            <MockSignInFolder page={page} />
            <FlowsFolder page={page} />
            <RequestsFolder />
            <ToolsFolder platform={platform} page={page} />
          </div>
        </div>
      ) : null}
    </div>
  );
}
