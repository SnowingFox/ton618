import * as React from "react";
import { Check, ChevronRight, Sparkles, Star } from "lucide-react";
import type { HarnessId, ModelCatalogEntry } from "@ton618/core";
import { Pressable, ProviderLogo, cn } from "@ton618/ui";
import {
  HARNESS_META,
  formatUsdPer1M,
  getModelRouteMeta,
  resolveModelBrandLogo,
} from "../common/format";
import { modelEntryKey, unpickableReason } from "./model-compat";
import type { PickerGroup, PickerRow } from "./model-picker-groups";

const ROW_CLASS =
  "relative flex h-(--h-menu-row) w-full min-w-0 cursor-pointer items-center gap-2 rounded px-2 text-left text-label font-normal text-foreground outline-none select-none data-[highlighted]:bg-popover-hover";
const MOBILE_ROW_CLASS =
  "relative flex min-h-10 w-full min-w-0 cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-label font-normal text-foreground outline-none select-none active:bg-popover-hover data-[selected]:bg-popover-hover";
const SEPARATOR_CLASS = "-mx-1 my-1 h-px shrink-0 bg-border-1";

export function GroupIcon({
  group,
  className,
}: {
  group: PickerGroup;
  className?: string;
}) {
  if (group.kind === "favorites") return <Star className={className} />;
  if (group.kind === "featured") return <Sparkles className={className} />;
  if (group.logo)
    return <ProviderLogo provider={group.logo} size={14} className={className} />;
  return null;
}

export interface ModelPickerListBodyProps {
  mobileMode: boolean;
  loading: boolean;
  harness: HarnessId;
  harnessModelCount: number;
  officialOff: boolean;
  query: string;
  groups: readonly PickerGroup[];
  olderRows: readonly PickerRow[];
  showOlder: boolean;
  onToggleShowOlder: () => void;
  activeKey: string | null;
  highlightedRowId: string | null;
  onOpenSettings: () => void;
  onSelectRow: (row: PickerRow, mobileMode: boolean) => void;
  rowPointerProps: (rowId: string) => {
    onPointerMove: (event: React.PointerEvent<HTMLElement>) => void;
    onPointerLeave: () => void;
    onMouseDown: (event: React.MouseEvent) => void;
  };
}

export function ModelPickerListBody({
  mobileMode,
  loading,
  harness,
  harnessModelCount,
  officialOff,
  query,
  groups,
  olderRows,
  showOlder,
  onToggleShowOlder,
  activeKey,
  highlightedRowId,
  onOpenSettings,
  onSelectRow,
  rowPointerProps,
}: ModelPickerListBodyProps): React.JSX.Element {
  const renderRow = (row: PickerRow) => {
    const { entry } = row;
    const key = modelEntryKey(entry);
    const selected = key === activeKey;
    const blocked = unpickableReason(entry);
    const meta = blocked ?? [row.scopeLabel, row.showMeta && getModelRouteMeta(entry)]
      .filter(Boolean)
      .join(" · ");
    const price =
      entry.pricing?.inputPer1M !== undefined &&
      entry.pricing?.outputPer1M !== undefined
        ? `${formatUsdPer1M(entry.pricing.inputPer1M)} / ${formatUsdPer1M(entry.pricing.outputPer1M)}`
        : "";
    return (
      <div
        key={row.rowId}
        role="option"
        tabIndex={-1}
        aria-selected={selected}
        aria-disabled={blocked ? true : undefined}
        data-unavailable={blocked ? "" : undefined}
        data-nav={row.rowId}
        data-entry-key={key}
        data-selected={mobileMode && selected ? "" : undefined}
        data-highlighted={
          !mobileMode && highlightedRowId === row.rowId ? "" : undefined
        }
        className={cn(
          mobileMode ? MOBILE_ROW_CLASS : ROW_CLASS,
          blocked && "cursor-default text-muted-foreground-2",
        )}
        onClick={() => {
          if (blocked) return;
          onSelectRow(row, mobileMode);
        }}
        {...(mobileMode ? {} : rowPointerProps(row.rowId))}
      >
        <ProviderLogo
          provider={resolveModelBrandLogo(entry)}
          size={14}
          className={cn("shrink-0", blocked && "opacity-50")}
        />
        <span className="flex min-w-0 flex-1 items-baseline gap-1.5">
          <span className="min-w-0 truncate">{entry.name}</span>
          {meta && (
            <span className="max-w-[50%] shrink-0 truncate text-caption text-muted-foreground-2">
              {meta}
            </span>
          )}
        </span>
        <span className="ml-auto flex shrink-0 items-center gap-2 pl-1">
          {price && (
            <span className="text-caption tabular-nums text-muted-foreground-2">
              {price}
            </span>
          )}
          {selected && (
            <Check className="size-(--icon-sm) shrink-0 text-foreground" />
          )}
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
    </div>
  );

  if (loading) {
    return (
      <div className="px-2 py-6 text-center text-label text-muted-foreground-2">
        Loading models…
      </div>
    );
  }
  if (harnessModelCount === 0) {
    return (
      <div className="flex flex-col items-center gap-1.5 px-4 py-6 text-center">
        <span className="text-label font-medium text-foreground">
          No models for {HARNESS_META[harness].label}
        </span>
        <span className="text-caption text-muted-foreground-2">
          {officialOff
            ? "Connect a subscription or an API key that supports this harness."
            : "Connect a subscription, an API key or the Official gateway that supports this harness."}
        </span>
        <Pressable
          type="button"
          onClick={onOpenSettings}
          className="mt-1 inline-flex h-7 cursor-pointer items-center rounded-md bg-secondary px-2.5 text-caption font-medium text-foreground transition-colors hover:bg-secondary-hover focus-visible:ring-0"
        >
          Open Settings → Models
        </Pressable>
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
    return <div className="pt-1">{rows.map((r) => renderRow(r))}</div>;
  }
  return (
    <>
      {groups.map((group, idx) => (
        <React.Fragment key={group.id}>
          {idx > 0 && <div aria-hidden="true" className={SEPARATOR_CLASS} />}
          <div data-anchor={group.id}>
            {renderGroupHeader(group)}
            {group.rows.map((r) => renderRow(r))}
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
            onClick={onToggleShowOlder}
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
          {showOlder && olderRows.map((r) => renderRow(r))}
        </>
      )}
    </>
  );
}
