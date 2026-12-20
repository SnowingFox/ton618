import * as React from "react";
import type { WorkspaceMember } from "@ton618/core";
import { Command, CommandInput, CommandItem, CommandList } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";

/**
 * Searchable list of workspace members with a check on the picked ones (TON-228 / TON-240):
 * used inside Popovers by New Workstream and the People dialog. Built on `@ton618/ui` Command
 * primitives (CommandItem carries the selection checkmark via `data-checked`) so it supports
 * search typing + keyboard navigation inside a Popover without raw `<button>` elements.
 */
export function MemberSearchList({
  members,
  picked,
  onToggle,
  emptyHint = "Nobody else is in this workspace yet. Invite people from Settings › Members.",
}: {
  members: readonly WorkspaceMember[];
  picked: ReadonlySet<string>;
  onToggle: (userId: string) => void;
  emptyHint?: string;
}): React.JSX.Element {
  const [query, setQuery] = React.useState("");
  const q = query.trim().toLowerCase();
  const matches = members.filter(
    (m) => !q || (m.name ?? "").toLowerCase().includes(q) || (m.email ?? "").toLowerCase().includes(q),
  );
  return (
    <Command shouldFilter={false} className="gap-1 bg-transparent p-0">
      <CommandInput
        autoFocus
        value={query}
        onValueChange={setQuery}
        placeholder="Search people in this workspace"
        aria-label="Search people"
      />
      <CommandList className="max-h-64 p-0.5">
        {matches.length === 0 ? (
          <p className="px-2 py-3 text-micro text-muted-foreground-3">
            {members.length === 0 ? emptyHint : "No one matches."}
          </p>
        ) : (
          matches.map((m) => {
            const checked = picked.has(m.userId);
            return (
              <CommandItem
                key={m.userId}
                value={m.userId}
                aria-checked={checked}
                data-checked={checked ? "true" : undefined}
                onSelect={() => onToggle(m.userId)}
                className="h-9 cursor-pointer"
              >
                <PersonAvatar url={m.avatarUrl} seed={m.userId} size={20} />
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-caption text-foreground">{m.name || m.email}</span>
                  <span className="truncate text-[11px] text-muted-foreground-3">{m.email}</span>
                </span>
              </CommandItem>
            );
          })
        )}
      </CommandList>
    </Command>
  );
}

/** Overlapping faces of a few people (owner first), with a "+n" when there are more. */
export function FaceStack({
  people,
  max = 4,
  size = 18,
  ringClass = "ring-card",
}: {
  people: readonly { userId: string; name?: string; avatarUrl?: string }[];
  max?: number;
  size?: number;
  ringClass?: string;
}): React.JSX.Element | null {
  if (people.length === 0) return null;
  const shown = people.slice(0, max);
  const extra = people.length - shown.length;
  return (
    <span className="flex shrink-0 items-center" title={people.map((p) => p.name).filter(Boolean).join(", ")}>
      {shown.map((p, i) => (
        <PersonAvatar
          key={p.userId}
          url={p.avatarUrl}
          seed={p.userId}
          size={size}
          className={i > 0 ? `-ml-1.5 ring-[1.5px] ${ringClass}` : `ring-[1.5px] ${ringClass}`}
        />
      ))}
      {extra > 0 && <span className="ml-1 text-micro text-muted-foreground-3 tabular-nums">+{extra}</span>}
    </span>
  );
}
