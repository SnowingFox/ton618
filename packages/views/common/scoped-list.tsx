/**
 * The parts of a page that lists what is yours and what the workspace shares (Devices, Projects):
 * the search in the header, the scope chips, a section that folds, and one row.
 */
import * as React from "react";
import { ChevronRight, LockKeyhole, Search, Users, X } from "lucide-react";
import { Button, Input, Pressable, Skeleton, cn } from "@ton618/ui";

/** The search behind the header's icon. `value` is null while it is closed. */
export function HeaderSearch({
  label,
  value,
  onChange,
  slashOpens,
}: {
  label: string;
  value: string | null;
  onChange: (next: string | null) => void;
  /** "/" opens it when nothing is being typed. */
  slashOpens?: boolean;
}): React.JSX.Element {
  React.useEffect(() => {
    if (!slashOpens) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey) return;
      const el = e.target as HTMLElement | null;
      if (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName))) return;
      e.preventDefault();
      onChange("");
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [slashOpens, onChange]);
  return (
    <>
      {value !== null && (
        <Input
          autoFocus
          aria-label={label}
          placeholder={label}
          value={value}
          className="h-7 w-[min(34vw,220px)] text-caption"
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") onChange(null);
          }}
        />
      )}
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={value === null ? "Search" : "Close search"}
        onClick={() => onChange(value === null ? "" : null)}
      >
        {value === null ? <Search /> : <X />}
      </Button>
    </>
  );
}

/** The row under the header: one chip per scope, and what filters the list at its end. */
export function ScopeBar<S extends string>({
  label,
  scopes,
  value,
  onChange,
  children,
}: React.PropsWithChildren<{
  label: string;
  scopes: readonly S[];
  value: S;
  onChange: (next: S) => void;
}>): React.JSX.Element {
  return (
    <div className="flex min-h-11 shrink-0 items-center gap-2 px-2">
      <div
        className="scrollbar-hide flex min-w-0 flex-1 gap-1.5 overflow-x-auto py-1.5"
        role="group"
        aria-label={label}
      >
        {scopes.map((s) => (
          <Pressable
            key={s}
            aria-pressed={value === s}
            onClick={() => onChange(s)}
            className={cn(
              "inline-flex h-7 shrink-0 items-center rounded-[var(--radius-button)] border-[0.5px] border-border-2 px-2 text-xs font-medium whitespace-nowrap transition-colors sm:px-2.5",
              value === s
                ? "bg-secondary-hover text-foreground"
                : "bg-button text-muted-foreground-1 shadow-plate hover:bg-button-hover hover:text-foreground",
            )}
          >
            {s}
          </Pressable>
        ))}
      </div>
      {children}
    </div>
  );
}

/** One section with its count and an optional action outside the disclosure button. */
export function ListGroup({
  title,
  count,
  action,
  showEmpty,
  children,
}: React.PropsWithChildren<{ title: string; count?: number; action?: React.ReactNode; showEmpty?: boolean }>): React.JSX.Element | null {
  const [open, setOpen] = React.useState(true);
  if (!showEmpty && count === 0) return null;
  return (
    <section aria-label={title} className="mb-2">
      <div className="flex items-center rounded-(--radius-card) bg-section">
        <Pressable
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className="flex h-9 min-w-0 flex-1 items-center gap-2 rounded-(--radius-card) px-2 text-left text-label font-medium"
        >
          <ChevronRight
            className={cn("size-3.5 text-muted-foreground-2 transition-transform", open && "rotate-90")}
          />
          {title}
          {count !== undefined && (
            <span className="text-caption font-normal text-muted-foreground-2 tabular-nums">{count}</span>
          )}
        </Pressable>
        {action}
      </div>
      {open && children}
    </section>
  );
}

/** "Personal" or who else it is for, with its icon. */
export function ScopeLabel({ scope }: { scope: string }): React.JSX.Element {
  const Icon = scope === "Personal" ? LockKeyhole : Users;
  return (
    <>
      {scope !== "This computer" && <Icon className="size-3.5 shrink-0" strokeWidth={1.6} />}
      <span className="truncate">{scope}</span>
    </>
  );
}

export interface ListLineProps {
  slot: string;
  icon: React.ReactNode;
  name: string;
  /** Small marks right after the name. */
  marks?: React.ReactNode;
  /** The dot before the status: green when true, grey when false. Undefined: no dot. */
  live?: boolean;
  status: React.ReactNode;
  meta: string;
  /** Optional owner avatar slot right before `scope`. `null` reserves the aligned column when other rows have an owner. */
  owner?: React.ReactNode;
  scope: React.ReactNode;
  onOpen: () => void;
  /** Its actions, in the row on hover and always on touch screens. null: none, but other rows of the
   * list have some, so the columns stay in line. */
  menu?: React.ReactNode;
  /** Keep `menu` visible at rest instead of hover-only (e.g. an offline reconnect cue). */
  menuVisible?: boolean;
}

/** One 44px row. It opens the item's drawer. */
export function ListLine({ slot, icon, name, marks, live, status, meta, owner, scope, onOpen, menu, menuVisible }: ListLineProps): React.JSX.Element {
  const line = (
    <Pressable
      data-slot={slot}
      onClick={onOpen}
      className="group flex h-11 w-full min-w-0 items-center gap-2 rounded-(--radius-card) px-2.5 text-left text-caption transition-colors hover:bg-section sm:gap-3 sm:px-3"
    >
      <span className="inline-flex size-4 shrink-0 items-center justify-center text-muted-foreground-1">{icon}</span>
      <span className="flex min-w-0 flex-1 flex-col sm:flex-row sm:items-center sm:gap-3">
        <span className="flex min-w-0 items-center gap-1.5 sm:w-[clamp(140px,23vw,310px)] sm:shrink-0">
          <span className="min-w-0 truncate text-label font-medium">{name}</span>
          {marks}
        </span>
        <span className="flex min-w-0 items-center gap-1.5 text-muted-foreground-2 sm:w-28 sm:shrink-0">
          {live !== undefined && (
            <span
              aria-hidden
              className={cn("size-1.5 shrink-0 rounded-full", live ? "bg-emerald-500/80" : "bg-muted-foreground-3/65")}
            />
          )}
          <span className="truncate">{status}</span>
        </span>
        <span className="hidden min-w-0 flex-1 truncate text-muted-foreground-2 sm:block">{meta}</span>
      </span>
      {owner !== undefined && (
        <span data-slot="list-line-owner" className="inline-flex size-5 shrink-0 items-center justify-center">
          {owner}
        </span>
      )}
      <span className="inline-flex min-w-0 shrink-0 items-center gap-1.5 text-muted-foreground-2 w-[88px] sm:w-[108px]">{scope}</span>
      {menu !== undefined && <span aria-hidden className="w-6 shrink-0" />}
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3 group-hover:text-foreground" />
    </Pressable>
  );
  if (!menu) return line;
  return (
    <div className="group/line relative">
      {line}
      <span
        className={cn(
          "absolute top-1/2 right-[34px] -translate-y-1/2 transition-opacity sm:right-9",
          menuVisible
            ? "opacity-100"
            : "opacity-0 group-hover/line:opacity-100 focus-within:opacity-100 has-[[aria-expanded=true]]:opacity-100 pointer-coarse:opacity-100",
        )}
      >
        {menu}
      </span>
    </div>
  );
}

/** What a page says when there is nothing in it yet, with its one next step. */
export function ListEmpty({
  slot,
  art,
  text,
  children,
}: React.PropsWithChildren<{ slot: string; art: React.ReactNode; text: string }>): React.JSX.Element {
  return (
    <div data-slot={slot} className="flex min-h-[50vh] flex-col items-center justify-center gap-3 px-3 text-center">
      {art}
      <p className="text-label text-muted-foreground-1">{text}</p>
      {children}
    </div>
  );
}

export function ListLineSkeleton({ owner }: { owner?: boolean } = {}): React.JSX.Element {
  return (
    <div className="flex h-11 items-center gap-3 px-3">
      <Skeleton className="size-4" />
      <Skeleton className="h-3.5 w-32" />
      {owner && <Skeleton className="ml-auto size-[18px] rounded-full" />}
      <Skeleton className={cn("h-3 w-20", !owner && "ml-auto")} />
    </div>
  );
}
