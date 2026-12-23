import type { NoticeDetail, NoticeTone } from "@ton618/ui";
import { formatModelDisplayName } from "./thread-metrics";

/**
 * Why a turn in Cloud stopped or never started, for its one line (TON-425): one sentence that says
 * what happened and what to do, and one next step. This is the only place that turns a Cloud code
 * into words. Errors of models, gateways and devices have their own cards.
 */
export type CloudFix = "retry" | "add_key" | "add_credits" | "show_sandboxes" | "switch_harness";

interface Entry {
  text: string;
  /** Something broke. All others are limits, or a choice the person has to make. */
  error?: true;
  /** The server's message is written for people: show it, and `text` only without one. */
  server?: true;
  fix?: CloudFix;
}

const PROBLEMS: Record<string, Entry> = {
  sandbox_start_failed: { text: "The cloud sandbox couldn't start. Try again.", error: true },
  cloud_unavailable: { text: "Cloud is unavailable right now. Try again later.", error: true },
  cloud_full: { text: "Cloud has no room right now. Try again later." },
  limit_reached: { text: "Cloud stayed busy, so this thread didn't start. Try again later.", server: true },
  kept_limit_reached: { text: "You keep too many cloud sandboxes. End one to start this thread.", server: true, fix: "show_sandboxes" },
  run_limit_reached: { text: "Cloud runs a thread only for so long without a break. Send a message to go on.", server: true },
  out_of_credits: { text: "There are no credits left for Cloud. Add some to go on.", server: true, fix: "add_credits" },
  harness_missing: { text: "This agent isn't available in Cloud.", error: true, server: true, fix: "switch_harness" },
  cloud_no_route: { text: "This thread has no model that runs in Cloud. Pick one below.", fix: "add_key" },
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
}): { tone: NoticeTone; text: string; fix: CloudFix; details: NoticeDetail[] } {
  const entry = PROBLEMS[code] ?? PROBLEMS.sandbox_start_failed!;
  const said = message.trim();
  const text = entry.server && said ? sentence(said) : entry.text;
  const details: NoticeDetail[] = [];
  if (modelKey && entry.fix === "add_key") details.push({ label: "Model", value: formatModelDisplayName(modelKey) });
  if (said && !entry.server) details.push({ label: "Message", value: said });
  if (requestId) details.push({ label: "Request ID", value: requestId });
  details.push({ label: "Code", value: code });
  return { tone: entry.error ? "error" : "neutral", text, fix: entry.fix ?? "retry", details };
}

/** A server line as a sentence: a capital first, a full stop last. */
export function sentence(line: string): string {
  const text = line.trim();
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}${/[.!?…]$/.test(text) ? "" : "."}`;
}
