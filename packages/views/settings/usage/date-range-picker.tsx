import * as React from "react";
import { CalendarDays, ChevronLeft, ChevronRight } from "lucide-react";
import { Pressable, Button, Popover, PopoverContent, PopoverTrigger, cn } from "@ton618/ui";
import { PhoneSheet, useIsPhone } from "../responsive";
import {
  buildMonthGrid,
  formatDay,
  orderDays,
  parseLocalISODate,
  shiftMonth,
  toLocalISODate,
} from "./usage-model";

const WEEKDAYS = ["S", "M", "T", "W", "T", "F", "S"];

export interface DateRangePickerProps<P extends string> {
  from?: string;
  to?: string;
  active: boolean;
  onApply: (range: { from: string; to: string }) => void;
  /** Ranges without days of their own, above the calendar. */
  presets: readonly { id: P; label: string }[];
  /** The range that is chosen now, also when it is none of them. */
  preset: string;
  onPreset: (id: P) => void;
}

/**
 * Single-month range calendar: first click sets the start, second the end
 * (hover previews the span); Apply commits. Future days are disabled.
 */
export function DateRangePicker<P extends string>({
  from,
  to,
  active,
  onApply,
  presets,
  preset,
  onPreset,
}: DateRangePickerProps<P>): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const isPhone = useIsPhone();
  const today = React.useMemo(() => toLocalISODate(new Date()), []);
  const initialMonth = () => {
    const anchor = parseLocalISODate(to ?? from) ?? new Date();
    return { year: anchor.getFullYear(), month0: anchor.getMonth() };
  };
  const [view, setView] = React.useState(initialMonth);
  const [start, setStart] = React.useState<string | null>(from ?? null);
  const [end, setEnd] = React.useState<string | null>(to ?? null);
  const [hover, setHover] = React.useState<string | null>(null);

  React.useEffect(() => {
    if (open) {
      setStart(from ?? null);
      setEnd(to ?? null);
      setHover(null);
      setView(initialMonth());
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const cells = React.useMemo(() => buildMonthGrid(view.year, view.month0), [view]);
  const previewEnd = end ?? (start ? hover : null);
  const span = start && previewEnd ? orderDays(start, previewEnd) : null;

  const handlePick = (iso: string) => {
    if (iso > today) return;
    if (!start || end) {
      setStart(iso);
      setEnd(null);
    } else if (iso < start) {
      setEnd(start);
      setStart(iso);
    } else {
      setEnd(iso);
    }
  };

  const ready = Boolean(start);
  const label =
    active && from && to
      ? from === to
        ? formatDay(from)
        : `${formatDay(orderDays(from, to).from)} – ${formatDay(orderDays(from, to).to)}`
      : presets.find((p) => p.id === preset)?.label;
  const chosen = label !== undefined;

  const monthLabel = new Date(view.year, view.month0, 1).toLocaleDateString(undefined, {
    month: "long",
    year: "numeric",
  });

  // Matches a ViewTabs chip (TON-171): hairline plate at rest, secondary fill when selected.
  const triggerClass = cn(
    "inline-flex h-(--h-control-sm) shrink-0 cursor-pointer items-center gap-1.5 rounded-[4px] border-[0.5px] border-border-2 px-2.5 text-caption font-medium transition-[color,background-color,box-shadow] duration-100 ease-out max-sm:px-2",
    chosen
      ? "bg-secondary text-foreground"
      : "bg-button text-muted-foreground-1 shadow-plate hover:bg-button-hover hover:text-foreground",
  );
  const triggerContent = (
    <>
      <CalendarDays className="size-3.5" />
      {chosen && <span className="tabular-nums">{label}</span>}
    </>
  );

  const calendar = (
    <>
        <div className="flex gap-1 border-b-[0.5px] border-border-1 pb-1.5">
          {presets.map((p) => (
            <Button
              key={p.id}
              type="button"
              variant="ghost"
              size={isPhone ? "sm" : "xs"}
              aria-pressed={preset === p.id}
              className={cn("flex-1", preset === p.id ? "bg-secondary text-foreground" : "text-muted-foreground-1")}
              onClick={() => {
                onPreset(p.id);
                setOpen(false);
              }}
            >
              {p.label}
            </Button>
          ))}
        </div>
        <div className={cn("flex items-center gap-1", isPhone ? "h-11 px-1" : "h-7")}>
          <Button
            type="button"
            variant="ghost"
            size={isPhone ? "icon-sm" : "icon-xs"}
            aria-label="Previous month"
            onClick={() => setView((v) => shiftMonth(v.year, v.month0, -1))}
          >
            <ChevronLeft className="size-3.5" />
          </Button>
          <span className="flex-1 text-center text-label font-medium text-foreground">
            {monthLabel}
          </span>
          <Button
            type="button"
            variant="ghost"
            size={isPhone ? "icon-sm" : "icon-xs"}
            aria-label="Next month"
            onClick={() => setView((v) => shiftMonth(v.year, v.month0, 1))}
          >
            <ChevronRight className="size-3.5" />
          </Button>
        </div>
        <div className="grid grid-cols-7 px-0.5">
          {WEEKDAYS.map((d, i) => (
            <span key={i} className="py-1 text-center text-micro text-muted-foreground-3">
              {d}
            </span>
          ))}
        </div>
        <div className="grid grid-cols-7 px-0.5" onMouseLeave={() => setHover(null)}>
          {cells.map((cell, index) => {
            const inSpan = span !== null && cell.iso >= span.from && cell.iso <= span.to;
            const isEdge = cell.iso === start || cell.iso === end;
            const rowStart = index % 7 === 0 || cell.iso === span?.from;
            const rowEnd = index % 7 === 6 || cell.iso === span?.to;
            const future = cell.iso > today;
            return (
              <div key={cell.iso} className="relative flex aspect-square items-center justify-center">
                {inSpan && (
                  <span
                    aria-hidden="true"
                    className={cn(
                      "absolute inset-y-[12%] bg-secondary",
                      rowStart ? "left-[12%] rounded-l" : "left-0",
                      rowEnd ? "right-[12%] rounded-r" : "right-0",
                    )}
                  />
                )}
                <Pressable
                  type="button"
                  disabled={future}
                  aria-pressed={isEdge}
                  aria-label={formatDay(cell.iso)}
                  onMouseEnter={() => start && !end && setHover(cell.iso)}
                  onClick={() => {
                    handlePick(cell.iso);
                    if (!cell.inMonth) {
                      const d = parseLocalISODate(cell.iso);
                      if (d) setView({ year: d.getFullYear(), month0: d.getMonth() });
                    }
                  }}
                  className={cn(
                    "relative flex size-[78%] cursor-pointer items-center justify-center rounded text-caption tabular-nums select-none",
                    isPhone && "text-label",
                    "disabled:cursor-not-allowed disabled:opacity-30",
                    cell.inMonth ? "text-foreground" : "text-muted-foreground-3",
                    !isEdge && !inSpan && !future && "hover:bg-secondary",
                    isEdge && "bg-foreground text-background",
                    cell.iso === today && !isEdge && "font-semibold underline decoration-muted-foreground-3 underline-offset-2",
                  )}
                >
                  {Number(cell.iso.slice(8))}
                </Pressable>
              </div>
            );
          })}
        </div>
        <div
          className={cn(
            "mt-1 flex items-center justify-between gap-2 border-t border-border-1 px-1 pt-2",
            isPhone && "mt-auto px-0 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))]",
          )}
        >
          <span className="min-w-0 truncate text-micro text-muted-foreground-2 tabular-nums">
            {start
              ? span && span.from !== span.to
                ? `${formatDay(span.from)} – ${formatDay(span.to)}`
                : formatDay(start)
              : "Pick a start day"}
          </span>
          <Button variant="plate"
            type="button"
            size={isPhone ? "default" : "xs"}
            className={cn(isPhone && "h-10 px-6")}
            disabled={!ready}
            onClick={() => {
              if (!start) return;
              onApply(orderDays(start, end ?? start));
              setOpen(false);
            }}
          >
            Apply
          </Button>
        </div>
    </>
  );

  if (isPhone) {
    return (
      <>
        <Pressable type="button" className={triggerClass} onClick={() => setOpen(true)} aria-label={label ? `Range: ${label}` : "Choose a range"}>
          {triggerContent}
        </Pressable>
        <PhoneSheet open={open} onOpenChange={setOpen} title="Range">
          <div className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto px-3 pt-2">{calendar}</div>
        </PhoneSheet>
      </>
    );
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={<Pressable type="button" className={triggerClass} aria-label={label ? `Range: ${label}` : "Choose a range"} />}>
        {triggerContent}
      </PopoverTrigger>
      <PopoverContent align="end" className="w-64 gap-1 p-2">
        {calendar}
      </PopoverContent>
    </Popover>
  );
}
