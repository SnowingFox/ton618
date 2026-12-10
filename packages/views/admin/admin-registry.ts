export type AdminGroupId = "observability" | "workspace";

export interface AdminPageEntry {
  slug: string;
  path: string;
  group: AdminGroupId;
  title: string;
  description: string;
  keywords: readonly string[];
}

export const ADMIN_GROUPS: readonly { id: AdminGroupId; label: string }[] = [
  { id: "observability", label: "Observability" },
  { id: "workspace", label: "Workspace" },
];

export const ADMIN_PAGES: readonly AdminPageEntry[] = [
  {
    slug: "overview",
    path: "/admin/overview",
    group: "observability",
    title: "Overview",
    description: "Machines, runs, cold starts, gateway traffic and spend at a glance.",
    keywords: ["kpi", "dashboard", "cold start", "wake", "spend", "errors"],
  },
  {
    slug: "machines",
    path: "/admin/machines",
    group: "observability",
    title: "Machines",
    description: "Every cloud machine in the workspace with live state, leases and resource use.",
    keywords: ["cpu", "memory", "disk", "lease", "checkpoint", "instance", "generation"],
  },
  {
    slug: "runs",
    path: "/admin/runs",
    group: "observability",
    title: "Executions",
    description: "Agent runs with duration, wake time, cost, errors and their traces.",
    keywords: ["runs", "turns", "trace", "waterfall", "spans", "harness"],
  },
  {
    slug: "stability",
    path: "/admin/stability",
    group: "observability",
    title: "Stability",
    description: "Failure codes, machine errors, lifecycle operations and OOM kills.",
    keywords: ["oom", "disconnect", "reconciler", "failure", "error", "p95"],
  },
  {
    slug: "gateway",
    path: "/admin/gateway",
    group: "observability",
    title: "Gateway",
    description: "Model gateway requests by API key and turn, with latency, tokens and cost.",
    keywords: ["api key", "requests", "latency", "ttfb", "tokens", "model"],
  },
  {
    slug: "billing",
    path: "/admin/billing",
    group: "workspace",
    title: "Billing",
    description: "Plan, credit sources, balance top-ups, usage and billing activity.",
    keywords: ["plan", "balance", "top up", "ledger", "credits", "usage", "invoice"],
  },
  {
    slug: "permissions",
    path: "/admin/permissions",
    group: "workspace",
    title: "Permissions",
    description: "Connectors, permission grants, access checks and the audit log.",
    keywords: ["github", "lark", "grant", "connector", "audit", "access"],
  },
];

export function findAdminPage(pathname: string): AdminPageEntry | undefined {
  return ADMIN_PAGES.find((page) => pathname === page.path || pathname.startsWith(`${page.path}/`));
}
