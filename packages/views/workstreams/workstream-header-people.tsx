import * as React from "react";
import { LogOut, MoreHorizontal, UserMinus, UserPlus } from "lucide-react";
import {
  useAuthMe,
  useLeaveWorkstream,
  useSetWorkstreamMembers,
  useWorkspaceMembers,
  useWorkstream,
  type WorkstreamDetail,
  type WorkstreamMember,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { formatRelativeTimeAgo } from "../common/format";
import { useNavigation } from "../navigation";
import { useAfterAnswer } from "../navigation/page-at-click";
import { MemberSearchList } from "./workstream-members";
import { useWorkstreamMemberEditor } from "./workstream-member-queue";
import { membersLabel } from "./workstream-model";

const MAX_HEADER_AVATARS = 3;

/**
 * Factory-style member avatar stack for the workstream header (right side, before Share):
 * up to 3 overlapping avatars + "+N". Clicking opens the People dialog with Invite and member
 * management (TON-240).
 */
export function WorkstreamHeaderPeople({
  workstreamId,
}: {
  workstreamId: string;
}): React.JSX.Element | null {
  const query = useWorkstream(workstreamId, { refetchInterval: 20_000 });
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const [peopleOpen, setPeopleOpen] = React.useState(false);

  React.useEffect(() => {
    setPeopleOpen(false);
  }, [workstreamId]);

  const ws = query.data;
  if (!ws) {
    if (!query.isLoading) return null;
    return (
      <span
        data-slot="workstream-header-people-skeleton"
        aria-hidden="true"
        className="inline-flex h-7 items-center px-1"
      >
        <Skeleton className="size-6 rounded-full" />
      </span>
    );
  }

  const members = ws.members ?? [];
  const shown = members.slice(0, MAX_HEADER_AVATARS);
  const extra = Math.max(0, members.length - shown.length);
  const summary = membersLabel(members, viewerId);
  const label =
    members.length === 1
      ? "1 person in this workstream"
      : `${members.length} people in this workstream`;

  return (
    <>
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              type="button"
              variant="ghost"
              size="sm"
              data-slot="workstream-header-people"
              aria-label={`People: ${label}`}
              onClick={() => setPeopleOpen(true)}
              className={cn(
                "h-7 gap-0 rounded-full hover:bg-secondary",
                shown.length === 1 && extra === 0
                  ? "size-7 p-0 md:px-0"
                  : "px-0.5 md:px-0.5",
              )}
            />
          }
        >
          <span className="flex items-center">
            {shown.map((member, index) => (
              <PersonAvatar
                key={member.userId}
                url={member.avatarUrl}
                seed={member.userId}
                size={24}
                className={cn("ring-2 ring-panel", index > 0 && "-ml-2")}
              />
            ))}
            {extra > 0 && (
              <span
                data-slot="workstream-header-people-extra"
                className="-ml-1.5 grid size-6 place-items-center rounded-full bg-secondary text-[11px] font-medium text-muted-foreground-1 ring-2 ring-panel tabular-nums"
              >
                +{extra}
              </span>
            )}
          </span>
        </TooltipTrigger>
        <TooltipContent side="bottom">
          {summary ? `People · ${summary}` : "People"}
        </TooltipContent>
      </Tooltip>

      <WorkstreamPeopleDialog ws={ws} open={peopleOpen} onOpenChange={setPeopleOpen} />
    </>
  );
}

function WorkstreamPeopleDialog({
  ws,
  open,
  onOpenChange,
}: {
  ws: WorkstreamDetail;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const nav = useNavigation();
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const members = ws.members ?? [];
  const setMembers = useSetWorkstreamMembers();
  const leave = useLeaveWorkstream();
  const afterAnswer = useAfterAnswer();
  const [inviteOpen, setInviteOpen] = React.useState(false);
  const workspaceMembers = useWorkspaceMembers(
    open && ws.canManageMembers ? ws.workspaceId : undefined,
    { staleTime: 60_000 },
  );
  const memberIds = React.useMemo(() => new Set(members.map((m) => m.userId)), [members]);
  const invitable = (workspaceMembers.data ?? []).filter((m) => m.userId !== ws.createdByUserId);
  const serverEditorIds = React.useMemo(
    () => members.filter((m) => !m.owner).map((m) => m.userId),
    [members],
  );
  const { activeEditorIds, toggle: toggleMember, remove: removeMember } =
    useWorkstreamMemberEditor({
      workstreamId: ws.id,
      serverEditorIds,
      save: (ids, callbacks) =>
        setMembers.mutate(
          { id: ws.id, userIds: ids },
          { onSuccess: () => callbacks.onSuccess(), onError: callbacks.onError },
        ),
      onError: (err) => toast.error(err.message || "Could not change who's in it"),
    });
  const pickedIds = React.useMemo(() => {
    const next = new Set(activeEditorIds);
    if (ws.createdByUserId) next.add(ws.createdByUserId);
    for (const m of members) {
      if (m.owner) next.add(m.userId);
    }
    return next;
  }, [activeEditorIds, members, ws.createdByUserId]);
  const amMember = Boolean(viewerId && memberIds.has(viewerId));
  const amOwner = viewerId === ws.createdByUserId;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-slot="workstream-people-dialog" className="max-w-sm gap-3">
        <div className="flex items-start justify-between gap-2 pr-7">
          <div className="flex min-w-0 flex-col gap-0.5">
            <DialogTitle>People</DialogTitle>
            <DialogDescription>
              {members.length} {members.length === 1 ? "person" : "people"} in this workstream
            </DialogDescription>
          </div>
          {ws.canManageMembers ? (
            <Popover open={inviteOpen} onOpenChange={setInviteOpen}>
              <PopoverTrigger
                render={
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    data-slot="workstream-people-invite"
                  />
                }
              >
                <UserPlus aria-hidden="true" />
                Invite
              </PopoverTrigger>
              <PopoverContent align="end" className="w-72 gap-1 p-1.5 flat-overlay">
                <MemberSearchList
                  members={invitable}
                  picked={pickedIds}
                  onToggle={toggleMember}
                />
              </PopoverContent>
            </Popover>
          ) : amMember && !amOwner ? (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              intent="danger"
              disabled={leave.isPending}
              onClick={() =>
                afterAnswer(leave.mutateAsync({ id: ws.id }), {
                  done: (onPage) => {
                    if (!onPage) return;
                    onOpenChange(false);
                    nav.push("/fleet");
                  },
                  failed: (err) => toast.error(err.message || "Could not leave"),
                })
              }
            >
              <LogOut aria-hidden="true" />
              Leave
            </Button>
          ) : null}
        </div>
        <ul className="flex max-h-[50dvh] flex-col divide-y divide-border-1 overflow-y-auto">
          {members.map((member) => (
            <MemberRow
              key={member.userId}
              member={member}
              isYou={member.userId === viewerId}
              canRemove={Boolean(ws.canManageMembers && !member.owner)}
              onRemove={() => removeMember(member.userId)}
            />
          ))}
        </ul>
      </DialogContent>
    </Dialog>
  );
}

function MemberRow({
  member,
  isYou,
  canRemove,
  onRemove,
}: {
  member: WorkstreamMember;
  isYou: boolean;
  canRemove: boolean;
  onRemove: () => void;
}) {
  const last = formatRelativeTimeAgo(member.lastMessageAt);
  return (
    <li className="group/member flex h-10 min-w-0 items-center gap-2 rounded-md">
      <PersonAvatar url={member.avatarUrl} seed={member.userId} size={22} />
      <span className="flex min-w-0 flex-1 flex-col leading-tight">
        <span className="truncate text-caption text-foreground">
          {member.name}
          {isYou && <span className="text-muted-foreground-3"> (you)</span>}
        </span>
        <span className="truncate text-[11px] text-muted-foreground-3">
          {member.owner ? "Owner" : "Member"}
          {last ? ` · wrote ${last}` : ""}
        </span>
      </span>
      {canRemove && (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={`Options for ${member.name}`}
                className="size-6 rounded-md text-muted-foreground-3 opacity-0 transition-opacity duration-150 hover:bg-secondary hover:text-foreground focus-visible:opacity-100 group-hover/member:opacity-100 data-[popup-open]:opacity-100"
              />
            }
          >
            <MoreHorizontal className="size-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-44 flat-overlay">
            <DropdownMenuItem onClick={onRemove}>
              <UserMinus className="size-3.5" />
              Remove from workstream
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </li>
  );
}
