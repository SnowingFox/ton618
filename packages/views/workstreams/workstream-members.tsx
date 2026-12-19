import {
  Input, Button } from "@ton618/ui";
import * as React from "react";
import { Check, Search } from "lucide-react";
import type { WorkspaceMember } from "@ton618/core";
import { PersonAvatar } from "../automations/person-avatar";

/**
 * Searchable list of workspace members with a check on the picked ones (TON-228): used by the
 * New Workstream dialog and by Invite on the People card.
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
    <div className="flex flex-col gap-1">
      <div className="flex h-8 items-center gap-1.5 rounded-md px-2">
        <Search className="size-3.5 text-muted-foreground-3" aria-hidden="true" />
        <Input
          autoFocus
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Search people in this workspace"
          aria-label="Search people"
          className="min-w-0 flex-1 bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-3"
        />
      </div>
      <div className="flex max-h-64 flex-col overflow-y-auto">
        {matches.length === 0 ? (
          <p className="px-2 py-3 text-micro text-muted-foreground-3">{members.length === 0 ? emptyHint : "No one matches."}</p>
        ) : (
          matches.map((m) => (
            <Button variant="ghost"
              key={m.userId}
              type="button"
              role="menuitemcheckbox"
              aria-checked={picked.has(m.userId)}
              onClick={() => onToggle(m.userId)}
              className="flex h-9 cursor-pointer items-center gap-2 rounded-md px-2 text-left outline-none transition-colors duration-100 hover:bg-secondary focus-visible:bg-secondary"
            >
              <PersonAvatar url={m.avatarUrl} seed={m.userId} size={20} />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="truncate text-caption text-foreground">{m.name || m.email}</span>
                <span className="truncate text-[11px] text-muted-foreground-3">{m.email}</span>
              </span>
              {picked.has(m.userId) && <Check className="size-3.5 text-foreground" aria-hidden="true" />}
            </Button>
          ))
        )}
      </div>
    </div>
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
