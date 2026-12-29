import * as React from "react";
import { DndContext, MouseSensor, closestCenter, useSensor, useSensors, type DragEndEvent } from "@dnd-kit/core";
import { SortableContext, horizontalListSortingStrategy } from "@dnd-kit/sortable";
import { ChevronLeft, Copy, Maximize2, Minimize2, PanelRightClose, Pin, Plus, RotateCcw, X } from "lucide-react";
import type { BrowserTab } from "@ton618/core";
import {
  Button, ContextMenu, ContextMenuContent, ContextMenuTrigger, DropdownMenuItem, DropdownMenuSeparator, Tooltip, TooltipContent, TooltipTrigger,
  copyText, prefersReducedMotion, toast, type SideSheetPresentation,
} from "@ton618/ui";
import { handleTabArrowKey } from "../common/tab-keys";
import { documentName, parseBrowserPageTabId, parseDocumentTabId } from "./document-tab-ids";
import { PINNED_TAB, PanelTab } from "./panel-tab";
import { TAB_META } from "./panel-tab-meta";
import type { WorkspacePanelTabId } from "./workspace-panel-store";

/** Space kept beside a tab scrolled into view, so it clears the strip's edge fade. */
const TAB_SCROLL_MARGIN = 28;

export interface WorkspacePanelTabBarProps {
  threadId: string;
  isFullscreen: boolean;
  presentation: SideSheetPresentation;
  visibleTabs: readonly WorkspacePanelTabId[];
  activeTab: WorkspacePanelTabId;
  previewTab?: WorkspacePanelTabId | null;
  browserTabs?: readonly BrowserTab[];
  /** A closed tab can come back. */
  canReopen?: boolean;
  desktopExpanded: boolean;
  onToggleDesktopExpanded: () => void;
  openIssueCount: number;
  integrationAttention: number;
  shellTooltips: Readonly<Record<string, string>>;
  onSelectTab: (tab: WorkspacePanelTabId) => void;
  onCloseTab: (tab: WorkspacePanelTabId) => void;
  onKeepTab?: (tab: WorkspacePanelTabId) => void;
  onMoveTab?: (tab: WorkspacePanelTabId, over: WorkspacePanelTabId) => void;
  onReopenTab?: () => void;
  onIssueTabResolved: (from: string, id: string) => void;
  onNewTab: () => void;
  onClose: () => void;
}

const isKnown = (tab: WorkspacePanelTabId) => tab in TAB_META || tab.includes(":");

/** The panel's tabs: they scroll with fades, move by drag, and close by ×, middle click or Delete (TON-623). */
export function WorkspacePanelTabBar({
  threadId, isFullscreen, presentation, visibleTabs, activeTab, previewTab, browserTabs = [], canReopen = false, desktopExpanded, onToggleDesktopExpanded,
  openIssueCount, integrationAttention, shellTooltips, onSelectTab, onCloseTab, onKeepTab, onMoveTab, onReopenTab, onIssueTabResolved, onNewTab, onClose,
}: WorkspacePanelTabBarProps): React.JSX.Element {
  const strip = React.useRef<HTMLDivElement>(null);
  const [menuFor, setMenuFor] = React.useState<WorkspacePanelTabId | null>(null);
  const pressed = React.useRef<WorkspacePanelTabId | null>(null);
  /** The tab closed by a key: its neighbour takes the focus. */
  const refocus = React.useRef(false);
  const tabs = visibleTabs.filter(isKnown);
  const tabStop = tabs.includes(activeTab) ? activeTab : tabs[0];
  const movable = React.useMemo(() => visibleTabs.filter((t) => t !== PINNED_TAB), [visibleTabs]);
  const sensors = useSensors(useSensor(MouseSensor, { activationConstraint: { distance: 6 } }));

  // The strip moves only as far as the chosen tab needs to be seen whole.
  const position = visibleTabs.indexOf(activeTab);
  React.useLayoutEffect(() => {
    const box = strip.current;
    const el = box?.querySelector<HTMLElement>(`[data-tab="${CSS.escape(activeTab)}"]`);
    if (!box || !el) return;
    if (refocus.current) {
      refocus.current = false;
      el.querySelector<HTMLElement>("[role=tab]")?.focus({ preventScroll: true });
    }
    if (box.scrollWidth <= box.clientWidth) return;
    const left = el.offsetLeft - TAB_SCROLL_MARGIN;
    const right = el.offsetLeft + el.offsetWidth + TAB_SCROLL_MARGIN - box.clientWidth;
    const target = left < box.scrollLeft ? left : right > box.scrollLeft ? right : null;
    if (target !== null) box.scrollTo({ left: Math.max(0, target), behavior: prefersReducedMotion() ? "auto" : "smooth" });
  }, [activeTab, visibleTabs.length, position]);

  const names = tabs.map((t) => { const doc = parseDocumentTabId(t); return doc && doc.kind !== "diff" ? documentName(doc.path) : null; });
  const onKeyDown = (event: React.KeyboardEvent<HTMLElement>, tab: WorkspacePanelTabId) => {
    if ((event.key === "Delete" || event.key === "Backspace") && tab !== PINNED_TAB) {
      event.preventDefault();
      refocus.current = true;
      onCloseTab(tab);
    } else if (event.altKey && (event.key === "ArrowLeft" || event.key === "ArrowRight")) {
      event.preventDefault();
      const over = tabs[tabs.indexOf(tab) + (event.key === "ArrowLeft" ? -1 : 1)];
      if (over) onMoveTab?.(tab, over);
    } else if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
      event.preventDefault();
      const { left, bottom } = event.currentTarget.getBoundingClientRect();
      event.currentTarget.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, button: 2, clientX: left, clientY: bottom }));
    } else handleTabArrowKey(event);
  };
  const onDragEnd = ({ active, over }: DragEndEvent) => {
    if (over && active.id !== over.id) onMoveTab?.(active.id as WorkspacePanelTabId, over.id as WorkspacePanelTabId);
  };
  const closeAll = (list: readonly WorkspacePanelTabId[]) => {
    if (menuFor && !list.includes(menuFor)) onSelectTab(menuFor);
    for (const tab of list) onCloseTab(tab);
  };
  const notePressed = (event: React.SyntheticEvent) => {
    pressed.current = ((event.target as Element).closest<HTMLElement>("[data-tab]")?.dataset.tab as WorkspacePanelTabId | undefined) ?? null;
    if (!pressed.current) event.stopPropagation();
  };
  const others = tabs.filter((t) => t !== menuFor && t !== PINNED_TAB);
  const toTheRight = menuFor ? tabs.slice(tabs.indexOf(menuFor) + 1).filter((t) => t !== PINNED_TAB) : [];
  const menuDocument = menuFor ? parseDocumentTabId(menuFor) : null;

  return (
    <div data-slot="workspace-panel-tabbar" className="flex h-11 shrink-0 items-center gap-0.5 border-b-[0.5px] border-border-1 px-2">
      {isFullscreen && (
        <Button variant="ghost" size="icon-sm" onClick={onClose} aria-label="Back to thread" className="size-7 text-muted-foreground-1 hover:text-foreground">
          <ChevronLeft className="size-4" strokeWidth={1.6} />
        </Button>
      )}
      <div className="flex min-w-0 flex-1 items-center gap-0.5">
        <ContextMenu onOpenChange={(open) => setMenuFor(open ? pressed.current : null)}>
          <DndContext sensors={sensors} collisionDetection={closestCenter} onDragEnd={onDragEnd}>
            <SortableContext items={movable} strategy={horizontalListSortingStrategy}>
              <ContextMenuTrigger
                render={
                  <div
                    ref={strip}
                    role="tablist"
                    aria-label="Workspace views"
                    data-slot="workspace-panel-strip"
                    onWheel={(e) => { if (!e.deltaX && !e.ctrlKey) e.currentTarget.scrollLeft += e.deltaY; }}
                    onContextMenuCapture={notePressed}
                    onTouchStartCapture={notePressed}
                    // The finger that opened the menu lifts: that is no tap on the tab.
                    onTouchEnd={(e) => { if (menuFor) e.preventDefault(); }}
                    className="no-scrollbar scroll-fade-x relative flex min-w-0 items-center gap-0.5 overflow-x-auto [--scroll-fade-ramp:24px]"
                  />
                }
              >
                {tabs.map((tab, i) => (
                  <PanelTab
                    key={tab}
                    tab={tab}
                    threadId={threadId}
                    selected={tab === activeTab}
                    tabStop={tab === tabStop}
                    preview={tab === previewTab}
                    ambiguous={names[i] !== null && names.filter((n) => n === names[i]).length > 1}
                    browserTab={browserTabs.find((b) => b.tabId === parseBrowserPageTabId(tab))}
                    count={tab === "issues" ? openIssueCount : tab === "integrations" ? integrationAttention : undefined}
                    shellTooltip={shellTooltips[`${threadId}:${tab}`]}
                    onSelect={() => onSelectTab(tab)}
                    onClose={() => onCloseTab(tab)}
                    onKeep={() => onKeepTab?.(tab)}
                    onKeyDown={(e) => onKeyDown(e, tab)}
                    onIssueResolved={onIssueTabResolved}
                  />
                ))}
              </ContextMenuTrigger>
            </SortableContext>
          </DndContext>
          <ContextMenuContent data-slot="workspace-panel-tab-menu" className="w-48" finalFocus={() => strip.current?.querySelector<HTMLElement>('[role=tab][tabindex="0"]') ?? false}>
            {menuFor === previewTab && menuFor && <DropdownMenuItem onClick={() => onKeepTab?.(menuFor)}><Pin /> Keep open</DropdownMenuItem>}
            {menuDocument && <DropdownMenuItem onClick={async () => { if (await copyText(menuDocument.path)) toast.success("Copied path"); }}><Copy /> Copy path</DropdownMenuItem>}
            {menuDocument && <DropdownMenuSeparator />}
            {menuFor && menuFor !== PINNED_TAB && <DropdownMenuItem onClick={() => onCloseTab(menuFor)}><X /> Close</DropdownMenuItem>}
            <DropdownMenuItem inset disabled={others.length === 0} onClick={() => closeAll(others)}>Close others</DropdownMenuItem>
            <DropdownMenuItem inset disabled={toTheRight.length === 0} onClick={() => closeAll(toTheRight)}>Close to the right</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem disabled={!canReopen} onClick={onReopenTab}><RotateCcw /> Reopen closed tab</DropdownMenuItem>
          </ContextMenuContent>
        </ContextMenu>
        <Button variant="ghost" size="icon-sm" aria-label="New tab" title="New tab" data-slot="workspace-panel-add" onClick={onNewTab} className="size-7 shrink-0 text-muted-foreground-2 hover:bg-secondary hover:text-foreground">
          <Plus className="size-3.5" strokeWidth={1.6} />
        </Button>
      </div>

      {presentation === "docked" && (
        <Tooltip>
          <TooltipTrigger
            render={<Button variant="ghost" size="icon-sm" onClick={onToggleDesktopExpanded} aria-label={desktopExpanded ? "Restore panel width" : "Expand workspace panel"} data-slot="workspace-panel-expand" className="size-7 text-muted-foreground-2 hover:text-foreground" />}
          >
            {desktopExpanded ? <Minimize2 className="size-3.5" strokeWidth={1.6} /> : <Maximize2 className="size-3.5" strokeWidth={1.6} />}
          </TooltipTrigger>
          <TooltipContent side="bottom">{desktopExpanded ? "Exit full screen" : "Full screen"}</TooltipContent>
        </Tooltip>
      )}
      <Tooltip>
        <TooltipTrigger
          render={<Button variant="ghost" size="icon-sm" onClick={onClose} aria-label="Hide workspace panel" data-slot="workspace-panel-collapse" className="size-7 text-muted-foreground-2 hover:text-foreground" />}
        >
          <PanelRightClose className="size-[15px]" strokeWidth={1.6} />
        </TooltipTrigger>
        <TooltipContent side="bottom">Hide panel</TooltipContent>
      </Tooltip>
    </div>
  );
}
