import * as React from "react";
import {
  DEFAULT_REACTION_MESSAGE_KEY,
  groupMessageReactions,
  isBotReaction,
  isOptimisticTurnId,
  useAuthMe,
  useSetTurnReaction,
  useTurnReactions,
} from "@ton618/core";
import {
  Button,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { useChatRoom } from "../workstreams/chat-presentation";
import { Arrival } from "./chat-arrival";

export interface ChatReactionChipsProps {
  threadId: string;
  turnId: string;
  messageKey: string;
  isMine?: boolean;
  readOnly?: boolean;
}

/**
 * Visible-at-rest reaction chips under a chat bubble (TON-242): emoji + count, highlighted when
 * the viewer reacted, tooltip naming who reacted, click to toggle your own reaction.
 */
export function ChatReactionChips({
  threadId,
  turnId,
  messageKey,
  isMine = false,
  readOnly = false,
}: ChatReactionChipsProps): React.JSX.Element | null {
  const reactionsQuery = useTurnReactions(threadId, turnId);
  const reactionMutation = useSetTurnReaction();
  const me = useAuthMe({ staleTime: 60_000 });
  const room = useChatRoom();

  const memberNames = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const m of room?.members ?? []) {
      if (m.userId && m.name) map.set(m.userId, m.name);
    }
    return map;
  }, [room?.members]);

  const botNames = React.useMemo(() => {
    const map = new Map<string, string>();
    if (room?.captain.id && room?.captain.name) {
      map.set(room.captain.id, room.captain.name);
    }
    return map;
  }, [room?.captain.id, room?.captain.name]);

  const captainReactedEmojis = React.useMemo(() => {
    const set = new Set<string>();
    const key = messageKey || DEFAULT_REACTION_MESSAGE_KEY;
    for (const r of reactionsQuery.data?.reactions ?? []) {
      const rKey = r.messageKey || DEFAULT_REACTION_MESSAGE_KEY;
      if (rKey !== key || !r.emoji || !isBotReaction(r)) continue;
      if (!room?.captain.id || !r.botId || r.botId === room.captain.id) {
        set.add(r.emoji);
      }
    }
    return set;
  }, [reactionsQuery.data?.reactions, messageKey, room?.captain.id]);

  const viewerId = room?.viewerId || me.data?.userId;
  const groups = React.useMemo(
    () =>
      groupMessageReactions(
        reactionsQuery.data?.reactions,
        messageKey,
        viewerId,
        memberNames,
        botNames,
      ),
    [reactionsQuery.data?.reactions, messageKey, viewerId, memberNames, botNames],
  );

  const isPendingTurn = isOptimisticTurnId(turnId);
  if (isPendingTurn || groups.length === 0) return null;

  const toggle = (emoji: string) => {
    if (readOnly || isPendingTurn) return;
    reactionMutation.mutate(
      { threadId, turnId, emoji, messageKey, toggle: true },
      { onError: () => toast.error("Could not save reaction") },
    );
  };

  return (
    <div
      data-slot="chat-reaction-chips"
      data-message-key={messageKey}
      className={cn(
        "relative z-[1] -mt-1.5 mb-0.5 flex max-w-[92%] flex-wrap items-center gap-1 sm:max-w-[77%]",
        "max-sm:group-data-[revealed=true]/chatmsg:mt-1",
        isMine ? "mr-1.5 justify-end" : "ml-1.5 justify-start",
      )}
    >
      {groups.map((group) => {
        const namesLabel =
          group.names.length <= 5
            ? group.names.join(", ")
            : `${group.names.slice(0, 5).join(", ")} +${group.names.length - 5} more`;
        return (
          <Arrival key={group.emoji} className="flex">
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  data-slot="chat-reaction-chip"
                  data-mine={group.mine ? "true" : undefined}
                  disabled={readOnly || reactionMutation.isPending}
                  aria-pressed={group.mine}
                  aria-label={`${group.emoji} ${group.count} (${namesLabel})`}
                  onClick={() => toggle(group.emoji)}
                  className={cn(
                    "h-[22px] gap-1 rounded-full border-[0.5px] bg-card px-1.5 text-micro shadow-plate transition-colors hover:bg-card-hover",
                    group.mine
                      ? "border-foreground/30 font-medium text-foreground"
                      : "border-border-2 text-muted-foreground-1 hover:text-foreground",
                  )}
                />
              }
            >
              <span aria-hidden="true" className="text-[12px] leading-none">
                {group.emoji}
              </span>
              <span className="tabular-nums leading-none">{group.count}</span>
            </TooltipTrigger>
            <TooltipContent side="bottom">
              {captainReactedEmojis.has(group.emoji) && room?.captain ? (
                <span className="inline-flex items-center gap-1.5">
                  <CaptainAvatar
                    avatar={room.captain.avatar}
                    name={room.captain.name}
                    seed={room.captain.id}
                    size={14}
                  />
                  <span>{namesLabel}</span>
                </span>
              ) : (
                namesLabel
              )}
            </TooltipContent>
          </Tooltip>
          </Arrival>
        );
      })}
    </div>
  );
}
