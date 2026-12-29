import * as React from "react";
import { ChevronDown } from "lucide-react";
import {
  useComposerStore,
  useGatewayStatus,
  useModels,
  useQuotas,
  useUpdatePreferences,
  type EffortLevel,
  type FavoriteModelSlot,
  type HarnessId,
  type ModelCatalogEntry,
  type ModelGroupingMode,
} from "@ton618/core";
import { ProviderLogo, cn } from "@ton618/ui";
import {
  getEffortTriggerLabel,
  resolveModelBrandLogo,
} from "../common/format";
import { useIsMobile } from "../composer/use-is-mobile";
import { useNavigation } from "../navigation";
import {
  filterCompatibleModels,
  findModelEntry,
  modelEntryKey,
  unpickableReason,
} from "./model-compat";
import { ModelDetailCard } from "./model-detail-card";
import {
  ModelPickerDesktopPopover,
  type CardLayout,
} from "./model-picker-desktop-popover";
import {
  buildPickerGroups,
  clampEffort,
  connectPath,
  listAlternateRoutes,
  type PickerRow,
} from "./model-picker-groups";
import { ModelPickerListBody } from "./model-picker-list";
import { ModelPickerMobileSheet } from "./model-picker-mobile-sheet";
import { matchQuotaForModel } from "./model-quota";

export { connectPath };

/** Window event that opens the composer's model picker (see `openModelPicker`). */
export const OPEN_MODEL_PICKER_EVENT = "ton618:open-model-picker";

/**
 * Opens the composer's model picker, e.g. from an error card's "Use a different model". `threadId`: only
 * that thread's, for a page that shows a second thread beside its own.
 */
export function openModelPicker(threadId?: string): void {
  if (typeof window !== "undefined")
    window.dispatchEvent(new CustomEvent(OPEN_MODEL_PICKER_EVENT, { detail: { threadId } }));
}

export interface ModelPickerProps {
  harness: HarnessId;
  /** The thread whose composer this is in. */
  threadId?: string | null;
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

export function ModelPicker({
  harness,
  threadId,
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
  const [highlightedRowId, setHighlightedRowIdState] = React.useState<
    string | null
  >(null);
  const [activeAnchor, setActiveAnchor] = React.useState<string | null>(null);
  const [scrolled, setScrolled] = React.useState(false);
  const [cardLayout, setCardLayout] = React.useState<CardLayout>({
    placement: "right",
    top: -5,
  });

  const triggerRef = React.useRef<HTMLButtonElement>(null);
  const searchRef = React.useRef<HTMLInputElement>(null);
  const listRef = React.useRef<HTMLDivElement>(null);
  const railRef = React.useRef<HTMLDivElement>(null);
  const highlightRef = React.useRef<string | null>(null);
  const hoverTimer = React.useRef<number | undefined>(undefined);
  const jumpingRef = React.useRef(false);
  const jumpTimer = React.useRef<number | undefined>(undefined);

  const setHighlightedRowId = React.useCallback((id: string | null) => {
    highlightRef.current = id;
    setHighlightedRowIdState(id);
  }, []);

  const allModels = modelsQuery.data ?? [];
  const quotas = quotasQuery.data ?? [];

  // Strict: only models whose harness list includes the current harness. No fallback. Models
  // this runtime can't run yet (a CLI subscription found but not connected, or signed out) are
  // listed muted with the reason and can't be picked (TON-144).
  const harnessModels = React.useMemo(
    () => filterCompatibleModels(allModels, harness),
    [allModels, harness],
  );
  // Only read for the empty state: a server with no Official provider doesn't suggest it.
  const officialOff = Boolean(
    useGatewayStatus({
      enabled: modelsQuery.isSuccess && harnessModels.length === 0,
    }).data?.officialOff,
  );

  const activeModel = React.useMemo(
    () => findModelEntry(harnessModels, modelKey, routeId),
    [harnessModels, modelKey, routeId],
  );
  const activeKey = activeModel ? modelEntryKey(activeModel) : null;
  const query = search.trim().toLowerCase();

  const { groups, olderRows } = React.useMemo(
    () =>
      buildPickerGroups({ harnessModels, favorites, modelGrouping, query }),
    [harnessModels, favorites, modelGrouping, query],
  );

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

  const alternateRoutes = React.useMemo(
    () => listAlternateRoutes(harnessModels, cardModel),
    [harnessModels, cardModel],
  );

  const cardQuota = React.useMemo(
    () =>
      cardModel ? matchQuotaForModel(cardModel, quotas, targetId) : undefined,
    [cardModel, quotas, targetId],
  );

  const railGroups = query ? [] : groups;
  const railVisible = railGroups.length > 1;

  // Error blocks ("Official models are temporarily unavailable. Pick another model.") open the
  // composer's picker through this window event.
  React.useEffect(() => {
    if (disabled) return;
    const onOpen = (event: Event) => {
      const wanted = (event as CustomEvent<{ threadId?: string } | null>).detail?.threadId;
      if (!wanted || wanted === threadId) setOpen(true);
    };
    window.addEventListener(OPEN_MODEL_PICKER_EVENT, onOpen);
    return () => window.removeEventListener(OPEN_MODEL_PICKER_EVENT, onOpen);
  }, [disabled, threadId]);

  // Reset transient state when the popover/sheet closes.
  React.useEffect(() => {
    if (open) return;
    window.clearTimeout(hoverTimer.current);
    setSearch("");
    setHighlightedRowId(null);
    setScrolled(false);
    setActiveAnchor(null);
  }, [open, setHighlightedRowId]);

  // When opening, scroll the current model's route/provider row into view.
  React.useLayoutEffect(() => {
    if (!open) return;
    const frame = window.requestAnimationFrame(() => {
      const list = listRef.current;
      if (!list || !activeKey) return;
      const rows = [
        ...list.querySelectorAll<HTMLElement>("[data-entry-key]"),
      ].filter((el) => el.dataset.entryKey === activeKey);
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
    const el = listRef.current?.querySelector<HTMLElement>(
      `[data-nav="${CSS.escape(rowId)}"]`,
    );
    el?.scrollIntoView({ block: "nearest" });
  };

  const handleListScroll = () => {
    const list = listRef.current;
    if (!list) return;
    setScrolled(list.scrollTop > 2);
    const anchors = [...list.querySelectorAll<HTMLElement>("[data-anchor]")];
    if (!jumpingRef.current && anchors.length > 0) {
      const atBottom =
        list.scrollTop + list.clientHeight >= list.scrollHeight - 2;
      const current = atBottom
        ? anchors.at(-1)
        : (anchors.filter((a) => a.offsetTop <= list.scrollTop + 24).at(-1) ??
          anchors[0]);
      setActiveAnchor(current?.dataset.anchor ?? null);
    }
    const highlighted = highlightRef.current;
    if (highlighted) {
      const el = list.querySelector<HTMLElement>(
        `[data-nav="${CSS.escape(highlighted)}"]`,
      );
      if (el) {
        const r = el.getBoundingClientRect();
        const l = list.getBoundingClientRect();
        if (r.bottom < l.top + 8 || r.top > l.bottom - 8)
          setHighlightedRowId(null);
      }
    }
  };

  const jumpToGroup = (groupId: string, smooth: boolean) => {
    const list = listRef.current;
    const anchor = list?.querySelector<HTMLElement>(
      `[data-anchor="${CSS.escape(groupId)}"]`,
    );
    if (!list || !anchor) return;
    jumpingRef.current = true;
    window.clearTimeout(jumpTimer.current);
    jumpTimer.current = window.setTimeout(
      () => {
        jumpingRef.current = false;
      },
      smooth ? 450 : 60,
    );
    setActiveAnchor(groupId);
    setHighlightedRowId(null);
    const reduce = window.matchMedia?.(
      "(prefers-reduced-motion: reduce)",
    ).matches;
    list.scrollTo({
      top: anchor.offsetTop,
      behavior: smooth && !reduce ? "smooth" : "auto",
    });
  };

  const pickRailFromPointer = (
    event: React.PointerEvent<HTMLDivElement>,
    smooth: boolean,
  ) => {
    const buttons = [...(railRef.current?.querySelectorAll("button") ?? [])];
    const idx = buttons.findIndex(
      (b) => event.clientY < b.getBoundingClientRect().bottom,
    );
    const group = railGroups[idx === -1 ? railGroups.length - 1 : idx];
    if (group && (smooth || group.id !== activeAnchor))
      jumpToGroup(group.id, smooth);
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
    const next: ModelGroupingMode =
      modelGrouping === "route" ? "provider" : "route";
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

  const selectEntry = (entry: ModelCatalogEntry, closeAfter: boolean) => {
    if (unpickableReason(entry)) return;
    if (modelEntryKey(entry) !== activeKey) onSelectModel(entry);
    const efforts = entry.efforts ?? [];
    const nextEffort = clampEffort(efforts, effort);
    if (nextEffort !== effort) onEffortChange(nextEffort);
    if (!entry.supportsFast && fastMode) onFastModeChange(false);
    if (closeAfter) setOpen(false);
  };

  const handleSelectRow = (row: PickerRow, mobileMode: boolean) => {
    if (mobileMode) {
      setHighlightedRowId(row.rowId);
      selectEntry(row.entry, false);
    } else {
      selectEntry(row.entry, true);
    }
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

  const handleSearchKeyDown = (
    event: React.KeyboardEvent<HTMLInputElement>,
  ) => {
    if (event.nativeEvent.isComposing) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      moveHighlight(event.key === "ArrowDown" ? 1 : -1);
      return;
    }
    if (event.key === "Enter") {
      const row = highlightedRow ?? (query ? navRows[0] : undefined);
      if (row) {
        event.preventDefault();
        selectEntry(row.entry, !isMobile);
      }
      return;
    }
    if (
      (event.key === "ArrowLeft" || event.key === "ArrowRight") &&
      !search &&
      cardModel
    ) {
      const efforts = cardModel.efforts ?? [];
      if (efforts.length < 2) return;
      event.preventDefault();
      const idx = efforts.indexOf(clampEffort(efforts, effort));
      const nextIdx = Math.max(
        0,
        Math.min(
          efforts.length - 1,
          idx + (event.key === "ArrowRight" ? 1 : -1),
        ),
      );
      const next = efforts[nextIdx];
      if (next) {
        if (cardKey !== activeKey) selectEntry(cardModel, false);
        onEffortChange(next);
      }
    }
  };

  const triggerModel =
    activeModel ?? findModelEntry(allModels, modelKey, routeId);
  const triggerMeta = [
    triggerModel && (triggerModel.efforts?.length ?? 0) > 1
      ? getEffortTriggerLabel(clampEffort(triggerModel.efforts, effort))
      : null,
    fastMode && triggerModel?.supportsFast ? "Fast" : null,
  ]
    .filter(Boolean)
    .join(" · ");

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
        {triggerModel?.name ??
          (modelsQuery.isLoading ? "Loading…" : "Select model")}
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

  const listBody = (mobileMode: boolean) => (
    <ModelPickerListBody
      mobileMode={mobileMode}
      loading={modelsQuery.isLoading && allModels.length === 0}
      harness={harness}
      harnessModelCount={harnessModels.length}
      officialOff={officialOff}
      query={query}
      groups={groups}
      olderRows={olderRows}
      showOlder={showOlder}
      onToggleShowOlder={() => setShowOlder((v) => !v)}
      activeKey={activeKey}
      highlightedRowId={highlightedRowId}
      onOpenSettings={() => {
        setOpen(false);
        nav.push("/settings/models");
      }}
      onSelectRow={handleSelectRow}
      rowPointerProps={rowPointerProps}
    />
  );

  const handleSearchChange = (next: string) => {
    setSearch(next);
    setHighlightedRowId(null);
  };

  if (isMobile) {
    return (
      <ModelPickerMobileSheet
        open={open}
        onOpenChange={setOpen}
        triggerRef={triggerRef}
        disabled={disabled}
        triggerClass={triggerClass}
        triggerContent={triggerContent}
        searchRef={searchRef}
        search={search}
        onSearchChange={handleSearchChange}
        onSearchKeyDown={handleSearchKeyDown}
        modelGrouping={modelGrouping}
        onGroupingToggle={handleGroupingToggle}
        railVisible={railVisible}
        railGroups={railGroups}
        railRef={railRef}
        activeAnchor={activeAnchor}
        onPickRailFromPointer={pickRailFromPointer}
        listRef={listRef}
        onListScroll={handleListScroll}
        listBody={listBody(true)}
        detailCard={renderDetailCard(true, true)}
      />
    );
  }

  return (
    <ModelPickerDesktopPopover
      open={open}
      onOpenChange={setOpen}
      triggerRef={triggerRef}
      disabled={disabled}
      triggerClass={triggerClass}
      triggerContent={triggerContent}
      searchRef={searchRef}
      search={search}
      query={query}
      onSearchChange={handleSearchChange}
      onSearchKeyDown={handleSearchKeyDown}
      modelGrouping={modelGrouping}
      onGroupingToggle={handleGroupingToggle}
      scrolled={scrolled}
      railVisible={railVisible}
      railGroups={railGroups}
      railRef={railRef}
      activeAnchor={activeAnchor}
      onPickRailFromPointer={pickRailFromPointer}
      listRef={listRef}
      onListScroll={handleListScroll}
      listBody={listBody(false)}
      cardKey={cardKey}
      groupCount={groups.length}
      cardLayout={cardLayout}
      onCardLayoutChange={setCardLayout}
      onClearHighlight={() => setHighlightedRowId(null)}
      renderDetailCard={(embedded) => renderDetailCard(embedded, false)}
    />
  );
}
