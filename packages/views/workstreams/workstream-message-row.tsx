import * as React from "react";
import {
  isOptimisticTurnId,
  type ChatBlock,
  type TurnRecord,
  type TurnReplyRef,
} from "@ton618/core";
import { StreamingMarkdown } from "@ton618/ui";
import { MaybeAnswerBubble } from "../thread/chat-answer-bubble";
import { ChatMessageActions } from "../thread/chat-message-actions";
import { ChatReactionChips } from "../thread/chat-reaction-chips";
import type { RowPlace } from "../thread/chat-row-groups";
import { isSilentReplyText } from "../thread/chat-silent-turn-model";
import { OutcomeCommandStatus } from "../thread/outcome-command";
import { TurnReplyHeader } from "../thread/turn-reply-header";
import { WaitingActions, useMessageRow } from "../thread/waiting-row";
import {
  ChatCaptainColumn,
  ChatHumanMessage,
  chatBubbleClass,
  type ChatRoom,
} from "./chat-presentation";
import {
  formatChatTime,
  formatChatTimeFull,
  type ChatPerson,
} from "./workstream-model";

export interface WorkstreamTurnMeta {
  captainWorking: boolean;
  showThinkingLine: boolean;
  showInlineThinking: boolean;
  humanTime?: string;
  humanTimeFull?: string;
  humanTimeIso?: string;
  assistantTime?: string;
  assistantTimeFull?: string;
  assistantTimeIso?: string;
}

/** Derives chat timestamps and thinking-indicator visibility for a turn in chat presentation. */
export function deriveWorkstreamTurnMeta({
  room,
  turn,
  isActiveTurn,
  chatHasAnswer,
  machineWaking,
  retrying,
  hasAnyErrorBlock,
  hasActiveCrew = false,
}: {
  room: ChatRoom | null;
  turn: Pick<TurnRecord, "status" | "startedAt" | "completedAt">;
  isActiveTurn: boolean;
  chatHasAnswer: boolean;
  machineWaking: boolean;
  retrying: boolean;
  hasAnyErrorBlock: boolean;
  hasActiveCrew?: boolean;
}): WorkstreamTurnMeta {
  const captainWorking = Boolean(
    isActiveTurn || turn.status === "running" || turn.status === "queued",
  );
  if (!room) {
    return { captainWorking, showThinkingLine: false, showInlineThinking: false };
  }
  const showThinkingLine = Boolean(
    captainWorking &&
      !hasActiveCrew &&
      !chatHasAnswer &&
      !machineWaking &&
      !retrying &&
      !hasAnyErrorBlock,
  );
  const showInlineThinking = Boolean(
    captainWorking &&
      !hasActiveCrew &&
      !showThinkingLine &&
      !hasAnyErrorBlock &&
      !machineWaking &&
      !retrying,
  );
  const assistantIso = turn.completedAt ?? turn.startedAt;
  return {
    captainWorking,
    showThinkingLine,
    showInlineThinking,
    humanTime: formatChatTime(turn.startedAt) || undefined,
    humanTimeFull: formatChatTimeFull(turn.startedAt) || undefined,
    humanTimeIso: turn.startedAt || undefined,
    assistantTime: formatChatTime(assistantIso) || undefined,
    assistantTimeFull: formatChatTimeFull(assistantIso) || undefined,
    assistantTimeIso: assistantIso || undefined,
  };
}

/** Workstream / chat-mode human message row: bubble, hover-only actions + timestamp, outcome status. */
export function WorkstreamHumanTurnRow({
  person,
  origin,
  meta,
  threadId,
  turnId,
  turnStatus,
  text,
  replyTo,
  readOnly,
  onEdit,
  blocks,
  captainName,
  outcomeCommand,
  place,
  children,
}: {
  person: ChatPerson;
  origin?: { via: "lark" | "slack" | ""; where?: string };
  meta: WorkstreamTurnMeta;
  threadId: string;
  turnId: string;
  turnStatus: TurnRecord["status"];
  text: string;
  replyTo?: TurnReplyRef;
  readOnly: boolean;
  onEdit: () => void;
  blocks: readonly ChatBlock[];
  captainName?: string;
  outcomeCommand: boolean;
  place?: RowPlace;
  children: React.ReactNode;
}): React.JSX.Element {
  const { waiting } = useMessageRow();
  const locked = readOnly || Boolean(origin?.via || waiting);
  return (
    <ChatHumanMessage
      person={person}
      place={place}
      origin={origin}
      timestamp={meta.humanTime}
      timestampTooltip={meta.humanTimeFull}
      timestampIso={meta.humanTimeIso}
      replyHeader={
        replyTo ? (
          <TurnReplyHeader
            threadId={threadId}
            replyTo={replyTo}
            align={person.isYou ? "end" : "start"}
          />
        ) : undefined
      }
      actions={waiting ? (
        <WaitingActions waiting={waiting} text={text} at={person.isYou ? "start" : "end"} word={person.isYou || place?.name === false} />
      ) : (
        <ChatMessageActions
          threadId={threadId}
          turnId={turnId}
          messageKey="user"
          text={text}
          senderName={person.name}
          isMine={person.isYou}
          readOnly={locked}
          onEdit={onEdit}
          blocks={blocks}
          captainName={captainName}
          timestamp={meta.humanTime}
          timestampTooltip={meta.humanTimeFull}
          timestampIso={meta.humanTimeIso}
          showTimestamp={person.isYou || place?.name === false}
        />
      )}
      reactions={
        !isOptimisticTurnId(turnId) ? (
          <ChatReactionChips
            threadId={threadId}
            turnId={turnId}
            messageKey="user"
            isMine={person.isYou}
            readOnly={readOnly}
          />
        ) : undefined
      }
    >
      <div
        data-slot="user-message"
        data-mine={person.isYou ? "true" : undefined}
        onDoubleClick={locked || !person.isYou ? undefined : onEdit}
        className={chatBubbleClass(person.isYou)}
      >
        {children}
      </div>
      {outcomeCommand && !waiting && (
        <OutcomeCommandStatus
          className="mt-1"
          captainId={threadId}
          captainName={captainName}
          turnId={turnId}
          ended={turnStatus === "failed" || turnStatus === "cancelled"}
        />
      )}
    </ChatHumanMessage>
  );
}

/**
 * Assistant side of a turn: plain stream column in transcript mode, or Capy-style bottom-aligned
 * captain column (with hover-only timestamp) in chat mode.
 */
export function WorkstreamCaptainFrame({
  room,
  meta,
  cancelledNote,
  silent = false,
  place,
  children,
}: {
  room: ChatRoom | null;
  meta: WorkstreamTurnMeta;
  cancelledNote?: string;
  /** Suppress the empty captain row/avatar for completed emoji-only / silent turns (TON-317). */
  silent?: boolean;
  place?: RowPlace;
  children: React.ReactNode;
}): React.JSX.Element | null {
  if (!room) {
    return <div className="flex flex-col gap-1.5 px-[var(--conversation-text-inset)]">{children}</div>;
  }
  if (silent) return null;
  return (
    <ChatCaptainColumn
      room={room}
      place={place}
      working={meta.captainWorking}
      timestamp={meta.assistantTime}
      timestampTooltip={meta.assistantTimeFull}
      timestampIso={meta.assistantTimeIso}
    >
      {children}
      {cancelledNote && (
        <div className="flex items-center gap-2 pt-0.5 text-micro text-muted-foreground-3">
          <span>{cancelledNote}</span>
        </div>
      )}
    </ChatCaptainColumn>
  );
}

/** Assistant text block, wrapped in a secondary bubble + hover-only actions when in chat mode. */
export function WorkstreamAnswerText({
  room,
  meta,
  isActiveTurn,
  content,
  isStreaming,
  fresh,
  threadId,
  turnId,
  messageKey,
  blocks,
  captainName,
  onUrlClick,
  onFileClick,
}: {
  room: ChatRoom | null;
  meta: WorkstreamTurnMeta;
  isActiveTurn: boolean;
  content: string;
  isStreaming: boolean;
  /** The reply began while the viewer was here. */
  fresh?: boolean;
  threadId: string;
  turnId: string;
  messageKey?: string;
  blocks: readonly ChatBlock[];
  captainName?: string;
  onUrlClick: (url: string) => void;
  onFileClick: (path: string, opts?: { isDir?: boolean }) => void;
}): React.JSX.Element | null {
  if (room && isSilentReplyText(content)) return null;
  return (
    <MaybeAnswerBubble
      bubble={Boolean(room)}
      streaming={isStreaming}
      showActions={Boolean(room && !isActiveTurn)}
      text={content}
      threadId={threadId}
      turnId={turnId}
      messageKey={messageKey}
      blocks={blocks}
      captainName={captainName}
      timestamp={meta.assistantTime}
      timestampTooltip={meta.assistantTimeFull}
      timestampIso={meta.assistantTimeIso}
    >
      <StreamingMarkdown
        content={content}
        isStreaming={isStreaming}
        fresh={fresh}
        mode="full"
        onUrlClick={onUrlClick}
        onFileClick={onFileClick}
        className="text-[12.5px] leading-[1.55] text-foreground [&_li]:leading-[1.55] [&_p]:leading-[1.55]"
      />
    </MaybeAnswerBubble>
  );
}
