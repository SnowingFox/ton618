import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, type Outcome, type OutcomeEvent, type PlatformAdapter } from "@ton618/core";
import { OutcomeAnsweredRow, OutcomeDecisionCards } from "./outcome-decision-asks";
import {
  budgetAnswer,
  budgetDecisionQa,
  outcomeAskChoice,
  outcomeAskToQuestionBlock,
  outcomeDecisionAsks,
  pairBudgetDecisions,
  priorSchedules,
  resolvedOutcomeAskBlock,
} from "./outcome-decision-ask-model";
import { activityRows } from "./outcome-detail";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const render = (el: React.ReactElement) =>
  renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} autoConnectWorkspaceEvents={false}>
      {el}
    </CoreProvider>,
  );

function outcome(patch: Partial<Outcome> = {}, budget: Partial<Outcome["budget"]> = {}): Outcome {
  return {
    id: "oc-2",
    code: "OC-2",
    captainId: "cap-1",
    captain: { id: "cap-1", title: "outcomes" },
    title: "ton618 issues waiting on my review",
    metric: "in_review issues",
    direction: "lower",
    kind: "one_time",
    target: 3,
    current: 19,
    status: "awaiting_approval",
    budget: { oneTimeUsd: 0, totalUsd: 0, spentUsd: 0, leftUsd: 0, approved: false, ...budget },
    tasks: [],
    readings: [],
    links: [],
    createdAt: "2026-12-19T10:00:00Z",
    updatedAt: "2026-12-21T10:00:00Z",
    ...patch,
  };
}

const REQUEST = {
  id: "req-5",
  oneTimeUsd: 5,
  reason: "one cheap step: triage the 12 in_review items into land / fix / close",
  requestedByName: "outcomes",
  requestedAt: "2026-12-21T10:00:00Z",
};

describe("outcome decision asks (TON-341)", () => {
  test("a first budget request becomes a Needs-you ask: asker, reason, three options", () => {
    const [ask] = outcomeDecisionAsks(outcome({}, { pendingRequest: REQUEST }));
    expect(ask?.kind).toBe("budget");
    expect(ask?.title).toBe("Goal and budget");
    expect(ask?.prompt).toBe("outcomes asks for $5");
    expect(ask?.context).toBe(REQUEST.reason);
    expect(ask?.askedBy).toBe("outcomes");
    expect(ask?.options.map((o) => [o.choice, o.label])).toEqual([
      ["approve", "Approve $5"],
      ["change", "Change amount"],
      ["decline", "Decline"],
    ]);

    const block = outcomeAskToQuestionBlock(ask!);
    expect(block.status).toBe("pending");
    expect(block.questionId).toBe("outcome-ask:budget:req-5");
    expect(block.questions[0]?.header).toBe("Needs you · Goal and budget");
    expect(block.questions[0]?.allowOther).toBe(false);
    expect(block.questions[0]?.options.map((o) => o.label)).toEqual(["Approve $5", "Change amount", "Decline"]);
    expect(outcomeAskChoice(ask!, { ask: "Change amount" })?.choice).toBe("change");
    expect(outcomeAskChoice(ask!, { ask: "Something else" })).toBeNull();
  });

  test("more budget, paused with a request, auto top-up and paused without one", () => {
    const more = outcomeDecisionAsks(
      outcome({ status: "running" }, { approved: true, totalUsd: 20, spentUsd: 17, leftUsd: 3, pendingRequest: { ...REQUEST, recurringUsd: 5, recurringPeriod: "monthly" } }),
    )[0]!;
    expect(more.title).toBe("More budget");
    expect(more.prompt).toBe("outcomes asks for $5 + $5/mo more");
    expect(more.options[0]?.label).toBe("Approve $5 + $5/mo");

    const paused = outcomeDecisionAsks(
      outcome({ status: "paused_budget" }, { approved: true, totalUsd: 20, spentUsd: 20, pendingRequest: { ...REQUEST, auto: true, reason: "Budget used up" } }),
    )[0]!;
    expect(paused.title).toBe("Paused · budget used up");
    expect(paused.prompt).toBe("Add $5 more?");
    expect(paused.context).toBe("Spent $20 of $20");

    const pausedAsked = outcomeDecisionAsks(
      outcome({ status: "paused_budget" }, { approved: true, totalUsd: 20, spentUsd: 22.4, pendingRequest: REQUEST }),
    )[0]!;
    expect(pausedAsked.prompt).toBe("outcomes asks for $5 more");
    expect(pausedAsked.context).toBe(`Spent $22 of $20 · ${REQUEST.reason}`);
    expect(paused.askedBy).toBe("ton618");
    expect(paused.options[0]?.label).toBe("Add $5");

    const bare = outcomeDecisionAsks(outcome({ status: "paused_budget" }, { approved: true, totalUsd: 20, spentUsd: 20 }))[0]!;
    expect(bare.kind).toBe("paused");
    expect(bare.options.map((o) => o.choice)).toEqual(["add-budget"]);
  });

  test("plan change and completion asks; the unified goal card owns its own budget", () => {
    const asks = outcomeDecisionAsks(
      outcome(
        {
          status: "running",
          pendingPlan: { summary: "Split triage into two crews.", requestedAt: "2026-12-21T09:00:00Z" },
          pendingCompletion: { summary: "", at: "2026-12-21T09:30:00Z" },
        },
        { approved: true },
      ),
    );
    expect(asks.map((a) => a.kind)).toEqual(["plan", "complete"]);
    expect(asks[0]?.options.map((o) => o.label)).toEqual(["Approve", "Keep current"]);
    expect(asks[1]?.prompt).toBe("Target met: 19 (target 3).");
    expect(asks[1]?.options.map((o) => o.answer)).toEqual(["Completed", "Kept monitoring"]);

    const withApproval = outcome({ pendingApproval: { id: "ap-1", tiers: [], requestedAt: "2026-12-21T10:00:00Z" } }, { pendingRequest: REQUEST });
    expect(outcomeDecisionAsks(withApproval)).toEqual([]);
  });

  test("a new proof is asked with its whole text, and each request is a question of its own", () => {
    const ask = (id: string, requestedByName?: string) =>
      outcomeDecisionAsks(outcome({ status: "running", pendingProof: { id, proof: "p90 of the last 14 days", requestedByName, requestedAt: "2026-12-27T09:00:00Z" } }, { approved: true }))[0]!;
    expect(ask("p1", "Nora")).toMatchObject({ kind: "proof", key: "proof:p1", title: "New proof", prompt: "p90 of the last 14 days", askedBy: "Nora" });
    expect(ask("p1").options.map((o) => [o.label, o.answer])).toEqual([["Approve", "Approved"], ["Keep current", "Kept the current proof"]]);
    expect(ask("p2").key).not.toBe(ask("p1").key);
    expect(ask("p2").askedBy).toBeTruthy();
  });

  test("answers read like the issue's answered ask", () => {
    expect(budgetAnswer({ approve: true, asked: "$5" })).toBe("Approved $5");
    expect(budgetAnswer({ approve: true, asked: "$80", granted: "$40", note: " start small " })).toBe(
      "Approved $40 of $80 asked · “start small”",
    );
    expect(budgetAnswer({ approve: true, asked: "$5", granted: "$5" })).toBe("Approved $5");
    expect(budgetAnswer({ approve: false, asked: "$5", note: "not now" })).toBe("Declined · “not now”");

    const [ask] = outcomeDecisionAsks(outcome({}, { pendingRequest: REQUEST }));
    const resolved = resolvedOutcomeAskBlock(ask!, "Approved $5");
    expect(resolved.status).toBe("answered");
    expect(resolved.questions[0]?.header).toBe("Goal and budget");
    expect(resolved.answers).toEqual({ ask: "Approved $5" });
  });

  test("budget decision events pair with the request they answered", () => {
    const ev = (id: string, kind: string, at: string, extra: Partial<OutcomeEvent> = {}): OutcomeEvent => ({
      id,
      kind,
      actorKind: "user",
      createdAt: at,
      ...extra,
    });
    const events = [
      ev("e1", "budget_requested", "2026-12-21T10:00:00Z", { actorKind: "bot", actorName: "outcomes", summary: "triage", data: { oneTimeUsd: 5 } }),
      ev("e2", "budget_approved", "2026-12-21T10:02:00Z", { actorName: "Local Owner", data: { oneTimeUsd: 5 } }),
      ev("e3", "budget_requested", "2026-12-21T11:00:00Z", { actorKind: "system", data: { oneTimeUsd: 20 } }),
      ev("e4", "budget_withdrawn", "2026-12-21T11:05:00Z"),
      ev("e5", "budget_requested", "2026-12-21T12:00:00Z", { actorKind: "bot", actorName: "outcomes", data: { oneTimeUsd: 80 } }),
      ev("e6", "budget_approved", "2026-12-21T12:03:00Z", { actorName: "Local Owner", summary: "start small", data: { oneTimeUsd: 40, askedOneTimeUsd: 80 } }),
      ev("e7", "budget_rejected", "2026-12-21T12:30:00Z", { actorName: "Local Owner", summary: "not now" }),
    ];
    const pairs = pairBudgetDecisions(events);
    expect(pairs.get("e2")?.id).toBe("e1");
    expect(pairs.get("e6")?.id).toBe("e5");
    expect(pairs.has("e7")).toBe(false);

    expect(budgetDecisionQa(events[1]!, pairs.get("e2"))).toEqual({ prompt: "outcomes asked for $5 · triage", answer: "Approved $5" });
    expect(budgetDecisionQa(events[5]!, pairs.get("e6"))?.answer).toBe("Approved $40 of $80 asked · “start small”");
    expect(budgetDecisionQa(events[6]!)).toEqual({ prompt: "Budget request", answer: "Declined · “not now”" });
    expect(budgetDecisionQa(events[0]!)).toBeNull();

    // A one-time top-up keeps an existing $8/mo schedule: the answer is the $5, the rate is carried.
    const topUp = [
      ev("t1", "budget_requested", "2026-12-21T13:00:00Z", { actorKind: "bot", actorName: "Nora", data: { oneTimeUsd: 5, recurringUsd: 0 } }),
      ev("t2", "budget_approved", "2026-12-21T13:01:00Z", { actorName: "Local Owner", data: { oneTimeUsd: 5, recurringUsd: 8, recurringPeriod: "monthly" } }),
    ];
    expect(budgetDecisionQa(topUp[1]!, topUp[0])).toEqual({
      prompt: "Nora asked for $5",
      answer: "Approved $5 · $8/mo unchanged",
    });
    // A request that asked for a new rate shows the granted rate as part of the answer.
    const newRate = [
      ev("n1", "budget_requested", "2026-12-21T14:00:00Z", { actorKind: "bot", actorName: "Nora", data: { oneTimeUsd: 5, recurringUsd: 10, recurringPeriod: "monthly" } }),
      ev("n2", "budget_approved", "2026-12-21T14:01:00Z", { actorName: "Local Owner", data: { oneTimeUsd: 5, recurringUsd: 10, recurringPeriod: "monthly" } }),
    ];
    expect(budgetDecisionQa(newRate[1]!, newRate[0])?.answer).toBe("Approved $5 + $10/mo");
    // Without the request (outside the loaded events) a rate is never claimed as newly granted.
    expect(budgetDecisionQa(topUp[1]!)?.answer).toBe("Approved $5 · $8/mo schedule");

    // Review v2 L2: the ask keeps its own period; the resulting schedule is described separately.
    // $5 + $10/wk asked, recurring set to 0, no prior schedule: the server event has rec 0, no period.
    const zeroNoPrior = [
      ev("z1", "budget_requested", "2026-12-22T09:00:00Z", { actorKind: "bot", actorName: "Nora", data: { oneTimeUsd: 5, recurringUsd: 10, recurringPeriod: "weekly" } }),
      ev("z2", "budget_approved", "2026-12-22T09:01:00Z", { actorName: "Local Owner", data: { oneTimeUsd: 5, recurringUsd: 0, recurringPeriod: "", askedOneTimeUsd: 5, askedRecurringUsd: 10 } }),
    ];
    expect(budgetDecisionQa(zeroNoPrior[1]!, zeroNoPrior[0])).toEqual({
      prompt: "Nora asked for $5 + $10/wk",
      answer: "Approved $5 of $5 + $10/wk asked · no recurring",
    });
    // $5 + $10/mo asked, recurring set to 0, a prior $8/wk schedule kept: never "approved $8/wk".
    const zeroKeepsPrior = [
      ev("k1", "budget_requested", "2026-12-22T10:00:00Z", { actorKind: "bot", actorName: "Nora", data: { oneTimeUsd: 5, recurringUsd: 10, recurringPeriod: "monthly" } }),
      ev("k2", "budget_approved", "2026-12-22T10:01:00Z", { actorName: "Local Owner", data: { oneTimeUsd: 5, recurringUsd: 8, recurringPeriod: "weekly", askedOneTimeUsd: 5, askedRecurringUsd: 10 } }),
    ];
    expect(budgetDecisionQa(zeroKeepsPrior[1]!, zeroKeepsPrior[0])).toEqual({
      prompt: "Nora asked for $5 + $10/mo",
      answer: "Approved $5 of $5 + $10/mo asked · $8/wk unchanged",
    });
    // A changed rate in the request's own period reads as granted, in that period.
    const weeklyChanged = [
      ev("w1", "budget_requested", "2026-12-22T11:00:00Z", { actorKind: "bot", actorName: "Nora", data: { oneTimeUsd: 5, recurringUsd: 10, recurringPeriod: "weekly" } }),
      ev("w2", "budget_approved", "2026-12-22T11:01:00Z", { actorName: "Local Owner", data: { oneTimeUsd: 5, recurringUsd: 4, recurringPeriod: "weekly", askedOneTimeUsd: 5, askedRecurringUsd: 10 } }),
    ];
    expect(budgetDecisionQa(weeklyChanged[1]!, weeklyChanged[0])?.answer).toBe("Approved $5 + $4/wk of $5 + $10/wk asked");
    // Same period, recurring set to 0, a prior $8/mo kept: the previous approval tells it apart.
    const samePeriodKept = [
      ev("s0", "budget_approved", "2026-12-22T08:00:00Z", { actorName: "Local Owner", data: { oneTimeUsd: 20, recurringUsd: 8, recurringPeriod: "monthly" } }),
      ev("s1", "budget_requested", "2026-12-22T12:00:00Z", { actorKind: "bot", actorName: "Nora", data: { oneTimeUsd: 5, recurringUsd: 10, recurringPeriod: "monthly" } }),
      ev("s2", "budget_approved", "2026-12-22T12:01:00Z", { actorName: "Local Owner", data: { oneTimeUsd: 5, recurringUsd: 8, recurringPeriod: "monthly", askedOneTimeUsd: 5, askedRecurringUsd: 10 } }),
    ];
    const prior = priorSchedules(samePeriodKept);
    expect(prior.get("s0")).toEqual({ rate: 0, period: "" });
    expect(budgetDecisionQa(samePeriodKept[2]!, samePeriodKept[1], prior.get("s2"))?.answer).toBe(
      "Approved $5 of $5 + $10/mo asked · $8/mo unchanged",
    );
    // Through the Activity rows the same pairing and prior apply.
    const rowsKept = activityRows(samePeriodKept.slice().reverse(), outcome({ status: "running" }, { approved: true }), []);
    expect(rowsKept.find((r) => r.id === "s2")?.answered?.answer).toBe("Approved $5 of $5 + $10/mo asked · $8/mo unchanged");
    // Without the paired request, the asked rate's period is unknown: no requested cadence is invented.
    expect(budgetDecisionQa(zeroNoPrior[1]!)?.answer).toBe("Approved $5 · no recurring");

    const rows = activityRows(events.slice().reverse(), outcome({ status: "running" }, { approved: true }), []);
    const approved = rows.find((r) => r.id === "e2");
    expect(approved?.answered).toEqual({ actorKind: "user", actorName: "Local Owner", prompt: "outcomes asked for $5 · triage", answer: "Approved $5" });
    expect(rows.find((r) => r.id === "e1")?.answered).toBeUndefined();
  });
});

describe("OutcomeDecisionCards render the issue Needs-you card", () => {
  test("pending budget: QuestionCard inline, needs-you glyph, meta, option rows, no solid primary", () => {
    const html = render(<OutcomeDecisionCards outcome={outcome({}, { pendingRequest: REQUEST })} onAction={() => undefined} pending={null} />);
    expect(html).toContain('data-slot="outcome-ask"');
    expect(html).toContain('data-kind="budget"');
    expect(html).toContain('data-slot="question-tray"');
    expect(html).toContain('data-variant="inline"');
    expect(html).toContain('data-status="needs_you"');
    expect(html).toContain("Needs you · Goal and budget");
    expect(html).toContain("outcomes asks for $5");
    expect(html).toContain(REQUEST.reason);
    expect(html).toMatch(/outcomes · (\d+[mhd] ago|just now|[A-Z][a-z]{2} \d+)/);
    expect(html).toContain("Approve $5");
    expect(html).toContain("Change amount");
    expect(html).toContain("Decline");
    expect(html).not.toContain("Other…");
    expect(html).not.toContain(">Skip<");
    expect(html).not.toContain("bg-primary");
    expect(html).not.toContain("rounded-full px-3.5");
    expect(html).not.toContain('data-slot="outcome-ask-editor"');
  });

  test("plan change and completion use the same card; nothing pending renders nothing", () => {
    const html = render(
      <OutcomeDecisionCards
        outcome={outcome(
          { status: "running", pendingPlan: { summary: "Split triage into two crews.", requestedAt: "2026-12-21T09:00:00Z" } },
          { approved: true },
        )}
        onAction={() => undefined}
        pending={null}
      />,
    );
    expect(html).toContain('data-kind="plan"');
    expect(html).toContain("Needs you · Plan change");
    expect(html).toContain("Keep current");
    expect(html).not.toContain("bg-primary");

    const none = render(<OutcomeDecisionCards outcome={outcome({ status: "running" }, { approved: true })} onAction={() => undefined} pending={null} />);
    expect(none).toBe("");
  });

  test("an answered budget row in Activity reads like the issue's answered ask", () => {
    const html = renderToStaticMarkup(
      <OutcomeAnsweredRow actorKind="user" actorName="Local Owner" prompt="outcomes asked for $5 · triage" answer="Approved $5" at="2026-12-21T10:02:00Z" />,
    );
    expect(html).toContain('data-slot="outcome-activity-answered"');
    expect(html).toContain("Local Owner");
    expect(html).toContain("answered");
    expect(html).toContain("outcomes asked for $5 · triage");
    expect(html).toContain("Approved $5");
  });
});
