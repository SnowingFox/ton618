export type AdminGroupId = "observability" | "infrastructure" | "workspace";

export interface AdminPageEntry {
  slug: string;
  path: string;
  group: AdminGroupId;
  title: string;
  description: string;
  keywords: readonly string[];
  /** Only server operators (and local owner) may see or open this page. */
  operatorOnly?: boolean;
  /** Hidden unless the corresponding server feature is turned on. */
  requiresFeature?: "machines";
}

export const ADMIN_GROUPS: readonly { id: AdminGroupId; label: string }[] = [
  { id: "observability", label: "Observability" },
  { id: "infrastructure", label: "Infrastructure" },
  { id: "workspace", label: "Workspace" },
];

export const ADMIN_PAGES: readonly AdminPageEntry[] = [
  {
    slug: "overview",
    path: "/admin/overview",
    group: "observability",
    title: "Overview",
    description: "Users, turns, tokens, model spend, cloud sandboxes and health at a glance.",
    keywords: ["kpi", "dashboard", "usage", "users", "people", "spend", "tokens", "sandboxes", "errors"],
  },
  {
    slug: "machines",
    path: "/admin/machines",
    group: "observability",
    title: "Machines",
    description: "Operator-only cloud machines (legacy) with live state, leases and resource use.",
    keywords: ["cpu", "memory", "disk", "lease", "checkpoint", "instance", "generation"],
    operatorOnly: true,
    requiresFeature: "machines",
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
    slug: "cloud",
    path: "/admin/cloud",
    group: "infrastructure",
    title: "Cloud providers",
    description: "Sandbox services for Cloud: health, priority and failover, plus a search across every sandbox by request ID.",
    keywords: ["sandbox", "e2b", "provider", "service", "request id", "failover", "health"],
    operatorOnly: true,
  },
  {
    slug: "updates",
    path: "/admin/updates",
    group: "infrastructure",
    title: "Updates",
    description: "Hold new turns while an update is installed, and see what still runs and what waits.",
    keywords: ["maintenance", "hold", "resume", "deploy", "restart", "queue"],
    operatorOnly: true,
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

export interface AdminPageVisibility {
  operator: boolean;
  machines: boolean;
}

/** Admin pages visible to this caller, hiding operator-only and disabled legacy pages. */
export function visibleAdminPages(
  visibility: AdminPageVisibility,
  pages: readonly AdminPageEntry[] = ADMIN_PAGES,
): AdminPageEntry[] {
  return pages.filter((page) => {
    if (page.operatorOnly && !visibility.operator) return false;
    if (page.requiresFeature === "machines" && !visibility.machines) return false;
    return true;
  });
}

export function findAdminPage(pathname: string): AdminPageEntry | undefined {
  return ADMIN_PAGES.find((page) => pathname === page.path || pathname.startsWith(`${page.path}/`));
}
