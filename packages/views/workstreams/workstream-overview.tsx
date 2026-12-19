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
  IconButton,
  LarkLogo,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { formatRelativeTimeAgo } from "../common/format";
import { useNavigation } from "../navigation";
import { MemberSearchList } from "./workstream-members";

/**
 * A workstream's Overview header (TON-228): the people in it and its Drive, above the
 * captain's work in progress (crew, flows, PRs) that BotOverview draws below.
 */

/**
 * Drive card slot (TON-222). The Drive crew's `DriveOverviewCard` registers itself here so this
 * file builds whichever lands first; with nothing registered the card is left out.
 */
export type WorkstreamDriveCard = React.ComponentType<{ captainId: string; onOpenDrive?: () => void; className?: string }>;
let driveCard: WorkstreamDriveCard | null = null;
export function registerWorkstreamDriveCard(card: WorkstreamDriveCard | null): void {
  driveCard = card;
}

/**
 * Chat group slot (TON-229). The Lark crew registers its bind card here; the slot shows only when
 * the server reports chat connectors (`detail.chat.available`).
 */
export type WorkstreamChatCard = React.ComponentType<{ workstream: WorkstreamDetail; className?: string }>;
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
}): React.JSX.Element {
  const query = useWorkstream(workstreamId, { refetchInterval: 20_000 });
  const ws = query.data;
  if (!ws) {
    return (
      <div data-slot="workstream-overview-loading" aria-hidden="true" className="flex flex-col gap-3">
        <div className={CARD}>
          <Skeleton className="h-3 w-12 rounded-[3px]" />
          <Skeleton className="h-3 w-[92%] rounded-[3px]" />
          <Skeleton className="h-3 w-[70%] rounded-[3px]" />
        </div>
        <div className={CARD}>
          <Skeleton className="h-3 w-14 rounded-[3px]" />
          <div className="flex gap-1.5">
            {[0, 1, 2].map((i) => (
              <Skeleton key={i} className="size-6 rounded-full" />
            ))}
          </div>
        </div>
      </div>
    );
  }
  const Drive = driveCard;
  const Chat = chatCard;
  return (
    <div data-slot="workstream-overview" className="flex flex-col gap-3">
      <PeopleCard ws={ws} />
      {includeDrive && Drive && <Drive captainId={ws.id} onOpenDrive={onOpenDrive} />}
      {ws.chat?.available && (Chat ? <Chat workstream={ws} /> : <ChatGroupPlaceholder ws={ws} />)}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* People                                                                      */
/* -------------------------------------------------------------------------- */

function PeopleCard({ ws }: { ws: WorkstreamDetail }) {
  const nav = useNavigation();
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const members = ws.members ?? [];
  const setMembers = useSetWorkstreamMembers();
  const leave = useLeaveWorkstream();
  const [inviteOpen, setInviteOpen] = React.useState(false);
  const [peopleOpen, setPeopleOpen] = React.useState(false);
  const workspaceMembers = useWorkspaceMembers(ws.canManageMembers ? ws.workspaceId : undefined, { staleTime: 60_000 });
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
    <section data-section="workstream-people" className={CARD}>
      <CardHead
        title={members.length === 1 && amOwner ? "People · only you" : `People · ${members.length}`}
        right={
          ws.canManageMembers ? (
            <Popover open={inviteOpen} onOpenChange={setInviteOpen}>
              <PopoverTrigger render={<Button type="button" variant="ghost" size="xs" className="-mr-1 text-muted-foreground-1" />}>
                <UserPlus aria-hidden="true" />
                Invite
              </PopoverTrigger>
              <PopoverContent align="end" className="w-72 gap-1 p-1.5 flat-overlay">
                <MemberSearchList
                  members={invitable}
                  picked={memberIds}
                  onToggle={(id) => save(memberIds.has(id) ? editorIds.filter((x) => x !== id) : [...editorIds, id])}
                />
              </PopoverContent>
            </Popover>
          ) : amMember && !amOwner ? (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className="-mr-1 text-muted-foreground-2"
              disabled={leave.isPending}
              onClick={() =>
                leave.mutate(
                  { id: ws.id },
                  {
                    onSuccess: () => nav.push("/fleet"),
                    onError: (err) => toast.error(err.message || "Could not leave"),
                  },
                )
              }
            >
              <LogOut aria-hidden="true" />
              Leave
            </Button>
          ) : null
        }
      />
      <div className="flex items-center gap-2">
        <div
          className="min-w-0 flex-1 overflow-hidden"
          style={{ maskImage: "linear-gradient(to right, black calc(100% - 3.5rem), transparent)" }}
        >
          <div className="flex min-w-max items-center pl-1 pr-8">
            {members.map((member, index) => (
              <PersonAvatar
                key={member.userId}
                url={member.avatarUrl}
                seed={member.userId}
                size={28}
                className={cn("border-2 border-card", index > 0 && "-ml-2")}
              />
            ))}
          </div>
        </div>
        <Button variant="ghost" size="xs" className="shrink-0 px-1.5 text-muted-foreground-1" onClick={() => setPeopleOpen(true)}>
          See all
        </Button>
      </div>
      <Dialog open={peopleOpen} onOpenChange={setPeopleOpen}>
        <DialogContent className="max-w-sm gap-3">
          <DialogTitle>People</DialogTitle>
          <DialogDescription>{members.length} {members.length === 1 ? "person" : "people"} in this workstream</DialogDescription>
          <ul className="flex flex-col divide-y divide-border-1">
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
    </section>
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
    <li className="group/member flex h-9 min-w-0 items-center gap-2 rounded-md">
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
              <IconButton
                type="button"
                size="icon-xs"
                variant="ghost"
                label={`Options for ${member.name}`}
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
