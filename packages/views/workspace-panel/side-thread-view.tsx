import * as React from "react";
import {
  EMPTY_ATTACHMENTS,
  composerFolder,
  useCancelTurn,
  useCompactThread,
  useComposerStore,
  useLoadEarlierTurns,
  useShellStore,
  useTargets,
  useThreadAccess,
  useThreadFolder,
  useThreadStream,
  isWorkstream,
  type Thread,
} from "@ton618/core";
import { cn, toast } from "@ton618/ui";
import { ComposerCard } from "../composer/composer-card";
import { ThreadPageScope } from "../entities/open-thread-beside";
import { threadRoutePath, useNavigation } from "../navigation";
import { ActivityPanel, ActivityPills, activityDockState, useActivitySummary, type ActivityTab } from "../thread/activity-tray";
import { useReadWhileOpen } from "../thread/keep-unread";
import { collectThreadTasks } from "../thread/transcript-model";
import { isCheckoutPreparing } from "../thread/checkout-status-model";
import { setupEnvironmentView } from "../thread/setup-environment-model";
import { ScrollBottomFade, ScrollTopFade } from "../thread/scroll-top-fade";
import { SteerQueue } from "../thread/steer-queue";
import { TranscriptList } from "../thread/transcript-list";
import { TranscriptSkeleton } from "../thread/transcript-skeleton";
import { RequestTrayPills, RequestTrays } from "../thread/request-trays";
import { ThreadImages, driveCaptainId } from "../thread/thread-images";
import { ThreadReadOnlyContext } from "../thread/thread-read-only";
import { ThreadRunSettingsProvider } from "../thread/thread-run-settings";
import { useFocusTurn } from "../thread/use-focus-turn";
import { useRequestTrays } from "../thread/use-request-trays";
import { SideThreadHint } from "./side-thread-hint";
import { SideThreadLoadError, sideThreadLoadFailure } from "./side-thread-load-error";
import { sideThreadRelation } from "./side-thread-relation";
import { ChatRoomContext, useWorkstreamChatRoom } from "../workstreams";
import { ButtonSendContext } from "../thread/button-send";
import { useSideThreadSend } from "./use-side-thread-send";
import { useSideThreadSettings } from "./use-side-thread-settings";

const TRANSCRIPT = '[data-slot="transcript-scroll"]';

/**
 * A thread in the page's right pane: a side thread (TON-163), or any thread opened from a link on
 * the page (TON-219). The normal transcript, the trays for what its turn waits for, and the full
 * composer (model + effort, attachments, @ and / menus, context ring, loader, steer/stop,
 * rewind/edit) with its harness locked. All of it belongs to this thread: model and effort are kept
 * on it, never in the page's composer, and links in here open the full page.
 */
export interface SideThreadViewProps {
  sideThreadId: string;
  /** The thread of the page. */
  parent?: Thread;
  /** Jump back to the parent thread's conversation. */
  onOpenParent?: () => void;
  /** `/side` typed inside the side thread opens a sibling side thread. */
  onNewSideThread?: (question: string, composerId: string) => void;
  className?: string;
}

export function SideThreadView({
  sideThreadId,
  parent,
  onOpenParent,
  onNewSideThread,
  className,
}: SideThreadViewProps): React.JSX.Element {
  const {
    detail,
    stream,
    isLoading,
    isFetching: detailFetching,
    error,
  } = useThreadStream(sideThreadId, { secondary: true });
  const { loadEarlier, loadingEarlier, hasMoreTurns, totalTurns } = useLoadEarlierTurns(sideThreadId);
  const thread = detail?.thread;
  // A linked captain/workstream tab uses the same captain chat visibility as its full page
  // (silent replies, crew bookkeeping, for-owner answers); ordinary threads and side threads keep
  // the transcript look (TON-612). Use fresh stream metadata on warm reopen, and never paint a
  // transcript in the wrong layout while the thread's kind is still unconfirmed (cached snapshot).
  const streamThread = stream && stream.threadId === sideThreadId && !stream.hydratedFromSnapshot
    ? stream.hydratedThread
    : undefined;
  const confirmedThread = thread ?? streamThread;
  const chatConfirmed = Boolean(confirmedThread);
  const chatKindKnown = confirmedThread ?? (stream?.hydratedFromSnapshot ? stream.hydratedThread : undefined);
  const layoutShape = React.useMemo(
    () => chatConfirmed && confirmedThread
      ? {
          threadId: sideThreadId,
          chat: Boolean(confirmedThread.isCaptain),
          workstream: isWorkstream(confirmedThread),
          pending: false,
          confirmed: true,
          known: confirmedThread,
        }
      : {
          threadId: sideThreadId,
          chat: false,
          workstream: false,
          pending: Boolean(chatKindKnown?.isCaptain),
          confirmed: false,
          known: chatKindKnown,
        },
    [sideThreadId, chatConfirmed, confirmedThread, chatKindKnown],
  );
  const chatRoom = useWorkstreamChatRoom(layoutShape);
  const waitingForKind = Boolean(stream) && !chatConfirmed;
  useFocusTurn(sideThreadId, loadEarlier, { loaded: Boolean(detail) && !detailFetching, followHash: false });
  const relation = sideThreadRelation(thread, parent);
  // A side thread is read-only work on the page's thread; everything else is a thread of its own.
  const own = relation !== undefined && relation !== "side";
  const queuedMessages = detail?.queuedMessages;
  const access = useThreadAccess(thread);
  const readOnly = Boolean(thread) && !access.canEdit;
  const targetsQuery = useTargets();
  const target = React.useMemo(
    () => (targetsQuery.data ?? []).find((t) => t.id === thread?.targetId),
    [targetsQuery.data, thread?.targetId],
  );
  const folder = useThreadFolder(
    thread,
    target,
    thread?.worktreePath || thread?.cwd || target?.defaultCwd,
  );
  const onCloud = thread?.runOn === "cloud";
  const setupView = React.useMemo(
    () =>
      setupEnvironmentView(thread?.checkoutStatus, {
        isCloud: onCloud,
        isSideThread: !own,
        branch: thread?.branch,
      }),
    [thread?.checkoutStatus, onCloud, own, thread?.branch],
  );
  const cancelTurn = useCancelTurn();
  const compactThread = useCompactThread();
  useReadWhileOpen(thread);
  const { settings, selectModel, selectEffort, selectFastMode } = useSideThreadSettings(thread, readOnly);

  // A subagent opens on the thread's own page, like every other link in the pane.
  const nav = useNavigation();
  const fullPageHref = threadRoutePath(thread ?? { id: sideThreadId });
  const subagentOpened = useShellStore((s) => s.rightPanel?.kind === "subagent" && s.rightPanel.threadId === sideThreadId);
  React.useEffect(() => {
    if (subagentOpened && own) nav.push(fullPageHref);
  }, [subagentOpened, own, nav, fullPageHref]);

  const attachments = useComposerStore((s) => s.attachmentsByThread[sideThreadId] ?? EMPTY_ATTACHMENTS);
  const addAttachment = useComposerStore((s) => s.addAttachment);
  const removeAttachment = useComposerStore((s) => s.removeAttachment);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);
  const clearDraft = useComposerStore((s) => s.clearDraft);

  const activeTurnId = stream?.activeTurnId ?? null;
  const tasks = React.useMemo(() => collectThreadTasks(stream), [stream]);
  const activity = useActivitySummary(tasks, thread);
  const [activityTab, setActivityTab] = React.useState<ActivityTab | null>(null);
  const dock = activityDockState(activity, activityTab);
  React.useEffect(() => { setActivityTab(null); }, [sideThreadId]);
  React.useEffect(() => {
    if (!dock.visible) setActivityTab(null);
  }, [dock.visible]);
  const isStreaming =
    Boolean(detail?.liveActive) ||
    Boolean(activeTurnId) ||
    (stream?.status !== undefined && stream.status !== "idle" && stream.status !== "error");

  const { questionRouting, ...trays } = useRequestTrays({ threadId: sideThreadId, stream, harness: thread?.harness });
  const { buttonSend, handleSubmit, steer, isSubmitting } = useSideThreadSend({
    sideThreadId,
    thread,
    detail,
    detailFetching,
    stream,
    activeTurnId,
    isStreaming,
    ...settings,
    allowPlanMode: own,
    questionRouting,
  });

  const failure = sideThreadLoadFailure(error, stream, thread);
  if (failure) {
    return (
      <div data-slot="side-thread-view" data-side-thread-id={sideThreadId} className={cn("ton-tab-enter relative flex min-h-0 flex-1 flex-col", className)}>
        <SideThreadLoadError failure={failure} error={error} fullPageHref={fullPageHref} />
      </div>
    );
  }
  return (
    <PaneThreadScope thread={thread} threadId={sideThreadId} settings={settings} readOnly={readOnly}>
      <div
        data-slot="side-thread-view"
        data-side-thread-id={sideThreadId}
        className={cn("ton-tab-enter relative flex min-h-0 flex-1 flex-col", className)}
      >
        <SideThreadHint relation={relation} thread={thread} parent={parent} onOpenParent={onOpenParent} fullPageHref={own ? fullPageHref : undefined} />
        <div data-slot="side-thread-transcript" className="relative flex min-h-0 flex-1 flex-col">
          <ScrollTopFade data-slot="side-thread-top-fade" scroller={TRANSCRIPT} />
          <ScrollBottomFade data-slot="side-thread-bottom-fade" scroller={TRANSCRIPT} />
          {isLoading && !stream ? (
            <TranscriptSkeleton />
          ) : waitingForKind ? (
            <TranscriptSkeleton />
          ) : (stream?.turnOrder.length ?? 0) === 0 && !queuedMessages?.length ? (
            <div
              data-slot="side-thread-empty"
              className="flex min-h-0 flex-1 flex-col items-center justify-center gap-1 px-6 text-center"
            >
              {own ? (
                <>
                  <p className="text-caption text-muted-foreground-1">No messages yet</p>
                  {relation === "crew" && (
                    <p className="max-w-[30ch] text-micro text-muted-foreground-3">
                      The captain's brief and this crew thread's work show here.
                    </p>
                  )}
                </>
              ) : (
                <>
                  <p className="text-caption text-muted-foreground-1">Ask about the main thread</p>
                  <p className="max-w-[30ch] text-micro text-muted-foreground-3">
                    Starts with its conversation and runs on the same machine. Read-only, so the main
                    thread's files stay as they are.
                  </p>
                </>
              )}
            </div>
          ) : (
            <ButtonSendContext.Provider value={buttonSend}><ChatRoomContext.Provider value={chatRoom}>
              <TranscriptList
                key={sideThreadId}
                threadId={sideThreadId}
                targetId={thread?.targetId}
                isCloud={onCloud || Boolean(target?.machineId)}
                cwd={folder.cwd}
                stream={stream}
                activeTurnId={activeTurnId}
                hasMoreTurns={hasMoreTurns}
                loadingEarlier={loadingEarlier}
                totalTurns={totalTurns}
                onLoadEarlier={loadEarlier}
                waitingForRepo={
                  isCheckoutPreparing(thread)
                    ? thread?.checkoutStatus?.repo || "the repository"
                    : undefined
                }
                setupView={setupView}
                setupThread={thread}
                queue={queuedMessages}
                canModerate={chatRoom?.canModerate}
              />
            </ChatRoomContext.Provider></ButtonSendContext.Provider>
          )}
        </div>

        <div className="relative z-10 flex shrink-0 flex-col gap-2 bg-panel px-3 pt-1 pb-3">
          {dock.visible && activityTab && (
            <ActivityPanel threadId={sideThreadId} summary={activity} tab={activityTab} onTabChange={setActivityTab} />
          )}
          {(dock.pill || (trays.hasPill && !readOnly)) && (
            <div className="flex min-w-0 flex-wrap justify-center gap-1.5">
              {dock.pill && <ActivityPills summary={activity} tab={null} onTabChange={setActivityTab} />}
              {!readOnly && <RequestTrayPills trays={trays} />}
            </div>
          )}
          {!readOnly && (
            <RequestTrays threadId={sideThreadId} thread={thread} cwd={folder.cwd} trays={trays} ownsKeyboard={false} />
          )}
          {!readOnly && (
            <SteerQueue
              items={steer.steerQueue}
              onEdit={steer.handleEditQueued}
              onSendNow={steer.handleSendNowQueued}
              onRemove={steer.handleRemoveQueued}
              waitingFor={
                isCheckoutPreparing(thread)
                  ? thread?.checkoutStatus?.repo || "the repository"
                  : undefined
              }
            />
          )}
          {readOnly ? (
            <div
              data-slot="side-thread-view-only"
              className="px-1 py-2 text-caption text-muted-foreground-3"
            >
              View only
            </div>
          ) : (
            <ComposerCard
              threadId={sideThreadId}
              draftKey={sideThreadId}
              sideThread={!own}
              harnessLocked={own}
              onSubmit={handleSubmit}
              onSteer={steer.handleSteer}
              onSide={own || !onNewSideThread ? undefined : (q) => onNewSideThread(q, sideThreadId)}
              onCancel={() => cancelTurn.mutate(sideThreadId, { onError: (err) => toast.error(err.message) })}
              onCompact={own ? () => compactThread.mutate(sideThreadId, {
                onSuccess: () => toast.success("Compacted thread context"),
                onError: (err) => toast.error(err.message),
              }) : undefined}
              onClear={() => {
                clearDraft(sideThreadId);
                clearAttachments(sideThreadId);
              }}
              isStreaming={isStreaming}
              isSubmitting={isSubmitting}
              placeholder={questionRouting.answerAsOther ? questionRouting.placeholder : "Ask anything, @ to mention, / for commands"}
              target={target}
              fileTargetId={thread?.targetId}
              cwd={composerFolder(folder)}
              harness={thread?.harness ?? parent?.harness ?? "claude-code"}
              {...settings}
              onSelectModel={selectModel}
              onEffortChange={selectEffort}
              onFastModeChange={selectFastMode}
              planMode={false}
              onPlanModeChange={() => undefined}
              onHarnessChange={() => undefined}
              attachments={attachments}
              onAddAttachment={(att) => addAttachment(att, sideThreadId)}
              onRemoveAttachment={(id) => removeAttachment(id, sideThreadId)}
            />
          )}
        </div>
      </div>
    </PaneThreadScope>
  );
}

/** What everything drawn in the pane reads as its thread: links, images, turn settings, rights. */
function PaneThreadScope({ thread, threadId, settings, readOnly, children }: {
  thread: Thread | undefined;
  threadId: string;
  settings: ReturnType<typeof useSideThreadSettings>["settings"];
  readOnly: boolean;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <ThreadPageScope threadId={null}>
      <ThreadImages threadId={threadId} captainId={driveCaptainId(thread)}>
        <ThreadRunSettingsProvider thread={thread} {...settings}>
          <ThreadReadOnlyContext.Provider value={readOnly}>{children}</ThreadReadOnlyContext.Provider>
        </ThreadRunSettingsProvider>
      </ThreadImages>
    </ThreadPageScope>
  );
}
