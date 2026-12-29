import * as React from "react";
import { isCaptainRefusal, useBotFiles, useDriveFolders, type BrowserTab, type Thread, type ThreadFolder } from "@ton618/core";
import { ErrorBoundary } from "@ton618/ui";
import { CaptainDriveTab, DriveFilePreviewPane } from "../drive";
import { DiffDocument } from "../files/diff-document";
import { DocumentFrame } from "../files/document-frame";
import { DocumentHeader } from "../files/document-header";
import { FilesBrowser } from "../files/files-browser";
import { HomeDocument } from "../files/home-document";
import { dropHomeDrafts } from "../files/home-drafts";
import { BrowserWorkspaceView, type BrowserWorkspace } from "../thread/browser-workspace";
import { driveCaptainId } from "../thread/thread-images";
import { FileViewerColumn } from "../thread/workspace-file-viewer";
import { NoFolderState } from "../thread/workspace-files-availability";
import { pathInFolder } from "../thread/workspace-files-state";
import { parseBrowserPageTabId, parseDocumentTabId, type DocumentKind } from "./document-tab-ids";
import { getWorkspacePanelStore, type WorkspacePanelDefaults, type WorkspacePanelTabId, type WorkspacePanelThreadState } from "./workspace-panel-store";

export interface PanelBrowser {
  workspace: BrowserWorkspace;
  /** The pages of this thread. */
  tabs: readonly BrowserTab[];
  close: (tabId: string) => void;
}

export interface PanelDocumentTabsProps {
  threadId: string;
  thread?: Thread;
  folder: ThreadFolder;
  isBot: boolean;
  canEdit: boolean;
  defaults: WorkspacePanelDefaults;
  activeTab: WorkspacePanelTabId;
  state: WorkspacePanelThreadState;
  browser?: PanelBrowser;
  onReferenceInChat?: (reference: string) => void;
}

/** Files, Drive, and the tabs that show one file, its changes or a page of the browser (TON-623). */
export function PanelDocumentTabs({ threadId, thread, folder, isBot, canEdit, defaults, activeTab, state, browser, onReferenceInChat }: PanelDocumentTabsProps): React.JSX.Element | null {
  const open = React.useCallback((kind: DocumentKind, path: string, keep = false) => getWorkspacePanelStore().openDocument(threadId, kind, path, { keep }, defaults), [threadId, defaults]);
  const moved = React.useCallback((from: string, to: string | null) => getWorkspacePanelStore().moveDocuments(threadId, "drive", from, to), [threadId]);
  const projectShown = React.useCallback(() => getWorkspacePanelStore().folderShown(threadId, "files"), [threadId]);
  const driveShown = React.useCallback(() => getWorkspacePanelStore().folderShown(threadId, "drive"), [threadId]);

  // A Drive that is refused is refused as a whole, whoever read it: no name of its files stays in the strip.
  const captainId = driveCaptainId(thread) ?? threadId;
  const [drive] = useDriveFolders(captainId, [""], { enabled: false });
  const refused = isCaptainRefusal(drive?.error);
  React.useLayoutEffect(() => { if (refused) moved("", null); }, [refused, moved]);
  // The same for the captain's home, with what was typed into its files.
  const homeRefused = isCaptainRefusal(useBotFiles(isBot ? threadId : undefined, { enabled: false }).error);
  React.useLayoutEffect(() => {
    if (!homeRefused) return;
    getWorkspacePanelStore().moveDocuments(threadId, "home", "", null);
    dropHomeDrafts(threadId);
  }, [homeRefused, threadId]);

  const pageId = parseBrowserPageTabId(activeTab);
  if (pageId) return browser ? <BrowserWorkspaceView key={pageId} threadId={threadId} tabId={pageId} workspace={browser.workspace} /> : null;

  const doc = parseDocumentTabId(activeTab);
  // In a list the file that was looked at last is marked, as long as it is open.
  const last = state.recentDocuments?.find((tab) => state.openTabs.includes(tab));
  const selected = doc ?? (last ? parseDocumentTabId(last) : null);

  if (activeTab === "drive" && isBot) {
    return (
      <CaptainDriveTab
        key={threadId} captainId={threadId} canEdit={canEdit} selected={selected?.kind === "drive" ? selected.path : null}
        showFolder={state.focusedDrivePath} onFolderShown={driveShown} onOpen={(path, keep) => open("drive", path, keep)} onMoved={moved}
      />
    );
  }
  if (activeTab !== "files" && !doc) return null;
  const files = (
    <FilesBrowser
      key={threadId} threadId={threadId} thread={thread} folder={folder} isBot={isBot} selected={selected}
      showFolder={state.focusedWorkspaceDir} onFolderShown={projectShown} onOpen={open} onMoved={moved}
    />
  );
  if (!doc) return <div data-slot="workspace-files-tab" className="flex min-h-0 flex-1 flex-col">{files}</div>;

  const showFolder = (root: "files" | "drive") => (path: string) => getWorkspacePanelStore().openFolder(threadId, root, path, defaults);
  const rootName = folder.cwd?.split(/[\\/]/).filter(Boolean).pop() || "Files";
  const { kind, path } = doc;
  const viewer = () => {
    switch (kind) {
      case "drive":
        return <DriveFilePreviewPane captainId={captainId} path={path} rootName={isBot ? thread?.title || "Drive" : "Drive"} canEdit={isBot && canEdit} onFolder={showFolder(isBot ? "drive" : "files")} onOpenPath={(next) => open("drive", next)} onMoved={moved} />;
      case "home":
        return <HomeDocument botId={threadId} path={path} onFolder={() => showFolder("files")("")} onKeep={() => getWorkspacePanelStore().keepTab(threadId, activeTab)} />;
      case "diff":
        return <DiffDocument targetId={thread?.targetId} folder={folder} path={pathInFolder(path, folder.cwd)} rootName={rootName} onFolder={showFolder("files")} onOpenFile={() => open("file", path)} />;
      case "file":
        if (folder.byServer && !folder.cwd && !folder.isLoading && !folder.error) return <><DocumentHeader root={rootName} path={path} /><NoFolderState folder={folder} /></>;
        return <FileViewerColumn targetId={thread?.targetId} folder={folder} filePath={pathInFolder(path, folder.cwd)} rootName={rootName} onFolder={showFolder("files")} onOpenChanges={() => open("diff", path)} onReferenceInChat={onReferenceInChat} />;
    }
  };
  return (
    <DocumentFrame tree={files} shown={activeTab} onKeep={() => getWorkspacePanelStore().keepTab(threadId, activeTab)}>
      <ErrorBoundary key={`${threadId}:${activeTab}`} resetKeys={[activeTab]} title="Couldn't show this file">{viewer()}</ErrorBoundary>
    </DocumentFrame>
  );
}
