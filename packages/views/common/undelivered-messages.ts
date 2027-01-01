import { undeliveredText, type UndeliveredMessages } from "@ton618/core";

/** The second line of the toast after a thread was archived: what it had not read yet. */
export function undelivered(answer: UndeliveredMessages | null | undefined): { description: string } | undefined {
  const description = undeliveredText(answer);
  return description ? { description } : undefined;
}
