import type { Automation, Flow, Issue, IssueAsk, IssueAskOption, IssueDetail, Thread } from "@ton618/core";
import { botOverviewSections } from "../workspace-panel/issue-model";
import type { OutcomeDecision } from "../workspace-panel/outcomes-tab";

interface Item {
  key: string;
  title: string;
  body?: string;
  createdAt?: string;
}

export type NeedsYouItem = Item & (
  | { kind: "issue"; issue: Issue; ask?: IssueAsk }
  | { kind: "thread"; threadId: string; issue?: Issue }
  | { kind: "automation"; id: string }
  | { kind: "outcome"; decision: OutcomeDecision }
  | { kind: "flow"; code: string }
);

export function issueRequestKey(issue: Issue): string {
  const ask = issue.activeAsk;
  return `issue:${issue.id}:${ask?.id || ask?.createdAt || issue.updatedAt}`;
}

/** The list may lag a replacement question or a change in answer permissions. */
export function canAnswerRequest(
  item: NeedsYouItem | undefined,
  detail: Pick<IssueDetail, "issue" | "canAnswer"> | undefined,
): boolean {
  if (item?.kind !== "issue" || !detail || detail.canAnswer === false) return false;
  const { issue } = detail;
  return issue.status === "needs_you" && issueRequestKey(issue) === item.key &&
    (!issue.activeAsk || issue.activeAsk.status === "pending");
}

/** Keep the original label as the answer, even when its recommendation becomes a badge. */
export function askOption(option: IssueAskOption & { recommended?: boolean }) {
  const label = option.label.replace(/\s*\(recommended\)/i, "").trim();
  return {
    label: label || option.label,
    description: option.description?.trim(),
    recommended: Boolean(option.recommended || /\(recommended\)/i.test(option.label)),
    answer: option.label,
  };
}

export function optionIndexForKey(key: string, index: number, count: number): number | null {
  if (!count) return null;
  if (key === "ArrowUp") return (index + count - 1) % count;
  if (key === "ArrowDown") return (index + 1) % count;
  if (/^[1-9]$/.test(key) && Number(key) <= count) return Number(key) - 1;
  return null;
}

/** Match Overview's de-duplication. Only an explicit needs_you issue accepts an answer.
 * A derived flag can instead mean a permission or plan must be reviewed in a crew thread. */
export function needsYouItems({
  issues = [], crew = [], automations = [], outcomes = [], flows = [],
}: {
  issues?: readonly Issue[];
  crew?: readonly Thread[];
  automations?: readonly Automation[];
  outcomes?: readonly OutcomeDecision[];
  flows?: readonly Flow[];
}): NeedsYouItem[] {
  const { needsYouIssues, needsYouThreads } = botOverviewSections(issues, crew);
  const asks: NeedsYouItem[] = [];
  const other: NeedsYouItem[] = [];
  for (const issue of needsYouIssues) {
    const key = issueRequestKey(issue);
    const ask = issue.activeAsk;
    if (issue.status === "needs_you" && (!ask || ask.status === "pending")) {
      const title = ask?.question.trim() || issue.title;
      const body = ask?.context?.trim() || issue.description?.trim();
      const item: NeedsYouItem = {
        key, kind: "issue", issue, ask, title, body: body === title ? undefined : body,
        createdAt: ask?.createdAt || issue.updatedAt,
      };
      (ask && !ask.legacy ? asks : other).push(item);
    } else if (issue.assignedThreadId && issue.status !== "needs_you") {
      other.push({
        key, kind: "thread", issue, threadId: issue.assignedThreadId,
        title: issue.title, body: issue.description, createdAt: issue.updatedAt,
      });
    }
  }
  for (const thread of needsYouThreads) {
    other.push({
      key: `thread:${thread.id}:${thread.status}:${thread.updatedAt}`,
      kind: "thread", threadId: thread.id, title: thread.title || "Review crew request",
      createdAt: thread.updatedAt,
    });
  }
  for (const decision of outcomes) {
    other.push({
      key: `outcome:${decision.key}:${decision.card?.turnId ?? ""}`,
      kind: "outcome", title: decision.title, decision,
    });
  }
  for (const a of automations) {
    if (a.approval !== "pending") continue;
    other.push({
      key: `automation:${a.id}:${a.updatedAt}`, kind: "automation", id: a.id,
      title: a.name, body: a.whenSummary, createdAt: a.createdAt,
    });
  }
  for (const flow of flows) {
    if (flow.state !== "active") continue;
    for (const proposal of flow.proposals ?? []) {
      if (proposal.state !== "pending") continue;
      other.push({
        key: `proposal:${proposal.id}`, kind: "flow", code: flow.code,
        title: proposal.summary, body: proposal.detail, createdAt: proposal.createdAt,
      });
    }
  }
  return [...asks, ...other];
}
