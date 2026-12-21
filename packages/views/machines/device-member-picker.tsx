/**
 * "Specific people" for a shared device (TON-331): a compact search field over hairline member
 * rows, each a whole-row toggle (avatar, name, email, Invited pill). Rendered as rows inside a
 * divided card, so the caller owns the card.
 */
import * as React from "react";
import { Plus, Search, X } from "lucide-react";
import { useAuthMe, useWorkspaceMembers } from "@ton618/core";
import { Button, Input, Pill, Pressable, Skeleton, cn } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";

export function DeviceMemberPicker({
  ids,
  onChange,
  fit = false,
}: {
  ids: string[];
  onChange: (ids: string[]) => void;
  /** Shrink inside a height-capped flex parent; only the member rows scroll. */
  fit?: boolean;
}): React.JSX.Element {
  const { data: me } = useAuthMe();
  const members = useWorkspaceMembers(me?.activeWorkspaceId || me?.workspaceId);
  const [search, setSearch] = React.useState("");
  const query = search.trim().toLowerCase();
  const selected = new Set(ids);
  const rows = (members.data ?? [])
    .filter(
      (m) =>
        (m.role === "member" || selected.has(m.userId)) &&
        (!query || [m.name, m.email].some((field) => field.toLowerCase().includes(query))),
    )
    .sort((a, b) => Number(selected.has(b.userId)) - Number(selected.has(a.userId)));
  return (
    <div data-slot="device-member-picker" className={cn("flex min-w-0 flex-col", fit && "min-h-0")}>
      <div className="relative shrink-0 px-3 pt-3 pb-2">
        <Search className="pointer-events-none absolute top-[21px] left-[22px] size-3.5 text-muted-foreground-2" />
        <Input
          type="search"
          aria-label="Search workspace members"
          placeholder="Search by name or email"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          className="h-8 border-border-1 bg-secondary/40 pl-8 text-caption shadow-none dark:bg-secondary/50"
        />
      </div>
      <div
        data-slot="device-member-list"
        className={cn("max-h-[264px] overflow-y-auto overscroll-contain px-1.5 pb-1.5", fit && "min-h-11")}
      >
        {members.isLoading ? (
          <div className="flex h-11 items-center gap-2.5 px-2.5">
            <Skeleton className="size-6 rounded-full" />
            <Skeleton className="h-3.5 w-32" />
          </div>
        ) : members.isError ? (
          <Button variant="ghost" size="sm" className="mx-1 my-1" onClick={() => void members.refetch()}>
            Retry loading members
          </Button>
        ) : rows.length === 0 ? (
          <p className="px-2.5 py-3 text-caption text-muted-foreground-2">
            {query ? "No matches" : "No other members to invite"}
          </p>
        ) : (
          rows.map((m) => {
            const included = selected.has(m.userId);
            const name = m.name || m.email;
            return (
              <Pressable
                key={m.userId}
                aria-label={`${included ? "Remove" : "Add"} ${name}`}
                onClick={() => {
                  onChange(included ? ids.filter((id) => id !== m.userId) : [...ids, m.userId]);
                  if (!included) setSearch("");
                }}
                className="group/member flex h-11 w-full min-w-0 items-center gap-2.5 rounded-[6px] px-2.5 text-left transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-hover"
              >
                <PersonAvatar size={24} url={m.avatarUrl} seed={m.userId} />
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-label text-foreground">{name}</span>
                  {m.name && m.email && (
                    <span className="truncate text-micro text-muted-foreground-2">{m.email}</span>
                  )}
                </span>
                {included && <Pill tone="outline">Invited</Pill>}
                <span
                  aria-hidden
                  className={cn(
                    "flex size-6 shrink-0 items-center justify-center rounded-[6px] transition-colors duration-100",
                    included
                      ? "text-muted-foreground-2 group-hover/member:bg-secondary group-hover/member:text-foreground"
                      : "text-muted-foreground-3 group-hover/member:bg-secondary group-hover/member:text-foreground",
                  )}
                >
                  {included ? <X className="size-3.5" /> : <Plus className="size-3.5" />}
                </span>
              </Pressable>
            );
          })
        )}
      </div>
      <p className="shrink-0 border-t-[0.5px] border-border-1 px-4 py-2.5 text-caption text-muted-foreground-2">
        Workspace owners and admins always have access.
      </p>
    </div>
  );
}
