import * as React from "react";
import { Check, Plus, X } from "lucide-react";
import {
  useAuthMe,
  useUpdateConnector,
  useWorkspaceMembers,
  useWorkspaceStore,
  type Connector,
  type LarkAccessPolicy,
  type WorkspaceMember,
} from "@ton618/core";
import {
  Pressable, Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Input,
  SegmentedControl,
  SegmentedControlItem,
  Skeleton,
  Switch,
  cn,
  toast,
} from "@ton618/ui";
import { effectiveLarkAccess, larkRegionLabel, parseLarkGroupIds } from "./lark-integration-model";

/**
 * Who can use a captain's Feishu/Lark bot (TON-90). Restrained on purpose: one row for the
 * audience (linked workspace members, or only listed people and groups), one for group chats.
 * The server checks every message against this, after the sender's account link and workspace
 * membership. People who can't manage the connection see it read-only.
 */
export function LarkAccessSection({
  connector: c,
  compact = false,
}: {
  connector: Connector;
  /** Flush layout for flat borderless drawers (no outer card padding). */
  compact?: boolean;
}): React.JSX.Element {
  const update = useUpdateConnector();
  const access = effectiveLarkAccess(c);
  const canManage = c.canManage !== false;
  const cloud = larkRegionLabel(c.lark?.domain);

  const save = (patch: Partial<LarkAccessPolicy>, done?: string) =>
    update.mutate(
      { id: c.id, patch: { lark: { access: { ...access, ...patch } } } },
      {
        onSuccess: () => done && toast.success(done),
        onError: (err) => toast.error(err.message),
      },
    );

  const rowClass = compact
    ? "flex items-center justify-between gap-3 py-1.5"
    : "flex items-center justify-between gap-4 px-4 py-3";

  return (
    <div data-slot="lark-access" className={cn("flex flex-col", compact && "gap-1")}>
      <div className={rowClass}>
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className={cn("font-medium text-foreground", compact ? "text-[12.5px]" : "text-label")}>
            Who can use it
          </span>
          <span className="text-caption text-muted-foreground-2">
            {access.mode === "members"
              ? "Linked workspace members."
              : "Only listed people and groups."}
          </span>
        </div>
        <SegmentedControl aria-label="Who can use it">
          {(
            [
              { id: "members", label: "Members" },
              { id: "allowlist", label: "Only some" },
            ] as const
          ).map((o) => (
            <SegmentedControlItem
              key={o.id}
              size="sm"
              active={access.mode === o.id}
              disabled={!canManage || update.isPending}
              onClick={() => access.mode !== o.id && save({ mode: o.id })}
            >
              {o.label}
            </SegmentedControlItem>
          ))}
        </SegmentedControl>
      </div>

      {access.mode === "allowlist" && (
        <div className={compact ? "-mx-4" : undefined}>
          <AllowList access={access} canManage={canManage} pending={update.isPending} cloud={cloud} onSave={save} />
        </div>
      )}

      <div className={rowClass}>
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className={cn("font-medium text-foreground", compact ? "text-[12.5px]" : "text-label")}>
            Group chats
          </span>
          <span className="text-caption text-muted-foreground-2">
            {access.groupChats ? "Answers when @-mentioned in a group." : "Direct messages only."}
          </span>
        </div>
        <Switch
          aria-label="Answer in group chats"
          checked={access.groupChats}
          disabled={!canManage || update.isPending}
          onCheckedChange={(v) => save({ groupChats: Boolean(v) })}
        />
      </div>

      {!canManage && (
        <p className={cn("text-caption text-muted-foreground-3", compact ? "pt-1" : "px-4 pb-3")}>
          Workspace owners and admins, or this captain’s owner, can change this.
        </p>
      )}
    </div>
  );
}

function AllowList({
  access,
  canManage,
  pending,
  cloud,
  onSave,
}: {
  access: Required<LarkAccessPolicy>;
  canManage: boolean;
  pending: boolean;
  cloud: string;
  onSave: (patch: Partial<LarkAccessPolicy>, done?: string) => void;
}): React.JSX.Element {
  const me = useAuthMe();
  const activeWorkspaceId = useWorkspaceStore((s) => s.activeWorkspaceId);
  const workspaceId = activeWorkspaceId || me.data?.activeWorkspaceId || me.data?.workspaceId || undefined;
  const members = useWorkspaceMembers(workspaceId, { staleTime: 60_000 });
  const byId = new Map((members.data ?? []).map((m) => [m.userId, m]));
  const candidates = (members.data ?? []).filter((m) => !access.people.includes(m.userId));
  const [groupText, setGroupText] = React.useState("");
  const disabled = !canManage || pending;

  const addGroups = () => {
    const { ids, invalid } = parseLarkGroupIds(groupText);
    if (invalid.length) {
      toast.error(`Not a chat id: ${invalid.join(", ")}. Chat ids start with oc_.`);
      return;
    }
    const next = [...access.groups, ...ids.filter((id) => !access.groups.includes(id))];
    if (next.length === access.groups.length) return;
    onSave({ groups: next });
    setGroupText("");
  };

  return (
    <div data-slot="lark-access-allowlist" className="flex flex-col gap-3 px-4 pt-1 pb-3">
      <div className="flex flex-col gap-1.5">
        <span className="text-micro font-medium text-muted-foreground-2">People</span>
        {members.isLoading ? (
          <Skeleton className="h-6 w-48 rounded-md" />
        ) : (
          <div className="flex flex-wrap items-center gap-1">
            {access.people.map((id) => (
              <Token
                key={id}
                label={memberLabel(byId.get(id)) || "Former member"}
                disabled={disabled}
                onRemove={() => onSave({ people: access.people.filter((p) => p !== id) })}
              />
            ))}
            {canManage && (
              <DropdownMenu>
                <DropdownMenuTrigger
                  disabled={disabled || candidates.length === 0}
                  className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-caption text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/60 hover:text-foreground focus-visible:ring-1 focus-visible:ring-border-3 disabled:cursor-default disabled:opacity-50"
                >
                  <Plus className="size-3" />
                  Add person
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="max-h-64 w-56 overflow-y-auto flat-overlay">
                  {candidates.map((m) => (
                    <DropdownMenuItem key={m.userId} onClick={() => onSave({ people: [...access.people, m.userId] })}>
                      <span className="min-w-0 flex-1 truncate">{memberLabel(m)}</span>
                      {m.email && <span className="truncate text-micro text-muted-foreground-3">{m.email}</span>}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
            {access.people.length === 0 && !canManage && <span className="text-caption text-muted-foreground-3">Nobody</span>}
          </div>
        )}
      </div>

      <div className="flex flex-col gap-1.5">
        <span className="text-micro font-medium text-muted-foreground-2">Groups</span>
        {access.groups.length > 0 && (
          <div className="flex flex-wrap items-center gap-1">
            {access.groups.map((id) => (
              <Token
                key={id}
                mono
                label={id}
                disabled={disabled}
                onRemove={() => onSave({ groups: access.groups.filter((g) => g !== id) })}
              />
            ))}
          </div>
        )}
        {canManage && (
          <form
            className="flex items-center gap-1.5"
            onSubmit={(e) => {
              e.preventDefault();
              addGroups();
            }}
          >
            <Input
              aria-label="Group chat id"
              value={groupText}
              onChange={(e) => setGroupText(e.target.value)}
              placeholder="oc_… chat id"
              className="h-7 max-w-64 font-mono text-caption"
              disabled={disabled}
            />
            <Button type="submit" size="xs" variant="ghost" disabled={disabled || !groupText.trim()}>
              <Check className="size-3" />
              Add
            </Button>
          </form>
        )}
        <p className="text-micro text-muted-foreground-3">
          Anyone in a listed {cloud} group can @-mention the bot there, once they have linked their account.
        </p>
      </div>
    </div>
  );
}

function memberLabel(m: WorkspaceMember | undefined): string {
  if (!m) return "";
  return m.name?.trim() || m.email?.split("@")[0] || "Member";
}

function Token({
  label,
  mono,
  disabled,
  onRemove,
}: {
  label: string;
  mono?: boolean;
  disabled?: boolean;
  onRemove: () => void;
}): React.JSX.Element {
  return (
    <span
      className={cn(
        "inline-flex h-6 max-w-56 items-center gap-1 rounded-md bg-secondary pr-0.5 pl-2 text-caption text-foreground",
        mono && "font-mono text-micro",
      )}
    >
      <span className="truncate">{label}</span>
      {!disabled && (
        <Pressable
          type="button"
          aria-label={`Remove ${label}`}
          onClick={onRemove}
          className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 outline-none hover:bg-secondary-hover hover:text-foreground focus-visible:ring-1 focus-visible:ring-border-3"
        >
          <X className="size-3" />
        </Pressable>
      )}
    </span>
  );
}
