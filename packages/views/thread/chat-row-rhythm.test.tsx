import { afterEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { CAPTAIN_ROW, INBOUND_ROW, placeTurnRows, type ChatRow } from "./chat-row-groups";
import { ChatRowsPublisher, useChatTail, useGroupEnd } from "./chat-row-rhythm";

useHeadlessReactRoot();

const captain = (startMs = 0): ChatRow => ({ sender: CAPTAIN_ROW, named: true, startMs, endMs: startMs });
const inbound: ChatRow = { sender: INBOUND_ROW, named: false };

const renders = new Map<string, number>();
const shown = new Map<string, { name: boolean; avatar: boolean }>();
afterEach(() => {
  renders.clear();
  shown.clear();
});

function Avatar({ id, place }: { id: string; place: ReturnType<typeof placeTurnRows>[number] }): null {
  renders.set(`avatar:${id}`, (renders.get(`avatar:${id}`) ?? 0) + 1);
  shown.set(id, { name: place.name, avatar: useGroupEnd(place) });
  return null;
}

/** A turn as `TurnView` wires it: its rows from what is above, its edges for its neighbours. */
const Turn = React.memo(function Turn({ id, row, prev, next }: { id: string; row?: ChatRow; prev?: string; next?: string; tick?: number }) {
  renders.set(id, (renders.get(id) ?? 0) + 1);
  const above = useChatTail(prev);
  if (!row) return <ChatRowsPublisher turnId={id} above={prev} below={next} />;
  const [place] = placeTurnRows([{ ...row }], above, next);
  return (
    <>
      <Avatar id={id} place={place!} />
      <ChatRowsPublisher turnId={id} head={place!.row} tail={place!.row} />
    </>
  );
});

interface TurnSpec { id: string; row?: ChatRow; tick?: number }
function mountTurns(initial: TurnSpec[]) {
  let set!: (turns: TurnSpec[]) => void;
  function List() {
    const [turns, setTurns] = React.useState(initial);
    set = setTurns;
    return <>{turns.map((t, i) => <Turn key={t.id} {...t} prev={turns[i - 1]?.id} next={turns[i + 1]?.id} />)}</>;
  }
  const root = mountHeadless(<List />);
  return { root, set: (turns: TurnSpec[]) => React.act(() => set(turns)) };
}

describe("message groups across turns (TON-382)", () => {
  test("the avatar follows the newest message, and comes back when it ends silently", async () => {
    const { root, set } = mountTurns([{ id: "a", row: captain() }]);
    try {
      expect(shown.get("a")).toEqual({ name: true, avatar: true });
      await set([{ id: "a", row: captain() }, { id: "b", row: captain(1) }]);
      expect(shown.get("a")).toEqual({ name: true, avatar: false });
      expect(shown.get("b")).toEqual({ name: false, avatar: true });
      await set([{ id: "a", row: captain() }, { id: "b" }]);
      expect(shown.get("a")).toEqual({ name: true, avatar: true });
    } finally {
      root.unmount();
    }
  });

  test("a row that repeats itself (streaming) renders nobody else", async () => {
    const list = (tick: number): TurnSpec[] => [{ id: "a", row: captain() }, { id: "b", row: captain(1), tick }, { id: "c", row: inbound }];
    const { root, set } = mountTurns(list(0));
    try {
      const before = new Map(renders);
      const [a, c] = [list(0)[0]!, list(0)[2]!];
      await set([a, { id: "b", row: captain(1), tick: 0 }, c]);
      renders.clear();
      for (let tick = 1; tick <= 50; tick++) await set([a, { id: "b", row: captain(1), tick }, c]);
      expect(before.get("b")).toBeGreaterThan(0);
      expect(renders.get("b")).toBe(50);
      for (const id of ["a", "avatar:a", "c", "avatar:c"]) expect([id, renders.get(id) ?? 0]).toEqual([id, 0]);
    } finally {
      root.unmount();
    }
  });

  test("hundreds of silent turns in between are skipped without a render chain", async () => {
    const silent = Array.from({ length: 400 }, (_, i) => ({ id: `s${i}` }));
    const top = { id: "a", row: captain() };
    const { root, set } = mountTurns([top, ...silent, { id: "z", row: captain(1) }]);
    try {
      expect(shown.get("a")).toEqual({ name: true, avatar: false });
      expect(shown.get("z")).toEqual({ name: false, avatar: true });
      await set([top, ...silent, { id: "z", row: inbound }]);
      expect(shown.get("a")).toEqual({ name: true, avatar: true });
      await set([{ id: "a", row: inbound }, ...silent, { id: "z", row: captain(1) }]);
      expect(shown.get("z")).toEqual({ name: true, avatar: true });
    } finally {
      root.unmount();
    }
  });
});
