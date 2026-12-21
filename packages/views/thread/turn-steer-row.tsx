import * as React from "react";
import type { SteerBlock, TurnRecord } from "@ton618/core";
import { cn } from "@ton618/ui";
import {
  ChatHumanMessage,
  chatBubbleClass,
  type ChatRoom,
} from "../workstreams/chat-presentation";
import {
  formatChatTime,
  formatChatTimeFull,
  messageOrigin,
  stripConnectorMetadata,
  type ChatPerson,
} from "../workstreams/workstream-model";
import { splitCoalescedSteer } from "./coalesced-steer-model";
import { CollapsibleMessageText } from "./collapsible-message-text";
import { InboundMessageBubble, resolveInboundMessage } from "./inbound-message";
import {
  OutcomeCommandStatus,
  OutcomeCommandToken,
  isOutcomeCommand,
  outcomeCommandGoal,
} from "./outcome-command";
import { AttachmentThumbnails, InlineHighlightedText } from "./turn-attachments";
import { TurnReplyHeader } from "./turn-reply-header";

function resolveSteerPerson(
  room: ChatRoom,
  chatSender?: ChatPerson | null,
): ChatPerson {
  return (
    chatSender ?? {
      userId: room.viewerId ?? "",
      name: "You",
      isYou: true,
    }
  );
}

export interface TurnSteerBlockRowProps {
  steer: SteerBlock;
  threadId: string;
  turnId: string;
  turnStatus: TurnRecord["status"];
  captainTitle?: string;
  isActiveTurn: boolean;
  steerKeysAtMount: ReadonlySet<string>;
  room: ChatRoom | null;
  chatSender?: ChatPerson | null;
  onOpenDrivePath: (drivePath: string) => void;
}

/**
 * Renders one chronological mid-turn steer block. A block folded from several senders before
 * TON-332 (an owner's message + a crew `[message from TH-n]`, a crew update or a wake-up) is
 * split back into its messages first, so what a person wrote always renders as their bubble with
 * its images, and each inbound part keeps its quiet row.
 */
export function TurnSteerBlockRow(props: TurnSteerBlockRowProps): React.JSX.Element | null {
  const { steer } = props;
  const parts = splitCoalescedSteer(steer);
  if (parts.length === 1) return <TurnSteerMessage {...props} />;
  return (
    <>
      {parts.map((part) => (
        <TurnSteerMessage
          key={part.key}
          {...props}
          steer={{
            ...steer,
            id: part.key,
            text: part.text,
            steerText: part.text,
            source: part.source,
            attachments: part.attachments,
            // Owner's commands and reply headers belong to the owner's own part only.
            intent: part.origin === "person" ? steer.intent : undefined,
            replyTo: part.origin === "person" ? steer.replyTo : undefined,
          }}
          steerKeysAtMount={props.steerKeysAtMount.has(steer.id) ? new Set([part.key]) : props.steerKeysAtMount}
        />
      ))}
    </>
  );
}

/**
 * One steer message.
 * - In chat mode (`room`): renders outside `ChatCaptainColumn` as a proper right-aligned
 *   `ChatHumanMessage` row (with own-bubble styling and without the gray "Steered mid-turn" label).
 * - In transcript mode (`!room`): renders inline with the "Steered mid-turn" caption.
 */
function TurnSteerMessage({
  steer,
  threadId,
  turnId,
  turnStatus,
  captainTitle,
  isActiveTurn,
  steerKeysAtMount,
  room,
  chatSender,
  onOpenDrivePath,
}: TurnSteerBlockRowProps): React.JSX.Element | null {
  const rawSteerText = (steer.steerText || steer.text || "").trim();
  const steerCommand = isOutcomeCommand(steer.intent);
  const steerAttachments = steer.attachments ?? [];
  if (!rawSteerText && steerAttachments.length === 0) return null;

  const animateSteer = isActiveTurn && !steerKeysAtMount.has(steer.id);
  const steerOrigin = room ? messageOrigin(steer.source) : undefined;
  const fromConnector = Boolean(room && steerOrigin?.via && chatSender);
  const steerText = fromConnector
    ? stripConnectorMetadata(rawSteerText)
    : rawSteerText;
  const inboundSteer = fromConnector
    ? null
    : resolveInboundMessage(
        rawSteerText,
        steer.source,
        steerAttachments.some((a) => a.kind === "file"),
      );

  if (inboundSteer) {
    if (room) {
      return (
        <div className="flex min-w-0 justify-end">
          <div className="flex min-w-0 max-w-full justify-end sm:max-w-[85%]">
            <InboundMessageBubble
              message={inboundSteer}
              className={cn(animateSteer && "glass-rise-in")}
              attachments={
                steerAttachments.length > 0 ? (
                  <AttachmentThumbnails
                    attachments={steerAttachments}
                    onOpenDrivePath={onOpenDrivePath}
                  />
                ) : undefined
              }
            />
          </div>
        </div>
      );
    }
    return (
      <div className="flex flex-col items-end gap-1 py-1.5">
        <InboundMessageBubble
          message={inboundSteer}
          className={cn("max-w-[85%]", animateSteer && "glass-rise-in")}
          attachments={
            steerAttachments.length > 0 ? (
              <AttachmentThumbnails attachments={steerAttachments} />
            ) : undefined
          }
        />
      </div>
    );
  }

  const content = (
    <>
      {steerAttachments.length > 0 && (
        <AttachmentThumbnails
          attachments={steerAttachments}
          onOpenDrivePath={onOpenDrivePath}
        />
      )}
      {steerText && (
        <CollapsibleMessageText>
          <p className="whitespace-pre-wrap break-words">
            {steerCommand && <OutcomeCommandToken />}
            <InlineHighlightedText
              text={steerCommand ? outcomeCommandGoal(steerText) : steerText}
              attachments={steerAttachments}
            />
          </p>
        </CollapsibleMessageText>
      )}
    </>
  );

  if (room) {
    const person = resolveSteerPerson(room, chatSender);
    const timestamp = formatChatTime(steer.createdAt) || undefined;
    const timestampTooltip = formatChatTimeFull(steer.createdAt) || undefined;
    return (
      <ChatHumanMessage
        person={person}
        origin={steerOrigin}
        timestamp={timestamp}
        timestampTooltip={timestampTooltip}
        timestampIso={steer.createdAt || undefined}
        replyHeader={
          steer.replyTo ? (
            <TurnReplyHeader
              threadId={threadId}
              replyTo={steer.replyTo}
              align={person.isYou ? "end" : "start"}
            />
          ) : undefined
        }
      >
        <div
          data-slot="turn-steer-message"
          data-mine={person.isYou ? "true" : undefined}
          className={cn(
            animateSteer && "glass-rise-in",
            chatBubbleClass(person.isYou),
          )}
        >
          {content}
        </div>
        {steerCommand && (
          <OutcomeCommandStatus
            className="mt-1"
            captainId={threadId}
            captainName={captainTitle}
            turnId={turnId}
            steerId={steer.steerId}
            ended={turnStatus === "failed" || turnStatus === "cancelled"}
          />
        )}
      </ChatHumanMessage>
    );
  }

  return (
    <div className="flex flex-col items-end gap-1 py-1.5">
      {steer.replyTo && (
        <TurnReplyHeader
          threadId={threadId}
          replyTo={steer.replyTo}
          align="end"
          className="mb-0 max-w-[85%]"
        />
      )}
      <div
        data-slot="turn-steer-message"
        className={cn(
          animateSteer && "glass-rise-in",
          "max-w-[85%] rounded-2xl bg-secondary/75 px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground",
        )}
      >
        {content}
      </div>
      {steerCommand ? (
        <OutcomeCommandStatus
          captainId={threadId}
          captainName={captainTitle}
          turnId={turnId}
          steerId={steer.steerId}
          ended={turnStatus === "failed" || turnStatus === "cancelled"}
        />
      ) : (
        <span className="pr-1 text-[11px] text-muted-foreground-3">
          Steered mid-turn
        </span>
      )}
    </div>
  );
}

export interface TurnLegacySteersProps {
  steers: readonly string[];
  room: ChatRoom | null;
  chatSender?: ChatPerson | null;
}

/** Legacy fallback when steer texts exist on the turn record without chronological steer blocks. */
export function TurnLegacySteers({
  steers,
  room,
  chatSender,
}: TurnLegacySteersProps): React.JSX.Element | null {
  const nonEmpty = steers.filter((steerText) => steerText.trim().length > 0);
  if (nonEmpty.length === 0) return null;

  if (room) {
    const person = resolveSteerPerson(room, chatSender);
    return (
      <>
        {nonEmpty.map((steerText, idx) => {
          const inboundSteer = resolveInboundMessage(steerText);
          if (inboundSteer) {
            return (
              <div key={`steer-${idx}`} className="flex min-w-0 justify-end">
                <div className="flex min-w-0 max-w-full justify-end sm:max-w-[85%]">
                  <InboundMessageBubble message={inboundSteer} />
                </div>
              </div>
            );
          }
          return (
            <ChatHumanMessage key={`steer-${idx}`} person={person}>
              <div
                data-slot="turn-steer-message"
                data-mine={person.isYou ? "true" : undefined}
                className={chatBubbleClass(person.isYou)}
              >
                <CollapsibleMessageText>
                  <p className="whitespace-pre-wrap break-words">{steerText}</p>
                </CollapsibleMessageText>
              </div>
            </ChatHumanMessage>
          );
        })}
      </>
    );
  }

  return (
    <div className="flex flex-col items-end gap-2 py-1">
      {nonEmpty.map((steerText, idx) => {
        const inboundSteer = resolveInboundMessage(steerText);
        if (inboundSteer) {
          return (
            <div key={`steer-${idx}`} className="flex w-full justify-end">
              <InboundMessageBubble message={inboundSteer} className="max-w-[85%]" />
            </div>
          );
        }
        return (
          <div
            key={`steer-${idx}`}
            data-slot="turn-steer-message"
            className="max-w-[85%] rounded-2xl bg-secondary/75 px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground"
          >
            <CollapsibleMessageText>
              <p className="whitespace-pre-wrap break-words">{steerText}</p>
            </CollapsibleMessageText>
          </div>
        );
      })}
    </div>
  );
}
