import * as React from "react";
import { Layers, X } from "lucide-react";
import type { ModelGroupingMode } from "@ton618/core";
import {
  Button,
  Input,
  Pressable,
  Sheet,
  SheetContent,
  SheetTitle,
  cn,
} from "@ton618/ui";
import type { PickerGroup } from "./model-picker-groups";
import { GroupIcon } from "./model-picker-list";

export interface ModelPickerMobileSheetProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  triggerRef: React.RefObject<HTMLButtonElement | null>;
  disabled: boolean;
  triggerClass: string;
  triggerContent: React.ReactNode;
  searchRef: React.RefObject<HTMLInputElement | null>;
  search: string;
  onSearchChange: (next: string) => void;
  onSearchKeyDown: React.KeyboardEventHandler<HTMLInputElement>;
  modelGrouping: ModelGroupingMode;
  onGroupingToggle: () => void;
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
  detailCard: React.ReactNode;
}

export function ModelPickerMobileSheet({
  open,
  onOpenChange,
  triggerRef,
  disabled,
  triggerClass,
  triggerContent,
  searchRef,
  search,
  onSearchChange,
  onSearchKeyDown,
  modelGrouping,
  onGroupingToggle,
  railVisible,
  railGroups,
  railRef,
  activeAnchor,
  onPickRailFromPointer,
  listRef,
  onListScroll,
  listBody,
  detailCard,
}: ModelPickerMobileSheetProps): React.JSX.Element {
  return (
    <>
      <Pressable
        ref={triggerRef}
        type="button"
        disabled={disabled}
        data-slot="model-picker-trigger"
        aria-label="Model"
        onClick={() => onOpenChange(true)}
        className={triggerClass}
      >
        {triggerContent}
      </Pressable>

      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent
          side="bottom"
          showCloseButton={false}
          data-slot="model-picker-mobile"
          className="inset-0 flex h-dvh w-screen max-w-none flex-col gap-0 rounded-none border-0 bg-popover p-0 pt-[var(--safe-top)] pb-[var(--safe-bottom)] shadow-none"
        >
          {/* Full-screen header: Close / Title / Done */}
          <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border-1 px-3 py-2.5">
            <Pressable
              type="button"
              data-slot="model-picker-close"
              onClick={() => onOpenChange(false)}
              className="inline-flex h-8 cursor-pointer items-center gap-1 rounded-md px-2 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-0"
            >
              <X className="size-3.5" />
              <span>Close</span>
            </Pressable>
            <SheetTitle className="text-body font-medium text-foreground">
              Select model
            </SheetTitle>
            <Button
              type="button"
              variant="plate"
              data-slot="model-picker-done"
              onClick={() => onOpenChange(false)}
            >
              Done
            </Button>
          </div>

          {/* Search + group-by */}
          <div className="flex shrink-0 items-center gap-1 border-b border-border-1 px-2.5 py-1.5">
            <Input
              ref={searchRef}
              type="text"
              value={search}
              onChange={(e) => onSearchChange(e.target.value)}
              onKeyDown={onSearchKeyDown}
              placeholder="Search models"
              aria-label="Search models"
              className="h-9 w-full min-w-0 rounded-none border-0 bg-transparent px-1.5 py-0 text-label text-foreground shadow-none outline-none focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0 focus-visible:outline-none placeholder:text-muted-foreground-3"
            />
            {search && (
              <Pressable
                type="button"
                aria-label="Clear search"
                onClick={() => onSearchChange("")}
                className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 hover:bg-secondary hover:text-foreground focus-visible:ring-0"
              >
                <X className="size-3.5" />
              </Pressable>
            )}
            <Pressable
              type="button"
              aria-label="Group by"
              onClick={onGroupingToggle}
              className="flex h-8 shrink-0 cursor-pointer items-center gap-1 rounded-md bg-secondary px-2 text-xs font-medium whitespace-nowrap text-foreground focus-visible:ring-0"
            >
              <Layers className="size-3.5 text-muted-foreground-1" />
              {modelGrouping === "route" ? "By route" : "By provider"}
            </Pressable>
          </div>

          {/* Left rail + model list */}
          <div className="flex min-h-0 flex-1 overflow-hidden">
            {railVisible && (
              <div
                data-slot="picker-route-rail"
                onPointerDown={(event) => {
                  event.currentTarget.setPointerCapture(event.pointerId);
                  onPickRailFromPointer(event, true);
                }}
                onPointerMove={(event) => {
                  if (event.buttons === 1) onPickRailFromPointer(event, false);
                }}
                className="flex w-11 shrink-0 cursor-pointer flex-col border-r border-border-1 bg-section/40"
              >
                <div
                  ref={railRef}
                  className="flex min-h-0 flex-1 scrollbar-hide flex-col items-center gap-0.5 overflow-y-auto px-1 py-1.5"
                >
                  {railGroups.map((group) => (
                    <Pressable
                      key={group.id}
                      type="button"
                      aria-label={group.label}
                      aria-current={activeAnchor === group.id}
                      data-mark={group.id}
                      className={cn(
                        "flex size-9 shrink-0 cursor-pointer items-center justify-center rounded-md transition-colors focus-visible:ring-0",
                        activeAnchor === group.id
                          ? "bg-popover-hover text-foreground"
                          : "text-muted-foreground-2",
                      )}
                    >
                      <GroupIcon group={group} className="size-4" />
                    </Pressable>
                  ))}
                </div>
              </div>
            )}

            <div
              ref={listRef}
              role="listbox"
              aria-label="Models"
              onScroll={onListScroll}
              className="relative min-w-0 flex-1 scroll-pt-7 overflow-y-auto px-2 pb-2"
            >
              {listBody}
            </div>
          </div>

          {/* Details section below */}
          {detailCard && (
            <div
              data-slot="model-picker-mobile-details"
              className="max-h-[42dvh] shrink-0 overflow-y-auto border-t border-border-1 bg-section/50 px-2 py-1.5"
            >
              {detailCard}
            </div>
          )}
        </SheetContent>
      </Sheet>
    </>
  );
}
