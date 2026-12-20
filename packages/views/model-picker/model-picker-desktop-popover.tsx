import * as React from "react";
import { Layers } from "lucide-react";
import type { ModelGroupingMode } from "@ton618/core";
import {
  AutoHeight,
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Pressable,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import {
  CARD_GAP,
  CARD_WIDTH,
  POPOVER_WIDTH,
  RAIL_WIDTH,
  VIEWPORT_MARGIN,
  type PickerGroup,
} from "./model-picker-groups";
import { GroupIcon } from "./model-picker-list";

export interface CardLayout {
  placement: "right" | "inline";
  top: number;
}

export interface ModelPickerDesktopPopoverProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  triggerRef: React.RefObject<HTMLButtonElement | null>;
  disabled: boolean;
  triggerClass: string;
  triggerContent: React.ReactNode;
  searchRef: React.RefObject<HTMLInputElement | null>;
  search: string;
  query: string;
  onSearchChange: (next: string) => void;
  onSearchKeyDown: React.KeyboardEventHandler<HTMLInputElement>;
  modelGrouping: ModelGroupingMode;
  onGroupingToggle: () => void;
  scrolled: boolean;
  railVisible: boolean;
  railGroups: readonly PickerGroup[];
  railRef: React.RefObject<HTMLDivElement | null>;
  activeAnchor: string | null;
  onPickRailFromPointer: (
    event: React.PointerEvent<HTMLDivElement>,
    smooth: boolean,
  ) => void;
  listRef: React.RefObject<HTMLDivElement | null>;
  onListScroll: () => void;
  listBody: React.ReactNode;
  cardKey: string | null;
  groupCount: number;
  cardLayout: CardLayout;
  onCardLayoutChange: React.Dispatch<React.SetStateAction<CardLayout>>;
  onClearHighlight: () => void;
  renderDetailCard: (embedded: boolean) => React.ReactNode;
}

export function ModelPickerDesktopPopover({
  open,
  onOpenChange,
  triggerRef,
  disabled,
  triggerClass,
  triggerContent,
  searchRef,
  search,
  query,
  onSearchChange,
  onSearchKeyDown,
  modelGrouping,
  onGroupingToggle,
  scrolled,
  railVisible,
  railGroups,
  railRef,
  activeAnchor,
  onPickRailFromPointer,
  listRef,
  onListScroll,
  listBody,
  cardKey,
  groupCount,
  cardLayout,
  onCardLayoutChange,
  onClearHighlight,
  renderDetailCard,
}: ModelPickerDesktopPopoverProps): React.JSX.Element {
  const [alignOffset, setAlignOffset] = React.useState(0);
  const containerRef = React.useRef<HTMLDivElement>(null);
  const cardRef = React.useRef<HTMLDivElement>(null);
  const leaveTimer = React.useRef<number | undefined>(undefined);

  React.useEffect(() => {
    if (!open) window.clearTimeout(leaveTimer.current);
  }, [open]);

  React.useEffect(
    () => () => {
      window.clearTimeout(leaveTimer.current);
    },
    [],
  );

  // Compute safe popover shift so the left rail and floating right detail card
  // both stay on-screen on desktop without ever flipping the popover sideways.
  const recomputeDesktopGeometry = React.useCallback(() => {
    if (typeof window === "undefined") return;
    const vw = window.innerWidth;
    const minLeft = railVisible
      ? RAIL_WIDTH + CARD_GAP + VIEWPORT_MARGIN
      : VIEWPORT_MARGIN;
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
      onCardLayoutChange((prev) =>
        prev.placement === "inline" ? prev : { placement: "inline", top: 0 },
      );
      return;
    }

    const containerRect = containerRef.current?.getBoundingClientRect();
    const popoverRight = containerRect
      ? Math.min(containerRect.right, estimatedLeft + POPOVER_WIDTH)
      : estimatedLeft + POPOVER_WIDTH;
    const fitsRight =
      popoverRight + CARD_GAP + CARD_WIDTH <= vw - VIEWPORT_MARGIN + 2;

    if (!fitsRight) {
      onCardLayoutChange((prev) =>
        prev.placement === "inline" ? prev : { placement: "inline", top: 0 },
      );
      return;
    }

    const cardHeight = cardRef.current?.offsetHeight ?? 280;
    const rectTop = containerRect?.top ?? 80;
    const maxTop = window.innerHeight - VIEWPORT_MARGIN - rectTop - cardHeight;
    const top = Math.round(
      Math.max(VIEWPORT_MARGIN - rectTop, Math.min(-5, maxTop)),
    );
    onCardLayoutChange((prev) =>
      prev.placement === "right" && prev.top === top
        ? prev
        : { placement: "right", top },
    );
  }, [railVisible, triggerRef, onCardLayoutChange]);

  React.useLayoutEffect(() => {
    if (!open) return;
    recomputeDesktopGeometry();
    const frame = window.requestAnimationFrame(recomputeDesktopGeometry);
    window.addEventListener("resize", recomputeDesktopGeometry);
    return () => {
      window.cancelAnimationFrame(frame);
      window.removeEventListener("resize", recomputeDesktopGeometry);
    };
  }, [open, recomputeDesktopGeometry, cardKey, groupCount]);

  return (
    <Popover
      open={open}
      onOpenChange={(nextOpen) => {
        if (nextOpen) recomputeDesktopGeometry();
        onOpenChange(nextOpen);
      }}
    >
      <PopoverTrigger
        disabled={disabled}
        render={
          <Pressable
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
        collisionAvoidance={{
          side: "flip",
          align: "shift",
          fallbackAxisSide: "none",
        }}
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
                onClearHighlight();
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
            <Input
              ref={searchRef}
              type="text"
              value={search}
              onChange={(e) => onSearchChange(e.target.value)}
              onKeyDown={onSearchKeyDown}
              placeholder="Search models"
              aria-label="Search models"
              className="h-(--h-menu-row) w-full min-w-0 rounded-none border-0 bg-transparent px-2 py-0 text-label text-foreground shadow-none outline-none focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0 focus-visible:outline-none placeholder:text-muted-foreground-3"
            />
            <Tooltip>
              <TooltipTrigger
                render={
                  <Pressable
                    type="button"
                    tabIndex={-1}
                    aria-label="Group by"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={onGroupingToggle}
                    className="mr-1 flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded px-1.5 text-xs font-normal whitespace-nowrap text-muted-foreground-2 hover:bg-popover-hover hover:text-foreground focus-visible:ring-0"
                  />
                }
              >
                <Layers className="size-(--icon-xs)" />
                {modelGrouping === "route" ? "By route" : "By provider"}
              </TooltipTrigger>
              <TooltipContent side="top">
                {modelGrouping === "route"
                  ? "Group by provider"
                  : "Group by route"}
              </TooltipContent>
            </Tooltip>
          </div>

          {/* Model list: its height eases as search narrows or widens it (TON-161). */}
          <AutoHeight
            className="relative -mx-1 -mb-1 min-h-0 shrink"
            innerClassName="flex min-h-0"
          >
            <div
              className={cn(
                "relative flex min-w-0 flex-1 overflow-hidden",
                cardLayout.placement === "right" &&
                  "rounded-b-(--radius-overlay)",
              )}
            >
              <div
                ref={listRef}
                role="listbox"
                aria-label="Models"
                onScroll={onListScroll}
                className={cn(
                  "relative isolate min-w-0 flex-1 scroll-pt-7 overflow-y-auto px-1 pb-1",
                  cardLayout.placement === "inline" ? "max-h-56" : "max-h-80",
                  query ? "scroll-fade-y" : "scroll-fade-b",
                )}
              >
                {listBody}
              </div>
            </div>
          </AutoHeight>

          {/* Inline detail card fallback when there's no room on the right (fixed height → zero layout shift) */}
          {cardKey && cardLayout.placement === "inline" && (
            <div
              ref={cardRef}
              data-slot="model-picker-inline-details"
              className="mt-1 max-h-[290px] shrink-0 overflow-y-auto border-t border-border-1 pt-1"
            >
              {renderDetailCard(true)}
            </div>
          )}

          {/* Provider / route rail */}
          <div
            data-slot="picker-route-rail"
            aria-hidden={!railVisible}
            onMouseDown={(e) => e.preventDefault()}
            onPointerDown={(event) => {
              event.currentTarget.setPointerCapture(event.pointerId);
              onPickRailFromPointer(event, true);
            }}
            onPointerMove={(event) => {
              if (event.buttons === 1) onPickRailFromPointer(event, false);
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
                      <Pressable
                        type="button"
                        tabIndex={-1}
                        aria-label={group.label}
                        aria-current={activeAnchor === group.id}
                        data-mark={group.id}
                        className={cn(
                          "flex h-(--h-menu-row) w-full shrink-0 cursor-pointer items-center justify-center rounded transition-colors hover:bg-popover-hover hover:text-foreground focus-visible:ring-0",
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
          {cardKey && cardLayout.placement === "right" && (
            <div
              ref={cardRef}
              className="absolute left-full ml-[11px] w-72"
              style={{ top: cardLayout.top }}
            >
              {renderDetailCard(false)}
            </div>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}
