// ---------------------------------------------------------------------------
// Automations and durable wake-ups (TON-168). Mirrors server/internal/protocol/automations.go.
// ---------------------------------------------------------------------------

import type { HarnessId } from "./blocks";

export type AutomationTargetKind = "captain" | "project";
export type AutomationThreadMode = "new" | "single";
export type AutomationTriggerKind = "schedule" | "once" | "manual";
export type AutomationRunStatus = "queued" | "running" | "done" | "failed" | "skipped";
export type AutomationApproval = "" | "pending" | "approved" | "rejected";

export interface AutomationTrigger {
  id: string;
  kind: AutomationTriggerKind;
  /** 5-field cron in `timezone` (schedule). */
  cron?: string;
  /** IANA zone (schedule, once). */
  timezone?: string;
  /** RFC3339 (once). */
  runAt?: string;
  /** Plain language: "Weekdays at 9:00 AM Asia/Shanghai". */
  summary?: string;
  nextFireAt?: string;
  lastFiredAt?: string;
  position: number;
}

export interface AutomationRunAs {
  userId: string;
  name?: string;
  email?: string;
}

export interface AutomationRun {
  id: string;
  automationId: string;
  triggerId?: string;
  /** schedule | once | manual | test */
  triggerKind: string;
  status: AutomationRunStatus;
  reason?: string;
  /** How many scheduled times this one run covers (missed while ton618 was offline). */
  folded?: number;
  scheduledFor?: string;
  threadId?: string;
  threadCode?: string;
  threadTitle?: string;
  turnId?: string;
  costUsd: number;
  /** When a quota/429 failure will automatically retry (RFC3339). */
  retryAt?: string;
  retryCount?: number;
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
}

export interface Automation {
  id: string;
  workspaceId?: string;
  name: string;
  description?: string;
  instructions: string;
  targetKind: AutomationTargetKind;
  captainId?: string;
  captainTitle?: string;
  projectId?: string;
  projectName?: string;
  threadMode: AutomationThreadMode;
  standingThreadId?: string;
  standingThreadCode?: string;
  runAs: AutomationRunAs;
  createdByUserId?: string;
  createdByName?: string;
  /** The captain that drafted it from chat (it waits for approval). */
  createdByThreadId?: string;
  enabled: boolean;
  disabledReason?: string;
  approval?: AutomationApproval;
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  maxRunsPerDay: number;
  preflight?: string;
  notifyOnFailure?: boolean;
  outcomeId?: string;
  outcomeMetric?: string;
  triggers: AutomationTrigger[];
  whenSummary?: string;
  nextRunAt?: string;
  lastRun?: AutomationRun;
  runs30d: number;
  costUsd30d: number;
  createdAt: string;
  updatedAt: string;
  canEdit: boolean;
}

export interface AutomationUsageDay {
  /** YYYY-MM-DD (UTC) */
  date: string;
  runs: number;
  skipped: number;
  costUsd: number;
}

export interface AutomationDetail {
  automation: Automation;
  runs: AutomationRun[];
  usage: AutomationUsageDay[];
}

export interface AutomationTriggerInput {
  kind: AutomationTriggerKind;
  cron?: string;
  timezone?: string;
  runAt?: string;
}

export interface CreateAutomationInput {
  name: string;
  description?: string;
  instructions: string;
  targetKind?: AutomationTargetKind;
  captainId?: string;
  projectId?: string;
  threadMode?: AutomationThreadMode;
  enabled?: boolean;
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  maxRunsPerDay?: number;
  preflight?: string;
  notifyOnFailure?: boolean;
  triggers: AutomationTriggerInput[];
}

export type UpdateAutomationInput = Partial<Omit<CreateAutomationInput, "triggers">> & {
  triggers?: AutomationTriggerInput[];
};

export interface ListAutomationsParams {
  captainId?: string;
  projectId?: string;
  enabled?: "on" | "off";
  mine?: boolean;
  limit?: number;
}

export type ThreadWakeupSource = "timer" | "automation" | "outcome" | "restart";
export type ThreadWakeupStatus = "pending" | "fired" | "cancelled" | "failed";

export interface ThreadWakeup {
  id: string;
  threadId: string;
  threadCode?: string;
  threadTitle?: string;
  fireAt: string;
  message: string;
  source: ThreadWakeupSource;
  automationId?: string;
  outcomeId?: string;
  metric?: string;
  createdByUserId?: string;
  createdByThreadId?: string;
  status: ThreadWakeupStatus;
  error?: string;
  turnId?: string;
  createdAt: string;
  firedAt?: string;
}

export interface CreateThreadWakeupInput {
  fireAt?: string;
  inSeconds?: number;
  message: string;
}

/** What a thread waits for: its soonest pending wake-up (Thread.waiting). */
export interface ThreadWaiting {
  /** RFC3339 */
  until: string;
  /** "Reminder you set" | "Scheduled · <automation>" | "Outcome check · <metric>" | "Continues after the server restart" */
  reason: string;
  source: ThreadWakeupSource;
  wakeupId: string;
  automationId?: string;
}
