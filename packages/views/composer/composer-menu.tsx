import * as React from "react";
import { ChevronRight } from "lucide-react";
import { EdgeFadeScrollArea, Popover, PopoverContent, Pressable, cn } from "@ton618/ui";

/** The tallest a menu gets, in px, when there is room for it. */
const FULL_HEIGHT = 420;

/**
 * Above the composer, or below it when a full menu doesn't fit above and there is clearly more room
 * below. Chosen once per opening and from the room alone: the popover's own flip also looks at the
 * height of the list, so the menu would change sides while typing narrows it.
 */
function sideWithRoom(anchor: HTMLElement | null): "top" | "bottom" {
  if (!anchor) return "top";
  const card = anchor.getBoundingClientRect();
  // With a phone's keyboard open, only the visual viewport ends above the keyboard.
  const view = window.visualViewport;
  const top = view?.offsetTop ?? 0;
  const above = card.top - top;
  const below = top + (view?.height ?? window.innerHeight) - card.bottom;
  return above < FULL_HEIGHT && below > above * 1.5 ? "bottom" : "top";
}

export interface ComposerMenuProps {
  /** `data-slot` of the menu. */
  slot: string;
  label: string;
  /** The composer card: the menu stands at its edge. */
  anchorRef: React.RefObject<HTMLElement | null>;
  /** Index of the highlighted row; the rows carry it as `data-menu-idx`. */
  highlighted: number;
  onHighlight: (index: number) => void;
  /** What the rows answer to. When it changes, the list goes back to the highlighted row. */
  listKey: string;
  /** Title of the open category or submenu: a header that leads back. */
  backTitle?: string;
  onBack: () => void;
  /** A click outside of the composer and the menu. */
  onDismiss: () => void;
  className?: string;
  children: React.ReactNode;
}

/**
 * The popup of the `@` and `/` menus (TON-465). It is never taller than the room it has, scrolls
 * inside with the edge fades, and keeps the highlighted row in view. The composer keeps the focus.
 *
 * Only the keys and a changed list scroll it. The pointer never does: the row under it would move
 * away before the click, and the click would hit another one.
 */
export function ComposerMenu({
  slot,
  label,
  anchorRef,
  highlighted,
  onHighlight,
  listKey,
  backTitle,
  onBack,
  onDismiss,
  className,
  children,
}: ComposerMenuProps): React.JSX.Element {
  const listRef = React.useRef<HTMLDivElement>(null);
  const [side] = React.useState(() => sideWithRoom(anchorRef.current));

  /** The row the pointer highlighted last, until that highlight is drawn. */
  const pointedRef = React.useRef<number | null>(null);
  /** The pointer moved or turned its wheel since the list last scrolled or changed by itself. */
  const pointingRef = React.useRef(false);

  React.useEffect(() => {
    const pointed = pointedRef.current === highlighted;
    pointedRef.current = null;
    if (pointed) return;
    pointingRef.current = false;
    listRef.current
      ?.querySelector<HTMLElement>(`[data-menu-idx="${highlighted}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [highlighted, listKey]);

  const highlightPointed = (event: React.MouseEvent) => {
    if (event.type === "mousemove") pointingRef.current = true;
    // A row that came under a resting pointer by itself doesn't take the highlight.
    if (!pointingRef.current || !(event.target instanceof Element)) return;
    const row = event.target.closest<HTMLElement>("[data-menu-idx]");
    const index = Number(row?.dataset.menuIdx);
    if (!row || index === highlighted) return;
    pointedRef.current = index;
    onHighlight(index);
  };

  return (
    <Popover
      open
      onOpenChange={(open, { reason, event }) => {
        // Escape belongs to the composer: in a submenu it goes back one step.
        if (open || reason !== "outside-press") return;
        if (event.target instanceof Node && anchorRef.current?.contains(event.target)) return;
        onDismiss();
      }}
    >
      <PopoverContent
        data-slot={slot}
        aria-label={label}
        anchor={anchorRef}
        side={side}
        align="start"
        sideOffset={8}
        collisionPadding={8}
        collisionAvoidance={{ side: "none", align: "shift", fallbackAxisSide: "none" }}
        initialFocus={false}
        finalFocus={false}
        onMouseDown={(e) => e.preventDefault()}
        className={cn(
          "desktop-no-drag max-h-[min(420px,55vh,var(--available-height))] w-(--anchor-width) max-w-(--available-width) gap-0 overflow-hidden border-[var(--card-hairline)] p-0 in-data-[anchor-hidden]:invisible",
          className,
        )}
      >
        {backTitle && (
          <Pressable
            type="button"
            onMouseDown={(e) => {
              e.preventDefault();
              onBack();
            }}
            className="flex h-8 shrink-0 cursor-pointer items-center gap-1.5 border-b-[0.5px] border-border-1 px-3 text-left text-micro font-medium text-muted-foreground-2 transition-colors hover:text-foreground"
          >
            <ChevronRight className="size-3 rotate-180" />
            <span>{backTitle}</span>
          </Pressable>
        )}
        <EdgeFadeScrollArea
          slot="composer-menu"
          fadeClassName="from-popover"
          className="flex flex-col"
          // The highlighted row stops short of the fades.
          viewportClassName="scroll-py-7"
        >
          <div
            ref={listRef}
            role="listbox"
            aria-label={label}
            onMouseMove={highlightPointed}
            onMouseOver={highlightPointed}
            onWheel={() => {
              pointingRef.current = true;
            }}
            className="p-1"
          >
            {children}
          </div>
        </EdgeFadeScrollArea>
      </PopoverContent>
    </Popover>
  );
}
