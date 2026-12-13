import * as React from "react";
import { Check, ChevronDown, ChevronRight, Layers, Sparkles, Star, X } from "lucide-react";
import {
  useComposerStore,
  useModels,
  useQuotas,
  useUpdatePreferences,
  type EffortLevel,
  type FavoriteModelSlot,
  type HarnessId,
  type ModelCatalogEntry,
  type ModelConnectTarget,
  type ModelGroupingMode,
} from "@ton618/core";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
  ProviderLogo,
  Sheet,
  SheetContent,
  SheetTitle,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import {
  HARNESS_META,
  formatUsdPer1M,
  getEffortTriggerLabel,
  getModelRouteMeta,
  resolveModelBrandLogo,
  resolveRouteLogo,
} from "../common/format";
import { useIsMobile } from "../composer/use-is-mobile";
import { useNavigation } from "../navigation";
import {
  filterCompatibleModels,
  findModelEntry,
  modelEntryKey,
  modelNameKey,
} from "./model-compat";
import { ModelDetailCard } from "./model-detail-card";
import { matchQuotaForModel } from "./model-quota";

export interface ModelPickerProps {
  harness: HarnessId;
  targetId?: string | null;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  onSelectModel: (entry: ModelCatalogEntry) => void;
  onEffortChange: (effort: EffortLevel) => void;
  onFastModeChange: (fastMode: boolean) => void;
  disabled?: boolean;
  className?: string;
}

type GroupKind = "favorites" | "featured" | "route" | "provider" | "search" | "older";

interface PickerRow {
  /** `${groupId}:${entryKey}` — unique per rendered row, so the same model in two groups never double-highlights. */
  rowId: string;
  entry: ModelCatalogEntry;
  showMeta: boolean;
}

interface PickerGroup {
  id: string;
  label: string;
  kind: GroupKind;
  logo?: string;
  rows: PickerRow[];
  /** Every row is disabled for the same reason: the header carries the Connect action. */
  connect?: ModelConnectTarget;
  connectReason?: string;
}

const BRAND_LABELS: Record<string, string> = {
  anthropic: "Anthropic",
  openai: "OpenAI",
  google: "Google",
  deepseek: "DeepSeek",
  grok: "xAI",
  kimi: "Moonshot AI",
  zai: "Z.ai",
  qwen: "Qwen",
  minimax: "MiniMax",
  cursor: "Cursor",
  mistral: "Mistral",
  openrouter: "OpenRouter",
  magpie: "Magpie",
};
const BRAND_ORDER = Object.keys(BRAND_LABELS);
const ROUTE_KIND_ORDER = ["subscription", "magpie", "byok", "builtin", "official"];

const ROW_CLASS =
  "relative flex h-(--h-menu-row) w-full min-w-0 cursor-pointer items-center gap-2 rounded px-2 text-left text-label font-normal text-foreground outline-none select-none data-[highlighted]:bg-popover-hover";
const MOBILE_ROW_CLASS =
  "relative flex min-h-10 w-full min-w-0 cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-label font-normal text-foreground outline-none select-none active:bg-popover-hover data-[selected]:bg-popover-hover";
const SEPARATOR_CLASS = "-mx-1 my-1 h-px shrink-0 bg-border-1";
const POPOVER_WIDTH = 320;
const CARD_WIDTH = 288;
const CARD_GAP = 11;
const RAIL_WIDTH = 37;
const VIEWPORT_MARGIN = 8;

function kindRank(entry: ModelCatalogEntry): number {
  const idx = ROUTE_KIND_ORDER.indexOf(entry.routeKind);
  return idx === -1 ? ROUTE_KIND_ORDER.length : idx;
}

/** Runnable entries first; disabled ones (not connected yet) after them. */
function disabledRank(entry: ModelCatalogEntry): number {
  return entry.disabled ? 1 : 0;
}

/** Settings → Models deep link for a disabled entry's Connect action. */
export function connectPath(target: ModelConnectTarget): string {
  return `/settings/models?connect=${encodeURIComponent(target)}`;
}

function brandLabel(id: string): string {
  return BRAND_LABELS[id] ?? id.charAt(0).toUpperCase() + id.slice(1);
}

function clampEffort(efforts: readonly EffortLevel[], effort: EffortLevel): EffortLevel {
  if (efforts.length === 0 || efforts.includes(effort)) return effort;
  return efforts[Math.min(efforts.length - 1, 2)] ?? efforts[0] ?? effort;
}

function searchTier(entry: ModelCatalogEntry, q: string): number {
  const name = entry.name.toLowerCase();
  if (name.startsWith(q)) return 0;
  if (name.split(/[\s\-_/.@]+/).some((w) => w.startsWith(q))) return 1;
  return 2;
}

function GroupIcon({ group, className }: { group: PickerGroup; className?: string }) {
  if (group.kind === "favorites") return <Star className={className} />;
  if (group.kind === "featured") return <Sparkles className={className} />;
  if (group.logo) return <ProviderLogo provider={group.logo} size={14} className={className} />;
  return null;
}

export function ModelPicker({
  harness,
  targetId,
  modelKey,
  routeId,
  effort,
  fastMode,
  onSelectModel,
  onEffortChange,
  onFastModeChange,
  disabled = false,
  className,
}: ModelPickerProps): React.JSX.Element {
  const isMobile = useIsMobile();
  const nav = useNavigation();
  const modelsQuery = useModels();
  const quotasQuery = useQuotas();
  const updatePrefs = useUpdatePreferences();

  const modelGrouping = useComposerStore((s) => s.modelGrouping);
  const setModelGrouping = useComposerStore((s) => s.setModelGrouping);
  const favorites = useComposerStore((s) => s.favorites);
  const toggleFavorite = useComposerStore((s) => s.toggleFavorite);

  const [open, setOpen] = React.useState(false);
  const [search, setSearch] = React.useState("");
  const [showOlder, setShowOlder] = React.useState(false);
  const [highlightedRowId, setHighlightedRowIdState] = React.useState<string | null>(null);
  const [activeAnchor, setActiveAnchor] = React.useState<string | null>(null);
  const [scrolled, setScrolled] = React.useState(false);
  const [alignOffset, setAlignOffset] = React.useState(0);
  const [cardLayout, setCardLayout] = React.useState<{
    placement: "right" | "inline";
    top: number;
  }>({
    placement: "right",
    top: -5,
  });

  const triggerRef = React.useRef<HTMLButtonElement>(null);
  const searchRef = React.useRef<HTMLInputElement>(null);
  const containerRef = React.useRef<HTMLDivElement>(null);
  const listRef = React.useRef<HTMLDivElement>(null);
  const railRef = React.useRef<HTMLDivElement>(null);
  const cardRef = React.useRef<HTMLDivElement>(null);
  const highlightRef = React.useRef<string | null>(null);
  const hoverTimer = React.useRef<number | undefined>(undefined);
  const leaveTimer = React.useRef<number | undefined>(undefined);
  const jumpingRef = React.useRef(false);
  const jumpTimer = React.useRef<number | undefined>(undefined);

  const setHighlightedRowId = React.useCallback((id: string | null) => {
    highlightRef.current = id;
    setHighlightedRowIdState(id);
  }, []);

  const allModels = modelsQuery.data ?? [];
  const quotas = quotasQuery.data ?? [];

  // Strict: only models whose harness list includes the current harness. No fallback.
  const harnessModels = React.useMemo(
    () => filterCompatibleModels(allModels, harness),
    [allModels, harness],
  );

  const activeModel = React.useMemo(
    () => findModelEntry(harnessModels, modelKey, routeId),
    [harnessModels, modelKey, routeId],
  );
  const activeKey = activeModel ? modelEntryKey(activeModel) : null;
  const query = search.trim().toLowerCase();

  const { groups, olderRows } = React.useMemo(() => {
    const result: PickerGroup[] = [];
    if (query) {
      const matches = harnessModels
        .filter((m) =>
          [m.name, m.key, m.provider, m.routeLabel, m.badge ?? ""].some((v) =>
            v.toLowerCase().includes(query),
          ),
        )
        .map((m, i) => ({ m, i }))
        .sort(
          (a, b) =>
            disabledRank(a.m) - disabledRank(b.m) ||
            searchTier(a.m, query) - searchTier(b.m, query) ||
            Number(Boolean(a.m.older)) - Number(Boolean(b.m.older)) ||
            kindRank(a.m) - kindRank(b.m) ||
            a.i - b.i,
        )
        .map(({ m }) => m);
      result.push({
        id: "search",
        label: "Results",
        kind: "search",
        rows: matches.map((entry) => ({
          rowId: `search:${modelEntryKey(entry)}`,
          entry,
          showMeta: true,
        })),
      });
      return { groups: result, olderRows: [] as PickerRow[] };
    }

    const current = harnessModels.filter((m) => !m.older);
    const older = harnessModels.filter((m) => m.older);

    const favoriteEntries = favorites
      .map((fav) =>
        current.find(
          (m) => m.key === fav.modelKey && m.routeId === fav.routeId && !m.disabled,
        ),
      )
      .filter((m): m is ModelCatalogEntry => Boolean(m));
    if (favoriteEntries.length > 0) {
      result.push({
        id: "favorites",
        label: "Favorites",
        kind: "favorites",
        rows: favoriteEntries.map((entry) => ({
          rowId: `favorites:${modelEntryKey(entry)}`,
          entry,
          showMeta: true,
        })),
      });
    }

    const featured = current.filter((m) => m.featured && !m.disabled);
    if (featured.length > 0) {
      result.push({
        id: "featured",
        label: "Featured",
        kind: "featured",
        rows: featured
          .map((m, i) => ({ m, i }))
          .sort((a, b) => kindRank(a.m) - kindRank(b.m) || a.i - b.i)
          .map(({ m: entry }) => ({
            rowId: `featured:${modelEntryKey(entry)}`,
            entry,
            showMeta: true,
          })),
      });
    }

    const buckets = new Map<string, PickerGroup>();
    for (const entry of current) {
      const byRoute = modelGrouping === "route";
      const brand = resolveModelBrandLogo(entry);
      // The Official catalog lists one model per maker (anthropic/…, openai/…, qwen/…), so
      // even when grouping by route it splits into one group per maker.
      const official = byRoute && entry.routeKind === "official";
      const id = official
        ? `route:official:${brand}`
        : byRoute
          ? `route:${entry.routeId}`
          : `provider:${brand}`;
      let group = buckets.get(id);
      if (!group) {
        group = {
          id,
          label: official
            ? `${brandLabel(brand)} · ${entry.routeLabel || "Official"}`
            : byRoute
              ? entry.routeLabel
              : brandLabel(brand),
          kind: byRoute && !official ? "route" : "provider",
          logo:
            byRoute && !official
              ? resolveRouteLogo(entry.routeKind, entry.routeId, entry.provider)
              : brand,
          rows: [],
        };
        buckets.set(id, group);
      }
      group.rows.push({
        rowId: `${id}:${modelEntryKey(entry)}`,
        entry,
        showMeta: !(byRoute && entry.routeKind !== "magpie"),
      });
    }

    const bucketList = [...buckets.values()];
    const brandRank = (g: PickerGroup) => {
      const i = BRAND_ORDER.indexOf(g.logo ?? "");
      return i === -1 ? 99 : i;
    };
    for (const group of bucketList) {
      group.rows = group.rows
        .map((r, i) => ({ r, i }))
        .sort(
          (a, b) =>
            disabledRank(a.r.entry) - disabledRank(b.r.entry) ||
            kindRank(a.r.entry) - kindRank(b.r.entry) ||
            a.i - b.i,
        )
        .map(({ r }) => r);
      const first = group.rows[0]?.entry;
      if (
        first?.disabled &&
        first.connect &&
        group.rows.every(
          (r) => r.entry.disabled && r.entry.connect === first.connect,
        )
      ) {
        group.connect = first.connect;
        group.connectReason = first.disabledReason;
      }
    }
    bucketList.sort((a, b) => {
      if (modelGrouping === "route") {
        const ka = a.rows[0] ? kindRank(a.rows[0].entry) : 99;
        const kb = b.rows[0] ? kindRank(b.rows[0].entry) : 99;
        return ka - kb || brandRank(a) - brandRank(b) || a.label.localeCompare(b.label);
      }
      return brandRank(a) - brandRank(b) || a.label.localeCompare(b.label);
    });
    result.push(...bucketList);

    return {
      groups: result,
      olderRows: older.map((entry) => ({
        rowId: `older:${modelEntryKey(entry)}`,
        entry,
        showMeta: true,
      })),
    };
  }, [harnessModels, favorites, modelGrouping, query]);

  const navRows = React.useMemo(() => {
    const rows = groups.flatMap((g) => g.rows);
    if (showOlder) rows.push(...olderRows);
    return rows;
  }, [groups, olderRows, showOlder]);

  const highlightedRow = React.useMemo(
    () => navRows.find((r) => r.rowId === highlightedRowId),
    [navRows, highlightedRowId],
  );
  const cardModel = highlightedRow?.entry ?? activeModel ?? navRows[0]?.entry;
  const cardKey = cardModel ? modelEntryKey(cardModel) : null;

  const alternateRoutes = React.useMemo(() => {
    if (!cardModel) return [];
    const name = modelNameKey(cardModel.name);
    return harnessModels
      .filter(
        (m) =>
          modelNameKey(m.name) === name &&
          (!m.disabled || modelEntryKey(m) === modelEntryKey(cardModel)),
      )
      .map((m, i) => ({ m, i }))
      .sort((a, b) => kindRank(a.m) - kindRank(b.m) || a.i - b.i)
      .map(({ m }) => m)
      .slice(0, 4);
  }, [harnessModels, cardModel]);

  const cardQuota = React.useMemo(
    () => (cardModel ? matchQuotaForModel(cardModel, quotas, targetId) : undefined),
    [cardModel, quotas, targetId],
  );

  const railGroups = query ? [] : groups;
  const railVisible = railGroups.length > 1;

  // Reset transient state when the popover/sheet closes.
  React.useEffect(() => {
    if (open) return;
    window.clearTimeout(hoverTimer.current);
    window.clearTimeout(leaveTimer.current);
    setSearch("");
    setHighlightedRowId(null);
    setScrolled(false);
    setActiveAnchor(null);
  }, [open, setHighlightedRowId]);

  // Compute safe popover shift so the left rail and floating right detail card
  // both stay on-screen on desktop without ever flipping the popover sideways.
  const recomputeDesktopGeometry = React.useCallback(() => {
    if (isMobile || typeof window === "undefined") return;
    const vw = window.innerWidth;
    const minLeft = railVisible ? RAIL_WIDTH + CARD_GAP + VIEWPORT_MARGIN : VIEWPORT_MARGIN;
    const triggerRect = triggerRef.current?.getBoundingClientRect();
    const canFitSideBySide =
      minLeft + POPOVER_WIDTH + CARD_GAP + CARD_WIDTH + VIEWPORT_MARGIN <= vw;

    let nextOffset = 0;
    let estimatedLeft = triggerRect?.left ?? minLeft;
    if (triggerRect) {
      const maxLeftForPopover = canFitSideBySide
        ? vw - VIEWPORT_MARGIN - POPOVER_WIDTH - CARD_GAP - CARD_WIDTH
        : vw - VIEWPORT_MARGIN - POPOVER_WIDTH;
      const clampedLeft = Math.max(
        minLeft,
        Math.min(triggerRect.left, maxLeftForPopover),
      );
      nextOffset = Math.round(clampedLeft - triggerRect.left);
      estimatedLeft = clampedLeft;
    }
    setAlignOffset((prev) => (prev === nextOffset ? prev : nextOffset));

    if (!canFitSideBySide) {
      setCardLayout((prev) =>
        prev.placement === "inline" ? prev : { placement: "inline", top: 0 },
      );
      return;
    }

    const containerRect = containerRef.current?.getBoundingClientRect();
    const popoverRight = containerRect
      ? Math.min(containerRect.right, estimatedLeft + POPOVER_WIDTH)
      : estimatedLeft + POPOVER_WIDTH;
    const fitsRight = popoverRight + CARD_GAP + CARD_WIDTH <= vw - VIEWPORT_MARGIN + 2;

    if (!fitsRight) {
      setCardLayout((prev) =>
        prev.placement === "inline" ? prev : { placement: "inline", top: 0 },
      );
      return;
    }

    const cardHeight = cardRef.current?.offsetHeight ?? 280;
    const rectTop = containerRect?.top ?? 80;
    const maxTop = window.innerHeight - VIEWPORT_MARGIN - rectTop - cardHeight;
    const top = Math.round(Math.max(VIEWPORT_MARGIN - rectTop, Math.min(-5, maxTop)));
    setCardLayout((prev) =>
      prev.placement === "right" && prev.top === top ? prev : { placement: "right", top },
    );
  }, [isMobile, railVisible]);

  React.useLayoutEffect(() => {
    if (!open || isMobile) return;
    recomputeDesktopGeometry();
    const frame = window.requestAnimationFrame(recomputeDesktopGeometry);
    window.addEventListener("resize", recomputeDesktopGeometry);
    return () => {
      window.cancelAnimationFrame(frame);
      window.removeEventListener("resize", recomputeDesktopGeometry);
    };
  }, [open, isMobile, recomputeDesktopGeometry, cardKey, groups.length]);

  // When opening, scroll the current model's route/provider row into view.
  React.useLayoutEffect(() => {
    if (!open) return;
    const frame = window.requestAnimationFrame(() => {
      const list = listRef.current;
      if (!list || !activeKey) return;
      const rows = [...list.querySelectorAll<HTMLElement>("[data-entry-key]")].filter(
        (el) => el.dataset.entryKey === activeKey,
      );
      const target = rows.at(-1);
      if (!target) return;
      if (target.offsetTop + target.offsetHeight > list.clientHeight) {
        list.scrollTop = target.offsetTop - list.clientHeight / 2;
      }
    });
    return () => window.cancelAnimationFrame(frame);
    // Only on open.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const scrollRowIntoView = (rowId: string) => {
    const el = listRef.current?.querySelector<HTMLElement>(`[data-nav="${CSS.escape(rowId)}"]`);
    el?.scrollIntoView({ block: "nearest" });
  };

  const handleListScroll = () => {
    const list = listRef.current;
    if (!list) return;
    setScrolled(list.scrollTop > 2);
    const anchors = [...list.querySelectorAll<HTMLElement>("[data-anchor]")];
    if (!jumpingRef.current && anchors.length > 0) {
      const atBottom = list.scrollTop + list.clientHeight >= list.scrollHeight - 2;
      const current = atBottom
        ? anchors.at(-1)
        : (anchors.filter((a) => a.offsetTop <= list.scrollTop + 24).at(-1) ?? anchors[0]);
      setActiveAnchor(current?.dataset.anchor ?? null);
    }
    const highlighted = highlightRef.current;
    if (highlighted) {
      const el = list.querySelector<HTMLElement>(`[data-nav="${CSS.escape(highlighted)}"]`);
      if (el) {
        const r = el.getBoundingClientRect();
        const l = list.getBoundingClientRect();
        if (r.bottom < l.top + 8 || r.top > l.bottom - 8) setHighlightedRowId(null);
      }
    }
  };

  const jumpToGroup = (groupId: string, smooth: boolean) => {
    const list = listRef.current;
    const anchor = list?.querySelector<HTMLElement>(`[data-anchor="${CSS.escape(groupId)}"]`);
    if (!list || !anchor) return;
    jumpingRef.current = true;
    window.clearTimeout(jumpTimer.current);
    jumpTimer.current = window.setTimeout(() => {
      jumpingRef.current = false;
    }, smooth ? 450 : 60);
    setActiveAnchor(groupId);
    setHighlightedRowId(null);
    const reduce = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    list.scrollTo({ top: anchor.offsetTop, behavior: smooth && !reduce ? "smooth" : "auto" });
  };

  const pickRailFromPointer = (event: React.PointerEvent<HTMLDivElement>, smooth: boolean) => {
    const buttons = [...(railRef.current?.querySelectorAll("button") ?? [])];
    const idx = buttons.findIndex((b) => event.clientY < b.getBoundingClientRect().bottom);
    const group = railGroups[idx === -1 ? railGroups.length - 1 : idx];
    if (group && (smooth || group.id !== activeAnchor)) jumpToGroup(group.id, smooth);
  };

  const rowPointerProps = (rowId: string) => ({
    onPointerMove: (event: React.PointerEvent<HTMLElement>) => {
      window.clearTimeout(hoverTimer.current);
      if (
        highlightRef.current === rowId ||
        event.buttons !== 0 ||
        (event.movementX === 0 && event.movementY === 0)
      ) {
        return;
      }
      const apply = () => setHighlightedRowId(rowId);
      const towardCard = cardLayout.placement === "right" ? event.movementX : 0;
      // Moving diagonally toward the floating right card: wait a beat so crossing
      // other rows doesn't swap the card content under the pointer.
      if (
        cardLayout.placement === "right" &&
        highlightRef.current !== null &&
        towardCard > Math.abs(event.movementY) + 1
      ) {
        hoverTimer.current = window.setTimeout(apply, 150);
      } else {
        apply();
      }
    },
    onPointerLeave: () => window.clearTimeout(hoverTimer.current),
    onMouseDown: (event: React.MouseEvent) => event.preventDefault(),
  });

  const handleGroupingToggle = () => {
    const next: ModelGroupingMode = modelGrouping === "route" ? "provider" : "route";
    setModelGrouping(next);
    updatePrefs.mutate({ modelGrouping: next });
    setHighlightedRowId(null);
    listRef.current?.scrollTo({ top: 0 });
  };

  const handleToggleFavorite = (model: ModelCatalogEntry) => {
    const slot: FavoriteModelSlot = {
      modelKey: model.key,
      routeId: model.routeId,
      effort,
      fastMode,
    };
    toggleFavorite(slot);
    updatePrefs.mutate({ favorites: useComposerStore.getState().favorites });
  };

  const openConnect = (target: ModelConnectTarget) => {
    setOpen(false);
    nav.push(connectPath(target));
  };

  const selectEntry = (entry: ModelCatalogEntry, closeAfter: boolean) => {
    // A disabled entry can't run yet: it stays listed with its reason and a Connect action.
    if (entry.disabled) return;
    if (modelEntryKey(entry) !== activeKey) onSelectModel(entry);
    const efforts = entry.efforts ?? [];
    const nextEffort = clampEffort(efforts, effort);
    if (nextEffort !== effort) onEffortChange(nextEffort);
    if (!entry.supportsFast && fastMode) onFastModeChange(false);
    if (closeAfter) setOpen(false);
  };

  const moveHighlight = (delta: 1 | -1) => {
    if (navRows.length === 0) return;
    const current = highlightRef.current
      ? navRows.findIndex((r) => r.rowId === highlightRef.current)
      : -1;
    const startIdx =
      current === -1
        ? delta > 0
          ? 0
          : navRows.length - 1
        : (current + delta + navRows.length) % navRows.length;
    const row = navRows[startIdx];
    if (!row) return;
    setHighlightedRowId(row.rowId);
    scrollRowIntoView(row.rowId);
  };

  const handleSearchKeyDown = (event: React.KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      moveHighlight(event.key === "ArrowDown" ? 1 : -1);
      return;
    }
    if (event.key === "Enter") {
      const row =
        highlightedRow ?? (query ? navRows.find((r) => !r.entry.disabled) : undefined);
      if (row) {
        event.preventDefault();
        selectEntry(row.entry, !isMobile);
      }
      return;
    }
    if ((event.key === "ArrowLeft" || event.key === "ArrowRight") && !search && cardModel) {
      const efforts = cardModel.efforts ?? [];
      if (efforts.length < 2) return;
      event.preventDefault();
      const idx = efforts.indexOf(clampEffort(efforts, effort));
      const nextIdx = Math.max(
        0,
        Math.min(efforts.length - 1, idx + (event.key === "ArrowRight" ? 1 : -1)),
      );
      const next = efforts[nextIdx];
      if (next) {
        if (cardKey !== activeKey) selectEntry(cardModel, false);
        onEffortChange(next);
      }
    }
  };

  const triggerModel = activeModel ?? findModelEntry(allModels, modelKey, routeId);
  const triggerMeta = [
    triggerModel && (triggerModel.efforts?.length ?? 0) > 1
      ? getEffortTriggerLabel(clampEffort(triggerModel.efforts, effort))
      : null,
    fastMode && triggerModel?.supportsFast ? "Fast" : null,
  ]
    .filter(Boolean)
    .join(" · ");

  const renderRow = (row: PickerRow, mobileMode: boolean, groupConnect?: ModelConnectTarget) => {
    const { entry } = row;
    const key = modelEntryKey(entry);
    const selected = key === activeKey;
    const disabledEntry = entry.disabled === true;
    // The group header already offers Connect when the whole group shares it.
    const rowConnect = disabledEntry && entry.connect && entry.connect !== groupConnect ? entry.connect : undefined;
    const meta = row.showMeta ? getModelRouteMeta(entry) : "";
    const price =
      entry.pricing?.inputPer1M !== undefined && entry.pricing?.outputPer1M !== undefined
        ? `${formatUsdPer1M(entry.pricing.inputPer1M)} / ${formatUsdPer1M(entry.pricing.outputPer1M)}`
        : "";
    return (
      <div
        key={row.rowId}
        role="option"
        tabIndex={-1}
        aria-selected={selected}
        aria-disabled={disabledEntry || undefined}
        title={disabledEntry ? entry.disabledReason : undefined}
        data-nav={row.rowId}
        data-entry-key={key}
        data-disabled={disabledEntry ? "" : undefined}
        data-selected={mobileMode && selected ? "" : undefined}
        data-highlighted={!mobileMode && highlightedRowId === row.rowId ? "" : undefined}
        className={cn(mobileMode ? MOBILE_ROW_CLASS : ROW_CLASS, disabledEntry && "cursor-default")}
        onClick={() => {
          if (disabledEntry) {
            // Show the reason in the detail card; nothing is selected.
            setHighlightedRowId(row.rowId);
            return;
          }
          if (mobileMode) {
            setHighlightedRowId(row.rowId);
            selectEntry(entry, false);
          } else {
            selectEntry(entry, true);
          }
        }}
        {...(mobileMode ? {} : rowPointerProps(row.rowId))}
      >
        <ProviderLogo
          provider={resolveModelBrandLogo(entry)}
          size={14}
          className={cn("shrink-0", disabledEntry && "opacity-45 grayscale")}
        />
        <span className="flex min-w-0 flex-1 items-baseline gap-1.5">
          <span className={cn("min-w-0 truncate", disabledEntry && "text-muted-foreground-2")}>
            {entry.name}
          </span>
          {meta && (
            <span className="shrink-0 truncate text-caption text-muted-foreground-2">{meta}</span>
          )}
        </span>
        <span className="ml-auto flex shrink-0 items-center gap-2 pl-1">
          {price && (
            <span
              className={cn(
                "text-caption tabular-nums",
                disabledEntry ? "text-muted-foreground-3" : "text-muted-foreground-2",
              )}
            >
              {price}
            </span>
          )}
          {rowConnect && (
            <ConnectButton target={rowConnect} reason={entry.disabledReason} onConnect={openConnect} />
          )}
          {selected && <Check className="size-(--icon-sm) shrink-0 text-foreground" />}
        </span>
      </div>
    );
  };

  const renderGroupHeader = (group: PickerGroup) => (
    <div
      className={cn(
        "sticky top-0 z-(--z-table-lead) -mx-1 flex min-h-[26px] items-center gap-1.5 bg-popover px-3 pt-1 text-xs font-medium text-muted-foreground-2",
      )}
    >
      {(group.kind === "route" || group.kind === "provider") && group.logo && (
        <ProviderLogo provider={group.logo} size={12} className="opacity-80" />
      )}
      <span className="truncate">{group.label}</span>
      {group.connect && (
        <span className="ml-auto flex min-w-0 shrink items-center gap-1.5 pl-2">
          {group.connectReason && (
            <span className="min-w-0 truncate font-normal text-muted-foreground-3">
              {group.connectReason}
            </span>
          )}
          <ConnectButton target={group.connect} reason={group.connectReason} onConnect={openConnect} />
        </span>
      )}
    </div>
  );

  const renderListBody = (mobileMode: boolean) => {
    if (modelsQuery.isLoading && allModels.length === 0) {
      return (
        <div className="px-2 py-6 text-center text-label text-muted-foreground-2">
          Loading models…
        </div>
      );
    }
    if (harnessModels.length === 0) {
      return (
        <div className="flex flex-col items-center gap-1.5 px-4 py-6 text-center">
          <span className="text-label font-medium text-foreground">
            No models for {HARNESS_META[harness].label}
          </span>
          <span className="text-caption text-muted-foreground-2">
            Connect a subscription, an API key or the Official gateway that supports this harness.
          </span>
          <button
            type="button"
            onClick={() => {
              setOpen(false);
              nav.push("/settings/models");
            }}
            className="mt-1 inline-flex h-7 cursor-pointer items-center rounded-md bg-secondary px-2.5 text-caption font-medium text-foreground transition-colors hover:bg-secondary-hover"
          >
            Open Settings → Models
          </button>
        </div>
      );
    }
    if (query) {
      const rows = groups[0]?.rows ?? [];
      if (rows.length === 0) {
        return (
          <div className="px-2 py-4 text-center text-label text-muted-foreground-2">
            No models found
          </div>
        );
      }
      return <div className="pt-1">{rows.map((r) => renderRow(r, mobileMode))}</div>;
    }
    return (
      <>
        {groups.map((group, idx) => (
          <React.Fragment key={group.id}>
            {idx > 0 && <div aria-hidden="true" className={SEPARATOR_CLASS} />}
            <div data-anchor={group.id}>
              {renderGroupHeader(group)}
              {group.rows.map((r) => renderRow(r, mobileMode, group.connect))}
            </div>
          </React.Fragment>
        ))}
        {olderRows.length > 0 && (
          <>
            <div aria-hidden="true" className={SEPARATOR_CLASS} />
            <div
              role="option"
              tabIndex={-1}
              aria-selected={false}
              aria-expanded={showOlder}
              className={mobileMode ? MOBILE_ROW_CLASS : ROW_CLASS}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => setShowOlder((v) => !v)}
            >
              <span className="min-w-0 flex-1 truncate text-muted-foreground-1">
                Older models
              </span>
              <ChevronRight
                className={cn(
                  "size-(--icon-sm) shrink-0 text-muted-foreground-3 transition-transform",
                  showOlder && "rotate-90",
                )}
              />
            </div>
            {showOlder && olderRows.map((r) => renderRow(r, mobileMode))}
          </>
        )}
      </>
    );
  };

  const renderDetailCard = (embedded: boolean, touch: boolean) => {
    if (!cardModel) return null;
    return (
      <ModelDetailCard
        model={cardModel}
        alternateRoutes={alternateRoutes}
        quota={cardQuota}
        effort={effort}
        fastMode={cardModel.supportsFast ? fastMode : false}
        isFavorite={favorites.some(
          (f) => f.modelKey === cardModel.key && f.routeId === cardModel.routeId,
        )}
        embedded={embedded}
        touch={touch}
        active={open}
        onEffortChange={(next) => {
          if (cardKey !== activeKey) selectEntry(cardModel, false);
          onEffortChange(next);
        }}
        onFastModeChange={(next) => {
          if (cardKey !== activeKey) selectEntry(cardModel, false);
          onFastModeChange(next);
        }}
        onSelectRoute={(routeEntry) => {
          selectEntry(routeEntry, false);
          setHighlightedRowId(null);
        }}
        onToggleFavorite={() => handleToggleFavorite(cardModel)}
        onConnect={openConnect}
      />
    );
  };

  const triggerClass = cn(
    "inline-flex h-7 min-w-0 max-w-[300px] shrink cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-foreground transition-colors outline-none hover:bg-secondary focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-not-allowed disabled:opacity-50",
    open && "bg-secondary",
    className,
  );

  const triggerContent = (
    <>
      {triggerModel ? (
        <ProviderLogo
          provider={resolveModelBrandLogo(triggerModel)}
          size={13}
          className="shrink-0"
        />
      ) : null}
      <span className="min-w-0 truncate">
        {triggerModel?.name ?? (modelsQuery.isLoading ? "Loading…" : "Select model")}
      </span>
      {triggerMeta && (
        <span className="shrink-0 whitespace-nowrap font-normal text-muted-foreground-2 @max-[448px]/composer:hidden">
          <span aria-hidden="true" className="mr-1 opacity-60">
            ·
          </span>
          {triggerMeta}
        </span>
      )}
      <ChevronDown className="size-3 shrink-0 text-muted-foreground-3" />
    </>
  );

  if (isMobile) {
    return (
      <>
        <button
          ref={triggerRef}
          type="button"
          disabled={disabled}
          data-slot="model-picker-trigger"
          aria-label="Model"
          onClick={() => setOpen(true)}
          className={triggerClass}
        >
          {triggerContent}
        </button>

        <Sheet open={open} onOpenChange={setOpen}>
          <SheetContent
            side="bottom"
            showCloseButton={false}
            data-slot="model-picker-mobile"
            className="inset-0 flex h-dvh w-screen max-w-none flex-col gap-0 rounded-none border-0 bg-popover p-0 pt-[var(--safe-top)] pb-[var(--safe-bottom)] shadow-none"
          >
            {/* Full-screen header: Close / Title / Done */}
            <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border-1 px-3 py-2.5">
              <button
                type="button"
                data-slot="model-picker-close"
                onClick={() => setOpen(false)}
                className="inline-flex h-8 cursor-pointer items-center gap-1 rounded-md px-2 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
              >
                <X className="size-3.5" />
                <span>Close</span>
              </button>
              <SheetTitle className="text-body font-medium text-foreground">
                Select model
              </SheetTitle>
              <button
                type="button"
                data-slot="model-picker-done"
                onClick={() => setOpen(false)}
                className="inline-flex h-8 cursor-pointer items-center rounded-md bg-primary px-3 text-caption font-medium text-primary-foreground transition-colors hover:bg-primary/90"
              >
                Done
              </button>
            </div>

            {/* Search + group-by */}
            <div className="flex shrink-0 items-center gap-1 border-b border-border-1 px-2.5 py-1.5">
              <input
                ref={searchRef}
                type="text"
                value={search}
                onChange={(e) => {
                  setSearch(e.target.value);
                  setHighlightedRowId(null);
                }}
                onKeyDown={handleSearchKeyDown}
                placeholder="Search models"
                aria-label="Search models"
                className="h-9 w-full min-w-0 bg-transparent px-1.5 text-label text-foreground outline-none focus-visible:outline-none placeholder:text-muted-foreground-3"
              />
              {search && (
                <button
                  type="button"
                  aria-label="Clear search"
                  onClick={() => setSearch("")}
                  className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
                >
                  <X className="size-3.5" />
                </button>
              )}
              <button
                type="button"
                aria-label="Group by"
                onClick={handleGroupingToggle}
                className="flex h-8 shrink-0 cursor-pointer items-center gap-1 rounded-md bg-secondary px-2 text-xs font-medium whitespace-nowrap text-foreground"
              >
                <Layers className="size-3.5 text-muted-foreground-1" />
                {modelGrouping === "route" ? "By route" : "By provider"}
              </button>
            </div>

            {/* Left rail + model list */}
            <div className="flex min-h-0 flex-1 overflow-hidden">
              {railVisible && (
                <div
                  data-slot="picker-route-rail"
                  onPointerDown={(event) => {
                    event.currentTarget.setPointerCapture(event.pointerId);
                    pickRailFromPointer(event, true);
                  }}
                  onPointerMove={(event) => {
                    if (event.buttons === 1) pickRailFromPointer(event, false);
                  }}
                  className="flex w-11 shrink-0 cursor-pointer flex-col border-r border-border-1 bg-section/40"
                >
                  <div
                    ref={railRef}
                    className="flex min-h-0 flex-1 scrollbar-hide flex-col items-center gap-0.5 overflow-y-auto px-1 py-1.5"
                  >
                    {railGroups.map((group) => (
                      <button
                        key={group.id}
                        type="button"
                        aria-label={group.label}
                        aria-current={activeAnchor === group.id}
                        data-mark={group.id}
                        className={cn(
                          "flex size-9 shrink-0 cursor-pointer items-center justify-center rounded-md transition-colors",
                          activeAnchor === group.id
                            ? "bg-popover-hover text-foreground"
                            : "text-muted-foreground-2",
                        )}
                      >
                        <GroupIcon group={group} className="size-4" />
                      </button>
                    ))}
                  </div>
                </div>
              )}

              <div
                ref={listRef}
                role="listbox"
                aria-label="Models"
                onScroll={handleListScroll}
                className="relative min-w-0 flex-1 scroll-pt-7 overflow-y-auto px-2 pb-2"
              >
                {renderListBody(true)}
              </div>
            </div>

            {/* Details section below */}
            {cardModel && (
              <div
                data-slot="model-picker-mobile-details"
                className="max-h-[42dvh] shrink-0 overflow-y-auto border-t border-border-1 bg-section/50 px-2 py-1.5"
              >
                {renderDetailCard(true, true)}
              </div>
            )}
          </SheetContent>
        </Sheet>
      </>
    );
  }

  return (
    <Popover
      open={open}
      onOpenChange={(nextOpen) => {
        if (nextOpen) recomputeDesktopGeometry();
        setOpen(nextOpen);
      }}
    >
      <PopoverTrigger
        disabled={disabled}
        render={
          <button
            ref={triggerRef}
            type="button"
            data-slot="model-picker-trigger"
            aria-label="Model"
            className={triggerClass}
          />
        }
      >
        {triggerContent}
      </PopoverTrigger>

      <PopoverContent
        side="top"
        align="start"
        alignOffset={alignOffset}
        sideOffset={8}
        collisionAvoidance={{ side: "flip", align: "shift", fallbackAxisSide: "none" }}
        initialFocus={searchRef}
        data-slot="picker-lab"
        className="relative flex max-h-(--available-height) w-80 flex-col gap-0 overflow-visible rounded-(--radius-overlay) p-1 text-label shadow-[var(--sh-overlay)]"
      >
        <div
          ref={containerRef}
          className="relative flex min-h-0 flex-col"
          onPointerEnter={() => window.clearTimeout(leaveTimer.current)}
          onPointerLeave={(event) => {
            if (event.buttons !== 0) return;
            window.clearTimeout(leaveTimer.current);
            leaveTimer.current = window.setTimeout(() => {
              if (cardRef.current?.contains(document.activeElement) !== true) {
                setHighlightedRowId(null);
              }
            }, 300);
          }}
        >
          {/* Search + group-by */}
          <div
            className={cn(
              "-mx-1 flex shrink-0 items-center border-b px-1 transition-colors",
              scrolled ? "border-border-1" : "border-transparent",
            )}
          >
            <input
              ref={searchRef}
              type="text"
              value={search}
              onChange={(e) => {
                setSearch(e.target.value);
                setHighlightedRowId(null);
              }}
              onKeyDown={handleSearchKeyDown}
              placeholder="Search models"
              aria-label="Search models"
              className="h-(--h-menu-row) w-full min-w-0 bg-transparent px-2 text-label text-foreground outline-none focus-visible:outline-none placeholder:text-muted-foreground-3"
            />
            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type="button"
                    tabIndex={-1}
                    aria-label="Group by"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={handleGroupingToggle}
                    className="mr-1 flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded px-1.5 text-xs font-normal whitespace-nowrap text-muted-foreground-2 hover:bg-popover-hover hover:text-foreground"
                  />
                }
              >
                <Layers className="size-(--icon-xs)" />
                {modelGrouping === "route" ? "By route" : "By provider"}
              </TooltipTrigger>
              <TooltipContent side="top">
                {modelGrouping === "route" ? "Group by provider" : "Group by route"}
              </TooltipContent>
            </Tooltip>
          </div>

          {/* Model list */}
          <div className="relative -mx-1 -mb-1 flex min-h-0">
            <div
              className={cn(
                "relative flex min-w-0 flex-1 overflow-hidden",
                cardLayout.placement === "right" && "rounded-b-(--radius-overlay)",
              )}
            >
              <div
                ref={listRef}
                role="listbox"
                aria-label="Models"
                onScroll={handleListScroll}
                className={cn(
                  "relative isolate min-w-0 flex-1 scroll-pt-7 overflow-y-auto px-1 pb-1",
                  cardLayout.placement === "inline" ? "max-h-56" : "max-h-80",
                  query ? "scroll-fade-y" : "scroll-fade-b",
                )}
              >
                {renderListBody(false)}
              </div>
            </div>
          </div>

          {/* Inline detail card fallback when there's no room on the right (fixed height → zero layout shift) */}
          {cardModel && cardLayout.placement === "inline" && (
            <div
              ref={cardRef}
              data-slot="model-picker-inline-details"
              className="mt-1 max-h-[290px] shrink-0 overflow-y-auto border-t border-border-1 pt-1"
            >
              {renderDetailCard(true, false)}
            </div>
          )}

          {/* Provider / route rail */}
          <div
            data-slot="picker-route-rail"
            aria-hidden={!railVisible}
            onMouseDown={(e) => e.preventDefault()}
            onPointerDown={(event) => {
              event.currentTarget.setPointerCapture(event.pointerId);
              pickRailFromPointer(event, true);
            }}
            onPointerMove={(event) => {
              if (event.buttons === 1) pickRailFromPointer(event, false);
            }}
            className={cn(
              "absolute -top-[5px] right-full -bottom-[5px] mr-[11px] flex w-[37px] cursor-pointer flex-col overflow-hidden rounded-(--radius-overlay) border-[0.5px] border-border-2 bg-popover p-0 shadow-[var(--sh-overlay)] transition-[opacity,translate] duration-150 ease-out motion-reduce:transition-none",
              !railVisible && "pointer-events-none translate-x-2 opacity-0",
            )}
          >
            <div
              ref={railRef}
              className="relative flex min-h-0 flex-1 scrollbar-hide flex-col gap-px overflow-y-auto p-1 scroll-fade-y"
            >
              {railGroups.map((group) => (
                <Tooltip key={group.id}>
                  <TooltipTrigger
                    render={
                      <button
                        type="button"
                        tabIndex={-1}
                        aria-label={group.label}
                        aria-current={activeAnchor === group.id}
                        data-mark={group.id}
                        className={cn(
                          "flex h-(--h-menu-row) w-full shrink-0 cursor-pointer items-center justify-center rounded transition-colors hover:bg-popover-hover hover:text-foreground",
                          activeAnchor === group.id
                            ? "bg-popover-hover text-foreground"
                            : "text-muted-foreground-2",
                        )}
                      />
                    }
                  >
                    <GroupIcon group={group} className="size-3.5" />
                  </TooltipTrigger>
                  <TooltipContent side="left">{group.label}</TooltipContent>
                </Tooltip>
              ))}
            </div>
          </div>

          {/* Detail card — outside the popover flow on the right when room exists */}
          {cardModel && cardLayout.placement === "right" && (
            <div
              ref={cardRef}
              className="absolute left-full ml-[11px] w-72"
              style={{ top: cardLayout.top }}
            >
              {renderDetailCard(false, false)}
            </div>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/** Small "Connect" chip on a disabled row or group header: opens Settings → Models. */
function ConnectButton({
  target,
  reason,
  onConnect,
}: {
  target: ModelConnectTarget;
  reason?: string;
  onConnect: (target: ModelConnectTarget) => void;
}): React.JSX.Element {
  return (
    <button
      type="button"
      title={reason}
      onMouseDown={(e) => e.preventDefault()}
      onClick={(e) => {
        e.stopPropagation();
        onConnect(target);
      }}
      className="inline-flex h-5 shrink-0 cursor-pointer items-center rounded-[5px] bg-secondary px-1.5 text-micro font-medium text-foreground transition-colors outline-none hover:bg-secondary-hover focus-visible:ring-1 focus-visible:ring-ring/40"
    >
      Connect
    </button>
  );
}
