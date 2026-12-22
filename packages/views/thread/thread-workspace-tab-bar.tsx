import * as React from "react";
import {
  Check,
  FileDiff,
  FolderTree,
  Globe,
  Lock,
  Pencil,
  Plus,
  X,
} from "lucide-react";
import type { BrowserTab, Thread } from "@ton618/core";
import {
  DotGridLoader,
  Input,
  LarkLogo,
  Pressable,
  Skeleton,
  cn,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import type { getThreadStatusMeta } from "../common/format";
import { handleTabActivationKey } from "../common/tab-keys";
import { WorkstreamTitleLarkMark } from "../workstreams";
import { browserTabLabel } from "./browser-workspace";
import { fileIconForName } from "./file-workspace";
import type { DiffChangeStats } from "./thread-metrics";
import type { ThreadWorkspaceState, ThreadWorkspaceTab } from "./workspace-tabs";

export interface ThreadWorkspaceTabBarProps {
  threadId: string | undefined;
  thread: Thread | undefined;
  isBot: boolean;
  isLoading: boolean;
  readOnly: boolean;
  statusMeta: ReturnType<typeof getThreadStatusMeta>;
  /** The thread has a folder to browse, or it isn't known yet. */
  hasFolder: boolean;
  diffStats: DiffChangeStats;
  editingTitle: boolean;
  titleInput: string;
  onTitleInputChange: (value: string) => void;
  onStartTitleEdit: () => void;
  onCommitTitleEdit: () => void;
  onCancelTitleEdit: () => void;
  workspace: ThreadWorkspaceState;
  activeWorkspaceTab: ThreadWorkspaceTab;
  hasSecondaryTabs: boolean;
  isThreadTabActive: boolean;
  showingFilesTab: boolean;
  showingChangesTab: boolean;
  browserTabs: readonly BrowserTab[];
  canOpenBrowser: boolean;
  onSelectTab: (tab: ThreadWorkspaceTab) => void;
  onCloseTab: (tab: Exclude<ThreadWorkspaceTab, { kind: "thread" }>) => void;
  onOpenFilesTab: (opts?: { focusFilter?: boolean }) => void;
  onOpenBrowserTab: () => void;
  onCloseBrowserTab: (tabId: string) => void;
}

export function ThreadWorkspaceTabBar({
  threadId,
  thread,
  isBot,
  isLoading,
  readOnly,
  statusMeta,
  hasFolder,
  diffStats,
  editingTitle,
  titleInput,
  onTitleInputChange,
  onStartTitleEdit,
  onCommitTitleEdit,
  onCancelTitleEdit,
  workspace,
  activeWorkspaceTab,
  hasSecondaryTabs,
  isThreadTabActive,
  showingFilesTab,
  showingChangesTab,
  browserTabs,
  canOpenBrowser,
  onSelectTab,
  onCloseTab,
  onOpenFilesTab,
  onOpenBrowserTab,
  onCloseBrowserTab,
}: ThreadWorkspaceTabBarProps): React.JSX.Element {
  if (editingTitle) {
    return (
      <form
        onSubmit={(e) => {
          e.preventDefault();
          onCommitTitleEdit();
        }}
        className="flex items-center gap-1"
      >
        <Input
          type="text"
          value={titleInput}
          onChange={(e) => onTitleInputChange(e.target.value)}
          onBlur={onCommitTitleEdit}
          onKeyDown={(e) => {
            if (e.key === "Escape") onCancelTitleEdit();
          }}
          autoFocus
          className="h-7 w-64 rounded-md border border-ring bg-field-bg px-2 py-0 text-label font-medium text-foreground outline-none focus-visible:ring-0"
        />
        <Pressable
          type="submit"
          aria-label="Save title"
          className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-success hover:bg-secondary"
        >
          <Check className="size-3.5" />
        </Pressable>
        <Pressable
          type="button"
          onClick={onCancelTitleEdit}
          aria-label="Cancel rename"
          className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-secondary"
        >
          <X className="size-3.5" />
        </Pressable>
      </form>
    );
  }

  return (
    <div
      role="tablist"
      aria-label="Thread workspace tabs"
      data-slot="thread-workspace-tabs"
      className="no-scrollbar flex min-w-0 items-center gap-1 overflow-x-auto py-0.5"
    >
      {/* Permanent Thread tab */}
      <Pressable
        type="button"
        role="tab"
        aria-selected={isThreadTabActive}
        onClick={() => {
          if (!isThreadTabActive && threadId) {
            onSelectTab({ kind: "thread" });
          } else {
            onStartTitleEdit();
          }
        }}
        title={
          isThreadTabActive
            ? "Click to rename thread"
            : "Switch back to thread conversation"
        }
        className={cn(
          "group/title flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-left transition-colors outline-none",
          hasSecondaryTabs
            ? isThreadTabActive
              ? "border-[0.5px] border-border-2 bg-card text-caption text-foreground"
              : "border-[0.5px] border-transparent text-caption text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground"
            : "-ml-1.5 text-label hover:bg-secondary",
        )}
      >
        {isBot ? (
          // Bot: 18px avatar with the status dot as a bottom-right badge. The
          // slot is fixed so loading → loaded never shifts the title.
          <span
            data-slot="bot-header-avatar"
            className="relative grid size-[18px] shrink-0 place-items-center"
          >
            {thread || !isLoading ? (
              <CaptainAvatar
                avatar={thread?.captainAvatar}
                name={thread?.title || "Bot"}
                seed={thread?.id ?? threadId}
                size={18}
              />
            ) : (
              <Skeleton className="size-[18px] rounded-[4px]" />
            )}
            {statusMeta.tone === "working" ? (
              // Working: the pixel loader in a small plate, like the sidebar's bot row
              <span
                data-slot="thread-header-working"
                className="absolute -right-1 -bottom-1 grid size-3 place-items-center rounded-[3px] bg-panel text-foreground/80"
              >
                <DotGridLoader size={8} label="Working" />
              </span>
            ) : (
              <span
                aria-hidden="true"
                className={cn(
                  "absolute -right-[3px] -bottom-[3px] size-[7px] rounded-full ring-[1.5px] ring-panel",
                  statusMeta.dotClass,
                )}
              />
            )}
          </span>
        ) : (
          // Fixed slot: the dot at rest, the pixel loader while working (TON-138)
          <span className="grid size-2.5 shrink-0 place-items-center">
            {statusMeta.tone === "working" ? (
              <span
                data-slot="thread-header-working"
                className="grid place-items-center text-foreground/75"
              >
                <DotGridLoader size={10} label="Working" />
              </span>
            ) : (
              <span className={cn("size-2 rounded-full", statusMeta.dotClass)} />
            )}
          </span>
        )}
        {thread?.visibility === "private" && (
          <Lock
            aria-label="Private thread (only you and its editors can see it)"
            className="size-3 shrink-0 text-muted-foreground-2"
          />
        )}
        {readOnly && (
          <span
            data-slot="thread-view-only-chip"
            title="You can view this thread but not change it"
            className="inline-flex shrink-0 items-center rounded-sm bg-secondary/80 px-1 py-px text-[10.5px] font-medium text-muted-foreground-1"
          >
            View only
          </span>
        )}
        {thread?.integrationBotId && (
          <span
            data-slot="integration-thread-chip"
            title="A Lark conversation, answered by its captain off the main chat"
            className="inline-flex shrink-0 items-center gap-1 rounded-sm bg-secondary/80 px-1 py-px text-[10.5px] font-medium text-muted-foreground-1"
          >
            <LarkLogo size={10} />
            Lark
          </span>
        )}
        <span
          key={thread?.title ?? "loading"}
          className={cn(
            "animate-crossfade-in truncate font-medium",
            hasSecondaryTabs
              ? "max-w-[180px] sm:max-w-[220px]"
              : "max-w-[240px] sm:max-w-[360px]",
            isThreadTabActive ? "text-foreground" : "text-muted-foreground-1",
          )}
        >
          {thread?.title || (isLoading ? "Loading…" : "Thread")}
        </span>
        <WorkstreamTitleLarkMark thread={thread} />
        {/* Always rendered (fades only) so switching tabs never changes this tab's width. */}
        <Pencil
          aria-hidden="true"
          className={cn(
            "size-3 shrink-0 text-muted-foreground-3 opacity-0 transition-opacity",
            isThreadTabActive && "group-hover/title:opacity-100",
          )}
        />
      </Pressable>

      {/* Files browser tab */}
      {workspace.filesTabOpen && threadId && (
        <div
          role="tab"
          tabIndex={0}
          aria-selected={showingFilesTab}
          data-slot="workspace-tab-files"
          onClick={() => onSelectTab({ kind: "files" })}
          onAuxClick={(e) => {
            if (e.button === 1) {
              e.preventDefault();
              onCloseTab({ kind: "files" });
            }
          }}
          onKeyDown={(e) =>
            handleTabActivationKey(e, () => onSelectTab({ kind: "files" }))
          }
          className={cn(
            "group/tab inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] px-2 text-caption transition-colors outline-none",
            showingFilesTab
              ? "border-border-2 bg-card text-foreground"
              : "border-transparent text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground",
          )}
        >
          <FolderTree className="size-3.5 shrink-0 opacity-80" />
          <span>Files</span>
          <Pressable
            type="button"
            aria-label="Close Files tab"
            onClick={(e) => {
              e.stopPropagation();
              onCloseTab({ kind: "files" });
            }}
            className={cn(
              "-mr-0.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary hover:text-foreground",
              showingFilesTab
                ? "opacity-75 hover:opacity-100"
                : "opacity-0 group-hover/tab:opacity-75 hover:opacity-100! focus-visible:opacity-100",
            )}
          >
            <X className="size-3" />
          </Pressable>
        </div>
      )}

      {/* Open File tabs (`docker-compose.yml ×`, etc.) */}
      {threadId &&
        workspace.openFilePaths.map((filePath) => {
          const isActive =
            activeWorkspaceTab.kind === "file" &&
            activeWorkspaceTab.path === filePath;
          const fileName = filePath.split("/").pop() ?? filePath;
          return (
            <div
              key={filePath}
              role="tab"
              tabIndex={0}
              aria-selected={isActive}
              title={filePath}
              data-slot="workspace-tab-file"
              onClick={() => onSelectTab({ kind: "file", path: filePath })}
              onAuxClick={(e) => {
                if (e.button === 1) {
                  e.preventDefault();
                  onCloseTab({ kind: "file", path: filePath });
                }
              }}
              onKeyDown={(e) =>
                handleTabActivationKey(e, () =>
                  onSelectTab({ kind: "file", path: filePath }),
                )
              }
              className={cn(
                "group/tab inline-flex h-7 w-[168px] shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] pr-1 pl-2 text-caption transition-colors outline-none",
                isActive
                  ? "border-border-2 bg-card text-foreground"
                  : "border-transparent text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground",
              )}
            >
              {fileIconForName(fileName, "size-3.5")}
              <span className="min-w-0 flex-1 truncate">{fileName}</span>
              <Pressable
                type="button"
                aria-label={`Close ${fileName}`}
                onClick={(e) => {
                  e.stopPropagation();
                  onCloseTab({ kind: "file", path: filePath });
                }}
                className={cn(
                  "-mr-0.5 inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary hover:text-foreground",
                  isActive
                    ? "opacity-75 hover:opacity-100"
                    : "opacity-0 group-hover/tab:opacity-75 hover:opacity-100! focus-visible:opacity-100",
                )}
              >
                <X className="size-3" />
              </Pressable>
            </div>
          );
        })}

      {/* Changes review tab */}
      {workspace.changesTabOpen && threadId && (
        <div
          role="tab"
          tabIndex={0}
          aria-selected={showingChangesTab}
          data-slot="workspace-tab-changes"
          onClick={() => onSelectTab({ kind: "changes" })}
          onAuxClick={(e) => {
            if (e.button === 1) {
              e.preventDefault();
              onCloseTab({ kind: "changes" });
            }
          }}
          onKeyDown={(e) =>
            handleTabActivationKey(e, () => onSelectTab({ kind: "changes" }))
          }
          className={cn(
            "group/tab inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] px-2 text-caption transition-colors outline-none",
            showingChangesTab
              ? "border-border-2 bg-card text-foreground"
              : "border-transparent text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground",
          )}
        >
          <FileDiff className="size-3.5 shrink-0 opacity-80" />
          <span>Changes</span>
          {diffStats.fileCount > 0 && (
            <span className="font-mono text-[11px] text-muted-foreground-3 tabular-nums">
              {diffStats.fileCount}
            </span>
          )}
          <Pressable
            type="button"
            aria-label="Close Changes tab"
            onClick={(e) => {
              e.stopPropagation();
              onCloseTab({ kind: "changes" });
            }}
            className={cn(
              "-mr-0.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary hover:text-foreground",
              showingChangesTab
                ? "opacity-75 hover:opacity-100"
                : "opacity-0 group-hover/tab:opacity-75 hover:opacity-100! focus-visible:opacity-100",
            )}
          >
            <X className="size-3" />
          </Pressable>
        </div>
      )}

      {/* Browser tabs of this thread (user tabs and ones agents opened with `ton browser`) */}
      {threadId &&
        browserTabs.map((browserTab) => {
          const isActive =
            activeWorkspaceTab.kind === "browser" &&
            activeWorkspaceTab.tabId === browserTab.tabId;
          const label = browserTabLabel(browserTab);
          return (
            <div
              key={browserTab.tabId}
              role="tab"
              tabIndex={0}
              aria-selected={isActive}
              title={`${label}\n${browserTab.url}`}
              data-slot="workspace-tab-browser"
              onClick={() =>
                onSelectTab({ kind: "browser", tabId: browserTab.tabId })
              }
              onAuxClick={(e) => {
                if (e.button === 1) {
                  e.preventDefault();
                  onCloseBrowserTab(browserTab.tabId);
                }
              }}
              onKeyDown={(e) =>
                handleTabActivationKey(e, () =>
                  onSelectTab({ kind: "browser", tabId: browserTab.tabId }),
                )
              }
              className={cn(
                "group/tab inline-flex h-7 w-[168px] shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] pr-1 pl-2 text-caption transition-colors outline-none",
                isActive
                  ? "border-border-2 bg-card text-foreground"
                  : "border-transparent text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground",
              )}
            >
              <Globe
                className={cn(
                  "size-3.5 shrink-0 opacity-80",
                  browserTab.loading && "animate-pulse",
                )}
              />
              <span className="min-w-0 flex-1 truncate">{label}</span>
              <Pressable
                type="button"
                aria-label={`Close browser tab ${label}`}
                onClick={(e) => {
                  e.stopPropagation();
                  onCloseBrowserTab(browserTab.tabId);
                }}
                className={cn(
                  "-mr-0.5 inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary hover:text-foreground",
                  isActive
                    ? "opacity-75 hover:opacity-100"
                    : "opacity-0 group-hover/tab:opacity-75 hover:opacity-100! focus-visible:opacity-100",
                )}
              >
                <X className="size-3" />
              </Pressable>
            </div>
          );
        })}

      {/* `+ Browser`: open a browser tab for this thread */}
      {canOpenBrowser && (
        <Pressable
          type="button"
          aria-label="New browser tab"
          title="New browser tab"
          data-slot="workspace-new-browser-tab"
          onClick={onOpenBrowserTab}
          className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 text-caption text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <Plus className="size-3" />
          <Globe className="size-3.5" />
          {!hasSecondaryTabs && <span>Browser</span>}
        </Pressable>
      )}

      {/* Quick `+` tab button to browse & open another file */}
      {hasSecondaryTabs && threadId && thread?.targetId && hasFolder && (
        <Pressable
          type="button"
          aria-label="Open another file"
          title="Browse files"
          onClick={() => onOpenFilesTab({ focusFilter: true })}
          className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <Plus className="size-3.5" />
        </Pressable>
      )}
    </div>
  );
}
