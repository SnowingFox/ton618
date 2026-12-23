import type { WorkspaceEvent } from "../protocol/events";

/** Valid `type` values carried on the workspace WebSocket stream. */
export const WORKSPACE_EVENT_TYPES = [
  "thread.created",
  "thread.updated",
  "thread.deleted",
  "thread.checkout",
  "thread.queue",
  "turn.reaction",
  "target.status",
  "node.status",
  "quota.updated",
  "providers.updated",
  "job.started",
  "job.progress",
  "job.completed",
  "job.failed",
  "git.changed",
  "projects.updated",
  "workspace.members_changed",
  "machine.updated",
  "machine.deleted",
  "prebuild.updated",
  "billing.updated",
  "device.pairing",
  "devices.changed",
  "browser.tabs",
  "connectors.updated",
  "connector.account_linked",
  "connector.account_unlinked",
  "issue.created",
  "issue.updated",
  "issue.deleted",
  "flow.created",
  "flow.updated",
  "flow.deleted",
  "automation.created",
  "automation.updated",
  "automation.deleted",
  "automation.run",
  "wakeup.changed",
  "outcome.created",
  "outcome.updated",
  "outcome.deleted",
  "drive.updated",
  "memory.updated",
  "cloud_sandbox.updated",
  "cloud_snapshot.updated",
  "cloud_service.updated",
  "sandbox_preview.updated",
  "pong",
] as const;

type WorkspaceEnvelopeEventType = (typeof WORKSPACE_EVENT_TYPES)[number];
type ExpectedWorkspaceEnvelopeType = WorkspaceEvent["type"] | "pong";
type MissingWorkspaceEventTypes = Exclude<
  ExpectedWorkspaceEnvelopeType,
  WorkspaceEnvelopeEventType
>;
type ExtraWorkspaceEventTypes = Exclude<
  WorkspaceEnvelopeEventType,
  ExpectedWorkspaceEnvelopeType
>;
const _assertWorkspaceEventTypesComplete: MissingWorkspaceEventTypes extends never
  ? true
  : never = true;
const _assertWorkspaceEventTypesExact: ExtraWorkspaceEventTypes extends never
  ? true
  : never = true;
void _assertWorkspaceEventTypesComplete;
void _assertWorkspaceEventTypesExact;

const NESTED_WORKSPACE_ID_KEYS = [
  "thread",
  "target",
  "node",
  "quota",
  "sandbox",
  "issue",
  "flow",
  "automation",
  "outcome",
  "machine",
  "pairing",
  "linked",
] as const;

function readTrimmedString(value: unknown): string | null {
  if (typeof value !== "string") return null;
  const trimmed = value.trim();
  return trimmed ? trimmed : null;
}

/**
 * Extract any workspace ID carried by a workspace WS event (top-level or on its
 * primary payload entity) so `WorkspaceWSClient` can drop cross-workspace frames.
 */
export function extractWorkspaceEventWorkspaceId(event: unknown): string | null {
  if (!event || typeof event !== "object") return null;
  const record = event as Record<string, unknown>;
  const direct = readTrimmedString(record.workspaceId);
  if (direct) return direct;
  for (const key of NESTED_WORKSPACE_ID_KEYS) {
    const nested = record[key];
    if (nested && typeof nested === "object") {
      const wsId = readTrimmedString((nested as Record<string, unknown>).workspaceId);
      if (wsId) return wsId;
    }
  }
  return null;
}
