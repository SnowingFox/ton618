import * as React from "react";
import {
  CalendarDays,
  Check,
  ChevronDown,
  ChevronRight,
  Search,
  Tag,
  X,
} from "lucide-react";
import type {
  CaptainAvatar as CaptainAvatarValue,
  IssuePriority,
  IssueStatus,
  Thread,
} from "@ton618/core";
import {
  Button, IconButton, Input, type IconButtonProps, DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  cn,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { ThreadGlyph } from "../entities/thread-glyph";
import { formatRelativeTime } from "../common/format";
import {
  ISSUE_PRIORITY_LABEL,
  ISSUE_PRIORITY_ORDER,
  ISSUE_STATUS_LABEL,
  ISSUE_STATUS_PICKER_ORDER,
  normalizeIssuePriority,
  normalizeIssueStatus,
  priorityBarCount,
} from "./issue-model";

/* -------------------------------------------------------------------------- */
/* Section header                                                             */
/* -------------------------------------------------------------------------- */

export interface SectionHeaderProps {
  label: React.ReactNode;
  /** Count after the label; `null` renders a same-size skeleton while loading. */
  count?: number | null;
  open: boolean;
  onToggle: () => void;
  /** Small icon actions on the right (kept outside the toggle button). */
  actions?: React.ReactNode;
  icon?: React.ReactNode;
  className?: string;
  "data-section"?: string;
}

/** Full-width rounded grey bar: label, muted count, chevron; click toggles collapse. */
export function SectionHeader({
  label,
  count,
  open,
  onToggle,
  actions,
  icon,
  className,
  ...rest
}: SectionHeaderProps): React.JSX.Element {
  return (
    <div
      data-slot="panel-section-header"
      data-section={rest["data-section"]}
      className={cn(
        "group/sect flex h-8 shrink-0 items-center gap-1 rounded-lg bg-secondary/65 pr-1 transition-colors hover:bg-secondary/90",
        className,
      )}
    >
      <Button
        type="button" variant="ghost" shape="square"
        aria-expanded={open}
        onClick={onToggle}
        className="flex h-full min-w-0 flex-1 cursor-pointer items-center gap-1.5 rounded-lg pl-2.5 text-left text-label font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring/25"
      >
        {icon}
        <span className="truncate">{label}</span>
        {count === null ? (
          <Skeleton className="h-3 w-4 rounded-[3px]" />
        ) : count !== undefined ? (
          <span className="min-w-[1.5ch] text-caption text-muted-foreground-2 tabular-nums">
            {count}
          </span>
        ) : null}
        <ChevronDown
          aria-hidden="true"
          className={cn(
            "size-3.5 shrink-0 text-muted-foreground-2 transition-transform duration-150",
            !open && "-rotate-90",
          )}
        />
      </Button>
      {actions && <div className="flex shrink-0 items-center gap-0.5">{actions}</div>}
    </div>
  );
}

/** Small square icon button used in section headers and toolbars. */
export const PanelIconButton = React.forwardRef<HTMLButtonElement, Omit<IconButtonProps, "label"> & { "aria-label": string; active?: boolean }>(function PanelIconButton({ className, active, ...props }, ref) {
  return (
    <IconButton
      ref={ref}
      type="button"
      {...props}
      label={props["aria-label"]} size="icon-xs"
      className={cn(
        "size-6 shrink-0 rounded-[4px] text-muted-foreground-2 hover:bg-secondary hover:text-foreground disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-(--icon-sm)",
        active && "bg-secondary text-foreground",
        className,
      )}
    />
  );
});

/** Smooth 170ms CSS-grid collapsible wrapper backed by `.ton-collapse-grid` in motion.css. */
export function CollapsibleGroup({
  open,
  children,
  className,
  innerClassName,
}: {
  open: boolean;
  children: React.ReactNode;
  className?: string;
  innerClassName?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot="collapsible-group"
      data-open={open ? "true" : undefined}
      aria-hidden={!open || undefined}
      inert={!open || undefined}
      className={cn("ton-collapse-grid", className)}
    >
      <div className={cn("min-h-0 overflow-hidden", innerClassName)}>{children}</div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Status icon                                                                */
/* -------------------------------------------------------------------------- */

const STATUS_COLOR: Record<IssueStatus, string> = {
  needs_you: "text-destructive",
  todo: "text-muted-foreground-2",
  in_progress: "text-warning-fg",
  in_review: "text-success",
  done: "text-complete",
  cancelled: "text-muted-foreground-3",
};

export function issueStatusColorClass(status: string | undefined): string {
  return STATUS_COLOR[normalizeIssueStatus(status)];
}

// Multica progress-ring geometry (viewBox 0 0 14 14, center 7,7)
const ICON_CX = 7;
const ICON_CY = 7;
const ICON_OUTER_R = 6;
const ICON_FILL_R = 3.5;

/** Clockwise pie-wedge SVG path starting from 12 o'clock. */
export function statusPiePath(
  cx: number,
  cy: number,
  r: number,
  progress: number,
): string {
  const angle = 2 * Math.PI * progress;
  const endX = cx + r * Math.sin(angle);
  const endY = cy - r * Math.cos(angle);
  const largeArc = progress > 0.5 ? 1 : 0;
  return `M${cx},${cy} L${cx},${cy - r} A${r},${r} 0 ${largeArc},1 ${endX},${endY} Z`;
}

function ProgressRing({
  progress,
  children,
}: {
  progress: number;
  children?: React.ReactNode;
}) {
  return (
    <>
      <circle
        cx={ICON_CX}
        cy={ICON_CY}
        r={ICON_OUTER_R}
        fill="none"
        stroke="currentColor"
        strokeWidth={1.5}
      />
      {progress === 1 ? (
        <circle cx={ICON_CX} cy={ICON_CY} r={ICON_OUTER_R} fill="currentColor" />
      ) : progress > 0 ? (
        <path
          d={statusPiePath(ICON_CX, ICON_CY, ICON_FILL_R, progress)}
          fill="currentColor"
        />
      ) : null}
      {children}
    </>
  );
}

/** Multica-style progress-ring status glyph. */
export function IssueStatusIcon({
  status,
  size = 14,
  className,
}: {
  status: IssueStatus | string;
  size?: number;
  className?: string;
}): React.JSX.Element {
  const st = normalizeIssueStatus(status);
  const common = {
    width: size,
    height: size,
    viewBox: "0 0 14 14",
    fill: "none",
    "aria-hidden": true,
    "data-status": st,
    className: cn("shrink-0", STATUS_COLOR[st], className),
  } as const;

  switch (st) {
    case "in_progress":
      return (
        <svg {...common}>
          <ProgressRing progress={0.5} />
        </svg>
      );
    case "in_review":
      return (
        <svg {...common}>
          <ProgressRing progress={0.75} />
        </svg>
      );
    case "done":
      return (
        <svg {...common}>
          <ProgressRing progress={1}>
            <path
              d="M10.951 4.24896C11.283 4.58091 11.283 5.11909 10.951 5.45104L5.95104 10.451C5.61909 10.783 5.0809 10.783 4.74896 10.451L2.74896 8.45104C2.41701 8.11909 2.41701 7.5809 2.74896 7.24896C3.0809 6.91701 3.61909 6.91701 3.95104 7.24896L5.35 8.64792L9.74896 4.24896C10.0809 3.91701 10.6191 3.91701 10.951 4.24896Z"
              fill="white"
              stroke="none"
            />
          </ProgressRing>
        </svg>
      );
    case "cancelled":
      return (
        <svg {...common}>
          <ProgressRing progress={0}>
            <path
              d="M5 5 L9 9 M9 5 L5 9"
              fill="none"
              stroke="currentColor"
              strokeWidth={1.5}
              strokeLinecap="round"
            />
          </ProgressRing>
        </svg>
      );
    case "needs_you":
      return (
        <svg {...common}>
          {/* Multica's "blocked": the ring with a slash — waiting on you, nothing moves. */}
          <ProgressRing progress={0}>
            <line
              x1={ICON_CX + ICON_FILL_R * Math.cos(Math.PI * 0.75)}
              y1={ICON_CY - ICON_FILL_R * Math.sin(Math.PI * 0.75)}
              x2={ICON_CX + ICON_FILL_R * Math.cos(-Math.PI * 0.25)}
              y2={ICON_CY - ICON_FILL_R * Math.sin(-Math.PI * 0.25)}
              stroke="currentColor"
              strokeWidth={1.5}
              strokeLinecap="round"
            />
          </ProgressRing>
        </svg>
      );
    case "todo":
    default:
      return (
        <svg {...common}>
          <ProgressRing progress={0} />
        </svg>
      );
  }
}

/* -------------------------------------------------------------------------- */
/* Priority bars                                                              */
/* -------------------------------------------------------------------------- */

/** Four ascending bars; filled count by priority (urgent 4 in red … low 1). */
export function PriorityBars({
  priority,
  className,
}: {
  priority: IssuePriority | string | undefined;
  className?: string;
}): React.JSX.Element {
  const p = normalizeIssuePriority(priority);
  const filled = priorityBarCount(p);
  const label = `${ISSUE_PRIORITY_LABEL[p]} priority`;
  return (
    <span
      role="img"
      aria-label={label}
      title={label}
      data-priority={p}
      className={cn("inline-flex h-3 w-3.5 shrink-0 items-end gap-[1.5px]", className)}
    >
      {[0, 1, 2, 3].map((i) => (
        <span
          key={i}
          className={cn(
            "w-[2px] rounded-[1px]",
            i < filled
              ? p === "urgent"
                ? "bg-destructive"
                : "bg-foreground/70"
              : "bg-border-3",
          )}
          style={{ height: `${(i + 1) * 25}%` }}
        />
      ))}
    </span>
  );
}

/* -------------------------------------------------------------------------- */
/* Avatars                                                                    */
/* -------------------------------------------------------------------------- */

export interface BotIdentity {
  id: string;
  name: string;
  avatar?: CaptainAvatarValue | null;
}

export function BotAvatar({
  bot,
  size = 14,
  className,
}: {
  bot: Pick<BotIdentity, "name" | "avatar"> & { id?: string };
  size?: number;
  className?: string;
}): React.JSX.Element {
  return (
    <CaptainAvatar
      avatar={bot.avatar}
      name={bot.name}
      seed={bot.id}
      size={size}
      className={className}
    />
  );
}

/** A thread's canonical glyph: the square chat icon, the dot loader while it works (TON-138). */
export function ThreadChip({
  id,
  status,
  code,
  title,
  size = 14,
  className,
}: {
  /** The thread's id: its live status comes from the query caches. */
  id?: string;
  status?: Thread["status"];
  code?: string;
  title?: string;
  size?: number;
  className?: string;
}): React.JSX.Element {
  return (
    <span data-slot="thread-chip" data-thread-code={code} className="inline-flex shrink-0">
      <ThreadGlyph
        threadId={id}
        status={status}
        size={size}
        title={title || code ? [code, title].filter(Boolean).join(" ") : undefined}
        className={className}
      />
    </span>
  );
}

function userInitials(name: string | undefined): string {
  const words = (name ?? "").trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return "Y";
  if (words.length === 1) return words[0]!.slice(0, 1).toUpperCase();
  return `${words[0]![0]}${words[1]![0]}`.toUpperCase();
}

/** Avatar for an activity actor: bot tile, canonical square thread glyph, user initials or a system dot. */
export function ActorAvatar({
  kind,
  name,
  threadCode,
  threadId,
  threadStatus,
  bot,
  size = 16,
}: {
  kind: string;
  name?: string;
  threadCode?: string;
  /** Thread actors: the live status of this thread animates the glyph (TON-138). */
  threadId?: string;
  threadStatus?: Thread["status"];
  bot?: Pick<BotIdentity, "name" | "avatar"> | null;
  size?: number;
}): React.JSX.Element {
  if (kind === "bot") {
    return <BotAvatar bot={bot ?? { name: name || "Captain" }} size={size} />;
  }
  if (kind === "thread") {
    const iconSize = Math.max(11, Math.round(size * 0.75));
    return (
      <span
        data-slot="actor-thread-glyph"
        data-thread-code={threadCode}
        title={[threadCode, name].filter(Boolean).join(" ") || undefined}
        className="inline-grid shrink-0 place-items-center"
        style={{ width: size, height: size }}
      >
        <ThreadGlyph threadId={threadId} status={threadStatus} size={iconSize} />
      </span>
    );
  }
  if (kind === "user") {
    return (
      <span
        aria-hidden="true"
        className="inline-grid shrink-0 place-items-center rounded-full bg-foreground/85 font-semibold text-background"
        style={{ width: size, height: size, fontSize: Math.max(7, Math.round(size * 0.5)) }}
      >
        {userInitials(name)}
      </span>
    );
  }
  return (
    <span
      aria-hidden="true"
      className="inline-grid shrink-0 place-items-center"
      style={{ width: size, height: size }}
    >
      <span className="size-1.5 rounded-full bg-muted-foreground-3" />
    </span>
  );
}

/** Relative age in a fixed-width, tabular slot so rows never jitter as time passes. */
export function AgeLabel({
  iso,
  className,
}: {
  iso: string | undefined;
  className?: string;
}): React.JSX.Element {
  return (
    <span
      className={cn(
        "inline-block min-w-[3ch] text-right text-micro text-muted-foreground-3 tabular-nums",
        className,
      )}
      title={iso ? new Date(iso).toLocaleString() : undefined}
    >
      {formatRelativeTime(iso)}
    </span>
  );
}

/* -------------------------------------------------------------------------- */
/* Pickers                                                                    */
/* -------------------------------------------------------------------------- */

interface PickerTriggerProps {
  children: React.ReactNode;
  triggerClassName?: string;
  ariaLabel: string;
  disabled?: boolean;
  align?: "start" | "center" | "end";
}

export function StatusPicker({
  value,
  onSelect,
  children,
  triggerClassName,
  ariaLabel,
  disabled,
  align = "start",
}: PickerTriggerProps & {
  value: IssueStatus;
  onSelect: (next: IssueStatus) => void;
}): React.JSX.Element {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        disabled={disabled}
        render={
          <Button
            type="button" variant="ghost" shape="square"
            aria-label={ariaLabel}
            title={ariaLabel}
            onClick={(e) => e.stopPropagation()}
            className={triggerClassName}
          />
        }
      >
        {children}
      </DropdownMenuTrigger>
      <DropdownMenuContent align={align} className="w-40 flat-overlay">
        {ISSUE_STATUS_PICKER_ORDER.map((st) => (
          <DropdownMenuItem
            key={st}
            onClick={() => {
              if (st !== value) onSelect(st);
            }}
            className="text-caption"
          >
            <IssueStatusIcon status={st} size={13} />
            <span>{ISSUE_STATUS_LABEL[st]}</span>
            {st === value && <Check className="ml-auto size-3 text-muted-foreground-2" />}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function PriorityPicker({
  value,
  onSelect,
  children,
  triggerClassName,
  ariaLabel,
  disabled,
  align = "start",
}: PickerTriggerProps & {
  value: IssuePriority;
  onSelect: (next: IssuePriority) => void;
}): React.JSX.Element {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        disabled={disabled}
        render={
          <Button
            type="button" variant="ghost" shape="square"
            aria-label={ariaLabel}
            title={ariaLabel}
            onClick={(e) => e.stopPropagation()}
            className={triggerClassName}
          />
        }
      >
        {children}
      </DropdownMenuTrigger>
      <DropdownMenuContent align={align} className="w-36 flat-overlay">
        {ISSUE_PRIORITY_ORDER.map((p) => (
          <DropdownMenuItem
            key={p}
            onClick={() => {
              if (p !== value) onSelect(p);
            }}
            className="text-caption"
          >
            <PriorityBars priority={p} />
            <span>{ISSUE_PRIORITY_LABEL[p]}</span>
            {p === value && <Check className="ml-auto size-3 text-muted-foreground-2" />}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function AssigneePicker({
  value,
  bot,
  crew,
  crewLoading,
  onSelect,
  children,
  triggerClassName,
  ariaLabel,
  disabled,
  align = "start",
}: PickerTriggerProps & {
  /** Assigned thread id (the bot id when the bot itself owns it); null/undefined = none. */
  value: string | null | undefined;
  bot: BotIdentity | null;
  crew: readonly Thread[];
  crewLoading?: boolean;
  onSelect: (threadId: string | null) => void;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const q = query.trim().toLowerCase();
  const members = React.useMemo(
    () =>
      crew.filter(
        (t) =>
          t.id !== bot?.id &&
          (!q ||
            (t.title || "").toLowerCase().includes(q) ||
            (t.code || "").toLowerCase().includes(q)),
      ),
    [crew, bot?.id, q],
  );
  const showBot = bot && (!q || bot.name.toLowerCase().includes(q));

  const pick = (id: string | null) => {
    setOpen(false);
    setQuery("");
    if (id !== (value ?? null)) onSelect(id);
  };

  const rowClass =
    "flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-caption text-foreground/90 transition-colors hover:bg-popover-hover hover:text-foreground";

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setQuery("");
      }}
    >
      <PopoverTrigger
        disabled={disabled}
        render={
          <Button
            type="button" variant="ghost" shape="square"
            aria-label={ariaLabel}
            title={ariaLabel}
            onClick={(e) => e.stopPropagation()}
            className={triggerClassName}
          />
        }
      >
        {children}
      </PopoverTrigger>
      <PopoverContent align={align} className="w-[min(17rem,calc(100vw-1.5rem))] gap-0 p-0 flat-overlay">
        <div className="flex items-center gap-1.5 border-b-[0.5px] border-border-1 px-2.5">
          <Search className="size-3.5 shrink-0 text-muted-foreground-3" />
          <Input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Assign to…"
            aria-label="Search assignees"
            className="h-9 min-w-0 flex-1 bg-transparent text-caption outline-none placeholder:text-muted-foreground-3"
          />
        </div>
        <div className="max-h-64 overflow-y-auto p-1">
          {!q && (
            <Button type="button" variant="ghost" shape="square" onClick={() => pick(null)} className={rowClass}>
              <span className="inline-grid size-3.5 shrink-0 place-items-center rounded-full border-[0.5px] border-dashed border-border-3" />
              <span className="flex-1 text-muted-foreground-1">No assignee</span>
              {!value && <Check className="size-3 text-muted-foreground-2" />}
            </Button>
          )}
          {showBot && bot && (
            <Button type="button" variant="ghost" shape="square" onClick={() => pick(bot.id)} className={rowClass}>
              <BotAvatar bot={bot} size={14} />
              <span className="min-w-0 flex-1 truncate">{bot.name}</span>
              <span className="shrink-0 text-micro text-muted-foreground-3">Captain</span>
              {value === bot.id && <Check className="size-3 text-muted-foreground-2" />}
            </Button>
          )}
          {crewLoading ? (
            <div className="flex flex-col gap-1.5 p-1.5" aria-hidden="true">
              <Skeleton className="h-5 w-full rounded-md" />
              <Skeleton className="h-5 w-4/5 rounded-md" />
            </div>
          ) : (
            members.map((t) => (
              <Button key={t.id} type="button" variant="ghost" shape="square" onClick={() => pick(t.id)} className={rowClass}>
                <ThreadChip id={t.id} status={t.status} code={t.code} title={t.title} size={14} />
                {t.code && (
                  <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground-2 tabular-nums">
                    {t.code}
                  </span>
                )}
                <span className="min-w-0 flex-1 truncate">{t.title || "Untitled thread"}</span>
                {value === t.id && <Check className="size-3 text-muted-foreground-2" />}
              </Button>
            ))
          )}
          {!crewLoading && members.length === 0 && !showBot && (
            <p className="px-2 py-2.5 text-micro text-muted-foreground-3">No matches</p>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}

export function DuePicker({
  value,
  onChange,
  children,
  triggerClassName,
  ariaLabel,
  disabled,
  align = "start",
}: PickerTriggerProps & {
  /** YYYY-MM-DD or "". */
  value: string;
  onChange: (next: string | null) => void;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [draft, setDraft] = React.useState(value);
  React.useEffect(() => {
    if (open) setDraft(value);
  }, [open, value]);

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        disabled={disabled}
        render={
          <Button
            type="button" variant="ghost" shape="square"
            aria-label={ariaLabel}
            title={ariaLabel}
            onClick={(e) => e.stopPropagation()}
            className={triggerClassName}
          />
        }
      >
        {children}
      </PopoverTrigger>
      <PopoverContent align={align} className="w-60 gap-2 p-2.5 flat-overlay">
        <span className="flex items-center gap-1.5 text-caption font-medium text-foreground">
          <CalendarDays className="size-3.5 text-muted-foreground-2" />
          Due date
        </span>
        <Input
          type="date"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && draft) {
              e.preventDefault();
              onChange(draft);
              setOpen(false);
            }
          }}
          aria-label="Due date"
          className="h-8 w-full rounded-md border-[0.5px] border-border-2 bg-card px-2 text-caption text-foreground tabular-nums outline-none focus-visible:border-border-3"
        />
        <div className="flex items-center justify-between gap-1.5">
          <Button
            type="button" variant="ghost" shape="square"
            disabled={!value}
            onClick={() => {
              onChange(null);
              setOpen(false);
            }}
            className="inline-flex h-6 cursor-pointer items-center rounded-md px-1.5 text-micro text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground disabled:cursor-not-allowed disabled:opacity-50"
          >
            Clear
          </Button>
          <Button
            type="button" variant="secondary" shape="square"
            disabled={!draft || draft === value}
            onClick={() => {
              onChange(draft);
              setOpen(false);
            }}
            className="h-6 px-2 text-micro"
          >
            Set date
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}

export function LabelsEditor({
  labels,
  onChange,
  children,
  triggerClassName,
  ariaLabel,
  disabled,
  align = "start",
}: PickerTriggerProps & {
  labels: readonly string[];
  onChange: (next: string[]) => void;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [draft, setDraft] = React.useState("");

  const add = () => {
    const clean = draft.trim();
    if (!clean) return;
    setDraft("");
    if (labels.some((l) => l.toLowerCase() === clean.toLowerCase())) return;
    onChange([...labels, clean]);
  };

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setDraft("");
      }}
    >
      <PopoverTrigger
        disabled={disabled}
        render={
          <Button
            type="button" variant="ghost" shape="square"
            aria-label={ariaLabel}
            title={ariaLabel}
            onClick={(e) => e.stopPropagation()}
            className={triggerClassName}
          />
        }
      >
        {children}
      </PopoverTrigger>
      <PopoverContent align={align} className="w-64 gap-2 p-2.5 flat-overlay">
        <span className="flex items-center gap-1.5 text-caption font-medium text-foreground">
          <Tag className="size-3.5 text-muted-foreground-2" />
          Labels
        </span>
        {labels.length > 0 ? (
          <div className="flex flex-wrap gap-1">
            {labels.map((label) => (
              <span
                key={label}
                className="inline-flex h-5 items-center gap-0.5 rounded-full border-[0.5px] border-border-2 bg-secondary/60 pr-0.5 pl-2 text-micro text-foreground/90"
              >
                {label}
                <IconButton
                  type="button"
                  label={`Remove ${label}`} size="icon-xs"
                  onClick={() => onChange(labels.filter((l) => l !== label))}
                  className="inline-grid size-4 cursor-pointer place-items-center rounded-full text-muted-foreground-3 hover:bg-secondary hover:text-foreground"
                >
                  <X className="size-2.5" />
                </IconButton>
              </span>
            ))}
          </div>
        ) : (
          <p className="text-micro text-muted-foreground-3">No labels yet.</p>
        )}
        <Input
          autoFocus
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              add();
            }
          }}
          placeholder="Add a label and press Enter"
          aria-label="New label"
          className="h-8 w-full rounded-md border-[0.5px] border-border-2 bg-card px-2 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
        />
      </PopoverContent>
    </Popover>
  );
}

/** Rotating chevron for inline expanders. */
export function ExpandChevron({ open, className }: { open: boolean; className?: string }) {
  return (
    <ChevronRight
      aria-hidden="true"
      className={cn(
        "size-3 shrink-0 transition-transform duration-150",
        open && "rotate-90",
        className,
      )}
    />
  );
}
