import type { Ton618ApiClient } from '@ton618/core/api';
import type { ChatBlock, TextBlock, ThreadDetail } from '@ton618/core/protocol';

/** A thread's last turns, plus what still waits or runs in the older ones (`openBlocks`). */
export async function getThreadWindow(client: Pick<Ton618ApiClient, 'getThread'>, threadId: string, limitTurns: number): Promise<ThreadDetail> {
  const detail = await client.getThread(threadId, undefined, {
    limitTurns,
    compactAttachments: true,
    includeOpen: true,
  });
  // A server from before `includeOpen` doesn't say what the older turns hold: read them all.
  return detail.hasMoreTurns && detail.totalBlocks === undefined ? client.getThread(threadId) : detail;
}

/** The thread's last text. When the turns that are here have none, older ones are read page by page. */
export async function lastText(client: Pick<Ton618ApiClient, 'getThreadHistory'>, detail: ThreadDetail): Promise<TextBlock | undefined> {
  let page: Pick<ThreadDetail, 'blocks' | 'hasMoreTurns' | 'oldestTurnIndex'> = detail;
  for (;;) {
    const found = [...page.blocks].reverse().find((b): b is TextBlock => b.kind === 'text');
    if (found || !page.hasMoreTurns || !page.oldestTurnIndex) return found;
    page = await client.getThreadHistory(detail.thread.id, { beforeTurnIndex: page.oldestTurnIndex, limit: 50, compactAttachments: true });
  }
}

/** The open blocks of older turns, then the blocks of the turns that are here. */
export const blocksWithOpen = (detail: ThreadDetail): ChatBlock[] => [
  ...(detail.openBlocks ?? []),
  ...(detail.blocks ?? []),
];

export const turnCount = (detail: ThreadDetail): number => detail.totalTurns || detail.turns.length;

export const blockCount = (detail: ThreadDetail): number => detail.totalBlocks ?? detail.blocks.length;
