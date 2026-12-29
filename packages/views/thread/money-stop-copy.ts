import type { WorkPause } from "@ton618/core";
import type { NoticeDetail } from "@ton618/ui";
import { listed } from "../billing/work-pause-model";
import type { TurnErrorCopy, TurnErrorFix } from "./turn-error-model";

/**
 * A turn that credits or a spending cap stopped (TON-618): what is used up, who can change that, and when it goes on by
 * itself. Never an amount: whoever may open the thread reads it.
 */
const TITLES = new Map([
  ["out_of_credits", "The workspace's credits are used up"],
  ["model_out_of_credits", "Official models need credits"],
  ["member_cap", "A personal spending cap is reached"],
  ["organization_cap", "The workspace's spending cap is reached"],
]);

export function isMoneyStop(code: string | undefined): boolean {
  return Boolean(code && TITLES.has(code));
}

export interface MoneyStopFacts {
  code: string;
  message?: string;
  resetsAt?: string;
  raisedBy?: WorkPause["raisedBy"];
  requestId?: string;
  /** The viewer is an owner or admin of the workspace. */
  canManage?: boolean;
  now?: number;
}

export function moneyStopCopy({ code, message = "", resetsAt, raisedBy, requestId, canManage = false, now = Date.now() }: MoneyStopFacts): TurnErrorCopy {
  const cap = code === "member_cap" || code === "organization_cap";
  // The server's sentence for a sandbox that nothing pays for any more. The names in it are for turns stored without `raisedBy`.
  const stopped = /, so the agent stopped\. The files are kept\. Send a message to continue (?:after a top-up|once it is raised)(?:, or on (\w+ \d+))?\.(?: (.+) can (?:add credits|raise it)\.)?$/.exec(message);
  const who = listed((raisedBy ?? []).map((p) => p.name).filter(Boolean)) || stopped?.[2] || "An owner or admin";
  const at = Date.parse(resetsAt ?? "");
  const day = at ? new Date(at).toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" }) : stopped?.[1];
  const text = at && at <= now
    ? "A new month has begun, so it can go on."
    : `${who} can ${cap ? "raise it" : "add credits"}.${day ? ` ${cap ? "It starts again" : "There are new ones"} on ${day}.` : ""}`;
  const details: NoticeDetail[] = [];
  if (message && !stopped && !/^out of credits$/i.test(message)) details.push({ label: "Message", value: message });
  if (requestId) details.push({ label: "Request ID", value: requestId });
  // Only for those who can do it. The others read whom to ask.
  const fixes: TurnErrorFix[] = !canManage ? []
    : cap ? [{ label: "Raise the cap", href: "/settings/billing" }]
    : [{ label: "Add credits", addCredits: code === "model_out_of_credits" ? "llm" : "machine" }];
  // Another model needs no credits of ours, but a sandbox does.
  if (!stopped && code !== "out_of_credits") fixes.push({ label: "Use a different model", pickModel: true });
  // A cap mostly refuses a call in the middle of a turn, and Retry would drop what the agent did until then.
  return { tone: "neutral", title: TITLES.get(code)!, text: stopped ? `${text} The files are kept.` : text, details, fixes, retry: stopped || cap ? "continue" : "quiet" };
}
