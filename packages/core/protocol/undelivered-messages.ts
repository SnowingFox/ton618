/** Part of the answer to whoever archived a thread: how many messages still waited there and were not delivered (TON-645). */
export interface UndeliveredMessages {
  undeliveredMessages?: number;
}

/** "2 waiting messages were not delivered", or undefined when none waited. */
export function undeliveredText(answer: UndeliveredMessages | null | undefined): string | undefined {
  const n = answer?.undeliveredMessages ?? 0;
  return n > 0 ? `${n} waiting ${n === 1 ? "message was" : "messages were"} not delivered` : undefined;
}
