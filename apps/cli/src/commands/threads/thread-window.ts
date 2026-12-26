import type { Ton618ApiClient } from '@ton618/core/api';
import type { ChatBlock, ThreadDetail } from '@ton618/core/protocol';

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

/** The open blocks of older turns, then the blocks of the turns that are here. */
export const blocksWithOpen = (detail: ThreadDetail): ChatBlock[] => [
  ...(detail.openBlocks ?? []),
  ...(detail.blocks ?? []),
];

export const turnCount = (detail: ThreadDetail): number => detail.totalTurns || detail.turns.length;

export const blockCount = (detail: ThreadDetail): number => detail.totalBlocks ?? detail.blocks.length;
