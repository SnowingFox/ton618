/** What became of the message a thread was created with (TON-543). */
export interface FirstMessage {
  /** It is in the thread, as its first turn or waiting to become one. */
  stored: boolean;
  /** Why it has not started yet, in words. */
  waits?: string;
}

/**
 * Whether the server has the first message of a new thread. Only then may its sender let go of the text: that the thread is
 * there says nothing about it. A server before TON-543 confirms it with the turn it became.
 */
export function firstMessageStored(created: { lastTurnId?: string; firstMessage?: FirstMessage }): boolean {
  return created.firstMessage?.stored ?? Boolean(created.lastTurnId);
}

/** The thread is there, and nobody confirmed that its message is. */
export const FIRST_MESSAGE_UNCONFIRMED = "The thread was created, but it isn't known whether your message is in it";
