import * as React from "react";
import {
  ArrowLeft,
  ArrowRight,
  Globe,
  Monitor,
  RotateCw,
  X,
} from "lucide-react";
import {
  queryKeys,
  useApi,
  useBrowserStatus,
  useCore,
  usePlatform,
  type BrowserHostStatus,
  type BrowserTab,
  type PlatformBrowserBridge,
} from "@ton618/core";
import { IconButton,  Input,
  Button,
  DotGridLoader,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
  fieldFocusWithin,
} from "@ton618/ui";

/** Portalled UI that would sit under the native browser view; the view hides while one overlaps. */
const OVERLAY_SELECTOR = [
  '[data-slot="dialog-overlay"]',
  '[data-slot="dialog-content"]',
  '[data-slot="sheet-content"]',
  '[data-slot="dropdown-menu-content"]',
  '[data-slot="dropdown-menu-sub-content"]',
  '[data-slot="popover-content"]',
  '[data-slot="select-content"]',
  '[data-slot="preview-card-content"]',
  '[role="dialog"]',
  '[role="alertdialog"]',
  '[role="menu"]',
].join(",");

export function browserTabLabel(tab: Pick<BrowserTab, "title" | "url">): string {
  const title = tab.title?.trim();
  if (title) return title;
  if (!tab.url || tab.url === "about:blank") return "New tab";
  try {
    const u = new URL(tab.url);
    return u.host || u.href;
  } catch {
    return tab.url;
  }
}

/** Tabs of one thread, oldest first (the strip order never jumps). */
export function threadBrowserTabs(
  tabs: BrowserTab[],
  threadId: string | undefined,
): BrowserTab[] {
  if (!threadId) return [];
  return tabs
    .filter((t) => t.threadId === threadId)
    .sort((a, b) => (a.createdAt < b.createdAt ? -1 : a.createdAt > b.createdAt ? 1 : 0));
}

export interface BrowserWorkspace {
  /** Every tab of the browser host (filter with `threadBrowserTabs`). */
  tabs: BrowserTab[];
  loaded: boolean;
  /** True in the desktop app, where the live page renders in place. */
  live: boolean;
  /** Web build: a desktop app is connected to the server as browser host. */
  hostConnected: boolean;
  open(threadId: string | undefined, url?: string): Promise<BrowserTab | undefined>;
  navigate(tabId: string, url: string): Promise<void>;
  nav(tabId: string, action: "back" | "forward" | "reload" | "stop"): Promise<void>;
  close(tabId: string): Promise<void>;
}

function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

/**
 * Tabs and actions for the built-in browser. Desktop talks to its own main process; the web
 * build goes through the server, which forwards to a connected desktop app.
 */
export function useBrowserWorkspace(): BrowserWorkspace {
  const platform = usePlatform();
  const api = useApi();
  const bridge = platform.browser;

  const [desktopTabs, setDesktopTabs] = React.useState<BrowserTab[] | null>(null);
  React.useEffect(() => {
    if (!bridge) return;
    let alive = true;
    const unsubscribe = bridge.onTabs((tabs) => {
      if (alive) setDesktopTabs(tabs);
    });
    void bridge.listTabs().then(
      (tabs) => {
        if (alive) setDesktopTabs((prev) => prev ?? tabs);
      },
      () => {
        if (alive) setDesktopTabs((prev) => prev ?? []);
      },
    );
    return () => {
      alive = false;
      unsubscribe();
    };
  }, [bridge]);

  const statusQuery = useBrowserStatus({ enabled: !bridge });
  const { queryClient } = useCore();

  // The host's tab-list push lags the open call: show the new tab right away.
  const upsert = React.useCallback(
    (tab: BrowserTab) => {
      const merge = (tabs: BrowserTab[]) =>
        tabs.some((t) => t.tabId === tab.tabId)
          ? tabs.map((t) => (t.tabId === tab.tabId ? { ...t, ...tab } : t))
          : [...tabs, tab];
      if (bridge) {
        setDesktopTabs((prev) => merge(prev ?? []));
        return;
      }
      queryClient.setQueryData<BrowserHostStatus>(
        queryKeys.browser.status(),
        (prev) => ({ connected: true, ...prev, tabs: merge(prev?.tabs ?? []) }),
      );
    },
    [bridge, queryClient],
  );

  return React.useMemo<BrowserWorkspace>(() => {
    if (bridge) {
      return {
        tabs: desktopTabs ?? [],
        loaded: desktopTabs !== null,
        live: true,
        hostConnected: true,
        open: async (threadId, url) => {
          const tab = await bridge.openTab({ threadId, url: url ?? "about:blank" });
          upsert(tab);
          return tab;
        },
        navigate: async (tabId, url) => {
          await bridge.navigate(tabId, url);
        },
        nav: async (tabId, action) => {
          await bridge.nav(tabId, action);
        },
        close: (tabId) => bridge.closeTab(tabId),
      };
    }
    return {
      tabs: statusQuery.data?.tabs ?? [],
      loaded: statusQuery.isFetched,
      live: false,
      hostConnected: statusQuery.data?.connected === true,
      open: async (threadId, url) => {
        const tab = await api.openBrowserTab({ threadId, url: url ?? "about:blank" });
        upsert(tab);
        return tab;
      },
      navigate: async (tabId, url) => {
        await api.execBrowserCommand(tabId, "goto", { url });
      },
      nav: async (tabId, action) => {
        if (action === "stop") return;
        await api.execBrowserCommand(tabId, action);
      },
      close: (tabId) => api.closeBrowserTab(tabId),
    };
  }, [api, bridge, desktopTabs, statusQuery.data, statusQuery.isFetched, upsert]);
}

/** Report the placeholder's bounds to main so the native view sits exactly on top of it. */
function useNativeViewPlacement(
  ref: React.RefObject<HTMLDivElement | null>,
  tabId: string,
  bridge: PlatformBrowserBridge | undefined,
): boolean {
  const [covered, setCovered] = React.useState(false);

  React.useEffect(() => {
    const el = ref.current;
    if (!bridge || !el) return;
    let raf = 0;
    let last = "";

    const report = () => {
      raf = 0;
      const r = el.getBoundingClientRect();
      let overlapped = false;
      for (const node of document.querySelectorAll(OVERLAY_SELECTOR)) {
        if (el.contains(node)) continue;
        const o = node.getBoundingClientRect();
        if (o.width > 0 && o.height > 0 && o.left < r.right && o.right > r.left && o.top < r.bottom && o.bottom > r.top) {
          overlapped = true;
          break;
        }
      }
      // CSS pixels; main converts with the window's zoom factor (DPR is the OS's business).
      const bounds = {
        x: Math.round(r.left),
        y: Math.round(r.top),
        width: Math.round(r.width),
        height: Math.round(r.height),
      };
      const visible = !overlapped && bounds.width > 0 && bounds.height > 0;
      const key = `${tabId}|${visible}|${bounds.x},${bounds.y},${bounds.width},${bounds.height}`;
      if (key === last) return;
      last = key;
      setCovered(overlapped);
      bridge.place({ tabId, visible, bounds });
    };
    const schedule = () => {
      if (!raf) raf = window.requestAnimationFrame(report);
    };

    report();
    const resize = new ResizeObserver(schedule);
    resize.observe(el);
    resize.observe(document.documentElement);
    const mutations = new MutationObserver(schedule);
    mutations.observe(document.body, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ["data-open", "data-closed", "data-ending-style", "hidden"],
    });
    window.addEventListener("resize", schedule);
    window.addEventListener("scroll", schedule, true);
    // Position-only moves (sidebar slides, header grows) fire no resize: poll cheaply.
    const poll = window.setInterval(schedule, 300);

    return () => {
      if (raf) window.cancelAnimationFrame(raf);
      resize.disconnect();
      mutations.disconnect();
      window.removeEventListener("resize", schedule);
      window.removeEventListener("scroll", schedule, true);
      window.clearInterval(poll);
      bridge.place({ tabId: null, visible: false });
    };
  }, [bridge, ref, tabId]);

  return covered;
}

interface BrowserToolbarProps {
  tab: BrowserTab;
  workspace: BrowserWorkspace;
}

function BrowserToolbar({ tab, workspace }: BrowserToolbarProps): React.JSX.Element {
  const [draft, setDraft] = React.useState(tab.url === "about:blank" ? "" : tab.url);
  const [editing, setEditing] = React.useState(false);
  const inputRef = React.useRef<HTMLInputElement>(null);

  React.useEffect(() => {
    if (!editing) setDraft(tab.url === "about:blank" ? "" : tab.url);
  }, [tab.url, editing]);

  // A fresh blank tab: put the caret in the address bar.
  React.useEffect(() => {
    if (!tab.url || tab.url === "about:blank") inputRef.current?.focus();
  }, [tab.tabId]); // eslint-disable-line react-hooks/exhaustive-deps

  const run = (p: Promise<void>) =>
    void p.catch((err) => toast.error(errorMessage(err)));

  const navButton = (
    label: string,
    icon: React.ReactNode,
    onClick: () => void,
    disabled?: boolean,
  ) => (
    <Tooltip>
      <TooltipTrigger
        render={
          <IconButton
            type="button"
            variant="ghost"
            size="icon-xs"
            label={label}
            disabled={disabled}
            onClick={onClick}
          />
        }
      >
        {icon}
      </TooltipTrigger>
      {/* Above the toolbar: below it the native page view would cover the tooltip. */}
      <TooltipContent side="top">{label}</TooltipContent>
    </Tooltip>
  );

  return (
    <div className="flex h-9 shrink-0 items-center gap-1 border-b-[0.5px] border-border-1 px-2">
      {navButton("Back", <ArrowLeft className="size-3.5" />, () => run(workspace.nav(tab.tabId, "back")), !tab.canGoBack)}
      {navButton("Forward", <ArrowRight className="size-3.5" />, () => run(workspace.nav(tab.tabId, "forward")), !tab.canGoForward)}
      {tab.loading && workspace.live
        ? navButton("Stop", <X className="size-3.5" />, () => run(workspace.nav(tab.tabId, "stop")))
        : navButton("Reload", <RotateCw className="size-3.5" />, () => run(workspace.nav(tab.tabId, "reload")))}

      <form
        className="flex min-w-0 flex-1"
        onSubmit={(e) => {
          e.preventDefault();
          const url = draft.trim();
          if (!url) return;
          setEditing(false);
          inputRef.current?.blur();
          run(workspace.navigate(tab.tabId, url));
        }}
      >
        <div className={cn("flex h-6 min-w-0 flex-1 items-center gap-1.5 rounded-md border-[0.5px] border-border-1 bg-field-bg px-2", fieldFocusWithin)}>
          {tab.loading ? (
            <DotGridLoader size={10} label="Loading page" className="shrink-0 text-muted-foreground-2" />
          ) : (
            <Globe className="size-3 shrink-0 text-muted-foreground-3" />
          )}
          <Input
            ref={inputRef}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onFocus={(e) => {
              setEditing(true);
              e.currentTarget.select();
            }}
            onBlur={() => setEditing(false)}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                setDraft(tab.url === "about:blank" ? "" : tab.url);
                e.currentTarget.blur();
              }
            }}
            placeholder="Search or enter address"
            aria-label="Address"
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            className="min-w-0 flex-1 bg-transparent font-mono text-[12px] text-foreground outline-none placeholder:font-sans placeholder:text-muted-foreground-3"
          />
        </div>
      </form>

      <span className="hidden max-w-[220px] shrink-0 truncate pl-1 text-[11px] text-muted-foreground-2 md:inline" title={tab.title}>
        {browserTabLabel(tab)}
      </span>
      <span className="hidden shrink-0 rounded border-[0.5px] border-border-1 px-1 font-mono text-[10px] text-muted-foreground-3 lg:inline" title="Tab id for `ton browser --tab`">
        {tab.tabId}
      </span>
    </div>
  );
}

export interface BrowserWorkspaceViewProps {
  threadId: string;
  tabId: string;
  workspace: BrowserWorkspace;
}

/** The `browser` workspace tab: toolbar + the live page (desktop) or a pointer to the desktop app (web). */
export function BrowserWorkspaceView({
  threadId,
  tabId,
  workspace,
}: BrowserWorkspaceViewProps): React.JSX.Element {
  const platform = usePlatform();
  const tab = workspace.tabs.find((t) => t.tabId === tabId);

  if (!tab) {
    return (
      <div className="flex min-h-0 flex-1 flex-col bg-panel">
        <div className="flex h-9 shrink-0 items-center gap-2 border-b-[0.5px] border-border-1 px-3">
          <Skeleton className="h-4 w-14 rounded" />
          <Skeleton className="h-5 flex-1 rounded-md" />
        </div>
        <div className="flex flex-1 items-center justify-center text-caption text-muted-foreground-2">
          {workspace.loaded ? "This browser tab was closed." : null}
        </div>
      </div>
    );
  }

  return (
    <div data-slot="browser-workspace" className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-panel">
      <BrowserToolbar tab={tab} workspace={workspace} />
      {workspace.live && platform.browser ? (
        <LiveBrowserViewport tab={tab} bridge={platform.browser} />
      ) : (
        <RemoteBrowserNotice threadId={threadId} tab={tab} workspace={workspace} />
      )}
    </div>
  );
}

function LiveBrowserViewport({
  tab,
  bridge,
}: {
  tab: BrowserTab;
  bridge: PlatformBrowserBridge;
}): React.JSX.Element {
  const ref = React.useRef<HTMLDivElement>(null);
  const covered = useNativeViewPlacement(ref, tab.tabId, bridge);
  return (
    <div
      ref={ref}
      data-slot="browser-viewport"
      className="relative flex min-h-0 flex-1 items-center justify-center bg-white dark:bg-neutral-900"
    >
      {/* Only visible while the native view is hidden (a menu or dialog overlaps it). */}
      <span className="text-caption text-muted-foreground-3">
        {covered ? browserTabLabel(tab) : null}
      </span>
    </div>
  );
}

function RemoteBrowserNotice({
  threadId,
  tab,
  workspace,
}: {
  threadId: string;
  tab: BrowserTab;
  workspace: BrowserWorkspace;
}): React.JSX.Element {
  const api = useApi();
  const [shot, setShot] = React.useState<string | null>(null);
  const [capturing, setCapturing] = React.useState(false);
  const tabs = threadBrowserTabs(workspace.tabs, threadId);

  const capture = async () => {
    setCapturing(true);
    try {
      const res = await api.execBrowserCommand<{ data: string }>(tab.tabId, "screenshot");
      setShot(`data:image/png;base64,${res.data}`);
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setCapturing(false);
    }
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-auto">
      <div className="mx-auto flex w-full max-w-[720px] flex-col gap-4 px-5 py-8">
        <div className="flex items-start gap-3 rounded-lg border-[0.5px] border-border-1 bg-card p-4 shadow-plate">
          <Monitor className="mt-0.5 size-4 shrink-0 text-muted-foreground-2" />
          <div className="flex min-w-0 flex-col gap-1">
            <p className="text-label font-medium text-foreground">
              Live browser runs in the ton618 desktop app
            </p>
            <p className="text-caption text-muted-foreground-2">
              {workspace.hostConnected
                ? "A desktop app is connected: agents can drive this tab with `ton browser`, and you can navigate it from here."
                : "No desktop app is connected to this server right now. Open the ton618 desktop app to bring the browser online."}
            </p>
          </div>
          {workspace.hostConnected && (
            <Button
              type="button"
              variant="outline"
              size="xs"
              className="ml-auto shrink-0"
              disabled={capturing}
              onClick={() => void capture()}
            >
              {capturing ? "Capturing…" : "Preview"}
            </Button>
          )}
        </div>

        {shot && (
          <img
            src={shot}
            alt={`Screenshot of ${browserTabLabel(tab)}`}
            className="w-full rounded-md border-[0.5px] border-border-1"
          />
        )}

        <div className="flex flex-col gap-1">
          <p className="text-[11px] font-medium tracking-wide text-muted-foreground-3 uppercase">
            Tabs in this thread
          </p>
          {tabs.map((t) => (
            <div
              key={t.tabId}
              className={cn(
                "flex min-w-0 items-center gap-2 rounded-md px-2 py-1.5",
                t.tabId === tab.tabId ? "bg-secondary" : undefined,
              )}
            >
              <Globe className="size-3.5 shrink-0 text-muted-foreground-3" />
              <span className="min-w-0 truncate text-caption text-foreground">{browserTabLabel(t)}</span>
              <span className="min-w-0 flex-1 truncate font-mono text-[11px] text-muted-foreground-2">{t.url}</span>
              <span className="shrink-0 font-mono text-[10px] text-muted-foreground-3">{t.tabId}</span>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
