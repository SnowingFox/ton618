import type { Automation, CaptainCrewThread, Flow, Issue, IssueAsk, IssueAskOption, IssueDetail } from "@ton618/core";
import { botOverviewSections, isThreadAwaitingOwner } from "../workspace-panel/issue-model";
import type { OutcomeDecision } from "../workspace-panel/outcomes-tab";

interface Item {
  key: string;
  title: string;
  body?: string;
  createdAt?: string;
  /** Missing gate identities can be collapsed but never hidden persistently. */
  collapseOnly?: boolean;
}

export type NeedsYouItem = Item & (
  | { kind: "issue"; issue: Issue; ask?: IssueAsk }
  | { kind: "thread"; threadId: string; issue?: Issue }
  | { kind: "automation"; id: string }
  | { kind: "outcome"; decision: OutcomeDecision }
  | { kind: "flow"; code: string }
);

/** Title-only requests have no comment. Their version matches legacyAskID on the server. */
export function issueAnswerId(issue: Issue): string | undefined {
  if (issue.activeAsk) return issue.activeAsk.id?.trim() || undefined;
  return issue.updatedAt ? `legacy:${issue.updatedAt}` : undefined;
}

export function issueRequestKey(issue: Issue): string {
  return `issue:${issue.id}:${issueAnswerId(issue) ?? "unversioned"}`;
}

/** Expire hidden decisions as soon as they leave the pending queue. */
export function retainPendingDismissals(hidden: Set<string>, pending: readonly NeedsYouItem[]) {
  if (hidden.size === 0) return hidden;
  const current = new Set(pending.filter((item) => !item.collapseOnly && hidden.has(item.key)).map((item) => item.key));
  return current.size === hidden.size ? hidden : current;
}

function crewRequest(threadId: string, thread?: CaptainCrewThread, issue?: Issue): NeedsYouItem {
  const gates = thread?.pendingGateIds;
  return {
    kind: "thread", threadId, issue,
    key: `thread:${threadId}:${JSON.stringify(gates ?? [])}`,
    collapseOnly: !gates?.length,
    title: issue?.title || thread?.title || "Review crew request",
    body: issue?.description,
    createdAt: thread?.updatedAt || issue?.updatedAt,
  };
}

/** The list may lag a replacement question or a change in answer permissions. */
export function canAnswerRequest(
  item: NeedsYouItem | undefined,
  detail: Pick<IssueDetail, "issue" | "canAnswer"> | undefined,
): boolean {
  if (item?.kind !== "issue" || !detail || detail.canAnswer === false) return false;
  const { issue } = detail;
  return issue.status === "needs_you" && Boolean(issueAnswerId(issue)) && issueRequestKey(issue) === item.key &&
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
  crew?: readonly CaptainCrewThread[];
  automations?: readonly Automation[];
  outcomes?: readonly OutcomeDecision[];
  flows?: readonly Flow[];
}): NeedsYouItem[] {
  const { needsYouIssues, needsYouThreads } = botOverviewSections(issues, crew);
  const byThread = new Map(crew.map((thread) => [thread.id, thread]));
  const linkedCrew = new Set<string>();
  const asks: NeedsYouItem[] = [];
  const other: NeedsYouItem[] = [];
  for (const issue of needsYouIssues) {
    const ask = issue.activeAsk;
    if (issue.status === "needs_you" && (!ask || ask.status === "pending")) {
      const title = ask?.question.trim() || issue.title;
      const body = ask?.context?.trim() || issue.description?.trim();
      const item: NeedsYouItem = {
        key: issueRequestKey(issue), collapseOnly: !issueAnswerId(issue),
        kind: "issue", issue, ask, title, body: body === title ? undefined : body,
        createdAt: ask?.createdAt || issue.updatedAt,
      };
      (ask && !ask.legacy ? asks : other).push(item);
    } else if (issue.assignedThreadId && issue.status !== "needs_you") {
      const owner = byThread.get(issue.assignedThreadId);
      if (!linkedCrew.has(issue.assignedThreadId) && (!owner || isThreadAwaitingOwner(owner.status))) {
        linkedCrew.add(issue.assignedThreadId);
        other.push(crewRequest(issue.assignedThreadId, owner, issue));
      }
    }
  }
  for (const thread of needsYouThreads) {
    other.push(crewRequest(thread.id, byThread.get(thread.id)));
  }
  for (const decision of outcomes) {
    other.push({
      key: `outcome:${decision.key}:${decision.requestId ?? decision.card?.turnId ?? ""}`,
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
