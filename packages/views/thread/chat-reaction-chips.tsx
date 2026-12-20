import * as React from "react";
import {
  groupMessageReactions,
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
import { useChatRoom } from "../workstreams/chat-presentation";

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

  const viewerId = room?.viewerId || me.data?.userId;
  const groups = React.useMemo(
    () => groupMessageReactions(reactionsQuery.data?.reactions, messageKey, viewerId, memberNames),
    [reactionsQuery.data?.reactions, messageKey, viewerId, memberNames],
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
        "mt-1 flex flex-wrap items-center gap-1",
        isMine ? "justify-end" : "justify-start",
      )}
    >
      {groups.map((group) => {
        const namesLabel =
          group.names.length <= 5
            ? group.names.join(", ")
            : `${group.names.slice(0, 5).join(", ")} +${group.names.length - 5} more`;
        return (
          <Tooltip key={group.emoji}>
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
                    "h-6 gap-1 rounded-full border-[0.5px] px-2 text-micro transition-colors",
                    group.mine
                      ? "border-foreground/30 bg-secondary font-medium text-foreground hover:bg-secondary-hover"
                      : "border-border-2 bg-card/85 text-muted-foreground-1 hover:bg-secondary/70 hover:text-foreground",
                  )}
                />
              }
            >
              <span aria-hidden="true" className="text-[12px] leading-none">
                {group.emoji}
              </span>
              <span className="tabular-nums leading-none">{group.count}</span>
            </TooltipTrigger>
            <TooltipContent side="bottom">{namesLabel}</TooltipContent>
          </Tooltip>
        );
      })}
    </div>
  );
}
