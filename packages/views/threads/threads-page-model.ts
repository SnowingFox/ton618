import type { ListThreadsParams, Thread, ThreadStatus } from "@galaxia/core";
import { isBotOwnedThread } from "../shell/sidebar-grouping";

/**
 * The Threads page (TON-161): the whole workspace's threads, as views (My / All / Archived)
 * plus optional filters. Pure, so the mapping to server params and the grouping are tested
 * without rendering.
 */

export type ThreadsView = "mine" | "all" | "archived";
export const THREADS_VIEWS: readonly ThreadsView[] = ["mine", "all", "archived"];
export const THREADS_VIEW_LABEL: Record<ThreadsView, string> = {
  mine: "My threads",
  all: "All threads",
  archived: "Archived",
};

export function parseThreadsView(raw: string | null | undefined): ThreadsView {
  return raw === "all" || raw === "archived" ? raw : "mine";
}

/** Status buckets a person filters by; "needs-you" covers every awaiting_* status. */
export type ThreadsStatusFilter = "working" | "needs-you" | "idle" | "error";
export const THREADS_STATUS_FILTERS: readonly ThreadsStatusFilter[] = ["working", "needs-you", "idle", "error"];
export const THREADS_STATUS_LABEL: Record<ThreadsStatusFilter, string> = {
  working: "Working",
  "needs-you": "Needs you",
  idle: "Idle",
  error: "Error",
};

export type ThreadsFilterKind = "participant" | "project" | "device" | "status" | "captain" | "model" | "automations";
export const THREADS_FILTER_KINDS: readonly ThreadsFilterKind[] = [
  "participant",
  "project",
  "device",
  "captain",
  "model",
  "automations",
  "status",
];
export const THREADS_FILTER_LABEL: Record<ThreadsFilterKind, string> = {
  participant: "Participant",
  project: "Project",
  device: "Device",
  status: "Status",
  captain: "Captain",
  model: "Model",
  automations: "Automations",
};

/**
 * Search-box tokens that act as filters (TON-170): typing `status:working` or `model:opus`
 * narrows the list like the menu does. The filter menu shows these as muted hints, so only
 * kinds the search understands get one.
 */
export const THREADS_QUERY_HINT: Partial<Record<ThreadsFilterKind, string>> = {
  project: "project:",
  device: "device:",
  captain: "captain:",
  model: "model:",
  status: "status:",
};

export interface ParsedThreadsQuery {
  /** Free text left after the tokens are taken out. */
  text: string;
  /** `key:value` tokens by kind (lowercased values; quotes allowed: `project:"web app"`). */
  tokens: Partial<Record<ThreadsFilterKind, string>>;
}

const TOKEN_KINDS: Record<string, ThreadsFilterKind> = {
  project: "project",
  device: "device",
  captain: "captain",
  model: "model",
  status: "status",
};

/** Splits `status:working fix "a b"` into tokens and the remaining free text. Pure. */
export function parseThreadsQuery(raw: string): ParsedThreadsQuery {
  const tokens: Partial<Record<ThreadsFilterKind, string>> = {};
  const rest: string[] = [];
  const re = /(\w+):(?:"([^"]*)"|(\S*))|(\S+)/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(raw)) !== null) {
    const key = m[1]?.toLowerCase();
    const kind = key ? TOKEN_KINDS[key] : undefined;
    if (kind) {
      const value = (m[2] ?? m[3] ?? "").trim().toLowerCase();
      if (value) tokens[kind] = value;
    } else {
      rest.push(m[0]);
    }
  }
  return { text: rest.join(" ").trim(), tokens };
}

/** Names the search tokens match against; each returns "" when unknown. */
export interface ThreadsNameLookup {
  project?: (thread: Thread) => string;
  device?: (thread: Thread) => string;
  captain?: (thread: Thread) => string;
  model?: (thread: Thread) => string;
}

/**
 * Threads that automation runs started (TON-168), Capy-style: hidden by default (a chip says so;
 * removing it shows them), or only them, or one automation's runs (its Events → View threads).
 */
export type ThreadsAutomationsFilter = "hidden" | "shown" | "only";

/**
 * Active filters. `participant` is "me" or a member's user id; undefined = anyone. On the
 * "mine" view participant is implicitly "me" (shown as a chip; removing it moves to All).
 */
export interface ThreadsFilters {
  participant?: string;
  projectId?: string;
  targetId?: string;
  status?: ThreadsStatusFilter;
  captainId?: string;
  /** Model key (client-side: every listed thread carries it). */
  modelKey?: string;
  /** Automation-run threads: undefined = hidden (the default). */
  automations?: Exclude<ThreadsAutomationsFilter, "hidden">;
  /** One automation's run threads. */
  automationId?: string;
}

/** The participant the list is for, after the view's implicit "me". */
export function effectiveParticipant(view: ThreadsView, filters: ThreadsFilters): string | undefined {
  if (view === "mine") return "me";
  return filters.participant || undefined;
}

/**
 * Server params for one view + filters. Participant, project, device, captain and archived go to
 * the server; status stays client-side (live status moves faster than a refetch).
 */
export function threadsQueryParams(view: ThreadsView, filters: ThreadsFilters, limit = 200): ListThreadsParams {
  const params: ListThreadsParams = { limit };
  const participant = effectiveParticipant(view, filters);
  if (participant) params.participant = participant;
  if (view === "archived") params.archived = "only";
  else params.archived = false;
  if (filters.projectId) params.projectId = filters.projectId;
  if (filters.targetId) params.targetId = filters.targetId;
  if (filters.captainId) params.captainId = filters.captainId;
  if (filters.automationId) params.automationId = filters.automationId;
  else if (filters.automations) params.automations = filters.automations;
  return params;
}

export function statusBucket(status: ThreadStatus | string | undefined): ThreadsStatusFilter {
  switch (status) {
    case "running":
      return "working";
    case "awaiting_approval":
    case "awaiting_plan":
    case "awaiting_question":
      return "needs-you";
    case "error":
      return "error";
    default:
      return "idle";
  }
}

/**
 * Filters a fetched list on the client: archived scope, status (by live status), model, and the
 * search box (free text plus `status:` / `model:` / `project:` / `device:` / `captain:` tokens).
 */
export function filterThreadsClient(
  threads: readonly Thread[],
  opts: {
    view: ThreadsView;
    status?: ThreadsStatusFilter;
    modelKey?: string;
    query?: string;
    liveStatus?: (thread: Thread) => ThreadStatus | undefined;
    names?: ThreadsNameLookup;
  },
): Thread[] {
  const parsed = parseThreadsQuery(opts.query ?? "");
  const q = parsed.text.toLowerCase();
  const tok = parsed.tokens;
  const has = (name: string | undefined, needle: string) => (name ?? "").toLowerCase().includes(needle);
  return threads.filter((t) => {
    // The archived view shows only archived threads, the others never do (guards a server that
    // ignores archived=only, and realtime patches that land in every list).
    if (opts.view === "archived" ? !t.archived : t.archived) return false;
    const bucket = statusBucket(opts.liveStatus?.(t) ?? t.status);
    if (opts.status && bucket !== opts.status) return false;
    if (opts.modelKey && t.modelKey !== opts.modelKey) return false;
    if (tok.status && !(bucket.startsWith(tok.status) || has(THREADS_STATUS_LABEL[bucket], tok.status))) return false;
    if (tok.model && !(has(t.modelKey, tok.model) || has(opts.names?.model?.(t), tok.model))) return false;
    if (tok.project && !has(opts.names?.project?.(t), tok.project)) return false;
    if (tok.device && !has(opts.names?.device?.(t), tok.device)) return false;
    if (tok.captain && !has(opts.names?.captain?.(t), tok.captain)) return false;
    if (q) {
      const hay = `${t.title} ${t.code ?? ""} ${t.modelKey} ${t.branch ?? ""}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });
}

export type ThreadsGroupKey = "captains" | "threads" | "crew";
export const THREADS_GROUP_LABEL: Record<ThreadsGroupKey, string> = {
  captains: "Captains",
  threads: "Threads",
  crew: "Crew",
};
/** Groups that start collapsed until the user opens them: none (owner, 2026-12-16: Crew opens
 * like Captains and Threads). A group the user folds stays folded (localStorage). */
export const THREADS_GROUPS_COLLAPSED_BY_DEFAULT: ReadonlySet<ThreadsGroupKey> = new Set();

export interface ThreadsGroup {
  key: ThreadsGroupKey;
  threads: Thread[];
}

function activityMs(t: Pick<Thread, "lastActivityAt">): number {
  const ms = Date.parse(t.lastActivityAt);
  return Number.isNaN(ms) ? 0 : ms;
}

/**
 * Captains, then the people's threads, then crew (captain-owned work). Inside a group: pinned
 * first, then most recent activity. Empty groups are dropped.
 */
export function groupThreadsForPage(threads: readonly Thread[]): ThreadsGroup[] {
  const buckets: Record<ThreadsGroupKey, Thread[]> = { captains: [], threads: [], crew: [] };
  for (const t of threads) {
    if (t.isCaptain) buckets.captains.push(t);
    else if (isBotOwnedThread(t)) buckets.crew.push(t);
    else buckets.threads.push(t);
  }
  const order: ThreadsGroupKey[] = ["captains", "threads", "crew"];
  return order
    .map((key) => ({
      key,
      threads: buckets[key]
        .map((t, i) => ({ t, i }))
        .sort((a, b) => {
          if (Boolean(a.t.pinned) !== Boolean(b.t.pinned)) return a.t.pinned ? -1 : 1;
          const d = activityMs(b.t) - activityMs(a.t);
          return d !== 0 ? d : a.i - b.i;
        })
        .map((x) => x.t),
    }))
    .filter((g) => g.threads.length > 0);
}

/** Chips for the active filters, in a stable order; the view's implicit Me is the first chip. */
export function activeFilterKinds(view: ThreadsView, filters: ThreadsFilters): ThreadsFilterKind[] {
  const out: ThreadsFilterKind[] = [];
  if (effectiveParticipant(view, filters)) out.push("participant");
  if (filters.projectId) out.push("project");
  if (filters.targetId) out.push("device");
  if (filters.captainId) out.push("captain");
  if (filters.modelKey) out.push("model");
  // Hidden by default: the chip is always there so people know they exist.
  if (view !== "archived" || filters.automations || filters.automationId) out.push("automations");
  if (filters.status) out.push("status");
  return out;
}

/**
 * Removing one filter. Removing Participant on the My view moves to All (the chip *is* the view);
 * returns the next view and filters.
 */
export function removeFilter(
  view: ThreadsView,
  filters: ThreadsFilters,
  kind: ThreadsFilterKind,
): { view: ThreadsView; filters: ThreadsFilters } {
  const next: ThreadsFilters = { ...filters };
  switch (kind) {
    case "participant":
      delete next.participant;
      return { view: view === "mine" ? "all" : view, filters: next };
    case "project":
      delete next.projectId;
      break;
    case "device":
      delete next.targetId;
      break;
    case "status":
      delete next.status;
      break;
    case "captain":
      delete next.captainId;
      break;
    case "model":
      delete next.modelKey;
      break;
    case "automations":
      // × on "Automations are hidden" shows them; on "shown"/"only"/one automation it hides them again.
      if (!next.automations && !next.automationId) next.automations = "shown";
      else {
        delete next.automations;
        delete next.automationId;
      }
      break;
  }
  return { view, filters: next };
}

/** The chip's operator and value: "Automations are Hidden" / "are Shown" / "are Only" / "is <name>". */
export function automationsChipValue(filters: ThreadsFilters): string {
  if (filters.automationId) return "One automation";
  if (filters.automations === "only") return "Only";
  if (filters.automations === "shown") return "Shown";
  return "Hidden";
}

/**
 * Setting Participant: "me" on All becomes the My view; anything else on My moves to All with
 * that participant. Archived keeps its view.
 */
export function setParticipant(
  view: ThreadsView,
  filters: ThreadsFilters,
  participant: string | undefined,
): { view: ThreadsView; filters: ThreadsFilters } {
  const next: ThreadsFilters = { ...filters };
  delete next.participant;
  if (view === "archived") {
    if (participant) next.participant = participant;
    return { view, filters: next };
  }
  if (participant === "me") return { view: "mine", filters: next };
  if (participant) next.participant = participant;
  return { view: "all", filters: next };
}

/** Which filter Esc removes next: the last chip, but never the My view's implicit Me. */
export function lastRemovableFilter(view: ThreadsView, filters: ThreadsFilters): ThreadsFilterKind | null {
  const kinds = activeFilterKinds(view, filters).filter(
    (k) => !(k === "participant" && view === "mine") && !(k === "automations" && !filters.automations && !filters.automationId),
  );
  return kinds.length > 0 ? kinds[kinds.length - 1]! : null;
}

/** Serialises filters for the URL (view lives in ?view=). */
export function filtersToSearch(filters: ThreadsFilters): Record<string, string> {
  const out: Record<string, string> = {};
  if (filters.participant) out.participant = filters.participant;
  if (filters.projectId) out.project = filters.projectId;
  if (filters.targetId) out.device = filters.targetId;
  if (filters.status) out.status = filters.status;
  if (filters.captainId) out.captain = filters.captainId;
  if (filters.modelKey) out.model = filters.modelKey;
  if (filters.automationId) out.automation = filters.automationId;
  else if (filters.automations) out.automations = filters.automations;
  return out;
}

export function filtersFromSearch(params: URLSearchParams): ThreadsFilters {
  const status = params.get("status");
  return {
    participant: params.get("participant") || undefined,
    projectId: params.get("project") || undefined,
    targetId: params.get("device") || undefined,
    status: (THREADS_STATUS_FILTERS as readonly string[]).includes(status ?? "")
      ? (status as ThreadsStatusFilter)
      : undefined,
    captainId: params.get("captain") || undefined,
    modelKey: params.get("model") || undefined,
    automations: params.get("automations") === "shown" || params.get("automations") === "only" ? (params.get("automations") as "shown" | "only") : undefined,
    automationId: params.get("automation") || undefined,
  };
}

/** `/threads?view=…&…`; the default My view with no filters is plain `/threads`. */
export function threadsPageHref(view: ThreadsView, filters: ThreadsFilters): string {
  const sp = new URLSearchParams();
  if (view !== "mine") sp.set("view", view);
  for (const [k, v] of Object.entries(filtersToSearch(filters))) sp.set(k, v);
  const qs = sp.toString();
  return qs ? `/threads?${qs}` : "/threads";
}
