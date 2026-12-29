import * as React from "react";
import { useSearchParams } from "react-router-dom";
import {
  draftAt,
  newId,
  onAnswer,
  returnMessage,
  useApi,
  useComposerStore,
  useCreateSideThread,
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
import { useDeleteAskingAboutSandbox } from "./delete-with-sandbox";
import {
  getWorkspacePanelStore,
  sideChatUploadAttachments,
  type WorkspacePanelDefaults,
} from "../workspace-panel";
import { askForFileSearch } from "../files/file-search-row";
import { browserPageTabId } from "../workspace-panel/document-tab-ids";
import type { PanelBrowser } from "../workspace-panel/panel-document-tabs";
import {
  threadBrowserTabs,
  useBrowserWorkspace,
} from "./browser-workspace";
import { useDraftParam } from "./use-draft-param";
import { pathInFolder } from "./workspace-files-state";

export interface UseThreadWorkspaceActionsParams {
  threadId: string | undefined;
  thread: Thread | undefined;
  isBot: boolean;
  readOnly: boolean;
  effectiveCwd: string | undefined;
  filesCwd: string | undefined;
  panelDefaults: WorkspacePanelDefaults;
  attachments: readonly TurnAttachment[];
  openWorkspacePanel: () => void;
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
  openWorkspacePanel,
}: UseThreadWorkspaceActionsParams) {
  const api = useApi();
  const nav = useNavigation();
  const updateThread = useUpdateThread();
  const deleteThread = useDeleteAskingAboutSandbox("thread");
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
  const browserWorkspace = useBrowserWorkspace();
  const browserTabs = React.useMemo(
    () => threadBrowserTabs(browserWorkspace.tabs, threadId),
    [browserWorkspace.tabs, threadId],
  );
  // The host knows which pages there are: agents open and close some themselves.
  const { loaded: browserLoaded } = browserWorkspace;
  React.useEffect(() => {
    if (!threadId || !browserLoaded) return;
    getWorkspacePanelStore().syncBrowserTabs(threadId, browserTabs.map((t) => browserPageTabId(t.tabId)), panelDefaults);
  }, [threadId, browserLoaded, browserTabs, panelDefaults]);

  const handleOpenBrowserTab = React.useCallback(() => {
    if (!threadId) return;
    void browserWorkspace.open(threadId).then(
      (tab) => {
        if (!tab) return;
        getWorkspacePanelStore().openTab(threadId, browserPageTabId(tab.tabId), panelDefaults);
        openWorkspacePanel();
      },
      (err: unknown) =>
        toast.error(err instanceof Error ? err.message : String(err)),
    );
  }, [browserWorkspace, panelDefaults, openWorkspacePanel, threadId]);

  const panelBrowser = React.useMemo<PanelBrowser>(() => ({
    workspace: browserWorkspace,
    tabs: browserTabs,
    close: (tabId) => void browserWorkspace.close(tabId).catch((err: unknown) => toast.error(err instanceof Error ? err.message : String(err))),
  }), [browserWorkspace, browserTabs]);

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
  // composer also lands here, so `/side` inside one opens a sibling. `composerId` is the thread
  // whose composer asked: its draft is taken here, and a question that fails goes back there.
  const creatingSideRef = React.useRef(false);
  const handleSide = React.useCallback(
    (question = "", composerId?: string) => {
      if (!threadId || creatingSideRef.current) return;
      const written = composerId ? draftAt(useComposerStore.getState(), composerId) : undefined;
      // Images pasted into the main composer go with the side question, not the next turn.
      const sideAttachments =
        composerId === threadId && question ? sideChatUploadAttachments(attachments) : [];
      creatingSideRef.current = true;
      if (composerId && question) {
        clearDraft(composerId);
        for (const att of sideAttachments) removeAttachment(att.id, threadId);
      }
      openWorkspacePanel();
      onAnswer(
        createSideThread.mutateAsync({
          threadId,
          input: {
            message: question || undefined,
            attachments: sideAttachments.length > 0 ? sideAttachments : undefined,
          },
        }),
        {
          onSuccess: (side) => {
            creatingSideRef.current = false;
            if (question || sideAttachments.length > 0) {
              // The question shows at once while the detail loads (optimistic, CLAUDE.md).
              useThreadStreamStore.getState().addOptimisticTurn(side.id, {
                id: `optimistic-${newId()}`,
                threadId: side.id,
                userMessage: question,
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
            if (composerId && written) returnMessage(composerId, written, sideAttachments);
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
    ],
  );

  /** The changes of one file in a tab of its own, or of all files. */
  const handleOpenDiff = React.useCallback(
    (filePath?: string) => {
      if (!threadId) return;
      const store = getWorkspacePanelStore();
      if (filePath) store.openDocument(threadId, "diff", pathInFolder(filePath, effectiveCwd), {}, panelDefaults);
      else store.openTab(threadId, "changes", panelDefaults);
      openWorkspacePanel();
    },
    [threadId, effectiveCwd, panelDefaults, openWorkspacePanel],
  );

  const handleOpenFiles = React.useCallback(() => {
    if (!threadId) return;
    getWorkspacePanelStore().openTab(threadId, "files", panelDefaults);
    openWorkspacePanel();
  }, [threadId, panelDefaults, openWorkspacePanel]);

  // ⌘P finds a file, wherever the caret is on the page.
  React.useEffect(() => {
    if (!threadId) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key.toLowerCase() !== "p" || !(event.metaKey || event.ctrlKey) || event.shiftKey || event.altKey || event.defaultPrevented) return;
      if (event.target instanceof Element && event.target.closest('[role="dialog"], [data-slot="shell-tab"]')) return;
      event.preventDefault();
      handleOpenFiles();
      askForFileSearch(threadId);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [threadId, handleOpenFiles]);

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
          getWorkspacePanelStore().openDocument(threadId, "home", botRel, {}, panelDefaults);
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
        getWorkspacePanelStore().openFolder(threadId, "files", clean, panelDefaults);
      } else getWorkspacePanelStore().openDocument(threadId, "file", clean, {}, panelDefaults);
      openWorkspacePanel();
    },
    [
      threadId,
      thread?.botHome,
      isBot,
      effectiveCwd,
      filesCwd,
      panelDefaults,
      openWorkspacePanel,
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
      toast.success(`Added ${reference} to composer`);
    },
    [threadId, setDraft],
  );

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

  const handleDeleteThread = () => {
    if (!thread) return;
    deleteThread.remove(thread.id, (onPage) => onPage && nav.push("/new"));
  };

  const canOpenBrowser = Boolean(
    threadId && (browserWorkspace.live || browserWorkspace.hostConnected),
  );
  return {
    editingTitle,
    setEditingTitle,
    titleInput,
    setTitleInput,
    startTitleEdit,
    commitTitleEdit,
    canOpenBrowser,
    handleOpenBrowserTab,
    handleSelectModel,
    handleHarnessChange,
    handleEffortChange,
    handlePlanModeChange,
    handlePermissionModeChange,
    handleSide,
    handleOpenDiff,
    handleOpenFiles,
    panelBrowser,
    handleSelectIssue,
    handleOpenFile,
    handleReferenceInChat,
    handlePromoteToCaptain,
    handleDeleteThread,
  };
}
