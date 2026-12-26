import * as React from "react";
import { Check, ChevronDown, Cloud, Container, FileDiff, GitBranch, Laptop, Lock, MonitorSmartphone, Server } from "lucide-react";
import type { ExecutionTarget } from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Pressable,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import type { LocalWorkOffer } from "../cloud/local-work-offer";
import { useLongPress } from "../common/use-long-press";
import { isAway } from "../devboxes/devbox-utils";

// Where a new thread or workstream runs: the same chip and the same menu on Home, in New thread and in New workstream
// (TON-533). States are a dot or a word, never a sentence.

export const IN_CLOUD = "cloud";

export interface MenuComputer {
  value: string;
  name: string;
  kind: ExecutionTarget["kind"];
  status?: ExecutionTarget["status"];
  /** Away right now: nothing can start there. */
  away?: boolean;
}

export function menuComputer(target: ExecutionTarget, value = target.id): MenuComputer {
  return { value, name: target.name, kind: target.kind, status: target.status, away: isAway(target) };
}

function ComputerIcon({ kind, className }: { kind: MenuComputer["kind"]; className?: string }): React.JSX.Element {
  const Icon = kind === "ssh" ? Server : kind === "docker" ? Container : Laptop;
  return <Icon aria-hidden="true" className={cn("size-3.5 shrink-0", className)} />;
}

function OnlineDot({ status }: { status?: MenuComputer["status"] }): React.JSX.Element | null {
  if (status !== "online" && status !== "offline" && status !== "error") return null;
  const color = status === "online" ? "bg-success" : status === "error" ? "bg-destructive" : "bg-muted-foreground-3";
  return <span data-slot="target-status-dot" role="img" aria-label={status} className={cn("size-1.5 shrink-0 rounded-full", color)} />;
}

export interface MachineMenuProps {
  /** The trigger's data-slot. */
  slot: string;
  /** IN_CLOUD or a computer's value. Undefined: there is none. */
  value: string | undefined;
  /** What the place depends on isn't there yet. */
  loading?: boolean;
  /** The server has Cloud. */
  cloud: boolean;
  computers: readonly MenuComputer[];
  /** The project runs on this one computer only (staysOnComputer): it is shown, and there is no menu. */
  fixed?: boolean;
  /** Why there is no computer to run on. */
  problem?: string;
  /** The branch a cloud thread starts from. Undefined: the project has no code on a Git host. */
  branch?: string;
  localWork: LocalWorkOffer;
  onPick: (value: string) => void;
  onAddDevice?: () => void;
  align?: "start" | "end";
  className?: string;
}

export function MachineMenu(props: MachineMenuProps): React.JSX.Element {
  const { slot, value, loading, cloud, computers, fixed, problem, branch, localWork, onPick, onAddDevice, align = "start", className } = props;
  const [open, setOpen] = React.useState(false);
  const onCloud = value === IN_CLOUD;
  const computer = onCloud ? undefined : computers.find((c) => c.value === value);
  const offline = Boolean(computer?.away);
  const chip = cn(
    "inline-flex h-7 min-w-0 items-center gap-1.5 rounded-md px-2 text-caption font-medium text-foreground/90",
    (offline || (!loading && !onCloud && !computer)) && "text-muted-foreground-3",
    className,
  );
  const label = loading ? (
    <>
      <Cloud aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" />
      <Skeleton className="h-3.5 w-14" />
    </>
  ) : onCloud ? (
    <>
      <Cloud aria-hidden="true" className="size-3.5 shrink-0" />
      <span className="truncate">Cloud{localWork.on ? ` + ${localWork.view?.count ?? "local"}` : ""}</span>
    </>
  ) : computer ? (
    <>
      <ComputerIcon kind={computer.kind} />
      <span className="truncate">{computer.name}</span>
      <OnlineDot status={computer.status} />
      {offline && <span className="shrink-0">Offline</span>}
    </>
  ) : (
    <>
      <ComputerIcon kind="local" />
      <span className="truncate">No computer</span>
    </>
  );

  if (fixed) {
    return (
      <span data-slot={slot} data-fixed="" title={problem} className={chip}>
        {label}
      </span>
    );
  }
  const row = (text: React.ReactNode, end?: React.ReactNode, checked = false) => (
    <>
      <span className="flex min-w-0 flex-1 items-center gap-2 text-foreground">{text}</span>
      {end}
      {checked && <Check aria-label="Selected" className="size-3.5 shrink-0 text-foreground" />}
    </>
  );
  const hasCheckout = onCloud && Boolean(branch || localWork.view);
  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger
        render={
          <Pressable
            type="button"
            data-slot={slot}
            className={cn(chip, "cursor-pointer transition-colors outline-none hover:bg-secondary data-[popup-open]:bg-secondary", !offline && "hover:text-foreground")}
          />
        }
      >
        {label}
        <ChevronDown aria-hidden="true" className="size-3 shrink-0 text-muted-foreground-2" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align={align} data-slot="machine-menu" className="w-60">
        {cloud && (
          <DropdownMenuItem data-slot="cloud-place" onClick={() => onPick(IN_CLOUD)}>
            <Cloud aria-hidden="true" className="size-3.5 shrink-0" />
            {row("Cloud", null, onCloud)}
          </DropdownMenuItem>
        )}
        {computers.map((c) => (
          <DropdownMenuItem key={c.value} data-slot="computer-place" disabled={c.away} onClick={() => onPick(c.value)}>
            <ComputerIcon kind={c.kind} />
            {row(
              <>
                <span className="truncate">{c.name}</span>
                {!c.away && <OnlineDot status={c.status} />}
              </>,
              c.away && <span className="shrink-0">Offline</span>,
              c.value === value,
            )}
          </DropdownMenuItem>
        ))}
        {computers.length === 0 && onAddDevice && (
          <DropdownMenuItem data-slot="add-device-entry" onClick={onAddDevice}>
            <MonitorSmartphone aria-hidden="true" className="size-3.5 shrink-0" />
            {row("Add a device")}
          </DropdownMenuItem>
        )}
        {hasCheckout && (
          <>
            <DropdownMenuSeparator />
            {branch && (
              <DropdownMenuItem data-slot="latest-branch" onClick={() => localWork.setOn(false)}>
                <GitBranch aria-hidden="true" className="size-3.5 shrink-0" />
                {row(<span className="truncate">Latest {branch}</span>, null, !localWork.on)}
              </DropdownMenuItem>
            )}
            {/* Without a branch there is nothing else to choose: a second click takes it back. */}
            <LocalChangesItem offer={localWork} onPick={() => localWork.setOn(branch ? true : !localWork.on)} onEscape={() => setOpen(false)} />
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** What comes along and what stays is in its tooltip, on a touch screen after a long press. */
function LocalChangesItem({ offer, onPick, onEscape }: { offer: LocalWorkOffer; onPick: () => void; onEscape: () => void }): React.JSX.Element | null {
  const id = React.useId();
  const [open, setOpen] = React.useState(false);
  const longPress = useLongPress(() => setOpen(true));
  const { view, on } = offer;
  if (!view) return null;
  const facts = [
    [`From ${view.device}`, view.comes],
    ["Stays there", view.stays],
  ] as const;
  return (
    <Tooltip
      open={open}
      onOpenChange={(next, { reason }) => {
        setOpen(next);
        if (!next && reason === "escape-key") onEscape(); // one Escape closes the menu, not only the tooltip
      }}
    >
      <TooltipTrigger
        render={
          <DropdownMenuItem
            data-slot="local-work"
            aria-describedby={id}
            {...longPress.props}
            onClick={(event) => {
              if (longPress.endedByClick()) event.preventBaseUIHandler(); // the menu stays open to read it
              else onPick();
            }}
          />
        }
      >
        <FileDiff aria-hidden="true" className="size-3.5 shrink-0" />
        <span className="flex-1 truncate text-foreground">With local changes</span>
        {view.count !== undefined && <span className="shrink-0 text-muted-foreground-2 tabular-nums">{view.count}</span>}
        {on && <Check aria-label="Selected" className="size-3.5 shrink-0 text-foreground" />}
        <span id={id} hidden>
          {facts.map(([label, text]) => `${label}: ${text}.`).join(" ")}
        </span>
      </TooltipTrigger>
      <TooltipContent side="bottom" align="start" data-slot="local-work-details" className="flex max-w-60 flex-col items-start gap-1.5 text-left">
        {facts.map(([label, text]) => (
          <span key={label} className="flex min-w-0 flex-col">
            <span className="opacity-65">{label}</span>
            <span className="break-words">{text}</span>
          </span>
        ))}
      </TooltipContent>
    </Tooltip>
  );
}

/** Beside a project that only its person sees: no choice and no sentence. */
export function OnlyYouLock({ className }: { className?: string }): React.JSX.Element {
  return (
    <span data-slot="only-you" role="img" aria-label="Only you see it" title="Only you see it" className={cn("inline-flex h-7 items-center px-2 text-muted-foreground-2", className)}>
      <Lock aria-hidden="true" className="size-3.5 shrink-0" />
    </span>
  );
}
