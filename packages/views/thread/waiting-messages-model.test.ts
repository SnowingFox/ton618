import { afterEach, describe, expect, test } from "bun:test";
import { resetLocalSends, type MessageSource, type QueuedMessage, type TurnRecord } from "@ton618/core";
import { disputed, goneWaiting, keepWaiting, leaveWaiting, nextWaiting, NOTHING_WAITS, releaseWaiting, waitingTurn, waitingTurnId, type WaitingState } from "./waiting-messages-model";

// Waiting messages and the turns they become arrive over two sockets, in any order (TON-433). Each message has
// exactly one row at every moment: its own, or that of its turn.

const at = (s: number) => new Date(Date.UTC(2026, 11, 23, 10, 0, s)).toISOString();
const crew: MessageSource = { kind: "thread", threadId: "th-11", threadCode: "TH-11", title: "Sidebar" };
const q = (id: string, over: Partial<QueuedMessage> = {}): QueuedMessage => ({ id, threadId: "t", senderUserId: "me", message: `text ${id}`, createdAt: at(10), ...over });
const turn = (id: string, userMessage: string, over: Partial<TurnRecord> = {}): TurnRecord =>
  ({ id, threadId: "t", userMessage, senderUserId: "me", harness: "codex", modelKey: "m", routeId: "r", status: "running", startedAt: at(20), ...over }) as TurnRecord;
const OLD = turn("old", "earlier", { startedAt: at(1), status: "completed" });

/** Feeds the changes in, as the page renders them. */
function run(steps: readonly { queue?: QueuedMessage[]; turns?: TurnRecord[] }[], { inChat = false, from = NOTHING_WAITS } = {}): WaitingState {
  let state = from;
  let queue: QueuedMessage[] = [];
  let turns = [OLD];
  for (const step of steps) {
    ({ queue = queue, turns = turns } = step);
    state = nextWaiting(state, { queue, turns, inChat, settled: true });
  }
  return state;
}
const waiting = (s: WaitingState) => s.entries.filter((e) => !e.leaving).map((e) => e.queued.id);
const leaving = (s: WaitingState) => s.entries.filter((e) => e.leaving).map((e) => e.queued.id);
afterEach(resetLocalSends);

describe("a message whose turn starts", () => {
  const started = [OLD, turn("new", "text a")];
  for (const [order, steps] of [
    ["the turn shows first", [{ queue: [q("a")] }, { turns: started }, { queue: [] }]],
    ["the queue changes first", [{ queue: [q("a")] }, { queue: [] }, { turns: started }]],
  ] as const) {
    test(`${order}: the turn takes over its row, and no row is there twice`, () => {
      const state = run(steps.map((s) => ({ ...s })) as never);
      expect(state.entries).toEqual([]);
      expect(state.taken.get("new")?.key).toBe(waitingTurnId("a"));
    });
  }

  test("an older answer of the server can't bring it back", () => {
    expect(waiting(run([{ queue: [q("a")] }, { turns: started }, { queue: [q("a")] }]))).toEqual([]);
  });

  test("one sender's messages become one turn; the next sender waits on", () => {
    const state = run([{ queue: [q("a"), q("b"), q("c", { source: crew })] }, { turns: [OLD, turn("new", "text a\n\ntext b")] }]);
    expect(state.taken.get("new")).toMatchObject({ key: waitingTurnId("a"), joined: [waitingTurnId("b")] });
    expect(waiting(state)).toEqual(["c"]);
  });

  describe("files sent as a message of their own", () => {
    const file = { id: "f", kind: "file", name: "a.txt" } as const;
    const files = q("b", { message: "", attachments: [file] });
    for (const [order, between] of [["turn first", { turns: started }], ["queue first", { queue: [] }]] as const) {
      test(`${order}: they join the turn when they leave the queue with its text`, () => {
        const state = run([{ queue: [q("a"), files] }, { ...between } as never, { queue: [], turns: started }]);
        expect(state.taken.get("new")).toMatchObject({ attachments: [file], joined: [waitingTurnId("b")] });
        expect(state.entries).toEqual([]);
      });
    }
    for (const [order, between] of [["turn first", { turns: started }], ["queue first", { queue: [files] }]] as const) {
      test(`${order}: they wait on when the queue still lists them, and can fail later`, () => {
        const state = run([{ queue: [q("a"), files] }, { ...between } as never, { queue: [files], turns: started }]);
        expect(state.taken.get("new")?.attachments).toBeUndefined();
        expect(waiting(state)).toEqual(["b"]);
        const failed = nextWaiting(state, { queue: [{ ...files, startError: "offline" }], turns: started, inChat: false, settled: true });
        expect(failed.entries[0]!.queued.startError).toBe("offline");
      });
    }
    test("behind a command, or a reply to another message, they never join", () => {
      for (const head of [q("a", { message: "/review" }), q("a", { replyTo: { turnId: "old", senderName: "Me", preview: "earlier" } }), q("a", { intent: "outcome_new" })]) {
        const turns = [OLD, turn("new", head.message)];
        for (const steps of [[{ queue: [head, files] }, { turns }, { queue: [] }], [{ queue: [head, files] }, { queue: [] }, { turns }]]) {
          expect(run(steps).taken.get("new")?.attachments).toBeUndefined();
        }
        expect(waiting(run([{ queue: [head, files] }, { turns }, { queue: [files] }]))).toEqual(["b"]);
      }
    });
    test("one between them that could not start doesn't part them", () => {
      const stuck = q("x", { startError: "offline" });
      const state = run([{ queue: [q("a"), stuck, files] }, { turns: started }, { queue: [stuck] }]);
      expect(state.taken.get("new")?.attachments).toEqual([file]);
      expect(waiting(state)).toEqual(["x"]);
    });
  });

  test("a message that could not start after all shows again, with the reason", () => {
    const state = run([{ queue: [q("a")] }, { turns: started }, { queue: [q("a", { startError: "offline" })] }]);
    expect(waiting(state)).toEqual(["a"]);
  });

  test("the same command twice, and the page opens after the first has started: the second gets its image and row back", () => {
    const image = { id: "i", kind: "image", name: "a.png", blobId: "b" } as const;
    const second = q("b", { message: "/review", attachments: [image] });
    const running = turn("new", "/review");
    const wrong = run([{ queue: [second], turns: [OLD, running] }]);
    expect(wrong.taken.get("new")?.attachments).toHaveLength(1);
    for (const [from, queue] of [[keepWaiting(wrong, "b"), [second]], [wrong, [{ ...second, startError: "offline" }]]] as const) {
      const right = nextWaiting(from, { queue, turns: [OLD, running], inChat: false, settled: true });
      expect(right.taken.get("new")?.attachments).toBeUndefined();
      expect(waiting(right)).toEqual(["b"]);
      // The turn is drawn in the row it took; the message needs one of its own.
      expect(right.entries[0]!.key).not.toBe(right.taken.get("new")!.key);
    }
  });

  test("a message that comes back stands where the queue has it", () => {
    const three = [q("a"), q("b"), q("c")];
    const without = leaveWaiting(run([{ queue: three }]), ["a"], true);
    expect(waiting(nextWaiting(keepWaiting(goneWaiting(without, "a"), "a"), { queue: three, turns: [OLD], inChat: false, settled: true }))).toEqual(["a", "b", "c"]);
  });

  test("the queue goes on listing it: disputed, until the server has said that it waits", () => {
    const listed = [q("a")];
    const state = run([{ queue: listed }, { turns: started }]);
    expect(disputed(state, listed)).toEqual(["a"]);
    expect(disputed(state, [])).toEqual([]);
    expect(waiting(nextWaiting(keepWaiting(state, "a"), { queue: listed, turns: started, inChat: false, settled: true }))).toEqual(["a"]);
  });

  test("the same words sent earlier, by somebody else or by a thread are not it", () => {
    for (const other of [turn("x", "text a", { startedAt: at(2) }), turn("x", "text a", { senderUserId: "ana" }), turn("x", "text a", { source: crew })]) {
      const turns = other.startedAt === at(2) ? [other, OLD] : [OLD, other];
      expect(waiting(run([{ queue: [q("a")], turns: other.startedAt === at(2) ? turns : [OLD] }, { turns }]))).toEqual(["a"]);
    }
  });

  test("a wrong clock on the server doesn't matter: its turn is below the ones that were there", () => {
    const state = run([{ queue: [q("a")] }, { turns: [OLD, turn("new", "text a", { startedAt: at(3) })] }]);
    expect(state.taken.has("new")).toBe(true);
  });
});

describe("a plan", () => {
  test("waits as a plan, and its turn takes over its row", () => {
    const plan = q("a", { planMode: true });
    expect(waitingTurn(plan).planMode).toBe(true);
    const s = run([{ queue: [plan] }, { queue: [], turns: [OLD, turn("t1", "text a", { planMode: true })] }]);
    expect(waiting(s)).toEqual([]);
    expect(s.taken.get("t1")?.messages.map((m) => m.id)).toEqual(["a"]);
  });
  test("never joins what was sent before it; what was sent behind it joins the plan", () => {
    const [before, plan, behind] = [q("a"), q("b", { planMode: true }), q("c")];
    const one = run([{ queue: [before, plan, behind] }, { queue: [plan, behind], turns: [OLD, turn("t1", "text a")] }]);
    expect(waiting(one)).toEqual(["b", "c"]);
    const two = run([{ queue: [], turns: [OLD, turn("t1", "text a"), turn("t2", "text b\n\ntext c", { planMode: true })] }], { from: one });
    expect(waiting(two)).toEqual([]);
    expect(two.taken.get("t2")?.messages.map((m) => m.id)).toEqual(["b", "c"]);
  });
});

describe("what waits longer", () => {
  test("a message that could not start, or stands behind a cut run, is never taken for a new one with its words", () => {
    for (const over of [{ startError: "offline" }, { afterCut: "old" }]) {
      expect(waiting(run([{ queue: [q("a", over)] }, { turns: [OLD, turn("new", "text a")] }]))).toEqual(["a"]);
    }
  });

  test("behind a cut run, Send lets its turn take it", () => {
    const cut = run([{ queue: [q("a", { afterCut: "old" })] }]);
    const state = nextWaiting(releaseWaiting(cut, "old"), { queue: [q("a", { afterCut: "old" })], turns: [OLD, turn("new", "text a")], inChat: false, settled: true });
    expect(state.taken.has("new")).toBe(true);
  });
});

describe("a crew message in a captain's chat", () => {
  const report = q("a", { source: crew, message: '[message from TH-11 "Sidebar"]\ndone' });
  test("shows while it waits and goes when its turn starts, right above that turn", () => {
    expect(waiting(run([{ queue: [report] }], { inChat: true }))).toEqual(["a"]);
    const state = run([{ queue: [report] }, { turns: [OLD, turn("new", report.message, { source: crew })] }], { inChat: true });
    expect(leaving(state)).toEqual(["a"]);
    expect(state.entries[0]!.startedTurn).toBe("new");
    expect(goneWaiting(state, "a").entries).toEqual([]);
  });
  test("a second report with the same words waits on", () => {
    const again = { ...report, id: "b", createdAt: at(12), attachments: undefined };
    const first = run([{ queue: [report, q("mine"), again] }, { turns: [OLD, turn("new", report.message, { source: crew })] }], { inChat: true });
    const state = run([{ queue: [q("mine"), again], turns: [OLD, turn("new", report.message, { source: crew })] }], { inChat: true, from: goneWaiting(first, "a") });
    expect(waiting(state)).toEqual(["mine", "b"]);
  });
  test("stays in an ordinary thread", () => {
    const state = run([{ queue: [report] }, { turns: [OLD, turn("new", report.message, { source: crew })] }]);
    expect(state.taken.get("new")?.key).toBe(waitingTurnId("a"));
  });
  test("crew updates and timers have no row", () => {
    expect(run([{ queue: [q("a", { source: { kind: "timer" } }), q("b", { source: { kind: "crew_update" } })] }]).entries).toEqual([]);
  });
});

describe("withdrawing", () => {
  test("fades out at once, also while the queue still lists it, and comes back when the server refuses", () => {
    const state = nextWaiting(leaveWaiting(run([{ queue: [q("a")] }]), ["a"], true), { queue: [q("a")], turns: [OLD], inChat: false, settled: true });
    expect([waiting(state), leaving(state)]).toEqual([[], ["a"]]);
    expect(waiting(nextWaiting(keepWaiting(state, "a"), { queue: [q("a")], turns: [OLD], inChat: false, settled: true }))).toEqual(["a"]);
  });
  test("one that left the queue without a turn goes too", () => {
    const state = leaveWaiting(run([{ queue: [q("a")] }, { queue: [] }]), ["a"], false);
    expect(leaving(state)).toEqual(["a"]);
  });
});

test("nothing new gives the same state, and a message keeps its turn object, so no row renders again", () => {
  const input = { queue: [q("a")], turns: [OLD], inChat: true, settled: true };
  const state = nextWaiting(NOTHING_WAITS, input);
  expect(nextWaiting(state, input)).toBe(state);
  expect(waitingTurn(input.queue[0]!)).toBe(waitingTurn(input.queue[0]!));
});

test("an uploaded image has an address to load it from", () => {
  const image = { id: "img 1", kind: "image", name: "a.png", blobId: "b" } as const;
  expect(waitingTurn(q("a", { attachments: [image] })).attachments![0]!.dataUrl).toBe("/api/threads/t/attachments/img%201");
});
