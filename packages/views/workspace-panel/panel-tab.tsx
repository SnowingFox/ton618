import * as React from "react";
import { useSortable } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { FileDiff, Globe, Monitor, SquareTerminal, X } from "lucide-react";
import type { BrowserTab } from "@ton618/core";
import { Button, DotGridLoader, Pressable, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { FileName } from "../common/file-name";
import { TreeItemIcon } from "../files/tree-item-icon";
import { parentOf } from "../files/tree-rows-model";
import { browserTabLabel } from "../thread/browser-workspace";
import { documentName, parseBrowserPageTabId, parseDocumentTabId, type DocumentRef } from "./document-tab-ids";
import { isDesktopTabId, parseFlowTabId, parseIssueTabId, parseSideTabId } from "./panel-tab-ids";
import { TAB_META } from "./panel-tab-meta";
import { parsePreviewTabId } from "./preview-tab-ids";
import { deriveShellTabLabel } from "./shell-model";
import { parseShellTabId } from "./shell-tab-ids";
import { isLegacySideChatId } from "./side-chat-store";
import { useThreadTabTitle } from "./thread-tab";
import { FlowTabLabel, IssueTabLabel, PreviewTabLabel, SideTabLabel } from "./workspace-panel-tab-labels";
import type { WorkspacePanelTab, WorkspacePanelTabId } from "./workspace-panel-store";

/** Only Overview stands still: it is always the first, and has no way to close it (TON-320). */
export const PINNED_TAB: WorkspacePanelTabId = "overview";

const ICON = "size-3.5 shrink-0";

export interface PanelTabProps {
  tab: WorkspacePanelTabId;
  threadId: string;
  selected: boolean;
  /** The one that Tab reaches. */
  tabStop: boolean;
  /** The next document takes its place. */
  preview: boolean;
  /** Another open file has the same name: its folder tells them apart. */
  ambiguous: boolean;
  browserTab?: BrowserTab;
  count?: number;
  shellTooltip?: string;
  onSelect: () => void;
  onClose: () => void;
  onKeep: () => void;
  onKeyDown: (event: React.KeyboardEvent<HTMLElement>) => void;
  onIssueResolved: (from: string, id: string) => void;
}

/** What a tab is called, for its Close button and its menu. */
export function panelTabName(tab: WorkspacePanelTabId, browserTab?: BrowserTab): string {
  const doc = parseDocumentTabId(tab);
  if (doc) return documentName(doc.path);
  const shell = parseShellTabId(tab);
  if (shell) return deriveShellTabLabel(shell.instance);
  if (parseBrowserPageTabId(tab)) return browserTab ? browserTabLabel(browserTab) : "Browser";
  if (isDesktopTabId(tab)) return "Desktop";
  if (parsePreviewTabId(tab)) return "Preview";
  return TAB_META[tab as WorkspacePanelTab]?.label ?? parseIssueTabId(tab) ?? parseFlowTabId(tab) ?? (parseSideTabId(tab) ? "Side thread" : "Tab");
}

function Label({ icon, children }: { icon: React.ReactNode; children: React.ReactNode }) {
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      {icon}
      <span data-slot="wtab-label" className="min-w-0 truncate whitespace-nowrap">{children}</span>
    </span>
  );
}

function DocumentLabel({ doc, ambiguous }: { doc: DocumentRef; ambiguous: boolean }) {
  const name = documentName(doc.path);
  const folder = documentName(parentOf(doc.path));
  return (
    <Tooltip>
      <TooltipTrigger
        delay={500}
        render={
          <span className="flex min-w-0 items-center gap-1.5">
            {doc.kind === "diff" ? <FileDiff aria-hidden="true" strokeWidth={1.6} className={ICON} /> : <TreeItemIcon name={name} className="text-current" />}
            <span data-slot="wtab-label" className="flex min-w-0 items-baseline whitespace-nowrap">
              <FileName name={name} />
              {ambiguous && folder && <span className="ml-1.5 max-w-20 shrink-0 truncate text-[11.5px] text-muted-foreground-3">{folder}</span>}
            </span>
          </span>
        }
      />
      <TooltipContent side="bottom" sideOffset={8} className="max-w-80 break-all">{doc.path}</TooltipContent>
    </Tooltip>
  );
}

function TabLabel({ tab, threadId, ambiguous, browserTab, shellTooltip, onIssueResolved }: PanelTabProps): React.JSX.Element {
  const doc = parseDocumentTabId(tab);
  if (doc) return <DocumentLabel doc={doc} ambiguous={ambiguous} />;
  const issue = parseIssueTabId(tab);
  if (issue) return <IssueTabLabel issueIdOrCode={issue} onResolved={onIssueResolved} />;
  const side = parseSideTabId(tab);
  if (side) return <SideTabLabel threadId={threadId} sideId={side} />;
  const flow = parseFlowTabId(tab);
  if (flow) return <FlowTabLabel flowIdOrCode={flow} />;
  const preview = parsePreviewTabId(tab);
  if (preview) return <PreviewTabLabel previewId={preview} />;
  const name = panelTabName(tab, browserTab);
  if (parseShellTabId(tab)) return <span title={shellTooltip} className="flex min-w-0"><Label icon={<SquareTerminal aria-hidden="true" strokeWidth={1.6} className={ICON} />}>{name}</Label></span>;
  if (isDesktopTabId(tab)) return <Label icon={<Monitor aria-hidden="true" strokeWidth={1.6} className={ICON} />}>{name}</Label>;
  if (parseBrowserPageTabId(tab)) {
    return <span title={browserTab?.url} className="flex min-w-0"><Label icon={browserTab?.loading ? <DotGridLoader size={12} label="Loading page" /> : <Globe aria-hidden="true" strokeWidth={1.6} className={ICON} />}>{name}</Label></span>;
  }
  const { Icon } = TAB_META[tab as WorkspacePanelTab];
  return <Label icon={<Icon aria-hidden="true" strokeWidth={1.6} className={ICON} />}>{name}</Label>;
}

interface CloseButtonProps {
  name: string;
  selected: boolean;
  tabStop: boolean;
  onClose: () => void;
}

function CloseButton({ name, selected, tabStop, onClose }: CloseButtonProps) {
  return (
    <Button
      variant="ghost"
      size="icon-xs"
      tabIndex={tabStop ? 0 : -1}
      aria-label={`Close ${name} tab`}
      onClick={(e) => { e.stopPropagation(); onClose(); }}
      onDoubleClick={(e) => e.stopPropagation()}
      className={cn(
        "absolute right-1 size-5 rounded-[4px] border-0 p-0 text-muted-foreground-2 opacity-0 transition-opacity duration-100 hover:bg-secondary-hover hover:text-foreground group-hover/wtab:opacity-100 group-has-[:focus-visible]/wtab:opacity-100 [&_svg:not([class*='size-'])]:size-3",
        selected ? "pointer-coarse:opacity-100" : "pointer-coarse:hidden",
      )}
    >
      <X strokeWidth={1.75} />
    </Button>
  );
}

function ThreadCloseButton({ threadId, ...props }: Omit<CloseButtonProps, "name"> & { threadId: string }) {
  return <CloseButton name={useThreadTabTitle(threadId)} {...props} />;
}

/**
 * One tab. It is as wide as its icon and name. The × lies over the end of the name, which fades
 * under it, so nothing moves when it shows (TON-623).
 */
export function PanelTab(props: PanelTabProps): React.JSX.Element {
  const { tab, selected, tabStop, preview, browserTab, count, onSelect, onClose, onKeep, onKeyDown } = props;
  const closable = tab !== PINNED_TAB;
  const { setNodeRef, listeners, transform, transition, isDragging } = useSortable({ id: tab, disabled: !closable });
  const side = parseSideTabId(tab);
  const sideThread = side && !isLegacySideChatId(side) ? side : null;
  const close = { selected, tabStop, onClose };
  return (
    <div
      ref={setNodeRef}
      role="presentation"
      data-tab={tab}
      data-preview={preview || undefined}
      style={{ transform: CSS.Translate.toString(transform && { ...transform, y: 0 }), transition }}
      onMouseDown={(e) => {
        // A middle press would start the browser's own scrolling.
        if (e.button === 1) e.preventDefault();
      }}
      onAuxClick={(e) => {
        if (e.button !== 1 || !closable) return;
        e.preventDefault();
        onClose();
      }}
      onDoubleClick={preview ? onKeep : undefined}
      className={cn(
        "group/wtab relative flex h-7 max-w-60 shrink-0 items-center rounded-md text-[12.5px] transition-colors duration-100",
        selected ? "bg-secondary text-foreground" : "text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
        (preview || tab === "new") && "italic",
        isDragging && "z-10 bg-secondary-hover text-foreground",
      )}
    >
      <Pressable
        role="tab"
        aria-selected={selected}
        aria-keyshortcuts={closable ? "Delete" : undefined}
        tabIndex={tabStop ? 0 : -1}
        onClick={onSelect}
        onKeyDown={onKeyDown}
        {...listeners}
        className={cn("flex h-full min-w-0 items-center gap-1.5 rounded-md px-2 text-left focus-visible:ring-1 focus-visible:ring-ring focus-visible:ring-inset", closable && selected && "pointer-coarse:pr-7")}
      >
        <span
          className={cn(
            "flex min-w-0 items-center gap-1.5",
            closable && "pointer-fine:group-hover/wtab:[mask-image:linear-gradient(to_right,black_calc(100%-32px),transparent_calc(100%-16px))] group-has-[:focus-visible]/wtab:[mask-image:linear-gradient(to_right,black_calc(100%-32px),transparent_calc(100%-16px))]",
          )}
        >
          <TabLabel {...props} />
          {Boolean(count) && <span className="shrink-0 text-[11px] text-muted-foreground-2 tabular-nums">{count}</span>}
        </span>
      </Pressable>
      {closable && (sideThread ? <ThreadCloseButton threadId={sideThread} {...close} /> : <CloseButton name={panelTabName(tab, browserTab)} {...close} />)}
    </div>
  );
}
