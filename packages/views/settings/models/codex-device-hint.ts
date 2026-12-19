import type { CodexDeviceStatus } from "@galaxia/core";

/**
 * Which ChatGPT prerequisite a failed Codex device sign-in points at, if any.
 *
 * - `personal`: the account must turn on "Enable device code authorization for Codex"
 *   (ChatGPT Settings → Security).
 * - `workspace`: a workspace owner must allow device-code sign-in (Workspace settings →
 *   Permissions & roles → Codex Local).
 */
export type CodexPrerequisiteHint = "personal" | "workspace";

export interface CodexDeviceOutcome {
  /** `CodexDeviceSession.status` of the settled session. */
  status?: CodexDeviceStatus;
  /** `CodexDeviceSession.message` of the settled session. */
  message?: string;
  /** Error message of a failed start (`POST /api/model-connections/codex/device`). */
  error?: string;
}

const DEVICE_CODE = /device[\s_-]?(code|auth)/;
const WORKSPACE = /\b(workspace|admin|administrator|owner)\b/;
const NEEDS_ENABLING = /\b(enable|enabled|disabled|turn on|security settings?)\b/;

/**
 * Decides whether to show the device-code prerequisite hint. It is shown only for the errors
 * that mean the setting is off, never for pending, connected, expired or unreachable sessions:
 *
 * - OpenAI's own wording when it is passed through ("Enable device code authorization for Codex
 *   in ChatGPT Security Settings…", "Please contact your workspace admin to enable device code
 *   authentication").
 * - A `denied` session: the server maps OpenAI's refusal of the code to `denied` ("OpenAI refused
 *   the sign-in"), and a disabled device-code setting is what makes OpenAI refuse it.
 */
export function codexPrerequisiteHint(
  outcome: CodexDeviceOutcome,
): CodexPrerequisiteHint | null {
  if (outcome.status === "pending" || outcome.status === "connected") return null;
  const text = [outcome.message, outcome.error]
    .filter(Boolean)
    .join(" ")
    .toLowerCase();
  if (DEVICE_CODE.test(text) && NEEDS_ENABLING.test(text)) {
    return WORKSPACE.test(text) ? "workspace" : "personal";
  }
  if (outcome.status === "denied") return "personal";
  return null;
}
