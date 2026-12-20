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
  LarkLogo,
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
import { MemberSearchList } from "./workstream-members";
import { membersLabel } from "./workstream-model";

/**
 * Workstream Overview & header people (TON-228 / TON-240):
 * - Header: overlapping member avatar stack (up to 3 + "+N") before Share; clicking opens the
 *   People dialog where Invite / Remove / Leave live.
 * - Overview header: Drive (when embedded) and Chat group card (Lark seam). The big People card
 *   no longer sits in Overview.
 */

/**
 * Drive card slot (TON-222). The Drive crew's `DriveOverviewCard` registers itself here so this
 * file builds whichever lands first; with nothing registered the card is left out.
 */
export type WorkstreamDriveCard = React.ComponentType<{
  captainId: string;
  onOpenDrive?: () => void;
  className?: string;
}>;
let driveCard: WorkstreamDriveCard | null = null;
export function registerWorkstreamDriveCard(card: WorkstreamDriveCard | null): void {
  driveCard = card;
}

/**
 * Chat group slot (TON-229). The Lark crew registers its bind card here; the slot shows only when
 * the server reports chat connectors (`detail.chat.available`).
 */
export type WorkstreamChatCard = React.ComponentType<{
  workstream: WorkstreamDetail;
  className?: string;
}>;
let chatCard: WorkstreamChatCard | null = null;
export function registerWorkstreamChatCard(card: WorkstreamChatCard | null): void {
  chatCard = card;
}

const CARD = "flex flex-col gap-2 rounded-xl border-[0.5px] border-border-1 bg-card px-3 py-2.5";

function CardHead({ title, right }: { title: string; right?: React.ReactNode }) {
  return (
    <div className="flex h-6 items-center justify-between gap-2">
      <span className="text-micro font-medium text-muted-foreground-2">{title}</span>
      {right}
    </div>
  );
}

export function WorkstreamOverviewHeader({
  workstreamId,
  onOpenDrive,
  includeDrive = true,
}: {
  workstreamId: string;
  onOpenDrive?: () => void;
  includeDrive?: boolean;
}): React.JSX.Element | null {
  const query = useWorkstream(workstreamId, { refetchInterval: 20_000 });
  const ws = query.data;
  if (!ws) {
    return (
      <div data-slot="workstream-overview-loading" aria-hidden="true" className="flex flex-col gap-3">
        <div className={CARD}>
          <Skeleton className="h-3 w-16 rounded-[3px]" />
          <Skeleton className="h-3.5 w-[72%] rounded-[3px]" />
        </div>
      </div>
    );
  }
  const Drive = driveCard;
  const Chat = chatCard;
  const showDrive = Boolean(includeDrive && Drive);
  const showChat = Boolean(ws.chat?.available);
  if (!showDrive && !showChat) return null;
  return (
    <div data-slot="workstream-overview" className="flex flex-col gap-3">
      {showDrive && Drive && <Drive captainId={ws.id} onOpenDrive={onOpenDrive} />}
      {showChat && (Chat ? <Chat workstream={ws} /> : <ChatGroupPlaceholder ws={ws} />)}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Header member avatar stack + People dialog                                  */
/* -------------------------------------------------------------------------- */

const MAX_HEADER_AVATARS = 3;

/**
 * Factory-style member avatar stack for the workstream header (right side, before Share):
 * up to 3 overlapping avatars + "+N". Clicking opens the People dialog with Invite and member management.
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
              className="h-7 gap-0 px-1.5 hover:bg-secondary md:px-1.5"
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
  const [inviteOpen, setInviteOpen] = React.useState(false);
  const workspaceMembers = useWorkspaceMembers(
    open && ws.canManageMembers ? ws.workspaceId : undefined,
    { staleTime: 60_000 },
  );
  const memberIds = React.useMemo(() => new Set(members.map((m) => m.userId)), [members]);
  const invitable = (workspaceMembers.data ?? []).filter((m) => m.userId !== ws.createdByUserId);
  const editorIds = members.filter((m) => !m.owner).map((m) => m.userId);
  const amMember = Boolean(viewerId && memberIds.has(viewerId));
  const amOwner = viewerId === ws.createdByUserId;

  const save = (ids: string[]) =>
    setMembers.mutate(
      { id: ws.id, userIds: ids },
      { onError: (err) => toast.error(err.message || "Could not change who's in it") },
    );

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
                  picked={memberIds}
                  onToggle={(id) =>
                    save(memberIds.has(id) ? editorIds.filter((x) => x !== id) : [...editorIds, id])
                  }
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
                leave.mutate(
                  { id: ws.id },
                  {
                    onSuccess: () => {
                      onOpenChange(false);
                      nav.push("/fleet");
                    },
                    onError: (err) => toast.error(err.message || "Could not leave"),
                  },
                )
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
              onRemove={() => save(editorIds.filter((x) => x !== member.userId))}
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

/* -------------------------------------------------------------------------- */
/* Chat group (TON-229 seam)                                                   */
/* -------------------------------------------------------------------------- */

function ChatGroupPlaceholder({ ws }: { ws: WorkstreamDetail }) {
  const bound = Boolean(ws.chat?.provider && ws.chat?.name);
  return (
    <section data-section="workstream-chat" className={CARD}>
      <CardHead title="Chat group" />
      <div className="flex items-center gap-2">
        <LarkLogo className="size-4 shrink-0" aria-hidden="true" />
        <span className="min-w-0 flex-1 truncate text-caption text-foreground/90">
          {bound ? ws.chat!.name : "Lark group · not connected"}
        </span>
      </div>
      <p className="text-micro text-muted-foreground-3">
        Messages that @mention the captain in the group land here, marked from Lark; replies go back.
      </p>
    </section>
  );
}
