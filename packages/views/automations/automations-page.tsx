import * as React from "react";
import {
  AlarmClock,
  CalendarClock,
  Check,
  ChevronRight,
  Copy,
  Filter,
  Globe,
  Pause,
  Play,
  Plus,
  Search,
  SlidersHorizontal,
  Target,
  Trash2,
  UserRound,
  X,
} from "lucide-react";
import {
  useAuthMe,
  useAutomations,
  useCaptains,
  useDeleteAutomation,
  useRunAutomation,
  useUpdateAutomation,
  useWorkspaceMembers,
  type Automation,
} from "@ton618/core";
import {
  Button,
  Collapse,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  FilterChip,
  IconButton,
  Input,
  GitHubLogo,
  LarkLogo,
  Skeleton,
  ViewTabs,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { AppLink, useNavigation } from "../navigation";
import { HeaderIconButton, TopBar } from "../shell/topbar";
import { formatUntil } from "./automation-model";
import {
  AUTOMATIONS_VIEWS,
  AUTOMATION_GROUP_LABEL,
  AUTOMATION_TEMPLATES,
  DEFAULT_DISPLAY,
  TEMPLATE_KIND_LABEL,
  activeAutomationFilterKinds,
  automationGroup,
  effectiveCreator,
  filterAutomationList,
  findTemplate,
  groupAutomationList,
  parseAutomationsView,
  rowScheduleLabel,
  type AutomationGroupKey,
  type AutomationTemplate,
  type AutomationsDisplay,
  type AutomationsFilters,
  type AutomationsView,
} from "./automations-list-model";
import { NewAutomationDialog } from "./new-automation-dialog";
import { PersonAvatar } from "./person-avatar";

const ICON_BTN =
  "inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-[4px] border-[0.5px] border-border-2 bg-button text-muted-foreground-1 shadow-plate outline-none transition-colors duration-100 hover:bg-button-hover hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25 aria-expanded:bg-button-hover [&_svg]:size-(--icon-sm)";

const DISPLAY_KEY = "ton618.automations.display";

function useDisplay(): [AutomationsDisplay, (d: AutomationsDisplay) => void] {
  const [display, setDisplay] = React.useState<AutomationsDisplay>(() => {
    try {
      const raw = typeof localStorage !== "undefined" ? localStorage.getItem(DISPLAY_KEY) : null;
      return raw ? { ...DEFAULT_DISPLAY, ...(JSON.parse(raw) as Partial<AutomationsDisplay>) } : DEFAULT_DISPLAY;
    } catch {
      return DEFAULT_DISPLAY;
    }
  });
  const set = React.useCallback((d: AutomationsDisplay) => {
    setDisplay(d);
    try {
      localStorage.setItem(DISPLAY_KEY, JSON.stringify(d));
    } catch {
      /* private mode */
    }
  }, []);
  return [display, set];
}

export function automationsFiltersFromSearch(sp: URLSearchParams): AutomationsFilters {
  const state = sp.get("state");
  return {
    creator: sp.get("creator") || undefined,
    captainId: sp.get("captain") || undefined,
    state: state === "approval" || state === "active" || state === "off" ? state : undefined,
  };
}

export function automationsHref(view: AutomationsView, f: AutomationsFilters): string {
  const sp = new URLSearchParams();
  if (view !== "mine") sp.set("view", view);
  if (f.creator) sp.set("creator", f.creator);
  if (f.captainId) sp.set("captain", f.captainId);
  if (f.state) sp.set("state", f.state);
  const qs = sp.toString();
  return qs ? `/automations?${qs}` : "/automations";
}

/* -------------------------------------------------------------------------- */
/* Rows                                                                       */
/* -------------------------------------------------------------------------- */

function TriggerGlyph({ a }: { a: Automation }): React.JSX.Element {
  const Icon = a.outcomeId
    ? Target
    : a.triggers.some((t) => t.kind === "schedule")
      ? CalendarClock
      : a.triggers.some((t) => t.kind === "once")
        ? AlarmClock
        : Play;
  return <Icon aria-hidden className="size-4 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />;
}

function RowActions({ a, onOpen }: { a: Automation; onOpen: () => void }): React.JSX.Element {
  const update = useUpdateAutomation();
  const run = useRunAutomation();
  const del = useDeleteAutomation();
  return (
    <>
      <DropdownMenuItem onClick={onOpen}>
        <ChevronRight aria-hidden />
        Open
      </DropdownMenuItem>
      <DropdownMenuItem
        disabled={a.approval === "pending"}
        onClick={() =>
          run.mutate(
            { id: a.id },
            {
              onSuccess: (r) => toast(r.status === "skipped" ? `Skipped: ${r.reason ?? ""}` : "Run started"),
              onError: (e) => toast.error(e.message),
            },
          )
        }
      >
        <Play aria-hidden />
        Run now
      </DropdownMenuItem>
      {a.canEdit && a.approval !== "pending" && (
        <DropdownMenuItem onClick={() => update.mutate({ id: a.id, patch: { enabled: !a.enabled } }, { onError: (e) => toast.error(e.message) })}>
          <Pause aria-hidden />
          {a.enabled ? "Turn off" : "Turn on"}
        </DropdownMenuItem>
      )}
      <DropdownMenuItem
        onClick={() =>
          void copyText(`${window.location.origin}/automations/${a.id}`).then((ok) =>
            ok ? toast.success("Link copied") : toast.error("Couldn't copy the link"),
          )
        }
      >
        <Copy aria-hidden />
        Copy link
      </DropdownMenuItem>
      {a.canEdit && (
        <>
          <DropdownMenuSeparator />
          <DropdownMenuItem variant="destructive" onClick={() => del.mutate(a.id, { onError: (e) => toast.error(e.message) })}>
            <Trash2 aria-hidden />
            Delete
          </DropdownMenuItem>
        </>
      )}
    </>
  );
}

function AutomationRow({
  a,
  avatarUrl,
  selected,
  selecting,
  onToggleSelect,
}: {
  a: Automation;
  avatarUrl?: string;
  selected: boolean;
  selecting: boolean;
  onToggleSelect: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const [menu, setMenu] = React.useState<{ x: number; y: number } | null>(null);
  const status =
    a.approval === "pending"
      ? "Needs approval"
      : a.enabled && a.nextRunAt
        ? formatUntil(a.nextRunAt).replace(/^in /, "")
        : a.enabled
          ? "On"
          : "Off";
  return (
    <div
      data-slot="automation-row"
      data-automation-id={a.id}
      data-group={automationGroup(a)}
      onContextMenu={(e) => {
        e.preventDefault();
        setMenu({ x: e.clientX, y: e.clientY });
      }}
      className={cn(
        "group/row relative flex h-11 min-w-0 items-center gap-2.5 rounded-[6px] pr-3 pl-2 transition-colors duration-100 hover:bg-secondary",
        selected && "bg-secondary",
      )}
    >
      <IconButton
        type="button" label={`Select ${a.name}`} size="icon-xs"
        role="checkbox"
        aria-checked={selected}
        aria-label={`Select ${a.name}`}
        onClick={onToggleSelect}
        className={cn(
          "inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-[4px] border-[0.5px] border-border-3 bg-card outline-none transition-opacity duration-100 focus-visible:opacity-100 max-sm:hidden",
          selected || selecting ? "opacity-100" : "opacity-0 group-hover/row:opacity-100",
          selected && "border-foreground/60 bg-foreground/70 text-background",
        )}
      >
        {selected && <Check className="size-3" strokeWidth={2.5} />}
      </IconButton>
      <AppLink to={`/automations/${a.id}`} className="flex min-w-0 flex-1 items-center gap-2.5 outline-none">
        <TriggerGlyph a={a} />
        <PersonAvatar url={avatarUrl} size={16} />
        <span className="min-w-0 flex-1 truncate text-body font-medium text-foreground">{a.name}</span>
        <span className="hidden shrink-0 text-caption text-muted-foreground-2 sm:inline">{rowScheduleLabel(a.whenSummary)}</span>
        <span
          className={cn(
            "min-w-10 shrink-0 text-right text-caption tabular-nums",
            a.approval === "pending" ? "text-foreground/80" : "text-muted-foreground-3",
          )}
          title={a.disabledReason || undefined}
        >
          {status}
        </span>
      </AppLink>
      {menu && (
        <DropdownMenu open onOpenChange={(o) => !o && setMenu(null)}>
          <DropdownMenuTrigger
            render={<span aria-hidden className="pointer-events-none fixed size-px" style={{ left: menu.x, top: menu.y }} />}
          />
          <DropdownMenuContent align="start" className="w-52">
            <RowActions a={a} onOpen={() => nav.push(`/automations/${a.id}`)} />
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </div>
  );
}

function GroupHeader({
  label,
  count,
  open,
  onToggle,
}: {
  label: string;
  count: number;
  open?: boolean;
  onToggle?: () => void;
}): React.JSX.Element {
  const inner = (
    <>
      {onToggle && (
        <ChevronRight
          aria-hidden
          className={cn(
            "size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150 ease-out-quint motion-reduce:transition-none",
            open && "rotate-90",
          )}
        />
      )}
      <span className="text-label font-medium text-foreground">{label}</span>
      <span className="text-label text-muted-foreground-3 tabular-nums">{count}</span>
    </>
  );
  const cls = cn(
    "flex h-9 w-full items-center gap-1.5 rounded-[var(--radius-card)] bg-section text-left",
    onToggle ? "cursor-pointer pr-3 pl-2 outline-none focus-visible:ring-2 focus-visible:ring-ring/25" : "px-3",
  );
  return onToggle ? (
    <Button type="button" variant="ghost" shape="square" aria-expanded={open} onClick={onToggle} className={cls} data-slot="automations-group-header">
      {inner}
    </Button>
  ) : (
    <div className={cls} data-slot="automations-group-header">
      {inner}
    </div>
  );
}

function TemplateGlyph({ kind }: { kind: AutomationTemplate["kind"] }): React.JSX.Element {
  if (kind === "github") return <GitHubLogo size={14} className="shrink-0 text-muted-foreground-1" />;
  if (kind === "lark") return <LarkLogo size={14} className="shrink-0 text-muted-foreground-1" />;
  if (kind === "webhook") return <Globe aria-hidden className="size-4 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />;
  return <CalendarClock aria-hidden className="size-4 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />;
}

function TemplateRow({ t }: { t: AutomationTemplate }): React.JSX.Element {
  const content = (
    <>
      <TemplateGlyph kind={t.kind} />
      <span className="min-w-0 shrink truncate text-body font-medium text-foreground sm:shrink-0">{t.name}</span>
      <span className="min-w-0 flex-1 truncate text-label text-muted-foreground-2 max-sm:hidden">{t.description}</span>
      <span className="ml-auto flex shrink-0 items-center gap-1.5">
        <span className={cn("inline-flex h-6 items-center gap-1 rounded-full border-[0.5px] border-border-2 bg-card px-2 text-caption text-muted-foreground-1 [&_svg]:size-3", !t.available && "max-sm:hidden")}>
          <TemplateGlyph kind={t.kind} />
          {TEMPLATE_KIND_LABEL[t.kind]}
        </span>
        {!t.available && (
          <span className="inline-flex h-6 items-center rounded-full border-[0.5px] border-border-2 bg-card px-2 text-caption text-muted-foreground-2">
            Coming soon
          </span>
        )}
      </span>
    </>
  );
  const cls = "flex h-11 min-w-0 items-center gap-2.5 rounded-[6px] px-3 transition-colors duration-100";
  return t.available ? (
    <AppLink to={`/automations/new?template=${t.id}`} className={cn(cls, "hover:bg-secondary")} data-slot="automation-template" data-template={t.id}>
      {content}
    </AppLink>
  ) : (
    <div className={cn(cls, "cursor-default opacity-70")} aria-disabled data-slot="automation-template" data-template={t.id}>
      {content}
    </div>
  );
}

function ListSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-1 px-2" aria-hidden>
      <Skeleton className="h-9 w-full rounded-[var(--radius-card)]" />
      {[0, 1, 2].map((i) => (
        <div key={i} className="flex h-11 items-center gap-2.5 px-2">
          <Skeleton className="size-4" />
          <Skeleton className="size-4 rounded-full" />
          <Skeleton className="h-3.5 w-48" />
          <Skeleton className="ml-auto h-3 w-40" />
        </div>
      ))}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Board                                                                      */
/* -------------------------------------------------------------------------- */

/**
 * The automations list (Capy anatomy, our code): view chips with Filter and Display on the
 * right, filter chips, collapsible status groups of flat rows, then templates. Mounted by
 * /automations and by the Captains page's Automations tab (TON-169).
 */
export function AutomationsBoard({
  view: viewProp,
  filters: filtersProp,
  onChange,
  query = "",
  captainId,
  showTemplates = true,
}: {
  view?: AutomationsView;
  filters?: AutomationsFilters;
  onChange?: (view: AutomationsView, filters: AutomationsFilters) => void;
  query?: string;
  captainId?: string;
  showTemplates?: boolean;
}): React.JSX.Element {
  const [localView, setLocalView] = React.useState<AutomationsView>("all");
  const [localFilters, setLocalFilters] = React.useState<AutomationsFilters>({});
  const view = viewProp ?? localView;
  const filters = filtersProp ?? localFilters;
  const go = (v: AutomationsView, f: AutomationsFilters) => {
    if (onChange) onChange(v, f);
    else {
      setLocalView(v);
      setLocalFilters(f);
    }
  };
  const [display, setDisplay] = useDisplay();
  const [collapsed, setCollapsed] = React.useState<Record<string, boolean>>({});
  const [selected, setSelected] = React.useState<Set<string>>(new Set());

  const me = useAuthMe().data;
  const listQuery = useAutomations(captainId ? { captainId } : undefined);
  const captains = (useCaptains().data ?? []).filter((c) => !c.archived);
  const members = useWorkspaceMembers(me?.workspaceId || me?.activeWorkspaceId).data ?? [];
  const avatarOf = React.useCallback((uid?: string) => members.find((m) => m.userId === uid)?.avatarUrl, [members]);
  const update = useUpdateAutomation();
  const del = useDeleteAutomation();

  const all = React.useMemo(() => listQuery.data ?? [], [listQuery.data]);
  const visible = React.useMemo(() => filterAutomationList(all, view, filters, me?.userId, query), [all, view, filters, me?.userId, query]);
  const groups = React.useMemo(() => groupAutomationList(visible, display), [visible, display]);
  const chips = activeAutomationFilterKinds(view, filters);
  const creator = effectiveCreator(view, filters);
  const creatorLabel = creator === "me" ? "Me" : members.find((m) => m.userId === creator)?.name || "Member";
  const counts = {
    mine: filterAutomationList(all, "mine", {}, me?.userId).length,
    all: all.length,
    scheduled: filterAutomationList(all, "scheduled", {}, me?.userId).length,
  };

  const toggleSelect = (id: string) =>
    setSelected((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  const bulk = (action: "on" | "off" | "delete") => {
    for (const id of selected) {
      if (action === "delete") del.mutate(id, { onError: (e) => toast.error(e.message) });
      else update.mutate({ id, patch: { enabled: action === "on" } }, { onError: (e) => toast.error(e.message) });
    }
    setSelected(new Set());
  };

  return (
    <div data-slot="automations-board" className="flex min-w-0 flex-col">
      {/* Row 2: views + filter / display */}
      <div className="flex min-h-11 items-center gap-2 px-2">
        <ViewTabs label="Automation views"
          items={AUTOMATIONS_VIEWS.map((v) => ({ ...v, count: listQuery.data ? counts[v.id] : undefined }))}
          value={view}
          onValueChange={(v) => go(v, v === "mine" ? { ...filters, creator: undefined } : filters)}
          className="min-w-0 flex-1"
        />
        <div className="flex shrink-0 items-center gap-1.5">
          <DropdownMenu>
            <DropdownMenuTrigger render={<IconButton type="button" label="Filter" size="icon-sm" className={ICON_BTN} data-slot="automations-filter" />}>
              <Filter aria-hidden />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-56">
              <DropdownMenuSub>
                <DropdownMenuSubTrigger>
                  <UserRound aria-hidden />
                  Creator
                </DropdownMenuSubTrigger>
                <DropdownMenuSubContent className="w-52">
                  <DropdownMenuItem onClick={() => go("all", { ...filters, creator: "me" })}>Me</DropdownMenuItem>
                  {members
                    .filter((m) => m.userId !== me?.userId)
                    .map((m) => (
                      <DropdownMenuItem key={m.userId} onClick={() => go("all", { ...filters, creator: m.userId })}>
                        {m.name}
                      </DropdownMenuItem>
                    ))}
                </DropdownMenuSubContent>
              </DropdownMenuSub>
              <DropdownMenuSub>
                <DropdownMenuSubTrigger>
                  <CalendarClock aria-hidden />
                  Captain
                </DropdownMenuSubTrigger>
                <DropdownMenuSubContent className="w-52">
                  {captains.map((c) => (
                    <DropdownMenuItem key={c.id} onClick={() => go(view, { ...filters, captainId: c.id })}>
                      <CaptainAvatar avatar={c.captainAvatar} name={c.title} seed={c.id} size={14} />
                      <span className="truncate">{c.title}</span>
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuSubContent>
              </DropdownMenuSub>
              <DropdownMenuSub>
                <DropdownMenuSubTrigger>
                  <Pause aria-hidden />
                  Status
                </DropdownMenuSubTrigger>
                <DropdownMenuSubContent className="w-48">
                  {(["approval", "active", "off"] as AutomationGroupKey[]).map((k) => (
                    <DropdownMenuItem key={k} onClick={() => go(view, { ...filters, state: k })}>
                      {AUTOMATION_GROUP_LABEL[k]}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuSubContent>
              </DropdownMenuSub>
            </DropdownMenuContent>
          </DropdownMenu>
          <DropdownMenu>
            <DropdownMenuTrigger render={<IconButton type="button" label="Display options" size="icon-sm" className={ICON_BTN} data-slot="automations-display" />}>
              <SlidersHorizontal aria-hidden />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-52">
              <DropdownMenuLabel>Group by</DropdownMenuLabel>
              <DropdownMenuRadioGroup value={display.groupBy} onValueChange={(v) => setDisplay({ ...display, groupBy: v as AutomationsDisplay["groupBy"] })}>
                <DropdownMenuRadioItem value="status">Status</DropdownMenuRadioItem>
                <DropdownMenuRadioItem value="captain">Captain</DropdownMenuRadioItem>
                <DropdownMenuRadioItem value="none">No grouping</DropdownMenuRadioItem>
              </DropdownMenuRadioGroup>
              <DropdownMenuSeparator />
              <DropdownMenuLabel>Sort</DropdownMenuLabel>
              <DropdownMenuRadioGroup value={display.sort} onValueChange={(v) => setDisplay({ ...display, sort: v as AutomationsDisplay["sort"] })}>
                <DropdownMenuRadioItem value="next">Next run</DropdownMenuRadioItem>
                <DropdownMenuRadioItem value="name">Name</DropdownMenuRadioItem>
                <DropdownMenuRadioItem value="created">Newest</DropdownMenuRadioItem>
              </DropdownMenuRadioGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>

      {/* Row 3: chips, or the bulk bar while rows are selected */}
      {selected.size > 0 ? (
        <div className="flex h-8 items-center gap-1.5 px-2 pb-2 text-caption" data-slot="automations-bulk">
          <span className="mr-1 text-muted-foreground-1 tabular-nums">{selected.size} selected</span>
          <Button type="button" variant="secondary" size="xs" className={cn(ICON_BTN, "w-auto px-2 text-caption")} onClick={() => bulk("on")}>
            Turn on
          </Button>
          <Button type="button" variant="secondary" size="xs" className={cn(ICON_BTN, "w-auto px-2 text-caption")} onClick={() => bulk("off")}>
            Turn off
          </Button>
          <Button type="button" variant="destructive" size="xs" className={cn(ICON_BTN, "w-auto px-2 text-caption text-destructive hover:text-destructive")} onClick={() => bulk("delete")}>
            Delete
          </Button>
          <IconButton
            type="button" label="Clear selection" size="icon-xs"
            className="ml-1 inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
            onClick={() => setSelected(new Set())}
          >
            <X className="size-3" />
          </IconButton>
        </div>
      ) : chips.length > 0 ? (
        <div className="no-scrollbar flex items-center gap-1.5 overflow-x-auto px-2 pb-2" data-slot="automations-chips">
          {chips.includes("creator") && (
            <FilterChip
              field="Creator"
              icon={<UserRound />}
              value={creatorLabel}
              onRemove={() => go(view === "mine" ? "all" : view, { ...filters, creator: undefined })}
              removeLabel="Remove Creator filter"
              className="h-6 shadow-plate"
            />
          )}
          {chips.includes("captain") && (
            <FilterChip
              field="Captain"
              icon={<CalendarClock />}
              value={captains.find((c) => c.id === filters.captainId)?.title ?? "Captain"}
              onRemove={() => go(view, { ...filters, captainId: undefined })}
              removeLabel="Remove Captain filter"
              className="h-6 shadow-plate"
            />
          )}
          {chips.includes("state") && filters.state && (
            <FilterChip
              field="Status"
              icon={<Pause />}
              value={AUTOMATION_GROUP_LABEL[filters.state]}
              onRemove={() => go(view, { ...filters, state: undefined })}
              removeLabel="Remove Status filter"
              className="h-6 shadow-plate"
            />
          )}
        </div>
      ) : null}

      {/* Groups */}
      {listQuery.isLoading ? (
        <ListSkeleton />
      ) : (
        <div className="flex flex-col gap-1 px-2" data-slot="automations-groups">
          {groups.length === 0 && (
            <div className="px-3 py-6 text-center text-label text-muted-foreground-2" data-slot="automations-empty">
              {query
                ? "No automations match"
                : view === "scheduled"
                  ? "Nothing scheduled"
                  : view === "mine"
                    ? "You have no automations yet. Start from a template below."
                    : "No automations yet. Start from a template below."}
            </div>
          )}
          {groups.map((g) => {
            const open = !collapsed[g.key];
            return (
              <section key={g.key} data-slot="automations-group" data-group={g.key}>
                <GroupHeader label={g.label} count={g.items.length} open={open} onToggle={() => setCollapsed((c) => ({ ...c, [g.key]: open }))} />
                <Collapse open={open}>
                  <div className="flex flex-col py-0.5">
                    {g.items.map((a) => (
                      <AutomationRow
                        key={a.id}
                        a={a}
                        avatarUrl={avatarOf(a.createdByUserId || a.runAs.userId)}
                        selected={selected.has(a.id)}
                        selecting={selected.size > 0}
                        onToggleSelect={() => toggleSelect(a.id)}
                      />
                    ))}
                  </div>
                </Collapse>
              </section>
            );
          })}

          {showTemplates && (
            <section className="mt-1" data-slot="automations-templates">
              <GroupHeader label="Templates" count={AUTOMATION_TEMPLATES.length} />
              <div className="flex flex-col py-0.5">
                {AUTOMATION_TEMPLATES.map((t) => (
                  <TemplateRow key={t.id} t={t} />
                ))}
              </div>
            </section>
          )}
        </div>
      )}
    </div>
  );
}

/** /automations */
export function AutomationsPage({ newFromTemplate = false }: { newFromTemplate?: boolean } = {}): React.JSX.Element {
  const nav = useNavigation();
  const view = parseAutomationsView(nav.searchParams.get("view"));
  const filters = React.useMemo(() => automationsFiltersFromSearch(nav.searchParams), [nav.searchParams]);
  const template = newFromTemplate ? findTemplate(nav.searchParams.get("template")) : undefined;
  const [creating, setCreating] = React.useState(newFromTemplate);
  const [searching, setSearching] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const searchRef = React.useRef<HTMLInputElement>(null);
  return (
    <div data-slot="automations-page" className="flex h-full min-h-0 flex-col bg-panel">
      <TopBar
        title="Automations"
        actions={
          <>
            <HeaderIconButton label="Search"
              pressed={searching}
              onClick={() => {
                if (searching) {
                  setQuery("");
                  setSearching(false);
                } else {
                  setSearching(true);
                  requestAnimationFrame(() => searchRef.current?.focus());
                }
              }}
              data-slot="automations-search-toggle"
            >
              <Search />
            </HeaderIconButton>
            <HeaderIconButton label="New automation" onClick={() => setCreating(true)} data-slot="automations-new">
              <Plus />
            </HeaderIconButton>
          </>
        }
      />
      <div className="min-h-0 flex-1 overflow-y-auto pb-6">
        <Collapse open={searching}>
          <label className="mx-2 mt-1.5 flex h-8 items-center gap-2 border-b-[0.5px] border-border-1 px-2 text-caption">
            <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
            <Input
              ref={searchRef}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Escape") {
                  setQuery("");
                  setSearching(false);
                }
              }}
              placeholder="Search automations"
              aria-label="Search automations"
              className="h-full min-w-0 flex-1 bg-transparent text-foreground outline-none placeholder:text-muted-foreground-2 max-sm:text-[16px]"
            />
          </label>
        </Collapse>
        <AutomationsBoard view={view} filters={filters} query={query} onChange={(v, f) => nav.replace(automationsHref(v, f))} />
      </div>
      <NewAutomationDialog
        open={creating}
        template={template}
        onOpenChange={(o) => {
          setCreating(o);
          if (!o && newFromTemplate) nav.replace("/automations");
        }}
      />
    </div>
  );
}
