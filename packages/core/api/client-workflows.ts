import type {
  Automation,
  AutomationDetail,
  AutomationRun,
  CreateAutomationInput,
  CreateThreadWakeupInput,
  ListAutomationsParams,
  ThreadWakeup,
  UpdateAutomationInput,
} from "../protocol/automations";
import type {
  AnswerIssueAskInput,
  AskIssueInput,
  CreateIssueInput,
  CreateIssueLinkInput,
  GitHubIssueSummary,
  Issue,
  IssueComment,
  IssueDetail,
  IssueAnswerItem,
  IssueAnswerResult,
  IssueEvent,
  IssueEventsFilter,
  IssueCounts,
  IssueGroupPage,
  IssueGroups,
  IssueLink,
  IssuePanelQuery,
  IssueStatus,
  ListIssuesParams,
  UpdateIssueInput,
} from "../protocol/issues";
import {
  addIssueCommentReq,
  addIssueLinkReq,
  answerIssueAskReq,
  submitIssueAnswersReq,
  askIssueReq,
  createIssueReq,
  deleteIssueReq,
  getIssueReq,
  issueCountsReq,
  issueGroupPageReq,
  issueGroupsReq,
  listIssueEventsReq,
  listIssuesReq,
  removeIssueLinkReq,
  updateIssueReq,
} from "./issues";
import type {
  AddFlowStepInput,
  ApplyFlowSpecInput,
  CreateFlowInput,
  CreateFlowProposalInput,
  FlowProposal,
  Flow,
  FlowDetail,
  FlowEvent,
  ListFlowsParams,
  UpdateFlowInput,
  UpdateFlowStepInput,
} from "../protocol/flows";
import type {
  CompleteOutcomeInput,
  CreateOutcomeInput,
  DecideOutcomeBudgetInput,
  DecideOutcomeProofInput,
  LinkOutcomeInput,
  ListOutcomesParams,
  Outcome,
  OutcomeDetail,
  OutcomeReading,
  OutcomeRequestDetail,
  RecordOutcomeReadingInput,
  RequestOutcomeBudgetInput,
  SetOutcomeTasksInput,
  UpdateOutcomeInput,
} from "../protocol/outcomes";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";

/**
 * Legacy author hint for POST /api/issues/{id}/comments. Current servers ignore it and attribute
 * the comment to the authenticated caller (TON-125): a turn token or the acting-thread header
 * makes it the agent thread's, anything else the signed-in person's. Only older servers read it.
 */
export interface IssueCommentAuthor {
  kind?: string;
  id?: string;
  name?: string;
}

export interface ImportGitHubIssuesInput {
  projectId: string;
  captainId?: string;
  numbers?: number[];
  state?: string;
}

export const workflowClientMethods = {
  // Automations (scheduled runs) and wake-ups (TON-168)
  async listAutomations(this: Ton618ApiTransport, params?: ListAutomationsParams, signal?: AbortSignal): Promise<Automation[]> {
    const data = await this.request<unknown>("/api/automations", {
      query: params
        ? {
            captainId: params.captainId,
            projectId: params.projectId,
            enabled: params.enabled,
            mine: params.mine ? "true" : undefined,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return asArray<Automation>(data);
  },

  getAutomation(this: Ton618ApiTransport, id: string, signal?: AbortSignal): Promise<AutomationDetail> {
    return this.request<AutomationDetail>(`/api/automations/${enc(id)}`, { signal });
  },

  createAutomation(this: Ton618ApiTransport, input: CreateAutomationInput, requestId?: string): Promise<Automation> {
    return this.request<Automation>("/api/automations", {
      method: "POST",
      body: input,
      headers: requestId ? { "Idempotency-Key": requestId } : undefined,
    });
  },

  updateAutomation(this: Ton618ApiTransport, id: string, patch: UpdateAutomationInput): Promise<Automation> {
    return this.request<Automation>(`/api/automations/${enc(id)}`, { method: "PATCH", body: patch });
  },

  deleteAutomation(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/automations/${enc(id)}`, { method: "DELETE" });
  },

  async listAutomationRuns(this: Ton618ApiTransport, id: string, limit?: number, signal?: AbortSignal): Promise<AutomationRun[]> {
    const data = await this.request<unknown>(`/api/automations/${enc(id)}/runs`, { query: { limit }, signal });
    return asArray<AutomationRun>(data);
  },

  runAutomation(this: Ton618ApiTransport, id: string, test = false): Promise<AutomationRun> {
    return this.request<AutomationRun>(`/api/automations/${enc(id)}/${test ? "test" : "run"}`, { method: "POST", body: {} });
  },

  decideAutomation(this: Ton618ApiTransport, id: string, approve: boolean): Promise<Automation> {
    return this.request<Automation>(`/api/automations/${enc(id)}/${approve ? "approve" : "reject"}`, { method: "POST", body: {} });
  },

  duplicateAutomation(this: Ton618ApiTransport, id: string, to: { captainId?: string; projectId?: string; name?: string }): Promise<Automation> {
    return this.request<Automation>(`/api/automations/${enc(id)}/duplicate`, { method: "POST", body: to });
  },

  async listWakeups(this: Ton618ApiTransport, params?: { threadId?: string; status?: string }, signal?: AbortSignal): Promise<ThreadWakeup[]> {
    const data = await this.request<unknown>("/api/wakeups", { query: params, signal });
    return asArray<ThreadWakeup>(data);
  },

  async listThreadWakeups(this: Ton618ApiTransport, threadId: string, signal?: AbortSignal): Promise<ThreadWakeup[]> {
    const data = await this.request<unknown>(`/api/threads/${enc(threadId)}/wakeups`, { signal });
    return asArray<ThreadWakeup>(data);
  },

  createThreadWakeup(this: Ton618ApiTransport, threadId: string, input: CreateThreadWakeupInput): Promise<ThreadWakeup> {
    return this.request<ThreadWakeup>(`/api/threads/${enc(threadId)}/wakeups`, { method: "POST", body: input });
  },

  stopThreadWakeups(this: Ton618ApiTransport, threadId: string): Promise<{ cancelled: number }> {
    return this.request<{ cancelled: number }>(`/api/threads/${enc(threadId)}/wakeups`, { method: "DELETE" });
  },

  cancelWakeup(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/wakeups/${enc(id)}`, { method: "DELETE" });
  },

  // Flows (captain plan graphs)
  async listFlows(this: Ton618ApiTransport, params?: ListFlowsParams, signal?: AbortSignal): Promise<Flow[]> {
    const data = await this.request<unknown>("/api/flows", {
      query: params
        ? {
            captainId: params.captainId,
            state: params.state,
            threadId: params.threadId,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return asArray<Flow>(data);
  },

  getFlow(this: Ton618ApiTransport, idOrCode: string, signal?: AbortSignal): Promise<FlowDetail> {
    return this.request<FlowDetail>(`/api/flows/${enc(idOrCode)}`, { signal });
  },

  async listFlowEvents(this: Ton618ApiTransport, idOrCode: string, signal?: AbortSignal): Promise<FlowEvent[]> {
    const data = await this.request<unknown>(`/api/flows/${enc(idOrCode)}/events`, { signal });
    return asArray<FlowEvent>(data);
  },

  createFlow(this: Ton618ApiTransport, input: CreateFlowInput): Promise<Flow> {
    return this.request<Flow>("/api/flows", { method: "POST", body: input });
  },

  updateFlow(this: Ton618ApiTransport, idOrCode: string, patch: UpdateFlowInput): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}`, { method: "PATCH", body: patch });
  },

  applyFlowSpec(this: Ton618ApiTransport, idOrCode: string, spec: ApplyFlowSpecInput): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}/spec`, { method: "PUT", body: spec });
  },

  addFlowStep(this: Ton618ApiTransport, idOrCode: string, step: AddFlowStepInput): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}/steps`, { method: "POST", body: step });
  },

  updateFlowStep(this: Ton618ApiTransport, idOrCode: string, key: string, patch: UpdateFlowStepInput): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}/steps/${enc(key)}`, {
      method: "PATCH",
      body: patch,
    });
  },

  removeFlowStep(this: Ton618ApiTransport, idOrCode: string, key: string): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}/steps/${enc(key)}`, {
      method: "DELETE",
    });
  },

  proposeFlowChange(this: Ton618ApiTransport, idOrCode: string, input: CreateFlowProposalInput): Promise<FlowProposal> {
    return this.request<FlowProposal>(`/api/flows/${enc(idOrCode)}/proposals`, { method: "POST", body: input });
  },

  decideFlowProposal(this: Ton618ApiTransport, idOrCode: string, proposalId: string, accept: boolean): Promise<FlowProposal> {
    return this.request<FlowProposal>(
      `/api/flows/${enc(idOrCode)}/proposals/${enc(proposalId)}/${accept ? "accept" : "decline"}`,
      { method: "POST" },
    );
  },

  deleteFlow(this: Ton618ApiTransport, idOrCode: string): Promise<void> {
    return this.request<void>(`/api/flows/${enc(idOrCode)}`, { method: "DELETE" });
  },

  // Outcomes (a captain's measurable goal: readings, budget, task plan)
  async listOutcomes(this: Ton618ApiTransport, params?: ListOutcomesParams, signal?: AbortSignal): Promise<Outcome[]> {
    const data = await this.request<unknown>("/api/outcomes", {
      query: params
        ? {
            captainId: params.captainId,
            status: params.status,
            startedBy: params.startedBy,
            kickoffTurnId: params.kickoffTurnId,
            kickoffSteerId: params.kickoffSteerId,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return asArray<Outcome>(data);
  },

  getOutcome(this: Ton618ApiTransport, idOrCode: string, signal?: AbortSignal): Promise<OutcomeDetail> {
    return this.request<OutcomeDetail>(`/api/outcomes/${enc(idOrCode)}`, { signal });
  },

  createOutcome(this: Ton618ApiTransport, input: CreateOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>("/api/outcomes", { method: "POST", body: input });
  },

  updateOutcome(this: Ton618ApiTransport, idOrCode: string, patch: UpdateOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}`, { method: "PATCH", body: patch });
  },

  /** Lifecycle actions: track (a proposal), dismiss, pause, resume, stop, reopen. */
  outcomeAction(
    this: Ton618ApiTransport,
    idOrCode: string,
    action: "track" | "dismiss" | "pause" | "resume" | "stop" | "approve-plan" | "reject-plan",
    body?: { reason?: string },
  ): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/${action}`, {
      method: "POST",
      body: body ?? {},
    });
  },

  approveOutcome(this: Ton618ApiTransport, idOrCode: string, input: import("../protocol/outcomes").ApproveOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/approve`, {
      method: "POST",
      body: input,
    });
  },

  completeOutcome(this: Ton618ApiTransport, idOrCode: string, input: CompleteOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/complete`, { method: "POST", body: input });
  },

  setOutcomeTasks(this: Ton618ApiTransport, idOrCode: string, input: SetOutcomeTasksInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/tasks`, { method: "PUT", body: input });
  },

  recordOutcomeReading(this: Ton618ApiTransport, idOrCode: string, input: RecordOutcomeReadingInput): Promise<OutcomeReading> {
    return this.request<OutcomeReading>(`/api/outcomes/${enc(idOrCode)}/readings`, { method: "POST", body: input });
  },

  editOutcomeReading(
    this: Ton618ApiTransport,
    idOrCode: string,
    readingId: string,
    input: Partial<RecordOutcomeReadingInput> & { delete?: boolean },
  ): Promise<OutcomeReading | void> {
    if (input.delete) {
      return this.request<void>(`/api/outcomes/${enc(idOrCode)}/readings/${enc(readingId)}`, { method: "DELETE" });
    }
    return this.request<OutcomeReading>(`/api/outcomes/${enc(idOrCode)}/readings/${enc(readingId)}`, {
      method: "PATCH",
      body: input,
    });
  },

  requestOutcomeBudget(this: Ton618ApiTransport, idOrCode: string, input: RequestOutcomeBudgetInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/budget/request`, { method: "POST", body: input });
  },

  decideOutcomeBudget(this: Ton618ApiTransport, idOrCode: string, input: DecideOutcomeBudgetInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/budget/decide`, { method: "POST", body: input });
  },

  decideOutcomeProof(this: Ton618ApiTransport, idOrCode: string, input: DecideOutcomeProofInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/proof/decide`, { method: "POST", body: input });
  },

  linkOutcome(this: Ton618ApiTransport, idOrCode: string, input: LinkOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/links`, { method: "POST", body: input });
  },

  getOutcomeRequest(this: Ton618ApiTransport, idOrCode: string, requestId: string, signal?: AbortSignal): Promise<OutcomeRequestDetail> {
    return this.request<OutcomeRequestDetail>(`/api/outcomes/${enc(idOrCode)}/requests/${enc(requestId)}`, { signal });
  },

  deleteOutcome(this: Ton618ApiTransport, idOrCode: string): Promise<void> {
    return this.request<void>(`/api/outcomes/${enc(idOrCode)}`, { method: "DELETE" });
  },

  // Issues, sub-issues, links & comments
  listIssues(this: Ton618ApiTransport, params?: ListIssuesParams, signal?: AbortSignal): Promise<Issue[]> {
    return listIssuesReq(this.request.bind(this), params, signal);
  },

  issueCounts(this: Ton618ApiTransport, query: IssuePanelQuery, signal?: AbortSignal, opts?: { labels?: boolean }): Promise<IssueCounts> {
    return issueCountsReq(this.request.bind(this), query, signal, opts);
  },

  issueGroups(
    this: Ton618ApiTransport,
    query: IssuePanelQuery,
    opts?: { limit?: number; windows?: Partial<Record<IssueStatus, number>>; signal?: AbortSignal },
  ): Promise<IssueGroups> {
    return issueGroupsReq(this.request.bind(this), query, opts);
  },

  issueGroupPage(
    this: Ton618ApiTransport,
    query: IssuePanelQuery,
    group: IssueStatus | undefined,
    after: string | undefined,
    opts?: { limit?: number; signal?: AbortSignal },
  ): Promise<IssueGroupPage> {
    return issueGroupPageReq(this.request.bind(this), query, group, after, opts);
  },

  listIssueEvents(this: Ton618ApiTransport, idOrCode: string, filter?: IssueEventsFilter, signal?: AbortSignal): Promise<IssueEvent[]> {
    return listIssueEventsReq(this.request.bind(this), idOrCode, filter, signal);
  },

  getIssue(this: Ton618ApiTransport, idOrCode: string, signal?: AbortSignal): Promise<IssueDetail> {
    return getIssueReq(this.request.bind(this), idOrCode, signal);
  },

  createIssue(this: Ton618ApiTransport, input: CreateIssueInput): Promise<Issue> {
    return createIssueReq(this.request.bind(this), input);
  },

  updateIssue(this: Ton618ApiTransport, idOrCode: string, patch: UpdateIssueInput): Promise<Issue> {
    return updateIssueReq(this.request.bind(this), idOrCode, patch);
  },

  deleteIssue(this: Ton618ApiTransport, idOrCode: string): Promise<void> {
    return deleteIssueReq(this.request.bind(this), idOrCode);
  },

  addIssueLink(this: Ton618ApiTransport, idOrCode: string, input: CreateIssueLinkInput): Promise<IssueLink> {
    return addIssueLinkReq(this.request.bind(this), idOrCode, input);
  },

  removeIssueLink(this: Ton618ApiTransport, idOrCode: string, linkId: string): Promise<void> {
    return removeIssueLinkReq(this.request.bind(this), idOrCode, linkId);
  },

  addIssueComment(this: Ton618ApiTransport, idOrCode: string, body: string, author?: IssueCommentAuthor): Promise<IssueComment> {
    return addIssueCommentReq(this.request.bind(this), idOrCode, body, author);
  },

  askIssue(this: Ton618ApiTransport, idOrCode: string, input: AskIssueInput): Promise<Issue> {
    return askIssueReq(this.request.bind(this), idOrCode, input);
  },

  answerIssueAsk(this: Ton618ApiTransport, idOrCode: string, input: AnswerIssueAskInput): Promise<Issue> {
    return answerIssueAskReq(this.request.bind(this), idOrCode, input);
  },

  submitIssueAnswers(this: Ton618ApiTransport, submissionId: string, items: readonly IssueAnswerItem[]): Promise<IssueAnswerResult[]> {
    return submitIssueAnswersReq(this.request.bind(this), submissionId, items);
  },

  async listProjectGitHubIssues(
    this: Ton618ApiTransport,
    projectId: string,
    state?: string,
    signal?: AbortSignal,
  ): Promise<GitHubIssueSummary[]> {
    const data = await this.request<unknown>(
      `/api/projects/${enc(projectId)}/github-issues`,
      {
        query: { state },
        signal,
      },
    );
    if (Array.isArray(data)) {
      return data as GitHubIssueSummary[];
    }
    if (data !== null && typeof data === "object") {
      if (
        "issues" in data &&
        Array.isArray((data as { issues: unknown }).issues)
      ) {
        return (data as { issues: GitHubIssueSummary[] }).issues;
      }
    }
    return asArray<GitHubIssueSummary>(data);
  },

  async importGitHubIssues(this: Ton618ApiTransport, input: ImportGitHubIssuesInput): Promise<Issue[]> {
    const data = await this.request<unknown>("/api/issues/import-github", {
      method: "POST",
      body: input,
    });
    if (Array.isArray(data)) {
      return data as Issue[];
    }
    if (data !== null && typeof data === "object") {
      if (
        "issues" in data &&
        Array.isArray((data as { issues: unknown }).issues)
      ) {
        return (data as { issues: Issue[] }).issues;
      }
      if (
        "imported" in data &&
        Array.isArray((data as { imported: unknown }).imported)
      ) {
        return (data as { imported: Issue[] }).imported;
      }
    }
    return asArray<Issue>(data);
  },
};

export type WorkflowClientMethods = StripThis<typeof workflowClientMethods>;
