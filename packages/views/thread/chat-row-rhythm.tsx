import * as React from "react";
import type { ChatBlock } from "@ton618/core";
import { UPDATES_LINE, joinsGroup, type ChatRow, type RowPlace } from "./chat-row-groups";

/**
 * Chat message rhythm (TON-335): rows of one group sit 4px apart, a new group gets clearly more room
 * (18px). The chat turn article has a 4px top padding and a 4px flex gap; this spacer adds the rest:
 * 4px gap + 10px + 4px gap.
 */
export function ChatRowGap() {
  return <div aria-hidden="true" data-slot="chat-row-gap" className="h-2.5 shrink-0" />;
}

interface EdgeRecord {
  row?: ChatRow;
  /** Set when the turn draws nothing: the turn whose row stands for it. */
  through?: string;
  /** What the captain wrote at this end of the turn that stays out of the chat (`EarlierUpdates`). */
  kept?: readonly ChatBlock[];
  owner: object;
}

const sameRow = (a: ChatRow | undefined, b: ChatRow | undefined) =>
  a === b || Boolean(a && b && a.sender === b.sender && a.named === b.named && a.startMs === b.startMs && a.endMs === b.endMs && a.origin === b.origin);

const sameList = (a: readonly unknown[] = [], b: readonly unknown[] = []) => a.length === b.length && a.every((x, i) => x === b[i]);

/**
 * One end of every rendered turn: its last row, for the turn below, or its first, for the turn above.
 * Written while the turn renders and announced after commit when it changed.
 *
 * A turn that draws nothing (TON-357) only points on to its neighbour. Reads and announcements follow
 * those links in a loop, never through a render per turn: a captain can have hundreds of silent turns
 * in a row, and a chain of 50 nested updates makes React drop the whole transcript.
 */
class TurnEdge {
  private records = new Map<string, EdgeRecord>();
  /** The silent turn that points to a turn: the reverse of `through`. */
  private pointing = new Map<string, string>();
  private listeners = new Map<string, Set<() => void>>();

  write(turnId: string, next: EdgeRecord): void {
    const old = this.records.get(turnId);
    if (old && old.owner === next.owner && old.through === next.through && sameRow(old.row, next.row) && sameList(old.kept, next.kept)) return;
    this.drop(turnId);
    this.records.set(turnId, next);
    if (next.through) this.pointing.set(next.through, turnId);
  }

  private drop(turnId: string): void {
    const through = this.records.get(turnId)?.through;
    if (through && this.pointing.get(through) === turnId) this.pointing.delete(through);
    this.records.delete(turnId);
  }

  forget(turnId: string, owner: object): void {
    if (this.records.get(turnId)?.owner === owner) this.drop(turnId);
  }

  read(turnId: string | undefined): ChatRow | undefined {
    let id = turnId;
    for (let hops = this.records.size; id && hops >= 0; hops -= 1) {
      const rec = this.records.get(id);
      if (rec?.kept?.length) return UPDATES_LINE;
      if (!rec?.through) return rec?.row;
      id = rec.through;
    }
    return undefined;
  }

  /** What stayed out of the chat from the end of `turnId` up to the last row on screen, oldest first. */
  kept(turnId: string | undefined): ChatBlock[] {
    const out: ChatBlock[][] = [];
    let id = turnId;
    for (let hops = this.records.size; id && hops >= 0; hops -= 1) {
      const rec = this.records.get(id);
      if (!rec) break;
      out.push([...(rec.kept ?? [])]);
      id = rec.through;
    }
    return out.reverse().flat();
  }

  announce(turnId: string): void {
    let id: string | undefined = turnId;
    for (let hops = this.records.size; id && hops >= 0; hops -= 1) {
      this.listeners.get(id)?.forEach((fn) => fn());
      id = this.pointing.get(id);
    }
  }

  subscribe(turnId: string | undefined, fn: () => void): () => void {
    if (!turnId) return () => undefined;
    let set = this.listeners.get(turnId);
    if (!set) this.listeners.set(turnId, (set = new Set()));
    set.add(fn);
    return () => {
      set.delete(fn);
      if (set.size === 0 && this.listeners.get(turnId) === set) this.listeners.delete(turnId);
    };
  }
}

const tails = new TurnEdge();
const heads = new TurnEdge();

/** The last row of the turn above. Siblings render in order, so it is right on the first paint. */
export function useChatTail(turnId: string | undefined): ChatRow | undefined {
  const subscribe = React.useCallback((fn: () => void) => tails.subscribe(turnId, fn), [turnId]);
  const read = () => tails.read(turnId);
  return React.useSyncExternalStore(subscribe, read, read);
}

const NONE: readonly ChatBlock[] = [];

/** What the captain wrote since the last row above a turn that stays out of the chat, oldest first. */
export function useKeptAbove(turnId: string | undefined): readonly ChatBlock[] {
  const last = React.useRef(NONE);
  const subscribe = React.useCallback((fn: () => void) => tails.subscribe(turnId, fn), [turnId]);
  const read = () => {
    const next = tails.kept(turnId);
    return sameList(last.current, next) ? last.current : (last.current = next);
  };
  return React.useSyncExternalStore(subscribe, read, read);
}

/**
 * True for the last row of its group, the one that carries the avatar (TON-382). The turn below renders
 * after this one, so its first row is read again before paint. Used only by the avatar itself: a
 * change below never renders the message again.
 */
export function useGroupEnd(place: RowPlace | undefined): boolean {
  const turnId = place?.belowTurnId;
  const [head, setHead] = React.useState(() => heads.read(turnId));
  React.useLayoutEffect(() => {
    const look = () => setHead(heads.read(turnId));
    look();
    return heads.subscribe(turnId, look);
  }, [turnId]);
  return !place || !joinsGroup(place.row, turnId ? head : place.below);
}

/**
 * Publishes a turn's first and last row for the turns around it, or, for a turn that draws nothing,
 * which turns stand above and below it. Renders nothing. When a silent turn gets its final message
 * another publisher takes over, so a publisher only removes what is still its own.
 */
export function ChatRowsPublisher({ turnId, head, tail, above, below, keptFirst, keptLast }: {
  turnId: string;
  head?: ChatRow;
  tail?: ChatRow;
  above?: string;
  below?: string;
  /** Hidden updates above its first row and below its last one. A turn without rows gives them as both. */
  keptFirst?: readonly ChatBlock[];
  keptLast?: readonly ChatBlock[];
}): null {
  const [owner] = React.useState(() => ({}));
  const write = () => {
    tails.write(turnId, { row: tail, through: above, kept: keptLast, owner });
    heads.write(turnId, { row: head, through: below, kept: keptFirst, owner });
  };
  write();
  const announced = React.useRef<{ turnId: string; tail?: ChatRow; head?: ChatRow; keptFirst?: readonly ChatBlock[]; keptLast?: readonly ChatBlock[] } | null>(null);
  React.useLayoutEffect(() => {
    write();
    const was = announced.current;
    announced.current = { turnId, tail: tails.read(turnId), head: heads.read(turnId), keptFirst, keptLast };
    if (was?.turnId !== turnId || !sameRow(was.tail, announced.current.tail) || !sameList(was.keptLast, keptLast)) tails.announce(turnId);
    if (was?.turnId !== turnId || !sameRow(was.head, announced.current.head) || !sameList(was.keptFirst, keptFirst)) heads.announce(turnId);
  });
  React.useEffect(
    () => () => {
      tails.forget(turnId, owner);
      heads.forget(turnId, owner);
    },
    [turnId, owner],
  );
  return null;
}
