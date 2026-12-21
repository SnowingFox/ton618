import type { CaptainAvatar } from "@ton618/core";

/**
 * One avatar writer per captain, shared by every Settings header mount (TON-337). Switching
 * panes or closing and reopening Settings remounts the header; keeping the queue here means
 * a new mount sees the pending choice and only one write per captain is ever in flight. The
 * latest pick always wins: it replaces anything still queued. Only unacknowledged picks are
 * held here; once the last write is acknowledged the entry is gone and the card rules.
 */
export type AvatarWrite = (avatar: CaptainAvatar) => Promise<unknown>;

interface QueuedWrite {
  avatar: CaptainAvatar;
  /** From the mount that made the pick, so a reopened header's client and toasts are used. */
  write: AvatarWrite;
  onError: (err: Error) => void;
  /** Runs when this is the last write and the server acknowledged it. */
  onSaved: (avatar: CaptainAvatar) => void;
}

interface CaptainWriter {
  /** The person's latest choice, raw, until the server acknowledges the last write. */
  choice: CaptainAvatar | null;
  writing: boolean;
  next: QueuedWrite | null;
}

const writers = new Map<string, CaptainWriter>();
const listeners = new Set<() => void>();
const IDLE: CaptainWriter = { choice: null, writing: false, next: null };

function emit() {
  for (const listener of listeners) listener();
}

function update(captainId: string, patch: Partial<CaptainWriter>) {
  const next = { ...(writers.get(captainId) ?? IDLE), ...patch };
  if (!next.choice && !next.writing && !next.next) writers.delete(captainId);
  else writers.set(captainId, next);
  emit();
}

export function subscribeAvatarWriters(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function avatarWriter(captainId: string): CaptainWriter {
  return writers.get(captainId) ?? IDLE;
}

/** True while a choice for this captain has not been acknowledged by the server yet. */
export function avatarWritePending(captainId: string): boolean {
  return writers.has(captainId);
}

async function drain(captainId: string, first: QueuedWrite) {
  update(captainId, { writing: true });
  let job: QueuedWrite | null = first;
  try {
    while (job) {
      const current: QueuedWrite = job;
      try {
        await current.write(current.avatar);
      } catch (err) {
        // Drop what was queued on top of the failed choice and fall back to the stored card.
        update(captainId, { writing: false, next: null, choice: null });
        current.onError(err as Error);
        return;
      }
      job = avatarWriter(captainId).next;
      if (!job) {
        // Acknowledged and nothing newer: the stored card is the source of truth again, so a
        // later change made elsewhere is never covered by this pick (review v5 M5).
        current.onSaved(current.avatar);
        update(captainId, { writing: false, next: null, choice: null });
        return;
      }
      update(captainId, { next: null });
    }
  } finally {
    if (avatarWriter(captainId).writing) update(captainId, { writing: false });
  }
}

/** Record a pick and write it, or queue it behind the write already in flight. */
export function chooseAvatar(
  captainId: string,
  avatar: CaptainAvatar,
  write: AvatarWrite,
  onError: (err: Error) => void,
  onSaved: (avatar: CaptainAvatar) => void = () => {},
) {
  const job = { avatar, write, onError, onSaved };
  if (avatarWriter(captainId).writing) {
    update(captainId, { choice: avatar, next: job });
    return;
  }
  update(captainId, { choice: avatar });
  void drain(captainId, job);
}

/** Drop all shared writer state (tests; a sign-out would also be a fine place). */
export function clearAvatarWriters() {
  writers.clear();
  emit();
}
