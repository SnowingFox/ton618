import { describe, expect, test } from "bun:test";
import type { Automation } from "@ton618/core";
import { cronProblem, cronToDraft, describeDraft, draftToCron, formatUsd, runStatusLabel, sameTriggers, triggerKindLabel } from "./automation-model";
import {
  AUTOMATION_TEMPLATES,
  activeAutomationFilterKinds,
  automationGroup,
  filterAutomationList,
  findTemplate,
  groupAutomationList,
  rowScheduleLabel,
} from "./automations-list-model";

const base: Automation = {
  id: "a",
  name: "Daily PR sweep",
  instructions: "x",
  targetKind: "captain",
  captainId: "cap",
  captainTitle: "ton618",
  threadMode: "single",
  runAs: { userId: "u-me" },
  createdByUserId: "u-me",
  enabled: true,
  maxRunsPerDay: 0,
  triggers: [],
  runs30d: 0,
  costUsd30d: 0,
  createdAt: "2026-12-16T10:00:00Z",
  updatedAt: "2026-12-16T10:00:00Z",
  canEdit: true,
};
const mk = (o: Partial<Automation>): Automation => ({ ...base, ...o });

describe("schedule presets", () => {
  test("round trip through cron", () => {
    for (const cron of ["0 9 * * *", "30 9 * * 1-5", "0 16 * * 5", "15 * * * *"]) {
      expect(draftToCron(cronToDraft(cron, "UTC"))).toBe(cron);
    }
    expect(cronToDraft("0 9 1 * *", "UTC").preset).toBe("custom");
    expect(describeDraft(cronToDraft("0 9 * * 1-5", "Asia/Shanghai"))).toBe("Weekdays at 9:00 AM Asia/Shanghai");
    expect(describeDraft(cronToDraft("30 10 * * 1", "UTC"))).toBe("Every Monday at 10:30 AM UTC");
  });

  test("custom cron sanity check matches the server's 5-minute floor", () => {
    expect(cronProblem("*/2 * * * *")).toContain("5 minutes");
    expect(cronProblem("0 9 * *")).toContain("5 fields");
    expect(cronProblem("*/5 * * * *")).toBeNull();
  });

  test("triggers compare by value", () => {
    expect(sameTriggers([{ kind: "schedule", cron: "0 9 * * *", timezone: "UTC" }], [{ kind: "schedule", cron: "0 9 * * *" }])).toBe(true);
    expect(sameTriggers([{ kind: "schedule", cron: "0 9 * * *" }], [{ kind: "schedule", cron: "0 10 * * *" }])).toBe(false);
  });

  test("money", () => {
    expect(formatUsd(0)).toBe("$0");
    expect(formatUsd(6.18)).toBe("$6.18");
  });

  test("quota retry run labels (TON-226)", () => {
    expect(runStatusLabel({ status: "failed", triggerKind: "schedule", retryAt: "2026-12-19T11:16:30Z" })).toBe("Retrying");
    expect(runStatusLabel({ status: "failed", triggerKind: "schedule" })).toBe("Failed");
    expect(triggerKindLabel("retry")).toBe("Retry");
  });
});

describe("list model", () => {
  const list = [
    mk({ id: "1", name: "B active", nextRunAt: "2026-12-17T01:00:00Z" }),
    mk({ id: "2", name: "A draft", approval: "pending", enabled: false }),
    mk({ id: "3", name: "C off", enabled: false, createdByUserId: "u-other", runAs: { userId: "u-other" } }),
  ];

  test("groups: Needs approval, Active, Off, in that order", () => {
    expect(automationGroup(list[1]!)).toBe("approval");
    const groups = groupAutomationList(list, { groupBy: "status", sort: "next" });
    expect(groups.map((g) => [g.key, g.items.map((a) => a.id)])).toEqual([
      ["approval", ["2"]],
      ["active", ["1"]],
      ["off", ["3"]],
    ]);
  });

  test("My view is the Creator is Me chip; Scheduled keeps only ones with a next run", () => {
    expect(activeAutomationFilterKinds("mine", {})).toEqual(["creator"]);
    expect(activeAutomationFilterKinds("all", {})).toEqual([]);
    expect(filterAutomationList(list, "mine", {}, "u-me").map((a) => a.id)).toEqual(["1", "2"]);
    expect(filterAutomationList(list, "scheduled", {}, "u-me").map((a) => a.id)).toEqual(["1"]);
    expect(filterAutomationList(list, "all", { state: "off" }, "u-me").map((a) => a.id)).toEqual(["3"]);
    expect(filterAutomationList(list, "all", {}, "u-me", "draft").map((a) => a.id)).toEqual(["2"]);
  });

  test("row schedule puts the zone in parentheses", () => {
    expect(rowScheduleLabel("Weekdays at 9:00 AM Asia/Shanghai")).toBe("Weekdays at 9:00 AM (Asia/Shanghai)");
    expect(rowScheduleLabel("Daily at 2:00 AM UTC")).toBe("Daily at 2:00 AM (UTC)");
    expect(rowScheduleLabel(undefined)).toBe("On demand");
  });

  test("templates: schedule ones are available, others are coming soon", () => {
    expect(findTemplate("daily-pr-sweep")?.draft.triggers[0]?.cron).toBe("0 9 * * 1-5");
    expect(findTemplate("webhook-triage")).toBeUndefined();
    expect(AUTOMATION_TEMPLATES.filter((t) => !t.available).map((t) => t.kind).sort()).toEqual(["github", "lark", "webhook"]);
  });
});
