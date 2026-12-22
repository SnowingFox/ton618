import * as React from "react";
import {
  BookMarked,
  Bot,
  CalendarClock,
  Check,
  ChevronLeft,
  CircleDot,
  Cloud,
  FileDiff,
  FolderTree,
  GitFork,
  GitPullRequest,
  Globe,
  HardDrive,
  LayoutGrid,
  Maximize2,
  Minimize2,
  Monitor,
  PanelRightClose,
  Play,
  Plug,
  Plus,
  Settings2,
  SquareTerminal,
  Target,
  Workflow,
  X,
} from "lucide-react";
import { useWakeMachine, type MachineDetail } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuHint,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
  MENU_ROW_CLASS,
  SlideIndicator,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  prefersReducedMotion,
  toast,
  type SideSheetPresentation,
} from "@ton618/ui";
import {
  isMachineAsleep,
  machineStatusMeta,
  resolveDisplayStatus,
} from "../machines/machine-model";
import { handleTabArrowKey } from "../common/tab-keys";
import {
  panelAddMenuGroups,
  type PanelAddMenuPage,
} from "./panel-add-menu-model";
import { deriveShellTabLabel } from "./shell-model";
import { isLegacySideChatId } from "./side-chat-store";
import { ThreadTabClose } from "./thread-tab";
import {
  FlowTabLabel,
  IssueTabLabel,
  PreviewTabLabel,
  SideTabLabel,
} from "./workspace-panel-tab-labels";
import {
  isDesktopTabId,
  isFlowTabId,
  isIssueTabId,
  isPreviewTabId,
  isShellTabId,
  isSideTabId,
  parseDesktopTabId,
  parseFlowTabId,
  parseIssueTabId,
  parsePreviewTabId,
  parseShellTabId,
  parseSideTabId,
  type ShellTabId,
  type WorkspacePanelTab,
  type WorkspacePanelTabId,
} from "./workspace-panel-store";

export const TAB_META: Record<
  WorkspacePanelTab,
  {
    label: string;
    Icon: React.ComponentType<{ className?: string }>;
  }
> = {
  overview: { label: "Overview", Icon: LayoutGrid },
  flows: { label: "Flows", Icon: Workflow },
  outcomes: { label: "Outcomes", Icon: Target },
  issues: { label: "Issues", Icon: CircleDot },
  drive: { label: "Drive", Icon: HardDrive },
  memory: { label: "Memory", Icon: BookMarked },
  integrations: { label: "Integrations", Icon: Plug },
  automations: { label: "Automations", Icon: CalendarClock },
  files: { label: "Files", Icon: FolderTree },
  setup: { label: "Setup", Icon: Settings2 },
  changes: { label: "Changes", Icon: FileDiff },
  prs: { label: "Pull requests", Icon: GitPullRequest },
  subagent: { label: "Subagent", Icon: Bot },
};

const BROWSER_MENU_META = { label: "Browser", Icon: Globe };
const PREVIEW_MENU_META = { label: "Preview", Icon: Globe };
const SHELL_MENU_META = { label: "Shell", Icon: SquareTerminal };
const DESKTOP_MENU_META = { label: "Desktop", Icon: Monitor };

/** Only Overview is pinned and cannot be closed from the strip (TON-320). */
const PINNED_TAB: WorkspacePanelTab = "overview";

/** Space kept beside a tab scrolled into view, so it clears the strip's edge fade. */
const TAB_SCROLL_MARGIN = 24;

export interface WorkspacePanelTabBarProps {
  threadId: string;
  isBot: boolean;
  isWorkstream?: boolean;
  isFullscreen: boolean;
  presentation: SideSheetPresentation;
  visibleTabs: readonly WorkspacePanelTabId[];
  activeTab: WorkspacePanelTabId;
  activeDesktopId: string | null;
  desktopExpanded: boolean;
  onToggleDesktopExpanded: () => void;
  openIssueCount: number;
  integrationAttention: number;
  subagentCount: number;
  openPRCount: number;
  changedCount: number;
  hasCheckout: boolean;
  browserAvailable: boolean;
  shellAvailable: boolean;
  desktopAvailable: boolean;
  previewCount?: number;
  shellTooltips: Readonly<Record<string, string>>;
  boundMachine?: MachineDetail;
  onSelectTab: (tab: WorkspacePanelTabId) => void;
  onCloseTab: (tab: WorkspacePanelTabId) => void;
  onIssueTabResolved: (from: string, id: string) => void;
  onOpenMenuPage: (id: PanelAddMenuPage) => void;
  onNewSideThread?: () => void;
  onClose: () => void;
}

/**
 * Right-pane tab strip + grouped `+` menu (UI-REVIEW B):
 * - Consistent anatomy on every tab: 12px icon + truncated label + × on hover (closable tabs).
 * - Never collapses Integrations (or any other tab) to icon-only; overflows cleanly with scroll + edge fade.
 * - `+` menu grouped with hairline separators: New side thread | Views (Issues/Files/PRs/Drive/…) | Machine (Shell/Desktop).
 */
export function WorkspacePanelTabBar({
  threadId,
  isBot,
  isWorkstream = false,
  isFullscreen,
  presentation,
  visibleTabs,
  activeTab,
  activeDesktopId,
  desktopExpanded,
  onToggleDesktopExpanded,
  openIssueCount,
  integrationAttention,
  subagentCount,
  openPRCount,
  changedCount,
  hasCheckout,
  browserAvailable,
  shellAvailable,
  desktopAvailable,
  previewCount = 0,
  shellTooltips,
  boundMachine,
  onSelectTab,
  onCloseTab,
  onIssueTabResolved,
  onOpenMenuPage,
  onNewSideThread,
  onClose,
}: WorkspacePanelTabBarProps): React.JSX.Element {
  const [menuOpen, setMenuOpen] = React.useState(false);
  const stripRef = React.useRef<HTMLDivElement>(null);
  const wakeMachine = useWakeMachine();

  const rovingTab = visibleTabs.includes(activeTab) ? activeTab : visibleTabs[0];
  const boundMachineStatus = boundMachine ? resolveDisplayStatus(boundMachine) : undefined;
  const boundMachineMeta = boundMachine ? machineStatusMeta(boundMachine) : undefined;

  const menuGroups = panelAddMenuGroups({
    isBot,
    isWorkstream,
    visibleTabs,
    openIssueCount,
    integrationAttention,
    subagentCount,
    openPRCount,
    changedCount,
    hasCheckout,
    browserAvailable,
    shellAvailable,
    desktopAvailable,
    previewCount,
  });

  // Keep the selected tab scrolled inside the strip's visible bounds (clearing the edge fade).
  React.useLayoutEffect(() => {
    const strip = stripRef.current;
    if (!strip || strip.scrollWidth <= strip.clientWidth) return;
    const el = strip.querySelector<HTMLElement>(`[data-indicator-key="${CSS.escape(activeTab)}"]`);
    if (!el) return;
    const left = el.offsetLeft - TAB_SCROLL_MARGIN;
    const right = el.offsetLeft + el.offsetWidth + TAB_SCROLL_MARGIN - strip.clientWidth;
    const target = left < strip.scrollLeft ? left : right > strip.scrollLeft ? right : null;
    if (target === null) return;
    strip.scrollTo({
      left: Math.max(0, target),
      behavior: prefersReducedMotion() ? "auto" : "smooth",
    });
  }, [activeTab, visibleTabs.length, visibleTabs.indexOf(activeTab)]);

  const handleOpenPage = (id: PanelAddMenuPage) => {
    setMenuOpen(false);
    onOpenMenuPage(id);
  };

  return (
    <div
      data-slot="workspace-panel-tabbar"
      className="@container/wtabs flex h-11 shrink-0 items-center gap-1 border-b-[0.5px] border-border-1 px-2"
    >
      {isFullscreen && (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          onClick={onClose}
          aria-label="Back to thread"
          className="size-7 rounded-md text-muted-foreground-1 hover:text-foreground"
        >
          <ChevronLeft className="size-4" />
        </Button>
      )}

      <div className="flex min-w-0 flex-1 items-center gap-1">
        <div
          ref={stripRef}
          role="tablist"
          aria-label="Workspace views"
          data-slot="workspace-panel-strip"
          className="no-scrollbar scroll-fade-x relative flex min-w-0 items-center gap-1 overflow-x-auto [--scroll-fade-ramp:24px] @max-[440px]/wtabs:gap-0.5"
        >
          {/* One plate slides to the selected tab instead of each tab swapping its fill (TON-161). */}
          <SlideIndicator
            activeKey={activeTab}
            className="inset-y-0 my-auto h-7 rounded-md bg-secondary shadow-[inset_0_0_0_0.5px_var(--border-2)]"
          />
          {visibleTabs.map((tab) => {
            const issueRef = isIssueTabId(tab) ? parseIssueTabId(tab) : null;
            const sideRef = isSideTabId(tab) ? parseSideTabId(tab) : null;
            const flowRef = isFlowTabId(tab) ? parseFlowTabId(tab) : null;
            const shellRef = isShellTabId(tab) ? parseShellTabId(tab) : null;
            const desktopRef = isDesktopTabId(tab) ? parseDesktopTabId(tab) : null;
            const previewRef = isPreviewTabId(tab) ? parsePreviewTabId(tab) : null;
            const meta =
              issueRef || sideRef || flowRef || shellRef || desktopRef || previewRef
                ? null
                : TAB_META[tab as WorkspacePanelTab];
            if (!issueRef && !sideRef && !flowRef && !shellRef && !desktopRef && !previewRef && !meta) return null;

            const shellKey = `${threadId}:${tab as ShellTabId}`;
            const shellLabel = shellRef ? deriveShellTabLabel(shellRef.instance) : null;
            const shellTooltip = shellRef ? (shellTooltips[shellKey] ?? shellLabel ?? "Shell") : null;
            const label =
              meta?.label ??
              issueRef ??
              flowRef ??
              shellLabel ??
              (desktopRef ? "Desktop" : previewRef ? "Preview" : sideRef ? "Side thread" : "Tab");
            const selected = activeTab === tab;
            const closeable = tab !== PINNED_TAB;
            const showIssueCount = tab === "issues" && openIssueCount > 0;
            const showIntegrationCount = tab === "integrations" && integrationAttention > 0;
            const iconClass = cn(
              "size-3 shrink-0 transition-colors",
              selected ? "text-foreground/80" : "text-muted-foreground-2",
            );

            return (
              <div
                key={tab}
                role="presentation"
                data-tab={tab}
                data-indicator-key={tab}
                className={cn(
                  "group/wtab relative flex h-7 shrink-0 items-center gap-1 rounded-md text-[12px] font-medium transition-colors duration-fast ease-out-quint",
                  closeable
                    ? "pl-2 pr-1 @max-[440px]/wtabs:pl-1.5"
                    : "px-2 @max-[440px]/wtabs:px-1.5",
                  selected
                    ? "text-foreground"
                    : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
                )}
              >
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  role="tab"
                  aria-selected={selected}
                  tabIndex={tab === rovingTab ? 0 : -1}
                  onClick={() => onSelectTab(tab)}
                  onKeyDown={handleTabArrowKey}
                  className="h-full gap-1.5 rounded-none border-0 bg-transparent px-0 text-[12px] font-medium text-inherit hover:bg-transparent hover:text-inherit active:brightness-100 [&_svg:not([class*='size-'])]:size-3"
                >
                  {issueRef ? (
                    <IssueTabLabel issueIdOrCode={issueRef} onResolved={onIssueTabResolved} />
                  ) : sideRef ? (
                    <SideTabLabel threadId={threadId} sideId={sideRef} />
                  ) : flowRef ? (
                    <FlowTabLabel flowIdOrCode={flowRef} />
                  ) : shellRef ? (
                    <span
                      className="flex max-w-[150px] items-center gap-1.5"
                      title={shellTooltip ?? "Shell"}
                    >
                      <SquareTerminal className={iconClass} aria-hidden="true" />
                      <span
                        data-slot="wtab-label"
                        className="max-w-[140px] truncate whitespace-nowrap"
                      >
                        {shellLabel}
                      </span>
                    </span>
                  ) : desktopRef ? (
                    <span className="flex items-center gap-1.5">
                      <Monitor className={iconClass} aria-hidden="true" />
                      <span
                        data-slot="wtab-label"
                        className="max-w-[140px] truncate whitespace-nowrap"
                      >
                        Desktop
                      </span>
                    </span>
                  ) : previewRef ? (
                    <PreviewTabLabel previewId={previewRef} />
                  ) : (
                    <>
                      {meta && <meta.Icon className={iconClass} aria-hidden="true" />}
                      <span
                        data-slot="wtab-label"
                        className="max-w-[140px] truncate whitespace-nowrap"
                      >
                        {label}
                      </span>
                    </>
                  )}
                  {showIssueCount && (
                    <span className="rounded-sm bg-card/80 px-1 py-px text-[10px] leading-none text-muted-foreground-2 tabular-nums">
                      {openIssueCount}
                    </span>
                  )}
                  {showIntegrationCount && (
                    <span className="rounded-sm bg-card/80 px-1 py-px text-[10px] leading-none text-muted-foreground-2 tabular-nums">
                      {integrationAttention}
                    </span>
                  )}
                </Button>
                {sideRef && !isLegacySideChatId(sideRef) ? (
                  <ThreadTabClose threadId={sideRef} selected={selected} onClose={() => onCloseTab(tab)} />
                ) : closeable && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={`Close ${label} tab`}
                    onClick={(e) => {
                      e.stopPropagation();
                      onCloseTab(tab);
                    }}
                    className={cn(
                      "size-4 rounded-sm border-0 p-0 text-muted-foreground-3 transition-opacity duration-fast hover:bg-secondary-hover hover:text-foreground [&_svg:not([class*='size-'])]:size-2.5",
                      selected
                        ? "opacity-75 hover:opacity-100"
                        : "opacity-0 group-hover/wtab:opacity-100 focus-visible:opacity-100",
                    )}
                  >
                    <X />
                  </Button>
                )}
              </div>
            );
          })}
        </div>

        {/* `+`: grouped menu with quiet separators (New side thread | Views | Machine). */}
        <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label="Open panel view"
                title="Open view"
                data-slot="workspace-panel-add"
                className="size-7 rounded-md text-muted-foreground-2 hover:bg-secondary/60 hover:text-foreground"
              />
            }
          >
            <Plus className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent
            side="bottom"
            align="start"
            className="w-56"
            data-slot="workspace-panel-add-menu"
          >
            {onNewSideThread && (
              <>
                <DropdownMenuItem
                  data-group="side-thread"
                  onClick={() => {
                    setMenuOpen(false);
                    onNewSideThread();
                  }}
                >
                  <GitFork aria-hidden />
                  <span className="min-w-0 flex-1 truncate">New side thread</span>
                  <DropdownMenuShortcut className="font-mono text-[11px]">/side</DropdownMenuShortcut>
                </DropdownMenuItem>
                {menuGroups.length > 0 && <DropdownMenuSeparator />}
              </>
            )}

            {menuGroups.map((group, groupIndex) => (
              <React.Fragment key={group.id}>
                {groupIndex > 0 && <DropdownMenuSeparator data-group-separator={group.id} />}
                {group.entries.map((entry) => {
                  const meta =
                    entry.id === "browser"
                      ? BROWSER_MENU_META
                      : entry.id === "preview"
                        ? PREVIEW_MENU_META
                        : entry.id === "shell"
                          ? SHELL_MENU_META
                          : entry.id === "desktop"
                            ? DESKTOP_MENU_META
                            : TAB_META[entry.id];
                  const Icon = meta.Icon;
                  return (
                    <DropdownMenuItem
                      key={entry.id}
                      data-page={entry.id}
                      data-group={group.id}
                      data-open={entry.open ? "true" : undefined}
                      onClick={() => handleOpenPage(entry.id)}
                    >
                      <Icon aria-hidden />
                      <span className="min-w-0 flex-1 truncate">
                        {entry.id === "subagent" ? "Subagents" : meta.label}
                      </span>
                      {entry.count !== undefined && (
                        <DropdownMenuShortcut>{entry.count}</DropdownMenuShortcut>
                      )}
                      {entry.open && (
                        <Check
                          data-slot="wtab-menu-open"
                          className="size-3.5 shrink-0 text-muted-foreground-2"
                          aria-hidden
                        />
                      )}
                    </DropdownMenuItem>
                  );
                })}
              </React.Fragment>
            ))}

            {boundMachine && boundMachineMeta && boundMachineStatus && (
              <>
                <DropdownMenuSeparator />
                <div className={MENU_ROW_CLASS} onClick={(e) => e.stopPropagation()}>
                  <Cloud aria-hidden />
                  <span className="min-w-0 flex-1 truncate">{boundMachine.name}</span>
                  {isMachineAsleep(boundMachineStatus) || boundMachineStatus === "error" ? (
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      disabled={wakeMachine.isPending}
                      onClick={() => {
                        wakeMachine.mutate(boundMachine.id, {
                          onSuccess: () => toast.success(`Waking ${boundMachine.name}`),
                          onError: (err) => toast.error(err.message),
                        });
                      }}
                      className="ml-auto h-6 gap-1 px-1.5 text-caption [&_svg:not([class*='size-'])]:size-2.5"
                    >
                      <Play className="fill-current" />
                      Wake
                    </Button>
                  ) : (
                    <DropdownMenuHint className="flex items-center gap-1.5">
                      {boundMachineStatus === "waking" || boundMachineStatus === "starting" ? (
                        <DotGridLoader size={8} label={boundMachineMeta.label} />
                      ) : (
                        <span
                          className={cn("size-1.5 shrink-0 rounded-full", boundMachineMeta.dotClass)}
                        />
                      )}
                      {boundMachineMeta.label}
                    </DropdownMenuHint>
                  )}
                </div>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {/* Expand/restore button for Desktop tab when docked */}
      {activeDesktopId && presentation === "docked" && (
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                onClick={onToggleDesktopExpanded}
                aria-label={desktopExpanded ? "Restore panel width" : "Expand desktop"}
                data-slot="workspace-panel-expand"
                className="size-7 rounded-md text-muted-foreground-2 hover:text-foreground"
              />
            }
          >
            {desktopExpanded ? (
              <Minimize2 className="size-3.5" />
            ) : (
              <Maximize2 className="size-3.5" />
            )}
          </TooltipTrigger>
          <TooltipContent side="bottom">
            {desktopExpanded ? "Exit full screen" : "Full screen"}
          </TooltipContent>
        </Tooltip>
      )}

      {/* Collapse button */}
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              onClick={onClose}
              aria-label="Hide workspace panel"
              data-slot="workspace-panel-collapse"
              className="size-7 rounded-md text-muted-foreground-2 hover:text-foreground"
            />
          }
        >
          <PanelRightClose className="size-4" />
        </TooltipTrigger>
        <TooltipContent side="bottom">Hide panel</TooltipContent>
      </Tooltip>
    </div>
  );
}
