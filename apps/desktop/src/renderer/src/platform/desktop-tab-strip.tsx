import * as React from "react";
import {
  FolderKanban,
  MessageSquare,
  Plus,
  Server,
  Settings,
  X,
} from "lucide-react";
import { usePlatform, useThreads, type Thread } from "@ton618/core";
import { HarnessLogo, Ton618Mark, cn } from "@ton618/ui";
import { useTabStore, type DesktopTab } from "./tab-store";

function extractThreadId(path: string): string | null {
  const pathname = path.split(/[?#]/, 1)[0] ?? "";
  const match = /^\/(threads|workstreams|captains|bots)\/([^/]+)$/.exec(pathname);
  if (!match?.[1] || !match[2]) return null;
  if (match[1] === "captains" && (match[2] === "outcomes" || match[2] === "automations")) {
    return null;
  }
  try {
    return decodeURIComponent(match[2]);
  } catch {
    return match[2];
  }
}

function TabIcon({
  path,
  thread,
}: {
  path: string;
  thread?: Thread;
}): React.JSX.Element {
  if (thread) {
    return <HarnessLogo harness={thread.harness} size={13} />;
  }
  const pathname = path.split(/[?#]/, 1)[0] ?? "";
  if (pathname === "/" || pathname === "/new") {
    return <Ton618Mark size={13} className="text-foreground/80" />;
  }
  if (pathname.startsWith("/threads")) {
    return <MessageSquare className="size-3.5 shrink-0" />;
  }
  if (pathname.startsWith("/devices") || pathname.startsWith("/devboxes")) {
    return <Server className="size-3.5 shrink-0" />;
  }
  if (pathname.startsWith("/projects")) {
    return <FolderKanban className="size-3.5 shrink-0" />;
  }
  if (pathname.startsWith("/settings")) {
    return <Settings className="size-3.5 shrink-0" />;
  }
  return <Ton618Mark size={13} className="text-foreground/80" />;
}

interface TabPillProps {
  tab: DesktopTab;
  isActive: boolean;
  thread?: Thread;
  onSelect: (id: string) => void;
  onClose: (id: string) => void;
}

function TabPill({
  tab,
  isActive,
  thread,
  onSelect,
  onClose,
}: TabPillProps): React.JSX.Element {
  const resolvedTitle = thread?.title?.trim() || tab.title;

  return (
    <div
      role="tab"
      tabIndex={isActive ? 0 : -1}
      aria-selected={isActive}
      data-tab-id={tab.id}
      data-tab-active={isActive ? "true" : "false"}
      onClick={() => onSelect(tab.id)}
      onAuxClick={(event) => {
        if (event.button === 1) {
          event.preventDefault();
          onClose(tab.id);
        }
      }}
      onKeyDown={(event) => {
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          onSelect(tab.id);
        }
      }}
      className={cn(
        // Tabs share the strip like browser tabs: up to 200px each, shrinking to 64px
        // in a narrow window before the strip starts to scroll.
        "desktop-no-drag group/tab relative flex h-7 max-w-[200px] min-w-[64px] flex-[0_1_200px] cursor-pointer items-center gap-1.5 rounded-[var(--radius-button)] border px-2.5 text-caption transition-colors outline-none",
        isActive
          ? "border-border-2 bg-panel font-medium text-foreground shadow-xs"
          : "border-transparent bg-transparent text-tab-inactive-foreground hover:bg-secondary/70 hover:text-tab-hover-foreground",
      )}
    >
      <span className="flex size-3.5 shrink-0 items-center justify-center opacity-85">
        <TabIcon path={tab.path} thread={thread} />
      </span>

      <span className="min-w-0 flex-1 truncate">{resolvedTitle}</span>

      <button
        type="button"
        aria-label={`Close ${resolvedTitle}`}
        onClick={(event) => {
          event.stopPropagation();
          onClose(tab.id);
        }}
        className={cn(
          "desktop-no-drag -mr-1 inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-xs text-muted-foreground-2 transition-opacity hover:bg-card-hover hover:text-foreground",
          isActive
            ? "opacity-75 hover:opacity-100"
            : "opacity-0 group-hover/tab:opacity-75 hover:opacity-100!",
        )}
      >
        <X className="size-3" />
      </button>
    </div>
  );
}

/**
 * Native frameless desktop tab strip (`h-10` = `2.5rem`) rendered at the top of
 * the window whenever more than one tab is open. Sets `data-tab-strip="true"`
 * on `<html>` so `--shell-top: 2.5rem` cleanly offsets `Ton618Shell`.
 */
export function DesktopTabStrip(): React.JSX.Element | null {
  const platform = usePlatform();
  const tabs = useTabStore((s) => s.tabs);
  const activeTabId = useTabStore((s) => s.activeTabId);
  const openTab = useTabStore((s) => s.openTab);
  const closeTab = useTabStore((s) => s.closeTab);
  const selectTab = useTabStore((s) => s.selectTab);

  const showStrip = tabs.length > 1;
  const scrollerRef = React.useRef<HTMLDivElement>(null);

  // Keep the active tab visible when the strip overflows.
  React.useEffect(() => {
    const active = scrollerRef.current?.querySelector<HTMLElement>(
      '[data-tab-active="true"]',
    );
    active?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [activeTabId, tabs.length]);

  const threadsQuery = useThreads(
    { archived: false, limit: 60 },
    { enabled: showStrip },
  );

  const threadsById = React.useMemo(() => {
    const map = new Map<string, Thread>();
    for (const thread of threadsQuery.data ?? []) {
      map.set(thread.id, thread);
    }
    return map;
  }, [threadsQuery.data]);

  React.useLayoutEffect(() => {
    if (typeof document === "undefined") return;
    const root = document.documentElement;
    if (showStrip) {
      root.dataset.tabStrip = "true";
    } else {
      delete root.dataset.tabStrip;
    }
    return () => {
      delete root.dataset.tabStrip;
    };
  }, [showStrip]);

  if (!showStrip) {
    return null;
  }

  const isMac = platform.os === "macos";

  return (
    <div
      data-slot="desktop-tab-strip"
      role="tablist"
      aria-label="Open tabs"
      className={cn(
        "desktop-drag-region fixed top-0 right-0 left-0 z-40 flex h-10 items-center gap-1 border-b border-border-1 bg-chrome pr-3 select-none",
        isMac ? "pl-[78px]" : "pl-3 pr-[138px]",
      )}
    >
      <div
        ref={scrollerRef}
        onWheel={(event) => {
          // Vertical wheel scrolls the tab row sideways once it overflows.
          const el = event.currentTarget;
          if (event.deltaX === 0 && el.scrollWidth > el.clientWidth) {
            el.scrollLeft += event.deltaY;
          }
        }}
        className="no-scrollbar flex min-w-0 flex-initial items-center gap-1 overflow-x-auto overscroll-x-contain py-1"
      >
        {tabs.map((tab) => {
          const threadId = extractThreadId(tab.path);
          const thread = threadId ? threadsById.get(threadId) : undefined;
          return (
            <TabPill
              key={tab.id}
              tab={tab}
              isActive={tab.id === activeTabId}
              thread={thread}
              onSelect={selectTab}
              onClose={closeTab}
            />
          );
        })}
      </div>

      {/* Outside the scroller so it never scrolls out of reach */}
      <button
        type="button"
        onClick={() => openTab("/new")}
        aria-label="New tab"
        title={isMac ? "New tab (⌘T)" : "New tab (Ctrl+T)"}
        className="desktop-no-drag inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-[var(--radius-button)] text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
      >
        <Plus className="size-3.5" />
      </button>
    </div>
  );
}
