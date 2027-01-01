import { undeliveredText, type UndeliveredMessages } from '@ton618/core';

/** What `release` and `--archive` add to their answer: what the thread had not read yet. */
export const notDelivered = (answer: UndeliveredMessages | undefined): string => {
  const text = undeliveredText(answer);
  return text ? `\n${text}. A thread that sent one gets it back with its next turn.` : '';
};
