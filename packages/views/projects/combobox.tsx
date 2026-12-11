import * as React from "react";
import { Popover, PopoverContent, cn } from "@ton618/ui";
import { PhoneSheet, useIsPhone } from "../settings/responsive";

/**
 * Debounce a fast-changing value (search input) before it becomes a query key.
 */
export function useDebouncedValue<T>(value: T, delayMs = 180): T {
  const [debounced, setDebounced] = React.useState(value);
  React.useEffect(() => {
    const handle = window.setTimeout(() => setDebounced(value), delayMs);
    return () => window.clearTimeout(handle);
  }, [value, delayMs]);
  return debounced;
}

/**
 * Keyboard model shared by the path / branch / repo pickers: arrow keys move a virtual
 * cursor while focus stays in the text input (so free typing always works).
 */
export function useListCursor(count: number, resetKey: unknown) {
  const [active, setActive] = React.useState(0);
  React.useEffect(() => {
    setActive(0);
  }, [resetKey]);
  React.useEffect(() => {
    if (active > count - 1) setActive(Math.max(0, count - 1));
  }, [active, count]);

  const move = React.useCallback(
    (delta: number) => {
      if (count === 0) return;
      setActive((prev) => (prev + delta + count) % count);
    },
    [count],
  );

  return { active, setActive, move };
}

export interface ComboboxPopupProps<T> {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Element the popup aligns to (and that does not count as an outside press). */
  anchorRef: React.RefObject<HTMLElement | null>;
  items: readonly T[];
  activeIndex: number;
  onActiveIndexChange: (index: number) => void;
  onSelect: (item: T) => void;
  getKey: (item: T) => string;
  renderItem: (item: T, state: { active: boolean }) => React.ReactNode;
  header?: React.ReactNode;
  footer?: React.ReactNode;
  empty?: React.ReactNode;
  className?: string;
  listClassName?: string;
  /** Extra content rendered above the list but below the header (e.g. a search input). */
  children?: React.ReactNode;
  /**
   * Phone layout (<640px): open as a full-screen sheet with this title and search field
   * instead of an anchored popover. The field should reuse the anchor input's value and
   * key handling.
   */
  phone?: { title: React.ReactNode; input: React.ReactNode };
}

/**
 * Floating candidate list anchored under an input. Never steals focus — the owner
 * handles keys on its input and passes `activeIndex` down.
 */
export function ComboboxPopup<T>({
  open,
  onOpenChange,
  anchorRef,
  items,
  activeIndex,
  onActiveIndexChange,
  onSelect,
  getKey,
  renderItem,
  header,
  footer,
  empty,
  className,
  listClassName,
  children,
  phone,
}: ComboboxPopupProps<T>): React.JSX.Element {
  const listRef = React.useRef<HTMLDivElement>(null);
  const isPhone = useIsPhone();
  const asSheet = isPhone && Boolean(phone);

  React.useEffect(() => {
    if (!open) return;
    const node = listRef.current?.querySelector<HTMLElement>(
      `[data-index="${activeIndex}"]`,
    );
    node?.scrollIntoView({ block: "nearest" });
  }, [activeIndex, open]);

  const list = (
    <div
      ref={listRef}
      role="listbox"
      className={cn(
        "no-scrollbar overflow-y-auto p-1",
        asSheet ? "min-h-0 flex-1 overscroll-contain px-2" : cn("max-h-64", listClassName),
      )}
    >
      {items.length === 0
        ? empty
        : items.map((item, index) => {
            const active = index === activeIndex;
            return (
              <div
                key={getKey(item)}
                role="option"
                aria-selected={active}
                data-index={index}
                data-active={active || undefined}
                onMouseDown={(e) => e.preventDefault()}
                onMouseMove={() => {
                  if (!active) onActiveIndexChange(index);
                }}
                onClick={() => onSelect(item)}
                className={cn(
                  "flex min-h-[var(--h-menu-row)] cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-label select-none",
                  asSheet && "min-h-11",
                  active ? "bg-popover-hover text-foreground" : "text-foreground/90",
                )}
              >
                {renderItem(item, { active })}
              </div>
            );
          })}
    </div>
  );

  if (asSheet && phone) {
    return (
      <PhoneSheet open={open} onOpenChange={onOpenChange} title={phone.title}>
        <div className="shrink-0 border-b border-border-1 px-3 py-2.5">{phone.input}</div>
        {header}
        {children}
        {list}
        {footer && <div className="shrink-0 pb-[env(safe-area-inset-bottom)]">{footer}</div>}
      </PhoneSheet>
    );
  }

  return (
    <Popover
      open={open}
      onOpenChange={(next, details) => {
        if (!next) {
          const target = (details?.event as Event | undefined)?.target;
          if (
            target instanceof Node &&
            anchorRef.current?.contains(target)
          ) {
            return;
          }
        }
        onOpenChange(next);
      }}
    >
      <PopoverContent
        anchor={anchorRef}
        align="start"
        sideOffset={4}
        initialFocus={false}
        finalFocus={false}
        className={cn(
          "w-[var(--anchor-width)] max-w-[calc(100vw-2rem)] gap-0 overflow-hidden p-0",
          className,
        )}
      >
        {header}
        {children}
        {list}
        {footer}
      </PopoverContent>
    </Popover>
  );
}

/**
 * Search field for the phone sheet. 16px text so iOS does not zoom the page on focus.
 */
export function ComboboxSheetInput({
  icon,
  trailing,
  className,
  ...props
}: React.ComponentProps<"input"> & {
  icon?: React.ReactNode;
  trailing?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex h-10 items-center gap-2 rounded-lg border border-input bg-field-bg px-3 focus-within:border-ring focus-within:ring-3 focus-within:ring-ring/30">
      {icon}
      <input
        autoComplete="off"
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
        enterKeyHint="done"
        {...props}
        className={cn(
          "h-full min-w-0 flex-1 bg-transparent text-[16px] text-foreground outline-none placeholder:text-muted-foreground-2",
          className,
        )}
      />
      {trailing}
    </div>
  );
}

export function ComboboxFooterHints({
  hints,
}: {
  hints: readonly { keys: string; label: string }[];
}): React.JSX.Element {
  return (
    <div className="flex items-center justify-end gap-3 border-t border-border-1 px-2.5 py-1.5 text-micro text-muted-foreground-2 max-sm:hidden">
      {hints.map((hint) => (
        <span key={hint.label} className="inline-flex items-center gap-1">
          <kbd className="inline-flex h-4 min-w-4 items-center justify-center rounded border border-border-2 bg-section px-1 font-sans text-[10px] text-muted-foreground-1">
            {hint.keys}
          </kbd>
          <span>{hint.label}</span>
        </span>
      ))}
    </div>
  );
}

export function ComboboxSectionLabel({
  children,
}: {
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="px-2.5 pt-2 pb-1 text-micro font-medium text-muted-foreground-2">
      {children}
    </div>
  );
}
