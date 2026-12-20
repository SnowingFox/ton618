import * as React from "react";
import { useWorkstream, type WorkstreamDetail } from "@ton618/core";
import { LarkLogo, Skeleton } from "@ton618/ui";

/**
 * Workstream Overview header (TON-228 / TON-240): Drive (when embedded) and Chat group card
 * (Lark seam). People & Invite live in `WorkstreamHeaderPeople` in the top bar.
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
