import * as React from "react";
import { Check, ChevronDown, Laptop } from "lucide-react";
import type { ExecutionTarget } from "@ton618/core";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, Pressable, cn } from "@ton618/ui";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind } from "../devboxes/devbox-utils";
import { StatusDot } from "./new-project-palette";

/** The computer that New project works with: its name, whether it can be reached, and the others. */
export function ComputerMenu({ computer, computers, offline, disabled, onlyOnline, isShared, onChange }: {
  /** Missing: the person has to choose. */
  computer?: ExecutionTarget;
  computers: readonly ExecutionTarget[];
  offline: boolean;
  disabled?: boolean;
  /** One that is offline can't be chosen. */
  onlyOnline?: boolean;
  /** Somebody else's, or the workspace's: the list says so. */
  isShared?: (computer: ExecutionTarget) => boolean;
  onChange: (id: string) => void;
}): React.JSX.Element {
  const others = computers.length > 1 || !computer;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger render={<Pressable aria-label="Computer" disabled={disabled} className={cn("inline-flex h-7 max-w-[60%] shrink-0 items-center gap-2 rounded-md px-1.5 text-label outline-none hover:bg-secondary focus-visible:bg-secondary", offline ? "text-muted-foreground-3" : "text-foreground")} />}>
        {computer ? <DevboxKindIcon kind={getDevboxKind(computer)} className="size-4 shrink-0 text-muted-foreground-2" /> : <Laptop className="size-4 shrink-0 text-muted-foreground-2" />}
        <span className="truncate">{computer?.name ?? "Choose a computer"}</span>
        {computer && <StatusDot online={!offline} />}
        {computer && offline && <span className="text-caption">Offline</span>}
        {others && <ChevronDown className="size-3.5 shrink-0 text-muted-foreground-3" />}
      </DropdownMenuTrigger>
      {others && (
        <DropdownMenuContent align="start" className="min-w-56 flat-overlay">
          {computers.map((c) => (
            <DropdownMenuItem key={c.id} disabled={onlyOnline && c.status !== "online"} onClick={() => onChange(c.id)}>
              <DevboxKindIcon kind={getDevboxKind(c)} />
              <span className="min-w-0 flex-1 truncate">{c.name}</span>
              {isShared?.(c) && <span className="text-caption text-muted-foreground-3">Shared</span>}
              {c.status === "online" ? <StatusDot online /> : <span className="text-caption text-muted-foreground-3">Offline</span>}
              <Check className={cn("size-3.5", c.id !== computer?.id && "opacity-0")} />
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      )}
    </DropdownMenu>
  );
}
