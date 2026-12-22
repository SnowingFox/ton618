import * as React from "react";
import {
  ArrowDown,
  FileText,
  HelpCircle,
  ShieldAlert,
  X,
} from "lucide-react";
import type {
  ApprovalBlock,
  EffortLevel,
  ExecutionTarget,
  HarnessId,
  Issue,
  ModelCatalogEntry,
  PermissionMode,
  PlanBlock,
  Project,
  PullRequestInfo,
  QuestionBlock,
  QueuedMessage,
  WorkstreamMember,
  Thread,
  ThreadFolder,
  TurnAttachment,
  TurnRecord,
} from "@ton618/core";
import { ErrorBoundary, Pressable, cn } from "@ton618/ui";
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
import { ApprovalTray } from "./approval-tray";
import { ComposerChangesPill } from "./changes-pill";
import { isCheckoutPreparing } from "./checkout-status-model";
import { ComposerFooterStrip } from "./composer-footer-strip";
import { CrewWorkingPill } from "./crew-working-pill";
import type { PlanDockState } from "./dock-model";
import {
  IntegrationNeedsYouPill,
  type useIntegrationNeedsYou,
} from "./integration-needs-you";
import type { CaptainRequest } from "./captain-requests-model";
import { CaptainRequestsPill } from "./captain-requests-pill";
import { CaptainRequestsTray } from "./captain-requests-tray";
import { PlanTray } from "./plan-tray";
import { QuestionTray } from "./question-tray";
import { ReadOnlyComposer } from "./read-only-composer";
import { SteerQueue, type QueuedSteer } from "./steer-queue";
import type { DiffChangeStats, ThreadUsageTotals } from "./thread-metrics";
import type { SubagentUsageItem } from "./thread-usage-popover";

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
  pendingApprovals: ApprovalBlock[];
  activeApproval: ApprovalBlock | null;
  approvalMinimized: boolean;
  onSetMinimizedApprovalId: (id: string | null) => void;
  activeQuestion: QuestionBlock | null;
  questionMinimized: boolean;
  onSetMinimizedQuestionId: (id: string | null) => void;
  activePlan: PlanBlock | null;
  planDock: PlanDockState;
  activeTrayKind: "approval" | "question" | "requests" | "plan" | null;
  onSetMinimizedPlanId: (id: string | null) => void;
  onSetDismissedPlanId: (id: string | null) => void;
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
  pendingApprovals,
  activeApproval,
  approvalMinimized,
  onSetMinimizedApprovalId,
  activeQuestion,
  questionMinimized,
  onSetMinimizedQuestionId,
  activePlan,
  planDock,
  activeTrayKind,
  onSetMinimizedPlanId,
  onSetDismissedPlanId,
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

                {captainRequests && captainRequests.length > 0 && activeTrayKind !== "requests" && (
                  <CaptainRequestsPill ref={requestsPill} count={captainRequests.length} onOpen={onOpenCaptainRequests} />
                )}

                {integrationNotice && (
                  <IntegrationNeedsYouPill
                    notice={integrationNotice}
                    onOpen={onOpenIntegrationNotice}
                  />
                )}

                {activeApproval && approvalMinimized && (
                  <Pressable
                    type="button"
                    onClick={() => onSetMinimizedApprovalId(null)}
                    className={DOCK_PILL_CLASS}
                  >
                    <ShieldAlert className="size-3.5 text-muted-foreground-2" />
                    <span>
                      Approval
                      {pendingApprovals.length > 1
                        ? ` (${pendingApprovals.length})`
                        : ""}
                    </span>
                  </Pressable>
                )}

                {activeQuestion &&
                  (questionMinimized || activeTrayKind !== "question") && (
                    <Pressable
                      type="button"
                      onClick={() => {
                        onSetMinimizedQuestionId(null);
                        if (activeApproval) {
                          onSetMinimizedApprovalId(activeApproval.approvalId);
                        }
                      }}
                      className={DOCK_PILL_CLASS}
                    >
                      <HelpCircle className="size-3.5 text-muted-foreground-2" />
                      <span>Question</span>
                    </Pressable>
                  )}

                {activePlan && planDock === "pill" && (
                  <span
                    data-slot="plan-pill"
                    className={cn(DOCK_PILL_CLASS, "group/plan-pill gap-1 pr-1")}
                  >
                    <Pressable
                      type="button"
                      onClick={() => {
                        onSetMinimizedPlanId(null);
                        if (activeApproval) {
                          onSetMinimizedApprovalId(activeApproval.approvalId);
                        }
                        if (activeQuestion) {
                          onSetMinimizedQuestionId(activeQuestion.questionId);
                        }
                      }}
                      className="inline-flex cursor-pointer items-center gap-1.5 outline-none"
                    >
                      <FileText className="size-3.5 text-foreground/75" />
                      <span>Plan</span>
                    </Pressable>
                    <Pressable
                      type="button"
                      aria-label="Dismiss plan"
                      title="Dismiss until the next plan"
                      onClick={() => onSetDismissedPlanId(activePlan.planId)}
                      className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 opacity-60 outline-none transition-[opacity,background-color] group-hover/plan-pill:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
                    >
                      <X className="size-3" />
                    </Pressable>
                  </span>
                )}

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
        {activeTrayKind === "approval" && activeApproval && !readOnly && (
          <ApprovalTray
            threadId={threadId ?? ""}
            targetId={thread?.targetId}
            cwd={effectiveCwd}
            approvals={pendingApprovals}
            minimized={approvalMinimized}
            onMinimizedChange={(min) =>
              onSetMinimizedApprovalId(min ? activeApproval.approvalId : null)
            }
          />
        )}

        {activeTrayKind === "question" && activeQuestion && !readOnly && (
          <QuestionTray
            threadId={threadId ?? ""}
            block={activeQuestion}
            harness={thread?.harness}
            minimized={questionMinimized}
            onMinimizedChange={(min) =>
              onSetMinimizedQuestionId(min ? activeQuestion.questionId : null)
            }
          />
        )}

        {thread?.isCaptain && threadId && (
          <CaptainRequestsTray
            key={threadId}
            captainId={threadId}
            requests={captainRequests}
            open={requestsOpen}
            covered={activeTrayKind !== "requests"}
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

        {activePlan && planDock !== "hidden" && !readOnly && (
          <PlanTray
            threadId={threadId ?? ""}
            plan={activePlan}
            minimized={activeTrayKind !== "plan"}
            onMinimizedChange={(min) =>
              onSetMinimizedPlanId(min ? activePlan.planId : null)
            }
            onPlanApproved={onPlanApproved}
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
