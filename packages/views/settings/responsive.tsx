import * as React from "react";
import { X } from "lucide-react";
import { IconButton, Button, Dialog, DialogClose, DialogContent, DialogTitle, cn } from "@ton618/ui";

/** Tailwind `sm` is 640px: below it a screen counts as a phone. */
export const PHONE_QUERY = "(max-width: 639.98px)";
/** Below Tailwind `md` (768px) settings switch to list → page push navigation. */
export const COMPACT_QUERY = "(max-width: 767.98px)";

export function useMediaQuery(query: string, fallback = false): boolean {
  const subscribe = React.useCallback(
    (onChange: () => void) => {
      if (typeof window === "undefined" || !window.matchMedia) return () => {};
      const mql = window.matchMedia(query);
      mql.addEventListener("change", onChange);
      return () => mql.removeEventListener("change", onChange);
    },
    [query],
  );
  return React.useSyncExternalStore(
    subscribe,
    () => (typeof window !== "undefined" && window.matchMedia ? window.matchMedia(query).matches : fallback),
    () => fallback,
  );
}

export function useIsPhone(): boolean {
  return useMediaQuery(PHONE_QUERY);
}

/**
 * `DialogContent` overrides: a centred card from `sm` up, a full-screen sheet on phones.
 * Pair with the header/body/footer classes below so the body scrolls while the header
 * (with the dialog's close button) and footer stay put.
 */
export const PHONE_SHEET = cn(
  "max-sm:top-0 max-sm:left-0 max-sm:h-dvh max-sm:max-h-dvh max-sm:w-full max-sm:max-w-none",
  "max-sm:translate-x-0 max-sm:translate-y-0 max-sm:rounded-none max-sm:ring-0",
  "max-sm:flex max-sm:flex-col max-sm:gap-0 max-sm:overflow-hidden max-sm:p-0",
  "max-sm:data-[starting-style]:translate-y-4 max-sm:data-[starting-style]:scale-100",
  "max-sm:data-[ending-style]:translate-y-4 max-sm:data-[ending-style]:scale-100",
);

export const PHONE_SHEET_HEADER = cn(
  "max-sm:shrink-0 max-sm:border-b max-sm:border-border-1 max-sm:px-4 max-sm:pr-12",
  "max-sm:pt-[max(0.875rem,env(safe-area-inset-top))] max-sm:pb-3",
);

export const PHONE_SHEET_BODY = "max-sm:min-h-0 max-sm:flex-1 max-sm:overflow-y-auto max-sm:overscroll-contain max-sm:px-4 max-sm:py-4";

export const PHONE_SHEET_FOOTER = cn(
  "max-sm:m-0 max-sm:shrink-0 max-sm:rounded-none",
  "max-sm:pb-[max(1rem,env(safe-area-inset-bottom))]",
);

/**
 * Full-screen picker used on phones in place of an anchored popover: its own title bar with
 * a close button, then whatever the picker renders (search field, list, footer).
 */
export function PhoneSheet({
  open,
  onOpenChange,
  title,
  children,
  className,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}): React.JSX.Element {
  const bodyRef = React.useRef<HTMLDivElement>(null);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showCloseButton={false}
        initialFocus={() =>
          bodyRef.current?.querySelector<HTMLElement>("input, [data-autofocus]") ?? bodyRef.current ?? true
        }
        finalFocus={false}
        className={cn(PHONE_SHEET, "gap-0 p-0 sm:max-w-md", className)}
      >
        <div className="flex h-12 shrink-0 items-center gap-1 border-b border-border-1 px-2 pt-[env(safe-area-inset-top)] max-sm:box-content">
          <DialogClose render={<IconButton type="button" variant="ghost" size="icon-sm" label="Close" />}>
            <X className="size-4" />
          </DialogClose>
          <DialogTitle className="min-w-0 truncate text-label font-medium">{title}</DialogTitle>
        </div>
        <div ref={bodyRef} tabIndex={-1} className="flex min-h-0 flex-1 flex-col outline-none">
          {children}
        </div>
      </DialogContent>
    </Dialog>
  );
}
