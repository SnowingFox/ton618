import * as React from "react";
import { ArrowDown } from "lucide-react";
import type {
  EffortLevel,
  ExecutionTarget,
  HarnessId,
  Issue,
  ModelCatalogEntry,
  PermissionMode,
  Project,
  PullRequestInfo,
  QueuedMessage,
  WorkstreamMember,
  Thread,
  ThreadFolder,
  TurnAttachment,
  TurnRecord,
} from "@ton618/core";
import { ErrorBoundary, Pressable, cn } from "@ton618/ui";
import { AnswerAdCard, AnswerAdSample } from "../ads/answer-ad-card";
import type { useAnswerAdSlot } from "../ads/use-answer-ad-slot";
import { isOfficialSelection } from "../billing/credits-model";
import { ComposerCreditsNotice } from "../billing/credits-notice";
import { ComposerCard } from "../composer/composer-card";
import type { ComposerSubmitMeta } from "../composer/composer-logic";
import { QueuedMessages, type useWorkstreamChatRoom } from "../workstreams";
import {
  ActivityPanel,
  ActivityPills,
  DOCK_PILL_CLASS,
  type ActivitySummary,
  type ActivityTab,
} from "./activity-tray";
import { ComposerChangesPill } from "./changes-pill";
import { isCheckoutPreparing } from "./checkout-status-model";
import { ComposerFooterStrip } from "./composer-footer-strip";
import { CrewWorkingPill } from "./crew-working-pill";
import {
  IntegrationNeedsYouPill,
  type useIntegrationNeedsYou,
} from "./integration-needs-you";
import type { CaptainRequest } from "./captain-requests-model";
import { CaptainRequestsPill } from "./captain-requests-pill";
import { CaptainRequestsTray } from "./captain-requests-tray";
import { ReadOnlyComposer } from "./read-only-composer";
import { RequestTrayPills, RequestTrays } from "./request-trays";
import { SteerQueue, type QueuedSteer } from "./steer-queue";
import type { DiffChangeStats, ThreadUsageTotals } from "./thread-metrics";
import type { SubagentUsageItem } from "./thread-usage-popover";
import type { RequestTraysState } from "./use-request-trays";

export interface ThreadBottomDockProps {
  threadId: string | undefined;
  thread: Thread | undefined;
  target: ExecutionTarget | undefined;
  project: Project | undefined;
  isBot: boolean;
  isPhone: boolean;
  isLoading: boolean;
  targetsLoading: boolean;
  readOnly: boolean;
  ownerName: string | undefined;
  effectiveCwd: string | undefined;
  /** The composer's folder: null while the server hasn't named the project's (TON-367). */
  composerCwd: string | null | undefined;
  folder: ThreadFolder;
  onCloud: boolean;
  isStreaming: boolean;
  isSubmitting: boolean;
  reconnecting: boolean;
  branch: string | undefined;
  branchPr: PullRequestInfo | undefined;
  sandboxStatus: TurnRecord["sandboxStatus"];
  rateLimitMessage: string | undefined;
  diffStats: DiffChangeStats;
  showingChangesTab: boolean;
  onToggleDiff: () => void;
  showPillStrip: boolean;
  showOtherPills: boolean;
  activitySummary: ActivitySummary;
  activityTab: ActivityTab | null;
  activityVisible: boolean;
  onActivityTabChange: (tab: ActivityTab | null) => void;
  crewPillValue: number | null;
  crewPillLeaving: boolean;
  onOpenCrewOverview: () => void;
  integrationNotice: ReturnType<typeof useIntegrationNeedsYou>;
  onOpenIntegrationNotice: () => void;
  /** Open requests on this captain's issues, answered from the pill strip (TON-387). */
  captainRequests: readonly CaptainRequest[] | undefined;
  requestsOpen: boolean;
  onOpenCaptainRequests: () => void;
  onCloseCaptainRequests: () => void;
  onOpenIssue: (issue: Issue) => void;
  trays: RequestTraysState;
  onPlanApproved: (mode: PermissionMode) => void;
  jumpVisible: boolean;
  jumpLeaving: boolean;
  onJumpToLatest: () => void;
  chatRoom: ReturnType<typeof useWorkstreamChatRoom>;
  queuedMessages: readonly QueuedMessage[] | undefined;
  steerQueue: readonly QueuedSteer[];
  onEditQueued: (item: QueuedSteer) => void;
  onSendNowQueued: (item: QueuedSteer) => void;
  onRemoveQueued: (item: QueuedSteer) => void;
  answerAd: ReturnType<typeof useAnswerAdSlot>;
  composerPlaceholder: string | undefined;
  harness: HarnessId;
  onHarnessChange: (h: HarnessId) => void;
  modelKey: string;
  routeId: string;
  onSelectModel: (entry: ModelCatalogEntry) => void;
  effort: EffortLevel;
  onEffortChange: (effort: EffortLevel) => void;
  fastMode: boolean;
  onFastModeChange: (fast: boolean) => void;
  planMode: boolean;
  onPlanModeChange: (plan: boolean) => void;
  permissionMode: PermissionMode;
  onPermissionModeChange: (mode: PermissionMode) => void;
  attachments: TurnAttachment[];
  onAddAttachment: (att: TurnAttachment) => void;
  onRemoveAttachment: (id: string) => void;
  onSubmit: (text: string, meta?: ComposerSubmitMeta) => void;
  onSteer: (text: string, meta?: ComposerSubmitMeta) => void;
  onSide: (question?: string) => void;
  onOpenOutcomes: (() => void) | undefined;
  onCancel: () => void;
  onCompact: () => void;
  onClearComposer: () => void;
  displayUsageTotals: ThreadUsageTotals;
  ownUsageTotals: ThreadUsageTotals;
  usageLoading: boolean;
  subagentUsage: SubagentUsageItem[];
}

const NO_MEMBERS: readonly WorkstreamMember[] = [];

export function ThreadBottomDock({
  threadId,
  thread,
  target,
  project,
  isBot,
  isPhone,
  isLoading,
  targetsLoading,
  readOnly,
  ownerName,
  effectiveCwd,
  composerCwd,
  folder,
  onCloud,
  isStreaming,
  isSubmitting,
  reconnecting,
  branch,
  branchPr,
  sandboxStatus,
  rateLimitMessage,
  diffStats,
  showingChangesTab,
  onToggleDiff,
  showPillStrip,
  showOtherPills,
  activitySummary,
  activityTab,
  activityVisible,
  onActivityTabChange,
  crewPillValue,
  crewPillLeaving,
  onOpenCrewOverview,
  integrationNotice,
  onOpenIntegrationNotice,
  captainRequests,
  requestsOpen,
  onOpenCaptainRequests,
  onCloseCaptainRequests,
  onOpenIssue,
  trays,
  onPlanApproved,
  jumpVisible,
  jumpLeaving,
  onJumpToLatest,
  chatRoom,
  queuedMessages,
  steerQueue,
  onEditQueued,
  onSendNowQueued,
  onRemoveQueued,
  answerAd,
  composerPlaceholder,
  harness,
  onHarnessChange,
  modelKey,
  routeId,
  onSelectModel,
  effort,
  onEffortChange,
  fastMode,
  onFastModeChange,
  planMode,
  onPlanModeChange,
  permissionMode,
  onPermissionModeChange,
  attachments,
  onAddAttachment,
  onRemoveAttachment,
  onSubmit,
  onSteer,
  onSide,
  onOpenOutcomes,
  onCancel,
  onCompact,
  onClearComposer,
  displayUsageTotals,
  ownUsageTotals,
  usageLoading,
  subagentUsage,
}: ThreadBottomDockProps): React.JSX.Element {
  const showFooterUsage = Boolean(isBot || thread?.isCaptain);
  const requestsPill = React.useRef<HTMLButtonElement>(null);

  return (
    <div
      className={cn(
        "relative z-20 shrink-0 bg-panel sm:px-5 sm:pb-2.5",
        isPhone
          ? "px-3 pb-[max(0.375rem,var(--safe-bottom))]"
          : "px-3 pb-2.5",
      )}
    >
      {/* Soft scroll fade directly above the dock — zero extra dead space */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 bottom-full h-11 bg-gradient-to-t from-panel from-15% via-panel/60 via-55% to-transparent"
      />

      {/* Floating pill strip overlaid over the bottom of the transcript */}
      {showPillStrip && (
        <div
          data-slot="bottom-dock-pills"
          className="pointer-events-none absolute inset-x-0 bottom-full z-20 px-3 pb-2 sm:px-5"
        >
          <div
            className={cn(
              "mx-auto flex w-full max-w-[var(--conversation-width,740px)] flex-wrap items-center gap-1.5 px-0.5",
              !thread?.isCaptain && diffStats.hasChanges ? "justify-between" : "justify-center",
            )}
          >
            {!thread?.isCaptain && diffStats.hasChanges && (
              <div className="pointer-events-auto">
                <ComposerChangesPill
                  key={threadId ?? "none"}
                  stats={diffStats}
                  active={showingChangesTab}
                  onClick={onToggleDiff}
                />
              </div>
            )}

            {showOtherPills && (
              <div className="pointer-events-auto flex min-w-0 max-w-full flex-wrap items-center justify-center gap-1.5">
                <ErrorBoundary resetKeys={[threadId]} fallback={null}>
                  <ActivityPills
                    key={threadId ?? "none"}
                    summary={activitySummary}
                    tab={activityVisible ? activityTab : null}
                    onTabChange={onActivityTabChange}
                  />
                </ErrorBoundary>

                {crewPillValue !== null && (
                  <CrewWorkingPill
                    count={crewPillValue}
                    leaving={crewPillLeaving}
                    onOpen={onOpenCrewOverview}
                  />
                )}

                {captainRequests && captainRequests.length > 0 && trays.activeTrayKind !== "requests" && (
                  <CaptainRequestsPill ref={requestsPill} count={captainRequests.length} onOpen={onOpenCaptainRequests} />
                )}

                {integrationNotice && (
                  <IntegrationNeedsYouPill
                    notice={integrationNotice}
                    onOpen={onOpenIntegrationNotice}
                  />
                )}

                <RequestTrayPills trays={trays} />

                {jumpVisible && (
                  <Pressable
                    type="button"
                    onClick={onJumpToLatest}
                    aria-label="Scroll to end"
                    aria-hidden={jumpLeaving || undefined}
                    tabIndex={jumpLeaving ? -1 : undefined}
                    data-slot="jump-to-latest"
                    className={cn(
                      DOCK_PILL_CLASS,
                      jumpLeaving ? "glass-sink-out" : "glass-rise-in",
                    )}
                  >
                    <ArrowDown className="size-3.5 shrink-0" />
                    <span>Scroll to end</span>
                  </Pressable>
                )}
              </div>
            )}
          </div>
        </div>
      )}

      <div
        className={cn(
          "mx-auto flex w-full max-w-[var(--conversation-width,740px)] flex-col",
          isPhone ? "gap-1.5" : "gap-2",
        )}
      >
        {/* 0. Unified activity drawer (Running subagents & shells, Waiting) */}
        {activityVisible && activityTab && threadId && (
          <ErrorBoundary
            resetKeys={[threadId, activityTab]}
            title="Couldn't show thread activity"
          >
            <ActivityPanel
              threadId={threadId}
              summary={activitySummary}
              tab={activityTab}
              onTabChange={onActivityTabChange}
              fullscreen={isPhone}
            />
          </ErrorBoundary>
        )}

        {/* 2. Active Floating Dock Tray (Approval > Question > Plan) */}
        {!readOnly && (
          <RequestTrays
            threadId={threadId ?? ""}
            thread={thread}
            cwd={effectiveCwd}
            trays={trays}
            onPlanApproved={onPlanApproved}
          />
        )}

        {thread?.isCaptain && threadId && (
          <CaptainRequestsTray
            key={threadId}
            captainId={threadId}
            requests={captainRequests}
            open={requestsOpen}
            covered={trays.activeTrayKind !== "requests"}
            onOpenIssue={onOpenIssue}
            onClose={() => {
              onCloseCaptainRequests();
              // Back to the button, unless the focus already moved on (to the composer).
              requestAnimationFrame(() => {
                if (document.activeElement === document.body) requestsPill.current?.focus({ preventScroll: true });
              });
            }}
          />
        )}

        {/* 2b. Messages that wait for a member's running turn (TON-228) or an update (TON-386) */}
        {threadId && queuedMessages && queuedMessages.length > 0 && (
          <QueuedMessages
            threadId={threadId}
            queue={queuedMessages}
            members={chatRoom?.members ?? NO_MEMBERS}
            canModerate={chatRoom?.canModerate}
          />
        )}

        {/* 3. Messages sent while running (waiting for next turn boundary) */}
        {!readOnly && (
          <SteerQueue
            items={steerQueue}
            onEdit={onEditQueued}
            onSendNow={onSendNowQueued}
            onRemove={onRemoveQueued}
            waitingFor={
              isCheckoutPreparing(thread)
                ? thread?.checkoutStatus?.repo || project?.name
                : undefined
            }
          />
        )}

        {/* 4. Credits, only when this thread's model or machine is billed and the
            workspace can't pay for it (TON-92) */}
        {!readOnly && (
          <ComposerCreditsNotice
            usesOfficialModel={isOfficialSelection(routeId, modelKey)}
            runsOnCloud={onCloud}
          />
        )}

        {/* The visibility observer belongs to one ad, even when this dock survives a thread switch. */}
        {answerAd === "sample" ? <AnswerAdSample /> : answerAd && (
          <AnswerAdCard key={answerAd.view ?? threadId} ad={answerAd} />
        )}

        {/* 5. Composer Card (a quiet "View only" line for read-only viewers, TON-116) */}
        {readOnly ? (
          <ReadOnlyComposer ownerName={ownerName} isCaptain={thread?.isCaptain} />
        ) : (
          <ComposerCard
            threadId={threadId}
            sideThread={Boolean(thread?.parentThreadId)}
            showContextUsage={!showFooterUsage}
            docked={isPhone}
            draftKey={threadId ?? null}
            onSubmit={onSubmit}
            onSteer={onSteer}
            onSide={onSide}
            onOpenOutcomes={onOpenOutcomes}
            onCancel={onCancel}
            onCompact={onCompact}
            onClear={onClearComposer}
            isStreaming={isStreaming}
            isSubmitting={isSubmitting}
            placeholder={composerPlaceholder}
            target={target}
            fileTargetId={thread?.targetId}
            cwd={composerCwd}
            harness={harness}
            onHarnessChange={onHarnessChange}
            modelKey={modelKey}
            routeId={routeId}
            onSelectModel={onSelectModel}
            effort={effort}
            onEffortChange={onEffortChange}
            fastMode={fastMode}
            onFastModeChange={onFastModeChange}
            planMode={planMode}
            onPlanModeChange={onPlanModeChange}
            permissionMode={permissionMode}
            onPermissionModeChange={onPermissionModeChange}
            attachments={attachments}
            onAddAttachment={onAddAttachment}
            onRemoveAttachment={onRemoveAttachment}
          />
        )}

        {/* 5. Below-composer environment & branch strip (with popover) + live hints */}
        <ComposerFooterStrip
          threadId={threadId}
          target={target}
          thread={thread}
          folder={folder}
          isCaptain={showFooterUsage}
          project={project}
          branch={branch}
          branchPr={branchPr}
          loading={
            (isLoading && !thread) ||
            (Boolean(thread?.targetId) && targetsLoading)
          }
          isStreaming={isStreaming}
          sandboxStatus={sandboxStatus}
          reconnecting={reconnecting}
          rateLimitMessage={rateLimitMessage}
          usage={displayUsageTotals}
          ownUsage={ownUsageTotals}
          usageLoading={usageLoading}
          subagents={subagentUsage}
          onCompact={readOnly ? undefined : onCompact}
        />
      </div>
    </div>
  );
}
