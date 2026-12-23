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
import { ThreadSteerRow } from "./captain-message-bubble";
import type { RowPlace, ThreadRowPlace } from "./chat-row-groups";
import { ChatRowGap } from "./chat-row-rhythm";
import { CrewSteerLabel } from "./crew-steer-label";
import { legacySteerPresentation, steerPresentation } from "./coalesced-steer-model";
import { CollapsibleMessageText } from "./collapsible-message-text";
import { InboundMessageBubble, resolveInboundMessage } from "./inbound-message";
import {
  OutcomeCommandStatus,
  OutcomeCommandToken,
  isOutcomeCommand,
  outcomeCommandGoal,
} from "./outcome-command";
import { SteerReceivedGroup } from "./steer-received-group";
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
  /** Where the message sits in its group: in a chat, and for a captain writing into its crew thread. */
  place?: RowPlace;
  threadPlace?: ThreadRowPlace;
  onOpenDrivePath: (drivePath: string) => void;
}

/**
 * Renders one chronological mid-turn steer block. Who it is drawn as comes only from what the
 * server stored (`steerPresentation`, TON-332): a person's steer is their bubble, a single agent
 * or integration steer is the quiet inbound row, and a block folded from several senders by an
 * older server (or a steer whose sender was lost) is one neutral, fully visible group.
 */
export function TurnSteerBlockRow(props: TurnSteerBlockRowProps): React.JSX.Element | null {
  const { steer, isActiveTurn, steerKeysAtMount, onOpenDrivePath } = props;
  if (steerPresentation(steer) === "group") {
    return (
      <SteerReceivedGroup
        text={(steer.steerText || steer.text || "").trim()}
        attachments={steer.attachments}
        createdAt={steer.createdAt}
        animate={isActiveTurn && !steerKeysAtMount.has(steer.id)}
        onOpenDrivePath={onOpenDrivePath}
      />
    );
  }
  return (
    <div data-message-part={[steer.steerId, ...(steer.mergedSteerIds ?? [])].filter(Boolean).join(" ")} className="flex min-w-0 flex-col">
      <TurnSteerMessage {...props} />
    </div>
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
  place,
  threadPlace,
  onOpenDrivePath,
}: TurnSteerBlockRowProps): React.JSX.Element | null {
  const rawSteerText = (steer.steerText || steer.text || "").trim();
  const steerCommand = isOutcomeCommand(steer.intent);
  const steerAttachments = steer.attachments ?? [];
  const animateSteer = isActiveTurn && !steerKeysAtMount.has(steer.id);
  const steerOrigin = room ? messageOrigin(steer.source) : undefined;
  const fromConnector = Boolean(room && steerOrigin?.via && chatSender);
  const steerText = fromConnector
    ? stripConnectorMetadata(rawSteerText)
    : rawSteerText;
  // A person's steer is never collapsed into the inbound row, whatever its text looks like.
  const inboundSteer =
    fromConnector || steerPresentation(steer) !== "inbound"
      ? null
      : resolveInboundMessage(
          rawSteerText,
          steer.source,
          steerAttachments.some((a) => a.kind === "file"),
        );
  if (!rawSteerText && steerAttachments.length === 0) return null;
  if (inboundSteer && !room && inboundSteer.kind === "thread") {
    return (
      <ThreadSteerRow
        threadId={threadId}
        message={inboundSteer}
        steer={steer}
        attachments={steerAttachments}
        animate={animateSteer}
        onOpenDrivePath={onOpenDrivePath}
        place={threadPlace}
      />
    );
  }

  if (inboundSteer) {
    if (room) {
      return (
        <div className="flex min-w-0 items-center justify-end gap-1.5">
          <CrewSteerLabel steerBlockId={steer.id} />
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
        place={place}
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
  places?: readonly RowPlace[];
}

/** Legacy fallback when steer texts exist on the turn record without chronological steer blocks. */
export function TurnLegacySteers({
  steers,
  room,
  chatSender,
  places,
}: TurnLegacySteersProps): React.JSX.Element | null {
  const nonEmpty = steers.filter((steerText) => steerText.trim().length > 0);
  if (nonEmpty.length === 0) return null;
  const person = room ? resolveSteerPerson(room, chatSender) : null;

  // Text-only history has no sender at all: plain text is the owner's; anything carrying an
  // inbound header (one crew message, or several messages folded together) is shown whole in
  // the neutral group, never collapsed and never attributed (TON-332).
  const rows = nonEmpty.map((steerText, idx) => {
    if (legacySteerPresentation(steerText) === "group") {
      return <SteerReceivedGroup key={`steer-${idx}`} text={steerText} />;
    }
    const bubble = (
      <div
        data-slot="turn-steer-message"
        data-mine={person?.isYou ? "true" : undefined}
        className={
          person
            ? chatBubbleClass(person.isYou)
            : "max-w-[85%] rounded-2xl bg-secondary/75 px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground"
        }
      >
        <CollapsibleMessageText>
          <p className="whitespace-pre-wrap break-words">{steerText}</p>
        </CollapsibleMessageText>
      </div>
    );
    return person ? (
      <ChatHumanMessage key={`steer-${idx}`} person={person} place={places?.[idx]}>
        {bubble}
      </ChatHumanMessage>
    ) : (
      <React.Fragment key={`steer-${idx}`}>{bubble}</React.Fragment>
    );
  });
  if (room) {
    return <>{rows.map((row, idx) => <React.Fragment key={`steer-row-${idx}`}>{places?.[idx]?.gap && <ChatRowGap />}{row}</React.Fragment>)}</>;
  }
  return <div className="flex flex-col items-end gap-2 py-1">{rows}</div>;
}
