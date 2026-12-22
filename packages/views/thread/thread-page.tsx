import * as React from "react";
import { useParams } from "react-router-dom";
import {
  EMPTY_ATTACHMENTS,
  hasNoFolder,
  useAnswerAd,
  useApi,
  useComposerStore,
  useLoadEarlierTurns,
  useThread,
  useThreadStream,
  useWorkspaceWsStatus,
} from "@ton618/core";
import {
  MarkdownImageResolverProvider,
  cn,
  threadImageUrl,
} from "@ton618/ui";
import { AnswerAdSlot } from "../ads/answer-ad-slot";
import { FundingSheet } from "../billing/funding-sheet";
import { openEditCaptainDialog } from "../captains/captain-dialog-store";
import { ThreadEntityResolverProvider } from "../entities";
import { chatRouteKindFromPathname, useNavigation, useOptionalNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import { WorkspacePanel, getWorkspacePanelStore } from "../workspace-panel";
import { ChatRoomContext } from "../workstreams";
import { BrowserWorkspaceView } from "./browser-workspace";
import { isCheckoutPreparing } from "./checkout-status-model";
import { SandboxIdleLine } from "./cloud-transcript-lines";
import {
  WorkspaceFileTabView,
  WorkspaceFilesBrowser,
} from "./file-workspace";
import { GitDiffDrawer } from "./git-diff-drawer";
import { ScrollTopFade } from "./scroll-top-fade";
import { ThreadTopBarActions } from "./thread-actions-menu";
import { ThreadBottomDock } from "./thread-bottom-dock";
import { ThreadReadOnlyContext } from "./thread-read-only";
import { ThreadWorkspaceTabBar } from "./thread-workspace-tab-bar";
import { TranscriptList } from "./transcript-list";
import { ChatTranscriptSkeleton } from "./chat-transcript-skeleton";
import { conversationView, type ChatRouteKind } from "./thread-layout-shape";
import { TranscriptSkeleton } from "./transcript-skeleton";
import { useFocusTurn } from "./use-focus-turn";
import { useThreadDerived } from "./use-thread-derived";
import { useThreadDocks } from "./use-thread-docks";
import { useThreadLayout } from "./use-thread-layout";
import { useThreadSend } from "./use-thread-send";
import { useThreadSteerQueue } from "./use-thread-steer-queue";
import { useThreadWorkspaceActions } from "./use-thread-workspace-actions";
import { useThreadWorkspaceStore } from "./workspace-tabs";

export interface ThreadPageProps {
  /** True when mounted at `/captains/:threadId`, `/workstreams/:threadId`, or legacy `/bots/:threadId` so bot panel defaults apply immediately while loading. */
  isBotRoute?: boolean;
}

export function ThreadPage({
  isBotRoute = false,
}: ThreadPageProps = {}): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const nav = useOptionalNavigation();
  // Which chat route this is decides the layout from the first frame (TON-345).
  const chatRouteKind: ChatRouteKind | null =
    (nav && chatRouteKindFromPathname(nav.pathname)) || (isBotRoute ? "bot" : null);
  const effectiveIsBotRoute = Boolean(chatRouteKind);
  const api = useApi();
  const threadQuery = useThread(threadId);
  const captainId = React.useMemo(() => {
    const t = threadQuery.data?.thread;
    if (t?.isCaptain) return t.id;
    if (t?.integrationBotId) return t.integrationBotId;
    if (t?.captainId) return t.captainId;
    return effectiveIsBotRoute ? threadId : undefined;
  }, [threadQuery.data?.thread, effectiveIsBotRoute, threadId]);
  // Local image paths (`![shot](/tmp/shot.png)`) load through the thread image endpoint;
  // Captain Drive URLs (`![shot](/api/drive/...)` or `drive://...`) resolve straight to Drive.
  const resolveMarkdownImage = React.useCallback(
    (src: string) =>
      threadId ? threadImageUrl(api.baseUrl, threadId, src, captainId) : null,
    [api.baseUrl, threadId, captainId],
  );
  // Images that failed while the server was down reload once the workspace socket reconnects
  const wsStatus = useWorkspaceWsStatus();
  const [imageRetryKey, setImageRetryKey] = React.useState(0);
  const lastWsStatusRef = React.useRef(wsStatus);
  React.useEffect(() => {
    const prev = lastWsStatusRef.current;
    lastWsStatusRef.current = wsStatus;
    if (wsStatus === "connected" && prev !== "connected" && prev !== "idle") {
      setImageRetryKey((n) => n + 1);
    }
  }, [wsStatus]);
  return (
    <MarkdownImageResolverProvider
      resolve={resolveMarkdownImage}
      retryKey={imageRetryKey}
    >
      <ThreadPageContent chatRouteKind={chatRouteKind} />
    </MarkdownImageResolverProvider>
  );
}

function ThreadPageContent({
  chatRouteKind,
}: {
  chatRouteKind: ChatRouteKind | null;
}): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const nav = useNavigation();
  const {
    detail,
    stream,
    wsStatus,
    isLoading,
    isFetching: detailFetching,
    error,
  } = useThreadStream(threadId);
  const {
    loadEarlier,
    loadingEarlier,
    hasMoreTurns,
    totalTurns,
  } = useLoadEarlierTurns(threadId);
  useFocusTurn(threadId, loadEarlier);

  // Side views dock beside the transcript, slide over it, or go full screen on phones
  const threadLayout = useThreadLayout();

  // The draft itself is read by ComposerCard (draftKey) so typing never
  // re-renders the page; only the setters and settings are read here.
  const clearDraft = useComposerStore((s) => s.clearDraft);
  const harness = useComposerStore((s) => s.harness);
  const modelKey = useComposerStore((s) => s.modelKey);
  const routeId = useComposerStore((s) => s.routeId);
  const effort = useComposerStore((s) => s.effort);
  const fastMode = useComposerStore((s) => s.fastMode);
  const setFastMode = useComposerStore((s) => s.setFastMode);
  const planMode = useComposerStore((s) => s.planMode);
  const permissionMode = useComposerStore((s) => s.permissionMode);
  const setPermissionMode = useComposerStore((s) => s.setPermissionMode);
  const attachments = useComposerStore((s) =>
    threadId
      ? (s.attachmentsByThread[threadId] ?? EMPTY_ATTACHMENTS)
      : EMPTY_ATTACHMENTS,
  );
  const addAttachment = useComposerStore((s) => s.addAttachment);
  const removeAttachment = useComposerStore((s) => s.removeAttachment);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);
  const clearReplyTo = useComposerStore((s) => s.clearReplyTo);
  const setActiveWorkspaceTab = useThreadWorkspaceStore((s) => s.setActiveTab);

  const d = useThreadDerived({ threadId, chatRouteKind, detail, stream });
  const conversation = conversationView(d.layoutShape, chatRouteKind, Boolean(d.transcriptStream));

  const answerAd = useAnswerAd({
    threadId,
    stream: d.transcriptStream,
    busy: d.activeTurnId !== null,
    allowed: Boolean(d.thread) && !d.chatRoom && !d.isBot && !d.readOnly,
  });

  const docks = useThreadDocks({
    threadId,
    thread: d.thread,
    stream,
    isBot: d.isBot,
    panelDefaults: d.panelDefaults,
    layoutMode: threadLayout.mode,
    activitySummary: d.activitySummary,
    crew: d.crew,
    diffStats: d.diffStats,
    setActiveWorkspaceTab,
  });

  const send = useThreadSend({
    threadId,
    detail,
    targets: d.targets,
    activeTurnId: d.activeTurnId,
    chatRoomViewerId: d.chatRoom?.viewerId,
    questionRouting: docks.questionRouting,
  });

  const steer = useThreadSteerQueue({
    threadId,
    detail,
    detailFetching,
    stream,
    activeTurnId: d.activeTurnId,
    activeTurnOwner: d.activeTurnOwner,
    isStreaming: d.isStreaming,
    hasChatRoom: Boolean(d.chatRoom),
    chatRoomViewerId: d.chatRoom?.viewerId,
    questionRouting: docks.questionRouting,
    sendMessage: send.sendMessage,
    restoreToComposer: send.restoreToComposer,
    enqueueLocalPending: send.enqueueLocalPending,
  });

  const ws = useThreadWorkspaceActions({
    threadId,
    thread: d.thread,
    isBot: d.isBot,
    readOnly: d.readOnly,
    effectiveCwd: d.effectiveCwd,
    filesCwd: d.filesCwd,
    panelDefaults: d.panelDefaults,
    attachments,
    subagentPanelActive: Boolean(docks.subagentPanel),
    openWorkspacePanel: docks.openWorkspacePanel,
    closeRightPanel: docks.closeRightPanel,
    restoreToComposer: send.restoreToComposer,
  });

  const threadTopBarActions = (
    <ThreadTopBarActions
      thread={d.thread}
      isCaptain={d.isBot}
      project={d.project}
      pullRequests={d.threadPRs}
      usage={d.displayUsageTotals}
      ownUsage={d.ownUsageTotals}
      usageLoading={d.usageLoading}
      subagentUsage={d.subagentUsage}
      diffStats={d.diffStats}
      isStreaming={d.isStreaming}
      fileTreeOpen={ws.showingFilesTab || ws.showingFileTab}
      hasWorkspaceFiles={Boolean(d.thread?.targetId) && !hasNoFolder(d.folder)}
      onToggleFileTree={ws.handleToggleFileTree}
      workspacePanelOpen={docks.effectiveWorkspacePanelOpen}
      workspacePanelAttention={docks.workspacePanelAttention}
      onToggleWorkspacePanel={docks.handleToggleWorkspacePanel}
      onRename={ws.startTitleEdit}
      onPinToggle={ws.handlePinToggle}
      onPromoteToCaptain={ws.handlePromoteToCaptain}
      onCompact={send.handleCompact}
      onOpenChanges={() => ws.handleOpenDiff()}
      onArchiveToggle={ws.handleArchiveToggle}
      onDelete={ws.handleDeleteThread}
    />
  );

  return (
    <ThreadReadOnlyContext.Provider value={d.readOnly}>
      <ThreadEntityResolverProvider
        projectId={d.thread?.projectId}
        captainId={d.isBot ? threadId : d.thread?.captainId}
        threadId={threadId}
        repoPRs={d.entityPRs}
        onSelectIssue={ws.handleSelectIssue}
      >
        <div
          ref={threadLayout.containerRef}
          data-slot="thread-page"
          data-side-presentation={threadLayout.mode}
          className="relative flex min-h-0 flex-1 overflow-hidden"
        >
          <div className="relative flex min-w-0 flex-1 flex-col overflow-hidden">
            {/* Built-in Thread Workspace Tab Bar (shared across Web & Desktop): Thread | Files | <file> | Changes */}
            <TopBar bordered={!ws.isThreadTabActive} actions={threadTopBarActions}>
              <ThreadWorkspaceTabBar
                threadId={threadId}
                thread={d.thread}
                isBot={d.isBot}
                isLoading={isLoading}
                readOnly={d.readOnly}
                statusMeta={d.statusMeta}
                hasFolder={!hasNoFolder(d.folder)}
                diffStats={d.diffStats}
                editingTitle={ws.editingTitle}
                titleInput={ws.titleInput}
                onTitleInputChange={ws.setTitleInput}
                onStartTitleEdit={ws.startTitleEdit}
                onCommitTitleEdit={ws.commitTitleEdit}
                onCancelTitleEdit={() => ws.setEditingTitle(false)}
                workspace={ws.workspace}
                activeWorkspaceTab={ws.activeWorkspaceTab}
                hasSecondaryTabs={ws.hasSecondaryTabs}
                isThreadTabActive={ws.isThreadTabActive}
                showingFilesTab={ws.showingFilesTab}
                showingChangesTab={ws.showingChangesTab}
                browserTabs={ws.browserTabs}
                canOpenBrowser={ws.canOpenBrowser}
                onSelectTab={(tab) => {
                  if (threadId) ws.setActiveWorkspaceTab(threadId, tab);
                }}
                onCloseTab={(tab) => {
                  if (threadId) ws.closeWorkspaceTab(threadId, tab);
                }}
                onOpenFilesTab={(opts) => {
                  if (threadId) ws.openFilesTab(threadId, opts);
                }}
                onOpenBrowserTab={ws.handleOpenBrowserTab}
                onCloseBrowserTab={ws.handleCloseBrowserTab}
              />
            </TopBar>

            {/* Main Content: Files tab | Opened File tab | Changes tab | Thread conversation */}
            <div className="relative flex min-h-0 flex-1 overflow-hidden">
              {ws.showingBrowserTab &&
              threadId &&
              ws.activeWorkspaceTab.kind === "browser" ? (
                <BrowserWorkspaceView
                  key={ws.activeWorkspaceTab.tabId}
                  threadId={threadId}
                  tabId={ws.activeWorkspaceTab.tabId}
                  workspace={ws.browserWorkspace}
                />
              ) : ws.showingChangesTab && threadId ? (
                <GitDiffDrawer
                  targetId={d.thread?.targetId}
                  folder={d.folder}
                  focusedFile={ws.focusedDiffFile}
                  onSelectFile={ws.setFocusedDiffFile}
                  onClose={() => ws.closeWorkspaceTab(threadId, { kind: "changes" })}
                  expanded
                  onToggleExpanded={() => {
                    getWorkspacePanelStore().openTab(
                      threadId,
                      "changes",
                      d.panelDefaults,
                    );
                    docks.openWorkspacePanel();
                    ws.setActiveWorkspaceTab(threadId, { kind: "thread" });
                  }}
                  presentation={threadLayout.mode}
                />
              ) : ws.showingFilesTab && threadId ? (
                <WorkspaceFilesBrowser
                  targetId={d.thread?.targetId}
                  folder={d.filesFolder}
                  focusFilterNonce={ws.workspace.focusFilesFilterNonce}
                  initialDir={ws.filesInitialDir}
                  initialDirNonce={ws.filesInitialDirNonce}
                  onOpenFileTab={(path) => ws.openFileTab(threadId, path)}
                  onReferenceInChat={ws.handleReferenceInChat}
                />
              ) : ws.showingFileTab &&
                threadId &&
                ws.activeWorkspaceTab.kind === "file" ? (
                <WorkspaceFileTabView
                  targetId={d.thread?.targetId}
                  folder={d.filesFolder}
                  filePath={ws.activeWorkspaceTab.path}
                  onOpenFileTab={(path) => ws.openFileTab(threadId, path)}
                  onReferenceInChat={ws.handleReferenceInChat}
                />
              ) : (
                <>
                  {/* Transcript + Floating Gradient & Pills + Anchored Composer */}
                  <div
                    data-slot="conversation-column"
                    className={cn(
                      "relative flex min-w-0 flex-1 flex-col overflow-hidden",
                      threadLayout.mode === "docked" && "min-w-[420px]",
                    )}
                  >
                    {/* Soft scroll fade directly below the borderless TopBar; nothing at rest */}
                    <ScrollTopFade
                      data-slot="transcript-top-fade"
                      scroller='[data-slot="transcript-scroll"]'
                    />
                    {conversation.endsWith("skeleton") && !error ? (
                      // No stream state yet (cold load, or cached detail before its hydrate effect),
                      // or cached data contradicts the route (held until the detail decides):
                      // a captain's placeholder is already shaped like its chat (TON-345).
                      conversation === "chat-skeleton" ? <ChatTranscriptSkeleton /> : <TranscriptSkeleton />
                    ) : error && !d.transcriptStream ? (
                      <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center">
                        <p className="text-label font-medium text-destructive">
                          Failed to load thread
                        </p>
                        <p className="text-caption text-muted-foreground-2">
                          {error.message}
                        </p>
                      </div>
                    ) : (
                      <ChatRoomContext.Provider value={d.chatRoom}>
                        <TranscriptList
                          key={threadId ?? "empty"}
                          threadId={threadId ?? ""}
                          targetId={d.thread?.targetId}
                          isCloud={d.onCloud}
                          cwd={d.effectiveCwd}
                          stream={d.transcriptStream}
                          tasks={d.threadTasks}
                          activeTurnId={d.activeTurnId}
                          hasMoreTurns={hasMoreTurns}
                          loadingEarlier={loadingEarlier}
                          totalTurns={totalTurns}
                          onLoadEarlier={loadEarlier}
                          onOpenDiff={ws.handleOpenDiff}
                          onOpenFile={ws.handleOpenFile}
                          onPinnedChange={docks.setPinnedToBottom}
                          scrollToBottomRef={docks.scrollToBottomRef}
                          waitingForRepo={
                            isCheckoutPreparing(d.thread)
                              ? d.thread?.checkoutStatus?.repo ||
                                d.project?.name ||
                                "the repository"
                              : undefined
                          }
                          setupView={d.setupView}
                          setupThread={d.thread}
                          afterLastTurn={
                            answerAd || d.onCloud || d.idleSandbox ? (
                              <>
                                <AnswerAdSlot ad={answerAd} />
                                {(d.onCloud || d.idleSandbox) && (
                                  <SandboxIdleLine
                                    sandbox={d.idleSandbox}
                                    retentionSeconds={
                                      d.cloudConfig?.limits.pausedRetentionSeconds
                                    }
                                  />
                                )}
                              </>
                            ) : undefined
                          }
                        />
                      </ChatRoomContext.Provider>
                    )}

                    {/* Bottom Dock Stack: gradient + floating pills overlay the transcript right above the composer */}
                    <ThreadBottomDock
                      threadId={threadId}
                      thread={d.thread}
                      target={d.target}
                      project={d.project}
                      isBot={d.isBot}
                      isPhone={threadLayout.isPhone}
                      isLoading={isLoading}
                      targetsLoading={d.targetsLoading}
                      readOnly={d.readOnly}
                      ownerName={d.ownerName}
                      effectiveCwd={d.effectiveCwd}
                      composerCwd={d.composerCwd}
                      folder={d.folder}
                      onCloud={d.onCloud}
                      isStreaming={d.isStreaming}
                      isSubmitting={send.isSubmitting}
                      reconnecting={wsStatus === "reconnecting"}
                      branch={d.gitData?.branch || d.thread?.branch}
                      branchPr={d.branchPr}
                      sandboxStatus={
                        d.activeTurnId
                          ? stream?.turnsById[d.activeTurnId]?.sandboxStatus
                          : undefined
                      }
                      rateLimitMessage={stream?.rateLimit?.message}
                      diffStats={d.diffStats}
                      showingChangesTab={ws.showingChangesTab}
                      onToggleDiff={ws.handleToggleDiff}
                      showPillStrip={docks.showPillStrip}
                      showOtherPills={docks.showOtherPills}
                      activitySummary={d.activitySummary}
                      activityTab={docks.activityTab}
                      activityVisible={docks.activityVisible}
                      onActivityTabChange={docks.handleActivityTabChange}
                      crewPillValue={docks.crewPillPresence.value}
                      crewPillLeaving={docks.crewPillPresence.leaving}
                      onOpenCrewOverview={docks.openCrewOverview}
                      integrationNotice={docks.integrationNotice}
                      onOpenIntegrationNotice={docks.openIntegrationNotice}
                      captainRequests={docks.captainRequests}
                      requestsOpen={docks.requestsOpen}
                      onOpenCaptainRequests={docks.openCaptainRequests}
                      onCloseCaptainRequests={docks.closeCaptainRequests}
                      onOpenIssue={ws.handleSelectIssue}
                      pendingApprovals={docks.pendingApprovals}
                      activeApproval={docks.activeApproval}
                      approvalMinimized={docks.approvalMinimized}
                      onSetMinimizedApprovalId={docks.setMinimizedApprovalId}
                      activeQuestion={docks.activeQuestion}
                      questionMinimized={docks.questionMinimized}
                      onSetMinimizedQuestionId={docks.setMinimizedQuestionId}
                      activePlan={docks.activePlan}
                      planDock={docks.planDock}
                      activeTrayKind={docks.activeTrayKind}
                      onSetMinimizedPlanId={docks.setMinimizedPlanId}
                      onSetDismissedPlanId={docks.setDismissedPlanId}
                      onPlanApproved={(mode) => {
                        setPermissionMode(mode);
                        if (threadId) d.exitThreadPlanMode(threadId);
                      }}
                      jumpVisible={Boolean(docks.jumpPresence.value)}
                      jumpLeaving={docks.jumpPresence.leaving}
                      onJumpToLatest={() =>
                        docks.scrollToBottomRef.current?.("smooth")
                      }
                      chatRoom={d.chatRoom}
                      queuedMessages={d.queuedMessages}
                      steerQueue={steer.steerQueue}
                      onEditQueued={steer.handleEditQueued}
                      onSendNowQueued={(item) => void steer.handleSendNowQueued(item)}
                      onRemoveQueued={steer.handleRemoveQueued}
                      composerPlaceholder={
                        docks.questionRouting.answerAsOther
                          ? docks.questionRouting.placeholder
                          : "Reply, / for commands & skills, or @file…"
                      }
                      harness={harness}
                      onHarnessChange={ws.handleHarnessChange}
                      modelKey={modelKey}
                      routeId={routeId}
                      onSelectModel={ws.handleSelectModel}
                      effort={effort}
                      onEffortChange={ws.handleEffortChange}
                      fastMode={fastMode}
                      onFastModeChange={setFastMode}
                      planMode={planMode}
                      onPlanModeChange={ws.handlePlanModeChange}
                      permissionMode={permissionMode}
                      onPermissionModeChange={ws.handlePermissionModeChange}
                      attachments={attachments}
                      onAddAttachment={(att) => {
                        if (threadId) addAttachment(att, threadId);
                      }}
                      onRemoveAttachment={(id) => {
                        if (threadId) removeAttachment(id, threadId);
                      }}
                      onSubmit={send.handleSend}
                      onSteer={steer.handleSteer}
                      onSide={(q) => ws.handleSide(q, true)}
                      onOpenOutcomes={
                        d.isBot && threadId
                          ? () => {
                              getWorkspacePanelStore().openTab(
                                threadId,
                                "outcomes",
                                d.panelDefaults,
                              );
                              docks.openWorkspacePanel();
                            }
                          : undefined
                      }
                      onCancel={send.handleCancel}
                      onCompact={send.handleCompact}
                      onClearComposer={() => {
                        if (threadId) {
                          clearDraft(threadId);
                          clearAttachments(threadId);
                          clearReplyTo(threadId);
                        }
                      }}
                      displayUsageTotals={d.displayUsageTotals}
                      ownUsageTotals={d.ownUsageTotals}
                      usageLoading={d.usageLoading}
                      subagentUsage={d.subagentUsage}
                    />
                  </div>
                </>
              )}
            </div>
          </div>

          {/* Unified Animated Right Workspace Panel (Overview | Issues | Files | Setup | +) */}
          {threadId && (
            <WorkspacePanel
              threadId={threadId}
              thread={d.thread}
              cwd={d.effectiveCwd}
              filesCwd={d.filesCwd}
              isBot={d.isBot}
              isWorkstream={d.panelDefaults.isWorkstream}
              pending={d.panelHold}
              open={docks.effectiveWorkspacePanelOpen}
              onClose={docks.closeWorkspacePanel}
              presentation={threadLayout.mode}
              stream={stream}
              activeQuestion={docks.activeQuestion}
              pendingNeedsYou={docks.pendingNeedsYou}
              browserAvailable={ws.canOpenBrowser}
              onOpenBrowser={ws.handleOpenBrowserTab}
              onOpenWorkspaceFile={(p) => ws.openFileTab(threadId, p)}
              onOpenWorkspaceChanges={() => ws.handleOpenDiff()}
              isCloud={d.onCloud}
              onNavigateThread={(id) => nav.push(`/threads/${id}`)}
              onOpenEditBotDialog={
                d.isBot ? () => openEditCaptainDialog(threadId) : undefined
              }
              onNewSideThread={
                d.readOnly || d.thread?.parentThreadId
                  ? undefined
                  : (q) => ws.handleSide(q, false)
              }
              onFocusMainThread={() => {
                if (threadLayout.mode !== "docked") docks.closeWorkspacePanel();
                docks.scrollToBottomRef.current?.("smooth");
              }}
            />
          )}

          <FundingSheet
            open={send.fundingOpen}
            onOpenChange={send.setFundingOpen}
            needs={send.fundingNeeds}
            onFunded={() => send.setFundingOpen(false)}
          />
        </div>
      </ThreadEntityResolverProvider>
    </ThreadReadOnlyContext.Provider>
  );
}
