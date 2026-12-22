import * as React from "react";
import { ArrowUpRight, GitFork } from "lucide-react";
import {
  EMPTY_ATTACHMENTS,
  composerFolder,
  useCancelTurn,
  useComposerStore,
  useLoadEarlierTurns,
  useTargets,
  useThreadAccess,
  useThreadFolder,
  useThreadStream,
  useUpdateThread,
  type ModelCatalogEntry,
  type Thread,
  type WorkstreamMember,
} from "@ton618/core";
import { Pressable, cn, toast } from "@ton618/ui";
import { ComposerCard } from "../composer/composer-card";
import { AppLink } from "../navigation";
import { ActivityPanel, ActivityPills, activityDockState, useActivitySummary, type ActivityTab } from "../thread/activity-tray";
import { collectThreadTasks } from "../thread/transcript-model";
import { isCheckoutPreparing } from "../thread/checkout-status-model";
import { setupEnvironmentView } from "../thread/setup-environment-model";
import { SteerQueue } from "../thread/steer-queue";
import { TranscriptList } from "../thread/transcript-list";
import { TranscriptSkeleton } from "../thread/transcript-skeleton";
import { ThreadReadOnlyContext } from "../thread/thread-read-only";
import { QueuedMessages } from "../workstreams";
import { SideThreadLoadError, sideThreadLoadFailure } from "./side-thread-load-error";
import { useSideThreadSend } from "./use-side-thread-send";

const EMPTY_MEMBERS: readonly WorkstreamMember[] = [];

/**
 * A side thread in the parent's panel (TON-163): the normal transcript and the full composer
 * (model + effort, attachments, @ and / menus, context ring, loader, steer/stop, rewind/edit),
 * with the parent's harness shown locked and read-only. Its model and effort are its own; they
 * are kept on the side thread, never in the page's composer state (the main thread's).
 */
export interface SideThreadViewProps {
  sideThreadId: string;
  parent?: Thread;
  /** Jump back to the parent thread's conversation. */
  onOpenParent?: () => void;
  /** `/side` typed inside the side thread opens a sibling side thread. */
  onNewSideThread?: (question: string, composerId: string) => void;
  className?: string;
}

/**
 * A crew thread opened beside its captain's chat (TON-349): the side tab shows it like a side
 * thread, with its own full composer (it is not read-only) and a "Crew of" divider.
 */
export function isCrewOf(thread: Pick<Thread, "captainId" | "parentThreadId"> | undefined, parent: Pick<Thread, "id"> | undefined): boolean {
  return Boolean(thread && parent && !thread.parentThreadId && thread.captainId === parent.id);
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
  const crew = isCrewOf(thread, parent);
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
        isSideThread: true,
        branch: thread?.branch,
      }),
    [thread?.checkoutStatus, onCloud, thread?.branch],
  );
  const cancelTurn = useCancelTurn();
  const updateThread = useUpdateThread();

  // The side thread's own model and effort: local state seeded from the thread, so picking
  // one never changes the main thread's composer.
  const [modelKey, setModelKey] = React.useState(thread?.modelKey ?? "");
  const [routeId, setRouteId] = React.useState(thread?.routeId ?? "");
  const [effort, setEffort] = React.useState(thread?.effort ?? "high");
  const [fastMode, setFastMode] = React.useState(Boolean(thread?.fastMode));
  const seededRef = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (!thread || seededRef.current === thread.id) return;
    seededRef.current = thread.id;
    setModelKey(thread.modelKey);
    setRouteId(thread.routeId);
    setEffort(thread.effort);
    setFastMode(Boolean(thread.fastMode));
  }, [thread]);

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

  const patchThread = (patch: Parameters<typeof updateThread.mutate>[0]["patch"]) => {
    if (!thread || readOnly) return;
    updateThread.mutate({ id: thread.id, patch }, { onError: (err) => toast.error(err.message) });
  };

  const { handleSubmit, steer, isSubmitting } = useSideThreadSend({
    sideThreadId,
    thread,
    detail,
    detailFetching,
    stream,
    activeTurnId,
    isStreaming,
    modelKey,
    routeId,
    effort,
    fastMode,
    allowPlanMode: crew,
  });

  const handleSelectModel = (entry: ModelCatalogEntry) => {
    setModelKey(entry.key);
    setRouteId(entry.routeId);
    patchThread({ modelKey: entry.key, routeId: entry.routeId });
  };

  const failure = sideThreadLoadFailure(error, stream);
  if (error && failure) {
    return (
      <div data-slot="side-thread-view" data-side-thread-id={sideThreadId} className={cn("ton-tab-enter relative flex min-h-0 flex-1 flex-col", className)}>
        <SideThreadLoadError failure={failure} error={error} fullPageHref={`/threads/${sideThreadId}`} />
      </div>
    );
  }
  return (
    <ThreadReadOnlyContext.Provider value={readOnly}>
      <div
        data-slot="side-thread-view"
        data-side-thread-id={sideThreadId}
        className={cn("ton-tab-enter relative flex min-h-0 flex-1 flex-col", className)}
      >
        <SideThreadDivider parent={parent} onOpenParent={onOpenParent} crew={crew} fullPageHref={crew ? `/threads/${sideThreadId}` : undefined} />
        {isLoading && !stream ? (
          <TranscriptSkeleton />
        ) : (stream?.turnOrder.length ?? 0) === 0 ? (
          <div
            data-slot="side-thread-empty"
            className="flex min-h-0 flex-1 flex-col items-center justify-center gap-1 px-6 text-center"
          >
            {crew ? (
              <>
                <p className="text-caption text-muted-foreground-1">No messages yet</p>
                <p className="max-w-[30ch] text-micro text-muted-foreground-3">
                  The captain's brief and this crew thread's work show here.
                </p>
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
          />
        )}

        <div className="relative z-10 flex shrink-0 flex-col gap-2 bg-panel px-3 pt-1 pb-3">
          {dock.visible && activityTab && (
            <ActivityPanel threadId={sideThreadId} summary={activity} tab={activityTab} onTabChange={setActivityTab} />
          )}
          {dock.pill && (
            <div className="flex min-w-0 justify-center">
              <ActivityPills summary={activity} tab={null} onTabChange={setActivityTab} />
            </div>
          )}
          {queuedMessages && queuedMessages.length > 0 && (
            <QueuedMessages
              threadId={sideThreadId}
              queue={queuedMessages}
              members={EMPTY_MEMBERS}
            />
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
              sideThread={!crew}
              harnessLocked={crew}
              onSubmit={handleSubmit}
              onSteer={steer.handleSteer}
              onSide={crew || !onNewSideThread ? undefined : (q) => onNewSideThread(q, sideThreadId)}
              onCancel={() => cancelTurn.mutate(sideThreadId, { onError: (err) => toast.error(err.message) })}
              onClear={() => {
                clearDraft(sideThreadId);
                clearAttachments(sideThreadId);
              }}
              isStreaming={isStreaming}
              isSubmitting={isSubmitting}
              placeholder="Ask anything, @ to mention, / for commands"
              target={target}
              cwd={composerFolder(folder)}
              harness={thread?.harness ?? parent?.harness ?? "claude-code"}
              modelKey={modelKey}
              routeId={routeId}
              onSelectModel={handleSelectModel}
              effort={effort}
              onEffortChange={(next) => {
                setEffort(next);
                patchThread({ effort: next });
              }}
              fastMode={fastMode}
              onFastModeChange={(next) => {
                setFastMode(next);
                patchThread({ fastMode: next });
              }}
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
    </ThreadReadOnlyContext.Provider>
  );
}

/**
 * "Side thread of <parent>" with the parent's title as the one link (hairlines both sides); a
 * crew thread opened from its captain reads "Crew of <captain>" (TON-349).
 */
export function SideThreadDivider({
  parent,
  onOpenParent,
  crew = false,
  fullPageHref,
}: {
  parent?: Thread;
  onOpenParent?: () => void;
  crew?: boolean;
  /** Set for a crew thread: opens it on its own page (TON-357). */
  fullPageHref?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot="side-thread-divider"
      className="flex shrink-0 items-center gap-2 px-4 pt-3 pb-1 text-micro text-muted-foreground-2"
    >
      <span aria-hidden="true" className="h-px flex-1 bg-border-1" />
      <span className="flex min-w-0 items-center gap-1.5">
        {!crew && <GitFork aria-hidden="true" className="size-3 shrink-0 text-muted-foreground-3" />}
        <span className="shrink-0">{crew ? "Crew of" : "Side thread of"}</span>
        {parent ? (
          <Pressable
            type="button"
            onClick={onOpenParent}
            title={parent.title}
            className="min-w-0 cursor-pointer truncate text-[var(--text-link)] outline-none hover:underline focus-visible:underline"
          >
            {parent.title || parent.code || "the main thread"}
          </Pressable>
        ) : (
          <span className="inline-block h-3 w-24 animate-pulse rounded-sm bg-secondary" />
        )}
      </span>
      <span aria-hidden="true" className="h-px flex-1 bg-border-1" />
      {fullPageHref && (
        <AppLink
          to={fullPageHref}
          aria-label="Open full page"
          title="Open full page"
          className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
        >
          <ArrowUpRight aria-hidden="true" className="size-3.5" />
        </AppLink>
      )}
    </div>
  );
}
