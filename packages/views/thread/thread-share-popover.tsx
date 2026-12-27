import * as React from "react";
import { Check, ChevronDown, Link2, Lock, Plus, Users, X } from "lucide-react";
import {
  isWorkstream,
  useAuthMe,
  useBootstrap,
  useThreadAccess,
  useUpdateThread,
  useWorkspaceMembers,
  useWorkspaceStore,
  type Thread,
  type WorkspaceMember,
} from "@ton618/core";
import { Pressable,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  Skeleton,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { threadRoutePath } from "../navigation";

export interface ThreadSharePopoverProps {
  thread: Thread;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Anchor element (the header `...` button) for positioning the popover. */
  anchor: React.RefObject<HTMLElement | null>;
  /** Focus target when closing; pass `false` when transitioning back to the overflow menu. */
  finalFocus?: boolean | React.RefObject<HTMLElement | null>;
}

type Access = "workspace" | "private";

/**
 * Anchored Share popover opened from the thread header's `...` menu (TON-116, TON-318):
 * general access (Private / Workspace can view), people with edit access, and Copy link.
 * Rendered as a standalone Popover (not inside a DropdownMenuSub) so ThreadSharePanel's
 * AccessPicker and Add people dropdowns open cleanly without nested-menu conflicts.
 */
export function ThreadSharePopover({
  thread,
  open,
  onOpenChange,
  anchor,
  finalFocus,
}: ThreadSharePopoverProps): React.JSX.Element {
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverContent
        anchor={anchor}
        side="bottom"
        align="end"
        sideOffset={6}
        finalFocus={finalFocus}
        data-slot="thread-share-popover"
        className="w-[320px] max-w-[calc(100vw-1.5rem)] gap-0 border border-border-1 bg-popover p-0 ring-0 flat-overlay"
      >
        <ThreadSharePanel thread={thread} />
      </PopoverContent>
    </Popover>
  );
}

/**
 * The Share popover's body: general access, people with edit access, Copy link. Members load
 * when the panel mounts (the popover only mounts it while open).
 */
export function ThreadSharePanel({ thread }: { thread: Thread }): React.JSX.Element {
  const access = useThreadAccess(thread);
  const me = useAuthMe();
  const bootstrap = useBootstrap();
  const activeWorkspaceId = useWorkspaceStore((s) => s.activeWorkspaceId);
  const workspaceId = thread.workspaceId || activeWorkspaceId || me.data?.activeWorkspaceId || me.data?.workspaceId || undefined;
  const members = useWorkspaceMembers(workspaceId, { staleTime: 60_000 });
  const update = useUpdateThread();

  const visibility: Access = thread.visibility === "private" ? "private" : "workspace";
  const editors = thread.editorUserIds ?? [];
  const allowPrivate = bootstrap.data?.workspace?.allowPrivateThreads !== false;
  const canShare = access.canShare;
  const busy = update.isPending;

  const byId = React.useMemo(() => new Map((members.data ?? []).map((m) => [m.userId, m])), [members.data]);
  const creator = thread.createdByUserId ? byId.get(thread.createdByUserId) : undefined;
  const candidates = (members.data ?? []).filter(
    (m) => m.userId !== thread.createdByUserId && !editors.includes(m.userId),
  );

  const save = (patch: { visibility?: Access; editorUserIds?: string[] }, done?: string) =>
    update.mutate(
      { id: thread.id, patch },
      {
        onSuccess: () => done && toast.success(done),
        onError: (err) => toast.error(err.message),
      },
    );

  const handleCopyLink = async () => {
    const path = threadRoutePath(thread);
    const url = typeof window !== "undefined" ? `${window.location.origin}${path}` : path;
    if (await copyText(url)) toast.success("Link copied");
  };

  const Icon = visibility === "private" ? Lock : Users;

  return (
    <div data-slot="thread-share-panel" className="flex flex-col">
        {/* General access */}
        <div className="flex flex-col gap-1.5 px-3.5 pt-3 pb-3">
          <span className="text-micro font-medium text-muted-foreground-2">General access</span>
          <div className="flex items-center gap-2.5">
            <span className="inline-flex size-7 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">
              <Icon className="size-3.5" />
            </span>
            <div className="flex min-w-0 flex-1 flex-col">
              <AccessPicker
                value={visibility}
                disabled={!canShare || busy}
                allowPrivate={allowPrivate}
                onChange={(v) => save({ visibility: v }, v === "private" ? "Thread is private" : "Workspace can view")}
              />
              <span className="truncate text-micro text-muted-foreground-3">
                {visibility === "private" ? "Only people below can open it" : "Members can view, not change"}
              </span>
            </div>
          </div>
        </div>

        <div className="h-px bg-border-1" />

        {/* People with edit access */}
        <div className="flex flex-col gap-1 px-3.5 pt-3 pb-2.5" data-slot="thread-share-editors">
          <div className="flex h-6 items-center justify-between">
            <span className="text-micro font-medium text-muted-foreground-2">Can edit</span>
            {canShare && (
              <DropdownMenu>
                <DropdownMenuTrigger
                  disabled={busy || members.isLoading || candidates.length === 0}
                  data-slot="thread-share-add"
                  className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-caption text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/60 hover:text-foreground focus-visible:ring-1 focus-visible:ring-border-3 disabled:cursor-default disabled:opacity-50"
                >
                  <Plus className="size-3" />
                  Add people
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="max-h-64 w-60 overflow-y-auto flat-overlay">
                  {candidates.map((m) => (
                    <DropdownMenuItem
                      key={m.userId}
                      onClick={() => save({ editorUserIds: [...editors, m.userId] }, `${memberLabel(m)} can edit`)}
                    >
                      <MemberAvatar member={m} size="sm" />
                      <span className="min-w-0 flex-1 truncate">{memberLabel(m)}</span>
                      {m.email && <span className="max-w-24 truncate text-micro text-muted-foreground-3">{m.email}</span>}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>

          {members.isLoading ? (
            <div className="flex flex-col">
              <PersonSkeleton />
              {editors.map((id) => (
                <PersonSkeleton key={id} />
              ))}
            </div>
          ) : (
            <ul className="flex flex-col">
              <PersonRow
                member={creator}
                fallback={thread.createdByUserId ? "Former member" : "Workspace"}
                you={Boolean(thread.createdByUserId) && thread.createdByUserId === me.data?.userId}
                note="Owner"
              />
              {editors.map((id) => {
                const m = byId.get(id);
                return (
                  <PersonRow
                    key={id}
                    member={m}
                    fallback="Former member"
                    you={id === me.data?.userId}
                    onRemove={
                      canShare && !busy
                        ? () => save({ editorUserIds: editors.filter((e) => e !== id) }, `${memberLabel(m) || "Member"} can view only`)
                        : undefined
                    }
                  />
                );
              })}
            </ul>
          )}
          {thread.isCaptain && !isWorkstream(thread) && (
            <p data-slot="captain-git-access" className="pt-1 text-micro text-muted-foreground-3">
              People who can message it can work in its project repository with{" "}
              {thread.createdByUserId === me.data?.userId ? "your" : `${memberLabel(creator) || "its owner"}'s`} access.
            </p>
          )}
          {!canShare && (
            <p className="pt-1 text-micro text-muted-foreground-3">Only the owner can change who can edit.</p>
          )}
        </div>

        <div className="h-px bg-border-1" />

        <div className="flex items-center justify-between px-2 py-1.5">
          <Pressable
            type="button"
            onClick={handleCopyLink}
            data-slot="thread-share-copy-link"
            className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-caption text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-border-3"
          >
            <Link2 className="size-3.5" />
            Copy link
          </Pressable>
        </div>
    </div>
  );
}

/** Same footprint as PersonRow so the list never jumps when members arrive. */
function PersonSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden="true" className="flex h-9 items-center gap-2.5">
      <Skeleton className="size-6 rounded-full" />
      <Skeleton className="h-3 w-28 rounded-[3px]" />
    </div>
  );
}

function AccessPicker({
  value,
  disabled,
  allowPrivate,
  onChange,
}: {
  value: Access;
  disabled: boolean;
  allowPrivate: boolean;
  onChange: (v: Access) => void;
}): React.JSX.Element {
  const label = value === "private" ? "Private" : "Workspace can view";
  if (disabled) {
    return <span className="truncate text-label font-medium text-foreground">{label}</span>;
  }
  const options: { id: Access; label: string; hint: string; icon: typeof Lock }[] = [
    { id: "private", label: "Private", hint: "You and editors", icon: Lock },
    { id: "workspace", label: "Workspace can view", hint: "Everyone in the workspace", icon: Users },
  ];
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        data-slot="thread-share-access"
        className="-ml-1 inline-flex w-fit cursor-pointer items-center gap-1 rounded-md px-1 text-label font-medium text-foreground outline-none transition-colors hover:bg-secondary/60 focus-visible:ring-1 focus-visible:ring-border-3"
      >
        {label}
        <ChevronDown className="size-3 text-muted-foreground-2" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-56 flat-overlay">
        {options.map((o) => {
          const unavailable = o.id === "private" && !allowPrivate;
          return (
            <DropdownMenuItem
              key={o.id}
              disabled={unavailable}
              onClick={() => o.id !== value && onChange(o.id)}
            >
              <o.icon className="size-3.5" />
              <span className="flex min-w-0 flex-1 flex-col">
                <span>{o.label}</span>
                <span className="text-micro text-muted-foreground-3">
                  {unavailable ? "Turned off for this workspace" : o.hint}
                </span>
              </span>
              <Check className={cn("size-3.5", o.id === value ? "opacity-100" : "opacity-0")} />
            </DropdownMenuItem>
          );
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function PersonRow({
  member,
  fallback,
  you,
  note,
  onRemove,
}: {
  member: WorkspaceMember | undefined;
  fallback: string;
  you?: boolean;
  note?: string;
  onRemove?: () => void;
}): React.JSX.Element {
  const label = memberLabel(member) || fallback;
  return (
    <li data-slot="thread-share-person" className="group flex h-9 items-center gap-2.5">
      <MemberAvatar member={member} />
      <span className="flex min-w-0 flex-1 items-baseline gap-1.5">
        <span className="truncate text-label text-foreground">{label}</span>
        {you && <span className="shrink-0 text-micro text-muted-foreground-3">you</span>}
      </span>
      {note ? (
        <span className="shrink-0 text-micro text-muted-foreground-3">{note}</span>
      ) : onRemove ? (
        <Pressable
          type="button"
          aria-label={`Remove ${label}`}
          onClick={onRemove}
          className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-border-3"
        >
          <X className="size-3.5" />
        </Pressable>
      ) : (
        <span className="shrink-0 text-micro text-muted-foreground-3">Editor</span>
      )}
    </li>
  );
}

function MemberAvatar({ member, size = "md" }: { member: WorkspaceMember | undefined; size?: "sm" | "md" }): React.JSX.Element {
  const cls = size === "sm" ? "size-5 text-[9px]" : "size-6 text-[10px]";
  if (member?.avatarUrl) {
    return <img src={member.avatarUrl} alt="" className={cn("shrink-0 rounded-full object-cover", cls)} />;
  }
  return (
    <span
      aria-hidden="true"
      className={cn("inline-flex shrink-0 items-center justify-center rounded-full bg-secondary font-medium text-muted-foreground-1", cls)}
    >
      {initials(memberLabel(member) || "?")}
    </span>
  );
}

export function memberLabel(m: WorkspaceMember | undefined): string {
  if (!m) return "";
  return m.name?.trim() || m.email?.split("@")[0] || "Member";
}

function initials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  const letters = parts.length > 1 ? parts[0]![0]! + parts[parts.length - 1]![0]! : name.slice(0, 2);
  return letters.toUpperCase();
}
