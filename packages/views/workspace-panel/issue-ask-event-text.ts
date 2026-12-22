import type { IssueEvent } from "@ton618/core";
import type { IssueEventPart } from "./issue-model";

function text(ev: IssueEvent, key: "question" | "answer"): string {
  const value = ev.data?.[key];
  return typeof value === "string" ? value : "";
}

/** Activity wording for a "Needs you" question: asked, then answered or skipped. */
export function describeAskEventParts(ev: IssueEvent): IssueEventPart[] {
  const question = text(ev, "question");
  const quoted: IssueEventPart = { text: `“${question}”`, emphasis: true };
  if (ev.kind === "asked") return question ? [{ text: "asked " }, quoted] : [{ text: "asked a question" }];
  if (ev.kind === "skipped") return question ? [{ text: "skipped " }, quoted] : [{ text: "skipped the question" }];
  const answer = text(ev, "answer");
  if (!answer) return [{ text: "answered" }];
  const given: IssueEventPart = { text: answer, emphasis: true };
  return question ? [{ text: "answered " }, quoted, { text: " → " }, given] : [{ text: "answered " }, given];
}
