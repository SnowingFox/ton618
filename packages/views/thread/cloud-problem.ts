import type { NoticeDetail, NoticeTone } from "@ton618/ui";
import { formatModelDisplayName } from "./thread-metrics";

/**
 * Why a turn in Cloud stopped or never started, for its one line (TON-425): one sentence that says
 * what happened and what to do, and one next step. This is the only place that turns a Cloud code
 * into words. Errors of models, gateways and devices have their own (route-error-notice.tsx).
 */
export type CloudFix = "retry" | "continue" | "add_key" | "add_credits" | "show_sandboxes" | "switch_harness" | "open_project";

interface Entry {
  text: string;
  /** What is good to know but asks for nothing. */
  hint?: string;
  /** Something broke. All others are limits, or a choice the person has to make. */
  error?: true;
  /** The server's message is written for people: show it, and `text` only without one. */
  server?: true;
  fix?: CloudFix;
}

const PROBLEMS: Record<string, Entry> = {
  sandbox_start_failed: { text: "The cloud sandbox couldn't start. Try again.", error: true },
  cloud_unavailable: { text: "Cloud is unavailable right now. Try again later.", error: true },
  cloud_full: { text: "Cloud is full", hint: "There is no room for another sandbox right now." },
  limit_reached: { text: "Cloud stayed busy, so this thread didn't start. Try again later.", server: true },
  kept_limit_reached: { text: "You keep too many cloud sandboxes. End one to start this thread.", server: true, fix: "show_sandboxes" },
  run_limit_reached: { text: "Paused after the longest run", hint: "A sandbox runs only so long without a pause. The files are kept.", fix: "continue" },
  out_of_credits: { text: "There are no credits left for Cloud. Add some to go on.", server: true, fix: "add_credits" },
  // A higher cap helps, not credits. A message sent before that waits and starts by itself.
  member_cap: { text: "A personal spending cap is reached, so the agent stopped.", server: true, fix: "continue" },
  organization_cap: { text: "The workspace's spending cap is reached, so the agent stopped.", server: true, fix: "continue" },
  harness_missing: { text: "This agent isn't available in Cloud.", error: true, server: true, fix: "switch_harness" },
  cloud_no_route: { text: "This thread has no model that runs in Cloud. Pick one below.", fix: "add_key" },
  // Also on a computer: the project runs only on another one (TON-576).
  project_device_only: { text: "This project can't run here.", server: true, fix: "open_project" },
  cloud_subscription: { text: "Claude and Codex sign-ins don't work in Cloud. Pick another model below.", fix: "add_key" },
};

/** Codes that machines and models use too: about Cloud only when the turn ran there. */
const SHARED = new Set(["out_of_credits", "limit_reached"]);

export function isCloudProblem(code: string | undefined, cloudTurn: boolean): code is string {
  return Boolean(code && Object.hasOwn(PROBLEMS, code) && (cloudTurn || !SHARED.has(code)));
}

export function cloudProblem({ code, message = "", modelKey, requestId }: {
  code: string;
  message?: string;
  modelKey?: string;
  requestId?: string;
}): { tone: NoticeTone; text: string; hint?: string; fix: CloudFix; details: NoticeDetail[] } {
  const entry = PROBLEMS[code] ?? PROBLEMS.sandbox_start_failed!;
  const said = message.trim();
  // The server says how long it may run: "On free Cloud time a sandbox runs for at most 1 hour without a pause, …"
  const longest = code === "run_limit_reached" ? /^(.*\bat most (\d+ \w+) without a pause)\b/.exec(said) : null;
  const text = longest ? `Paused after ${longest[2]}` : entry.server && said ? sentence(said) : entry.text;
  const hint = longest ? `${longest[1]}. The files are kept.` : entry.hint;
  const details: NoticeDetail[] = [];
  if (modelKey && entry.fix === "add_key") details.push({ label: "Model", value: formatModelDisplayName(modelKey) });
  if (said && !entry.server) details.push({ label: "Message", value: said });
  if (requestId) details.push({ label: "Request ID", value: requestId });
  details.push({ label: "Code", value: code });
  return { tone: entry.error ? "error" : "neutral", text, hint, fix: entry.fix ?? "retry", details };
}

/** A server line as a sentence: a capital first, a full stop last. */
export function sentence(line: string): string {
  const text = line.trim();
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}${/[.!?…]$/.test(text) ? "" : "."}`;
}
