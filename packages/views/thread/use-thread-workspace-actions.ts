import * as React from "react";
import { useSearchParams } from "react-router-dom";
import {
  newId,
  useApi,
  useComposerStore,
  useCreateSideThread,
  useDeleteThread,
  useShellStore,
  useThreadStreamStore,
  useUpdateThread,
  type HarnessId,
  type Issue,
  type ModelCatalogEntry,
  type PermissionMode,
  type Thread,
  type TurnAttachment,
  type EffortLevel,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { captainRoutePath, useNavigation } from "../navigation";
import {
  getWorkspacePanelStore,
  sideChatUploadAttachments,
  type WorkspacePanelDefaults,
} from "../workspace-panel";
import {
  threadBrowserTabs,
  useBrowserWorkspace,
} from "./browser-workspace";
import { useDraftParam } from "./use-draft-param";
import {
  DEFAULT_THREAD_WORKSPACE,
  useThreadWorkspaceStore,
} from "./workspace-tabs";

export interface UseThreadWorkspaceActionsParams {
  threadId: string | undefined;
  thread: Thread | undefined;
  isBot: boolean;
  readOnly: boolean;
  effectiveCwd: string | undefined;
  filesCwd: string | undefined;
  panelDefaults: WorkspacePanelDefaults;
  attachments: readonly TurnAttachment[];
  subagentPanelActive: boolean;
  openWorkspacePanel: () => void;
  closeRightPanel: () => void;
  restoreToComposer: (text: string, restoredAttachments?: TurnAttachment[]) => void;
}

export function useThreadWorkspaceActions({
  threadId,
  thread,
  isBot,
  readOnly,
  effectiveCwd,
  filesCwd,
  panelDefaults,
  attachments,
  subagentPanelActive,
  openWorkspacePanel,
  closeRightPanel,
  restoreToComposer,
}: UseThreadWorkspaceActionsParams) {
  const api = useApi();
  const nav = useNavigation();
  const updateThread = useUpdateThread();
  const deleteThread = useDeleteThread();
  const createSideThread = useCreateSideThread();

  const setDraft = useComposerStore((s) => s.setDraft);
  const clearDraft = useComposerStore((s) => s.clearDraft);
  const setHarness = useComposerStore((s) => s.setHarness);
  const setModel = useComposerStore((s) => s.setModel);
  const setEffort = useComposerStore((s) => s.setEffort);
  const setPlanMode = useComposerStore((s) => s.setPlanMode);
  const setPermissionMode = useComposerStore((s) => s.setPermissionMode);
  const removeAttachment = useComposerStore((s) => s.removeAttachment);

  const [editingTitle, setEditingTitle] = React.useState(false);
  const [titleInput, setTitleInput] = React.useState("");
  const [focusedDiffFile, setFocusedDiffFile] = React.useState<string | null>(
    null,
  );
  const [filesInitialDir, setFilesInitialDir] = React.useState<string | null>(
    null,
  );
  const [filesInitialDirNonce, setFilesInitialDirNonce] = React.useState(0);

  const workspace = useThreadWorkspaceStore((s) =>
    threadId ? (s.byThread[threadId] ?? DEFAULT_THREAD_WORKSPACE) : DEFAULT_THREAD_WORKSPACE,
  );
  const setActiveWorkspaceTab = useThreadWorkspaceStore((s) => s.setActiveTab);
  const openFilesTab = useThreadWorkspaceStore((s) => s.openFilesTab);
  const toggleFilesTab = useThreadWorkspaceStore((s) => s.toggleFilesTab);
  const openChangesTab = useThreadWorkspaceStore((s) => s.openChangesTab);
  const toggleChangesTab = useThreadWorkspaceStore((s) => s.toggleChangesTab);
  const openFileTab = useThreadWorkspaceStore((s) => s.openFileTab);
  const closeWorkspaceTab = useThreadWorkspaceStore((s) => s.closeTab);
  const reconcileBrowserTabs = useThreadWorkspaceStore(
    (s) => s.reconcileBrowserTabs,
  );

  const browserWorkspace = useBrowserWorkspace();
  const browserTabs = React.useMemo(
    () => threadBrowserTabs(browserWorkspace.tabs, threadId),
    [browserWorkspace.tabs, threadId],
  );
  // A tab closed elsewhere (agent `ton browser close`, another window): move off it.
  React.useEffect(() => {
    if (!threadId || !browserWorkspace.loaded) return;
    reconcileBrowserTabs(
      threadId,
      browserTabs.map((t) => t.tabId),
    );
  }, [threadId, browserWorkspace.loaded, browserTabs, reconcileBrowserTabs]);

  const handleOpenBrowserTab = React.useCallback(() => {
    if (!threadId) return;
    void browserWorkspace.open(threadId).then(
      (tab) => {
        if (tab) setActiveWorkspaceTab(threadId, { kind: "browser", tabId: tab.tabId });
      },
      (err: unknown) =>
        toast.error(err instanceof Error ? err.message : String(err)),
    );
  }, [browserWorkspace, setActiveWorkspaceTab, threadId]);

  const handleCloseBrowserTab = React.useCallback(
    (tabId: string) => {
      if (!threadId) return;
      closeWorkspaceTab(threadId, { kind: "browser", tabId });
      void browserWorkspace
        .close(tabId)
        .catch((err: unknown) =>
          toast.error(err instanceof Error ? err.message : String(err)),
        );
    },
    [browserWorkspace, closeWorkspaceTab, threadId],
  );

  const startTitleEdit = () => {
    if (!thread || readOnly) return;
    setTitleInput(thread.title);
    setEditingTitle(true);
  };

  const commitTitleEdit = () => {
    if (!thread) {
      setEditingTitle(false);
      return;
    }
    const next = titleInput.trim();
    setEditingTitle(false);
    if (!next || next === thread.title) return;
    updateThread.mutate(
      { id: thread.id, patch: { title: next } },
      { onError: (err) => toast.error(err.message) },
    );
  };

  const handleSelectModel = (entry: ModelCatalogEntry) => {
    setModel(entry.key, entry.routeId);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { modelKey: entry.key, routeId: entry.routeId },
      });
    }
  };

  const handleHarnessChange = (nextHarness: HarnessId) => {
    setHarness(nextHarness);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { harness: nextHarness },
      });
    }
  };

  const handleEffortChange = (nextEffort: EffortLevel) => {
    setEffort(nextEffort);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { effort: nextEffort },
      });
    }
  };

  const handlePlanModeChange = (nextPlanMode: boolean) => {
    setPlanMode(nextPlanMode);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { planMode: nextPlanMode },
      });
    }
  };

  const handlePermissionModeChange = (nextMode: PermissionMode) => {
    setPermissionMode(nextMode);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { permissionMode: nextMode },
      });
    }
  };

  // `/side <question>` (or its `/btw` alias), the panel's "New side thread": open a side thread
  // (TON-163) in a panel tab, with the question as its first message. A side thread's own
  // composer also lands here, so `/side` inside one opens a sibling.
  const creatingSideRef = React.useRef(false);
  const handleSide = React.useCallback(
    (question?: string, fromMainComposer = true) => {
      if (!threadId || creatingSideRef.current) return;
      const trimmed = (question ?? "").trim();
      // Images pasted into the main composer go with the side question, not the next turn.
      const sideAttachments =
        fromMainComposer && trimmed ? sideChatUploadAttachments(attachments) : [];
      creatingSideRef.current = true;
      if (fromMainComposer && trimmed) {
        clearDraft(threadId);
        for (const att of sideAttachments) removeAttachment(att.id, threadId);
      }
      openWorkspacePanel();
      createSideThread.mutate(
        {
          threadId,
          input: {
            message: trimmed || undefined,
            attachments: sideAttachments.length > 0 ? sideAttachments : undefined,
          },
        },
        {
          onSuccess: (side) => {
            creatingSideRef.current = false;
            if (trimmed || sideAttachments.length > 0) {
              // The question shows at once while the detail loads (optimistic, CLAUDE.md).
              useThreadStreamStore.getState().addOptimisticTurn(side.id, {
                id: `optimistic-${newId()}`,
                threadId: side.id,
                userMessage: trimmed,
                attachments: sideAttachments.length > 0 ? sideAttachments : undefined,
                harness: side.harness,
                modelKey: side.modelKey,
                routeId: side.routeId,
                effort: side.effort,
                planMode: false,
                status: "running",
                startedAt: new Date().toISOString(),
              });
            }
            getWorkspacePanelStore().openSideTab(threadId, side.id, panelDefaults);
          },
          onError: (err) => {
            creatingSideRef.current = false;
            if (fromMainComposer && trimmed) {
              restoreToComposer(
                `/side ${trimmed}`,
                sideAttachments.length > 0 ? sideAttachments : undefined,
              );
            }
            toast.error(`Couldn't open a side thread: ${err.message}`);
          },
        },
      );
    },
    [
      threadId,
      panelDefaults,
      openWorkspacePanel,
      clearDraft,
      attachments,
      removeAttachment,
      createSideThread,
      restoreToComposer,
    ],
  );

  const handleOpenDiff = React.useCallback(
    (filePath?: string) => {
      if (!threadId) return;
      if (filePath) setFocusedDiffFile(filePath);
      if (useShellStore.getState().rightPanel?.kind === "subagent") {
        closeRightPanel();
      }
      openChangesTab(threadId);
    },
    [threadId, closeRightPanel, openChangesTab],
  );

  const handleToggleDiff = () => {
    if (!threadId) return;
    if (subagentPanelActive) {
      closeRightPanel();
      openChangesTab(threadId);
      return;
    }
    toggleChangesTab(threadId);
  };

  const handleToggleFileTree = () => {
    if (!threadId) return;
    if (subagentPanelActive) {
      closeRightPanel();
    }
    toggleFilesTab(threadId);
  };

  const handleSelectIssue = React.useCallback(
    (issue: Issue) => {
      if (!threadId) return;
      getWorkspacePanelStore().openIssueTab(threadId, issue.id, panelDefaults);
      openWorkspacePanel();
    },
    [threadId, panelDefaults, openWorkspacePanel],
  );

  // Deep link: /captains/:id?issue=TON-3 or /workstreams/:id?issue=TON-3 (the issue tab's "Copy link") opens that issue tab once.
  // The code is resolved to the issue id first so the tab dedupes with list clicks (which
  // open `issue:<id>`); if the lookup fails the tab opens by the raw code. The param is
  // cleared only after the lookup settles: clearing re-runs this effect, whose cleanup
  // aborts an in-flight lookup (also on thread switch, so no tab opens on the wrong bot).
  const [searchParams, setSearchParams] = useSearchParams();
  const issueParam = searchParams.get("issue");

  // `?draft=<text>` (e.g. an outcome's "Edit in chat") seeds this thread's composer once.
  useDraftParam(threadId, searchParams, setSearchParams);
  React.useEffect(() => {
    if (!threadId || !issueParam) return;
    const ref = issueParam.trim();
    const clearParam = () =>
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.delete("issue");
          return next;
        },
        { replace: true },
      );
    if (!ref) {
      clearParam();
      return;
    }
    const controller = new AbortController();
    api
      .getIssue(ref, controller.signal)
      .then(
        (detail) => ({ id: detail.issue.id, code: detail.issue.code }),
        () => ref,
      )
      .then((resolved) => {
        if (controller.signal.aborted) return;
        getWorkspacePanelStore().openIssueTab(threadId, resolved, panelDefaults);
        openWorkspacePanel();
        clearParam();
      });
    return () => controller.abort();
  }, [api, threadId, issueParam, panelDefaults, openWorkspacePanel, setSearchParams]);

  const handleOpenFile = React.useCallback(
    (rawPath: string, opts?: { isDir?: boolean }) => {
      if (!threadId) return;
      let clean = rawPath
        .trim()
        .replace(/^file:\/\//i, "")
        .replace(/\\/g, "/");
      const botHome = thread?.botHome?.replace(/\/+$/, "");
      if (isBot && !opts?.isDir) {
        let botRel: string | null = null;
        if (botHome && clean.startsWith(`${botHome}/`)) {
          botRel = clean.slice(botHome.length + 1);
        } else {
          const stripped = clean.replace(/^\.\/+/, "");
          if (
            /^(?:SOUL\.md|CREW\.md|NOTES\.md|MEMORY\.md|AGENTS\.md|CLAUDE\.md|(?:memory|reports|renders)\/.+)$/i.test(
              stripped,
            )
          ) {
            botRel = stripped;
          }
        }
        if (botRel) {
          getWorkspacePanelStore().openBotFile(threadId, botRel, panelDefaults);
          openWorkspacePanel();
          return;
        }
      }
      const filesRoot = filesCwd?.replace(/\/+$/, "");
      const cwdRoot = effectiveCwd?.replace(/\/+$/, "");
      if (filesRoot && clean.startsWith(`${filesRoot}/`)) {
        clean = clean.slice(filesRoot.length + 1);
      } else if (cwdRoot && clean.startsWith(`${cwdRoot}/`)) {
        clean = clean.slice(cwdRoot.length + 1);
      }
      clean = clean.replace(/^\.\/+/, "");
      if (!clean) return;
      if (opts?.isDir || clean.endsWith("/")) {
        const dirPath = clean.replace(/\/+$/, "");
        setFilesInitialDir(dirPath);
        setFilesInitialDirNonce((n) => n + 1);
        openFilesTab(threadId);
        return;
      }
      openFileTab(threadId, clean);
    },
    [
      threadId,
      thread?.botHome,
      isBot,
      effectiveCwd,
      filesCwd,
      panelDefaults,
      openWorkspacePanel,
      openFilesTab,
      openFileTab,
    ],
  );

  const handleReferenceInChat = React.useCallback(
    (reference: string) => {
      if (!threadId) return;
      const currentDraft = useComposerStore.getState().draftsByThread[threadId] ?? "";
      const nextDraft = currentDraft.trim()
        ? `${currentDraft.trimEnd()} ${reference} `
        : `${reference} `;
      setDraft(threadId, nextDraft);
      setActiveWorkspaceTab(threadId, { kind: "thread" });
      toast.success(`Added ${reference} to composer`);
    },
    [threadId, setDraft, setActiveWorkspaceTab],
  );

  const handlePinToggle = () => {
    if (!thread) return;
    updateThread.mutate(
      { id: thread.id, patch: { pinned: !thread.pinned } },
      {
        onSuccess: () =>
          toast.success(thread.pinned ? "Unpinned thread" : "Pinned thread"),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handlePromoteToCaptain = () => {
    if (!thread) return;
    updateThread.mutate(
      { id: thread.id, patch: { isCaptain: true } },
      {
        onSuccess: () => {
          toast.success("Promoted thread to Bot");
          nav.push(captainRoutePath({ id: thread.id, captainKind: thread.captainKind }));
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleArchiveToggle = () => {
    if (!thread) return;
    const nextArchived = !thread.archived;
    updateThread.mutate(
      { id: thread.id, patch: { archived: nextArchived } },
      {
        onSuccess: () => {
          toast.success(nextArchived ? "Thread archived" : "Thread unarchived");
          if (nextArchived) nav.push("/new");
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleDeleteThread = () => {
    if (!thread) return;
    deleteThread.mutate(thread.id, {
      onSuccess: () => {
        toast.success("Thread deleted");
        nav.push("/new");
      },
      onError: (err) => toast.error(err.message),
    });
  };

  const activeWorkspaceTab = workspace.activeTab;
  const hasSecondaryTabs =
    workspace.filesTabOpen ||
    workspace.changesTabOpen ||
    workspace.openFilePaths.length > 0 ||
    browserTabs.length > 0;
  const canOpenBrowser = Boolean(
    threadId && (browserWorkspace.live || browserWorkspace.hostConnected),
  );
  const showingBrowserTab =
    activeWorkspaceTab.kind === "browser" &&
    browserTabs.some(
      (t) =>
        activeWorkspaceTab.kind === "browser" &&
        t.tabId === activeWorkspaceTab.tabId,
    );
  const showingFilesTab = activeWorkspaceTab.kind === "files";
  const showingFileTab = activeWorkspaceTab.kind === "file";
  const showingChangesTab = activeWorkspaceTab.kind === "changes";
  const isThreadTabActive = activeWorkspaceTab.kind === "thread";

  return {
    editingTitle,
    setEditingTitle,
    titleInput,
    setTitleInput,
    startTitleEdit,
    commitTitleEdit,
    focusedDiffFile,
    setFocusedDiffFile,
    filesInitialDir,
    filesInitialDirNonce,
    workspace,
    setActiveWorkspaceTab,
    openFilesTab,
    openFileTab,
    closeWorkspaceTab,
    browserWorkspace,
    browserTabs,
    canOpenBrowser,
    handleOpenBrowserTab,
    handleCloseBrowserTab,
    activeWorkspaceTab,
    hasSecondaryTabs,
    showingBrowserTab,
    showingFilesTab,
    showingFileTab,
    showingChangesTab,
    isThreadTabActive,
    handleSelectModel,
    handleHarnessChange,
    handleEffortChange,
    handlePlanModeChange,
    handlePermissionModeChange,
    handleSide,
    handleOpenDiff,
    handleToggleDiff,
    handleToggleFileTree,
    handleSelectIssue,
    handleOpenFile,
    handleReferenceInChat,
    handlePinToggle,
    handlePromoteToCaptain,
    handleArchiveToggle,
    handleDeleteThread,
  };
}
