import * as React from "react";
import {
  ChevronLeft,
  List,
  Maximize2,
  Minimize2,
  Plus,
  X,
} from "lucide-react";
import {
  useThreadPRs,
  type QuestionBlock,
  type ThreadStreamState,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  ErrorBoundary,
  Pressable,
  SideSheet,
  SideSheetBody,
  SideSheetClose,
  SubagentStatusIndicator,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  formatCompactTokens,
  type SideSheetPresentation,
} from "@ton618/ui";
import { SubagentConversation } from "./subagent-conversation";
import {
  SubagentOverview,
  flattenSubagentTree,
  resolveTaskStatus,
} from "./subagent-pane-overview";
import {
  collapseSubagentLineages,
  describePaneTab,
  resolvePaneEntry,
} from "./subagent-view-model";
import {
  collectThreadTasks,
  getSubagentDisplayName,
  getTaskTokens,
  type ThreadTaskEntry,
} from "./transcript-model";

export interface SubagentSideViewProps {
  threadId: string;
  taskId: string;
  /** @deprecated No longer shown; kept so callers need not change. */
  threadTitle?: string;
  harness?: string;
  activeQuestion?: QuestionBlock | null;
  stream: ThreadStreamState | undefined;
  onSelectTask?: (taskId: string) => void;
  onClose: () => void;
  onOpenDiff?: (filePath?: string) => void;
  /** Docked beside the transcript, over it (tablets), or full screen (phones). */
  presentation?: SideSheetPresentation;
  /** The thread runs on a cloud machine. */
  isCloud?: boolean;
  /** Embedded inside WorkspacePanel: omits the redundant outer SideSheet and subagent tab bar. */
  embedded?: boolean;
}

type ActivePaneTab = { kind: "overview" } | { kind: "task"; taskId: string };

/**
 * Two-pane subagent inspector:
 * - Header tab strip: `≡ Overview` + opened subagent tabs (italic while running) + `+`
 * - Right-aligned token total + maximize toggle + close
 * - Full conversation rendering inside each subagent tab + Overview directory
 */
export function SubagentSideView({
  threadId,
  taskId,
  harness,
  activeQuestion,
  stream,
  onSelectTask,
  onClose,
  onOpenDiff,
  presentation = "docked",
  isCloud = false,
  embedded = false,
}: SubagentSideViewProps): React.JSX.Element {
  const prsQuery = useThreadPRs(threadId);
  const repoPRs = prsQuery.data?.pullRequests;
  const allSubagents = React.useMemo(
    () =>
      collapseSubagentLineages(
        collectThreadTasks(stream).filter((e) => e.task.kind === "subagent"),
      ),
    [stream],
  );
  const treeSubagents = React.useMemo(
    () => flattenSubagentTree(allSubagents),
    [allSubagents],
  );

  const [openTabIds, setOpenTabIds] = React.useState<string[]>(() =>
    taskId ? [taskId] : [],
  );
  const [activeTab, setActiveTab] = React.useState<ActivePaneTab>(() =>
    taskId ? { kind: "task", taskId } : { kind: "overview" },
  );
  const [expanded, setExpanded] = React.useState(false);

  const indexByBlockId = React.useMemo(() => {
    const map = new Map<string, number>();
    allSubagents.forEach((entry, index) => map.set(entry.blockId, index));
    return map;
  }, [allSubagents]);

  // Tabs resolve through every id a task is known by (tool call id, native id,
  // twin aliases, or resumed runs of the same agent), from any turn. A task the
  // stream drops for a moment keeps its last known copy instead of vanishing.
  const lastKnownRef = React.useRef(new Map<string, ThreadTaskEntry>());
  const resolveTab = React.useCallback(
    (id: string) => {
      const hit = resolvePaneEntry(allSubagents, id, lastKnownRef.current);
      if (hit && !hit.stale) lastKnownRef.current.set(id, hit.entry);
      return hit
        ? { ...hit, index: indexByBlockId.get(hit.entry.blockId) ?? 0 }
        : null;
    },
    [allSubagents, indexByBlockId],
  );

  const resolveTabRef = React.useRef(resolveTab);
  resolveTabRef.current = resolveTab;
  const openTabIdsRef = React.useRef(openTabIds);
  openTabIdsRef.current = openTabIds;

  const findOpenLineageTab = React.useCallback((id: string): string | undefined => {
    const prev = openTabIdsRef.current;
    if (prev.includes(id)) return id;
    const incomingBlockId = resolveTabRef.current(id)?.entry.blockId;
    if (!incomingBlockId) return undefined;
    return prev.find(
      (existingId) =>
        resolveTabRef.current(existingId)?.entry.blockId === incomingBlockId,
    );
  }, []);

  // Sync whenever the caller selects a subagent card from the transcript; if a
  // tab for the same logical subagent (e.g. pre-resume run) is already open,
  // focus it instead of creating a duplicate tab.
  React.useEffect(() => {
    if (!taskId) return;
    const existing = findOpenLineageTab(taskId);
    if (existing) {
      setActiveTab({ kind: "task", taskId: existing });
      return;
    }
    setOpenTabIds((prev) => (prev.includes(taskId) ? prev : [...prev, taskId]));
    setActiveTab({ kind: "task", taskId });
  }, [taskId, findOpenLineageTab]);

  // Tokens for the open subagent (or all of them on Overview)
  const headerTokens = React.useMemo(() => {
    if (activeTab.kind === "task") {
      const hit = resolveTab(activeTab.taskId);
      return hit ? (getTaskTokens(hit.entry.task) ?? 0) : 0;
    }
    return allSubagents.reduce((sum, e) => sum + (getTaskTokens(e.task) ?? 0), 0);
  }, [activeTab, resolveTab, allSubagents]);

  const openTaskTab = React.useCallback(
    (id: string) => {
      const existing = findOpenLineageTab(id);
      if (existing) {
        setActiveTab({ kind: "task", taskId: existing });
        onSelectTask?.(id);
        return;
      }
      setOpenTabIds((prev) => (prev.includes(id) ? prev : [...prev, id]));
      setActiveTab({ kind: "task", taskId: id });
      onSelectTask?.(id);
    },
    [onSelectTask, findOpenLineageTab],
  );

  const closeTaskTab = (id: string) => {
    setOpenTabIds((prev) => {
      const next = prev.filter((item) => item !== id);
      if (activeTab.kind === "task" && activeTab.taskId === id) {
        const fallback = next[next.length - 1];
        setActiveTab(
          fallback ? { kind: "task", taskId: fallback } : { kind: "overview" },
        );
      }
      return next;
    });
  };

  const activeEntryInfo =
    activeTab.kind === "task" ? resolveTab(activeTab.taskId) : null;
  const openBlockIds = new Set(
    openTabIds.flatMap((id) => {
      const hit = resolveTab(id);
      return hit ? [hit.entry.blockId] : [];
    }),
  );
  const closedSubagents = allSubagents.filter((e) => !openBlockIds.has(e.blockId));
  const isFullscreen = presentation === "fullscreen";

  const innerContent = (
    <ErrorBoundary
      resetKeys={[
        threadId,
        activeTab.kind === "task" ? activeTab.taskId : "overview",
      ]}
      title="Couldn't show this subagent"
      description="Something went wrong rendering its transcript."
    >
      {/* Two-pane tab header (omitted when embedded inside WorkspacePanel's own tab bar) */}
      {!embedded && (
        <div
          data-slot="subagent-tab-bar"
          className="relative z-10 flex h-11 shrink-0 items-center gap-1 bg-panel px-2"
        >
          {isFullscreen && (
            <Pressable
              type="button"
              onClick={onClose}
              aria-label="Back to thread"
              className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground"
            >
              <ChevronLeft className="size-4" />
            </Pressable>
          )}

          <div
            role="tablist"
            aria-label="Subagent tabs"
            className="no-scrollbar flex min-w-0 flex-1 items-center gap-1 overflow-x-auto"
          >
            <Pressable
              type="button"
              role="tab"
              aria-selected={activeTab.kind === "overview"}
              onClick={() => setActiveTab({ kind: "overview" })}
              className={cn(
                "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-[12px] font-medium outline-none transition-colors",
                activeTab.kind === "overview"
                  ? "bg-secondary text-foreground"
                  : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
              )}
            >
              <List className="size-3.5 shrink-0" />
              <span>Overview</span>
            </Pressable>

            {openTabIds.map((id) => {
              const info = resolveTab(id);
              const label = info
                ? getSubagentDisplayName(info.entry.task, info.index)
                : "Subagent";
              const status = info
                ? resolveTaskStatus(info.entry, stream)
                : "completed";
              const selected =
                activeTab.kind === "task" && activeTab.taskId === id;
              const tooltip = info ? describePaneTab(label, info.entry.task) : label;

              return (
                <div
                  key={id}
                  role="tab"
                  aria-selected={selected}
                  data-status={status}
                  className={cn(
                    "group/subtab relative flex h-7 max-w-[180px] shrink-0 items-center gap-1 rounded-md pl-2 pr-1 text-[12px] font-medium transition-colors",
                    selected
                      ? "bg-secondary text-foreground shadow-[inset_0_0_0_0.5px_var(--border-2)]"
                      : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
                  )}
                >
                  <Pressable
                    type="button"
                    onClick={() => openTaskTab(id)}
                    title={tooltip}
                    className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 outline-none"
                  >
                    <SubagentStatusIndicator status={status} size={11} />
                    <span className="truncate">{label}</span>
                  </Pressable>
                  <Pressable
                    type="button"
                    aria-label={`Close ${label} tab`}
                    onClick={(e) => {
                      e.stopPropagation();
                      closeTaskTab(id);
                    }}
                    className={cn(
                      "inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary-hover hover:text-foreground",
                      selected
                        ? "opacity-75 hover:opacity-100"
                        : "opacity-0 group-hover/subtab:opacity-100 focus-visible:opacity-100",
                    )}
                  >
                    <X className="size-2.5" />
                  </Pressable>
                </div>
              );
            })}

            {allSubagents.length > 0 && (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Pressable
                      type="button"
                      aria-label="Open subagent tab"
                      title="Open subagent tab"
                      className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/60 hover:text-foreground"
                    />
                  }
                >
                  <Plus className="size-3.5" />
                </DropdownMenuTrigger>
                <DropdownMenuContent side="bottom" align="start" className="w-60">
                  {(closedSubagents.length > 0
                    ? treeSubagents.filter((node) => !openBlockIds.has(node.entry.blockId))
                    : treeSubagents
                  ).map(({ entry, depth, numberPath }) => {
                    const label = getSubagentDisplayName(
                      entry.task,
                      indexByBlockId.get(entry.blockId) ?? 0,
                    );
                    const status = resolveTaskStatus(entry, stream);
                    return (
                      <DropdownMenuItem
                        key={entry.blockId}
                        onClick={() => openTaskTab(entry.task.taskId)}
                        style={depth > 0 ? { paddingLeft: 8 + depth * 12 } : undefined}
                      >
                        <SubagentStatusIndicator status={status} />
                        <span className="truncate" title={describePaneTab(label, entry.task)}>
                          {depth > 0 ? `↳ ${numberPath} ${label}` : label}
                        </span>
                      </DropdownMenuItem>
                    );
                  })}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>

          <div className="flex shrink-0 items-center gap-1 pl-1">
            {headerTokens > 0 && (
              <span className="hidden px-1 text-[11.5px] font-medium text-muted-foreground-3 tabular-nums sm:inline">
                {formatCompactTokens(headerTokens)}
              </span>
            )}
            {presentation === "docked" && (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <Pressable
                      type="button"
                      onClick={() => setExpanded((v) => !v)}
                      aria-label={expanded ? "Restore pane width" : "Expand pane"}
                      className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground"
                    />
                  }
                >
                  {expanded ? (
                    <Minimize2 className="size-3.5" />
                  ) : (
                    <Maximize2 className="size-3.5" />
                  )}
                </TooltipTrigger>
                <TooltipContent side="bottom">
                  {expanded ? "Restore width" : "Expand pane"}
                </TooltipContent>
              </Tooltip>
            )}
            <SideSheetClose />
          </div>
        </div>
      )}

      {/* Active tab content */}
      {activeTab.kind === "overview" ? (
        <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
          <div
            aria-hidden="true"
            data-slot="subagent-overview-top-fade"
            className="pointer-events-none absolute inset-x-0 top-0 z-10 h-7 bg-gradient-to-b from-panel from-15% via-panel/70 via-55% to-transparent"
          />
          <SideSheetBody className="px-0 pt-2 pb-0">
            <SubagentOverview
              threadId={threadId}
              harness={harness}
              entries={allSubagents}
              stream={stream}
              repoPRs={repoPRs}
              isCloud={isCloud}
              onOpenTask={openTaskTab}
            />
          </SideSheetBody>
        </div>
      ) : activeEntryInfo ? (
        <SubagentConversation
          // The tab id is stable; the block id changes when a synthesized entry
          // is replaced by its real task block, which would remount the pane
          key={activeTab.kind === "task" ? activeTab.taskId : activeEntryInfo.entry.blockId}
          threadId={threadId}
          harness={harness}
          activeQuestion={activeQuestion}
          entry={activeEntryInfo.entry}
          allEntries={allSubagents}
          index={activeEntryInfo.index}
          stream={stream}
          stale={activeEntryInfo.stale}
          repoPRs={repoPRs}
          isCloud={isCloud}
          onOpenTask={openTaskTab}
          onOpenDiff={onOpenDiff}
        />
      ) : (
        <SideSheetBody>
          <p className="py-10 text-center text-[13px] text-muted-foreground-2">
            This subagent isn't in the loaded thread.
          </p>
          <div className="flex justify-center">
            <Pressable
              type="button"
              onClick={() => setActiveTab({ kind: "overview" })}
              className="h-7 cursor-pointer rounded-md px-2.5 text-[12px] text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
            >
              Back to Overview
            </Pressable>
          </div>
        </SideSheetBody>
      )}
    </ErrorBoundary>
  );

  if (embedded) {
    return (
      <div
        data-slot="subagent-side-view"
        className="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel pt-1.5"
      >
        {innerContent}
      </div>
    );
  }

  return (
    <SideSheet
      onClose={onClose}
      presentation={presentation}
      defaultWidth={520}
      label="Subagents"
      data-slot="subagent-side-view"
      className={cn(
        presentation === "docked" && expanded && "!w-[min(760px,58%)] !max-w-[58%]",
      )}
    >
      {innerContent}
    </SideSheet>
  );
}
