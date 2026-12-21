import type { SteerBlock } from "./blocks";
import type { MessageSource, TurnAttachment, TurnIntent, TurnReplyRef } from "./targets";

/** A steer reached the live turn (one event per steer, with its own sender since TON-332). */
export interface TurnSteeredEvent {
  type: "turn_steered";
  turnId: string;
  text: string;
  steerText?: string;
  /** Id returned by POST /steer; lets the client match its queued row. */
  steerId?: string;
  /** Older servers only (before TON-332): every steer ID folded into this one message. */
  mergedSteerIds?: string[];
  attachments?: TurnAttachment[];
  /** Set when an agent or integration sent this steer. */
  source?: MessageSource;
  /** A person typed this steer (no `source`). See {@link SteerBlock.fromPerson}. */
  fromPerson?: boolean;
  /** The steer was sent as a command (TON-176). */
  intent?: TurnIntent;
  /** Earlier message in the same thread this steer replies to (TON-316). */
  replyTo?: TurnReplyRef;
  ts?: string;
}

/** A queued steer message was withdrawn before the harness consumed it. */
export interface SteerCancelledEvent {
  type: "steer_cancelled";
  turnId: string;
  steerId: string;
  ts?: string;
}
