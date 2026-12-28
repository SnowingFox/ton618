import type {
  CaptainAvatar,
  CaptainCard,
  ExecutionTarget,
  HarnessId,
  UpdateCaptainInput,
} from "@ton618/core";
import { NO_PROJECT } from "../captains/captain-dialog-model";
import { IN_CLOUD } from "../projects/machine-menu";

export interface ConnectorAgentDraft {
  name?: string;
  avatar?: CaptainAvatar;
  runtime: string;
  projectId: string;
  harness: HarnessId;
  modelKey: string;
  routeId: string;
}

/** Positive online confirmation: unknown, probing, error, and offline targets are not eligible (M3). */
export function isTargetOnline(
  target: Pick<ExecutionTarget, "status"> | undefined,
): boolean {
  return target?.status === "online";
}

/** Pick an eligible default runtime: Cloud when enabled, else a confirmed online device, else none (""). */
export function defaultConnectorRuntime(
  targets: readonly ExecutionTarget[],
  cloudOn: boolean,
  preferredTarget?: ExecutionTarget,
): string {
  if (cloudOn) return IN_CLOUD;
  if (isTargetOnline(preferredTarget)) return preferredTarget!.id;
  const online = targets.find((t) => isTargetOnline(t));
  return online ? online.id : "";
}

/** True only when the selected runtime can execute (Cloud enabled, or a confirmed online device). */
export function isConnectorRuntimeReady(
  runtime: string,
  cloudOn: boolean,
  selectedTarget: ExecutionTarget | undefined,
): boolean {
  if (runtime === IN_CLOUD) return cloudOn;
  return isTargetOnline(selectedTarget);
}

function sameAvatar(a?: CaptainAvatar, b?: CaptainAvatar): boolean {
  if (!a && !b) return true;
  if (!a || !b) return false;
  return a.kind === b.kind && a.value === b.value && (a.background ?? "") === (b.background ?? "");
}

/** Build a full reconciliation PATCH from a draft (used after an ambiguous write failure). */
export function fullConnectorAgentPatch(draft: ConnectorAgentDraft): UpdateCaptainInput {
  const nextRunOn: "cloud" | "target" = draft.runtime === IN_CLOUD ? "cloud" : "target";
  const nextTargetId = nextRunOn === "cloud" ? "" : draft.runtime;
  return {
    ...(draft.name?.trim() ? { name: draft.name.trim() } : {}),
    ...(draft.avatar ? { avatar: draft.avatar } : {}),
    runOn: nextRunOn,
    targetId: nextTargetId,
    projectId: draft.projectId === NO_PROJECT ? "" : draft.projectId,
    harness: draft.harness,
    modelKey: draft.modelKey || undefined,
    routeId: draft.routeId || undefined,
  };
}

/**
 * Compute a minimal PATCH body against a loaded `CaptainCard`.
 * Returns `null` when nothing changed so untouched fields (like `projectId`) are never sent or cleared.
 */
export function diffConnectorAgentPatch(
  card: CaptainCard,
  draft: ConnectorAgentDraft,
): UpdateCaptainInput | null {
  const patch: UpdateCaptainInput = {};
  let changed = false;

  if (draft.name !== undefined) {
    const trimmed = draft.name.trim();
    if (trimmed && trimmed !== (card.title || "").trim()) {
      patch.name = trimmed;
      changed = true;
    }
  }
  if (draft.avatar !== undefined && !sameAvatar(draft.avatar, card.captainAvatar)) {
    patch.avatar = draft.avatar;
    changed = true;
  }

  const cardRunOn: "cloud" | "target" = card.runOn === "cloud" ? "cloud" : "target";
  const nextRunOn: "cloud" | "target" = draft.runtime === IN_CLOUD ? "cloud" : "target";
  const cardTargetId = cardRunOn === "cloud" ? "" : card.targetId || "";
  const nextTargetId = nextRunOn === "cloud" ? "" : draft.runtime;
  if (nextRunOn !== cardRunOn || nextTargetId !== cardTargetId) {
    patch.runOn = nextRunOn;
    patch.targetId = nextTargetId;
    changed = true;
  }

  const cardProjectId = card.projectId || NO_PROJECT;
  if (draft.projectId !== cardProjectId) {
    patch.projectId = draft.projectId === NO_PROJECT ? "" : draft.projectId;
    changed = true;
  }

  if (draft.harness !== (card.harness ?? "claude-code")) {
    patch.harness = draft.harness;
    changed = true;
  }
  if (draft.modelKey !== (card.modelKey ?? "")) {
    patch.modelKey = draft.modelKey || undefined;
    changed = true;
  }
  if (draft.routeId !== (card.routeId ?? "")) {
    patch.routeId = draft.routeId || undefined;
    changed = true;
  }

  return changed ? patch : null;
}
