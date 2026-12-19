import type { Automation, CreateAutomationInput } from "@galaxia/core";

/* -------------------------------------------------------------------------- */
/* List page model: views, filters, groups, templates (pure, tested)          */
/* -------------------------------------------------------------------------- */

export type AutomationsView = "mine" | "all" | "scheduled";

export const AUTOMATIONS_VIEWS: readonly { id: AutomationsView; label: string }[] = [
  { id: "mine", label: "My automations" },
  { id: "all", label: "All automations" },
  { id: "scheduled", label: "Scheduled" },
];

export function parseAutomationsView(raw: string | null | undefined): AutomationsView {
  return raw === "all" || raw === "scheduled" ? raw : "mine";
}

export type AutomationsFilterKind = "creator" | "captain" | "state";

export interface AutomationsFilters {
  /** "me" or a user id; on the My view it is implicitly "me". */
  creator?: string;
  captainId?: string;
  state?: AutomationGroupKey;
}

export type AutomationGroupKey = "approval" | "active" | "off";

export const AUTOMATION_GROUP_LABEL: Record<AutomationGroupKey, string> = {
  approval: "Needs approval",
  active: "Active",
  off: "Off",
};

export function automationGroup(a: Pick<Automation, "approval" | "enabled">): AutomationGroupKey {
  if (a.approval === "pending") return "approval";
  return a.enabled && a.approval !== "rejected" ? "active" : "off";
}

export type AutomationsSort = "name" | "next" | "created";
export type AutomationsGroupBy = "status" | "captain" | "none";

export interface AutomationsDisplay {
  groupBy: AutomationsGroupBy;
  sort: AutomationsSort;
}

export const DEFAULT_DISPLAY: AutomationsDisplay = { groupBy: "status", sort: "next" };

/** The creator the list is for after the view's implicit "me". */
export function effectiveCreator(view: AutomationsView, filters: AutomationsFilters): string | undefined {
  if (view === "mine") return filters.creator ?? "me";
  return filters.creator;
}

export function activeAutomationFilterKinds(view: AutomationsView, filters: AutomationsFilters): AutomationsFilterKind[] {
  const out: AutomationsFilterKind[] = [];
  if (effectiveCreator(view, filters)) out.push("creator");
  if (filters.captainId) out.push("captain");
  if (filters.state) out.push("state");
  return out;
}

export function filterAutomationList(
  list: readonly Automation[],
  view: AutomationsView,
  filters: AutomationsFilters,
  myUserId: string | undefined,
  query = "",
): Automation[] {
  const creator = effectiveCreator(view, filters);
  const who = creator === "me" ? myUserId : creator;
  const q = query.trim().toLowerCase();
  return list.filter((a) => {
    if (who && a.createdByUserId !== who && a.runAs.userId !== who) return false;
    if (view === "scheduled" && !a.nextRunAt) return false;
    if (filters.captainId && a.captainId !== filters.captainId) return false;
    if (filters.state && automationGroup(a) !== filters.state) return false;
    if (q && !`${a.name} ${a.whenSummary ?? ""} ${a.captainTitle ?? ""} ${a.projectName ?? ""}`.toLowerCase().includes(q)) return false;
    return true;
  });
}

function byName(a: Automation, b: Automation): number {
  return a.name.localeCompare(b.name);
}

export function sortAutomationList(list: readonly Automation[], sort: AutomationsSort): Automation[] {
  const out = [...list];
  switch (sort) {
    case "name":
      return out.sort(byName);
    case "created":
      return out.sort((a, b) => (a.createdAt < b.createdAt ? 1 : a.createdAt > b.createdAt ? -1 : 0));
    case "next":
      return out.sort((a, b) => {
        const x = a.nextRunAt ? Date.parse(a.nextRunAt) : Number.POSITIVE_INFINITY;
        const y = b.nextRunAt ? Date.parse(b.nextRunAt) : Number.POSITIVE_INFINITY;
        return x === y ? byName(a, b) : x - y;
      });
  }
}

export interface AutomationGroup {
  key: string;
  label: string;
  items: Automation[];
}

/** Groups in a stable order (Needs approval, Active, Off; or captains by name). Empty groups drop. */
export function groupAutomationList(list: readonly Automation[], display: AutomationsDisplay): AutomationGroup[] {
  const sorted = sortAutomationList(list, display.sort);
  if (display.groupBy === "none") return sorted.length ? [{ key: "all", label: "Automations", items: sorted }] : [];
  if (display.groupBy === "captain") {
    const map = new Map<string, AutomationGroup>();
    for (const a of sorted) {
      const key = a.captainId ? `c:${a.captainId}` : a.projectId ? `p:${a.projectId}` : "none";
      const label = a.captainTitle || a.projectName || "No target";
      if (!map.has(key)) map.set(key, { key, label, items: [] });
      map.get(key)!.items.push(a);
    }
    return [...map.values()].sort((x, y) => x.label.localeCompare(y.label));
  }
  return (["approval", "active", "off"] as const)
    .map((k) => ({ key: k, label: AUTOMATION_GROUP_LABEL[k], items: sorted.filter((a) => automationGroup(a) === k) }))
    .filter((g) => g.items.length > 0);
}

/** "Weekdays at 9:00 AM (Asia/Shanghai)": the summary with its zone in parentheses. */
export function rowScheduleLabel(summary: string | undefined): string {
  if (!summary) return "On demand";
  const m = /^(.*) ([A-Za-z]+\/[A-Za-z_]+(?:\/[A-Za-z_]+)?|UTC)$/.exec(summary);
  return m ? `${m[1]} (${m[2]})` : summary;
}

/* -------------------------------------------------------------------------- */
/* Templates                                                                  */
/* -------------------------------------------------------------------------- */

export type TemplateKind = "schedule" | "webhook" | "github" | "lark";

export interface AutomationTemplate {
  id: string;
  name: string;
  description: string;
  kind: TemplateKind;
  /** Kinds without a backend yet show "Coming soon" and cannot be picked. */
  available: boolean;
  draft: Omit<CreateAutomationInput, "captainId" | "projectId" | "targetKind">;
}

export const TEMPLATE_KIND_LABEL: Record<TemplateKind, string> = {
  schedule: "Schedule",
  webhook: "Webhook",
  github: "GitHub",
  lark: "Lark",
};

export const AUTOMATION_TEMPLATES: readonly AutomationTemplate[] = [
  {
    id: "daily-pr-sweep",
    name: "Daily PR sweep",
    description: "Review open pull requests, nudge stale ones and ask before merging",
    kind: "schedule",
    available: true,
    draft: {
      name: "Daily PR sweep",
      instructions:
        "Go through every open pull request. List the ones ready to merge and ask me in one line before merging. Nudge the author thread of any PR with no activity for 2 days. Post a 5-line summary here.",
      threadMode: "single",
      maxRunsPerDay: 2,
      preflight: "there are open pull requests",
      triggers: [{ kind: "schedule", cron: "0 9 * * 1-5" }],
    },
  },
  {
    id: "weekly-deps",
    name: "Weekly dependency updates",
    description: "Prepare small, safe dependency updates on a weekly cadence",
    kind: "schedule",
    available: true,
    draft: {
      name: "Weekly dependency updates",
      instructions:
        "Check for outdated dependencies. Open one small pull request per safe upgrade (patch and minor), with the changelog link. For major upgrades, open an issue instead of a PR.",
      threadMode: "new",
      triggers: [{ kind: "schedule", cron: "30 10 * * 1" }],
    },
  },
  {
    id: "nightly-flaky",
    name: "Nightly flaky-test report",
    description: "Find tests that failed then passed on retry and file the worst ones",
    kind: "schedule",
    available: true,
    draft: {
      name: "Nightly flaky-test report",
      instructions:
        "Collect the last 24 hours of CI runs. List tests that failed and then passed on retry. File the top 3 as issues with links to the failing runs.",
      threadMode: "new",
      maxRunsPerDay: 1,
      triggers: [{ kind: "schedule", cron: "0 2 * * *" }],
    },
  },
  {
    id: "release-notes",
    name: "Release notes draft",
    description: "Draft release notes from pull requests merged since the last tag",
    kind: "schedule",
    available: true,
    draft: {
      name: "Release notes draft",
      instructions: "Draft release notes from pull requests merged since the last tag, grouped by area, in plain language. Post the draft here for review.",
      threadMode: "single",
      triggers: [{ kind: "schedule", cron: "0 16 * * 5" }],
    },
  },
  {
    id: "github-issue-pr",
    name: "GitHub issue to PR",
    description: "Turn implementation-ready issues into scoped pull requests",
    kind: "github",
    available: false,
    draft: { name: "GitHub issue to PR", instructions: "", triggers: [] },
  },
  {
    id: "lark-triage",
    name: "Lark channel triage",
    description: "Classify questions in a Lark group and draft answers from the repository",
    kind: "lark",
    available: false,
    draft: { name: "Lark channel triage", instructions: "", triggers: [] },
  },
  {
    id: "webhook-triage",
    name: "Custom webhook triage",
    description: "Classify and triage external events sent to a secret webhook",
    kind: "webhook",
    available: false,
    draft: { name: "Custom webhook triage", instructions: "", triggers: [] },
  },
];

export function findTemplate(id: string | null | undefined): AutomationTemplate | undefined {
  return AUTOMATION_TEMPLATES.find((t) => t.id === id && t.available);
}
