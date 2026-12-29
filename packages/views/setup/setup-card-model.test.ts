import { describe, expect, test } from "bun:test";
import { resolveSetupCard, type SetupCardInput } from "./setup-card-model";
import { resolveSetupProgress, type SetupStep } from "./setup-progress";

const LOADED = { github: true, devices: true, subscription: true, threads: true };
const fresh = resolveSetupProgress({ github: { appConfigured: true, installations: [] }, devices: [] }, LOADED);
const finished = resolveSetupProgress(
  { githubUnavailable: true, localMode: true, subscription: { gateway: { magpieReachable: true } }, myThreads: [{ id: "t" }] },
  LOADED,
);
const unknown = resolveSetupProgress({}, { ...LOADED, devices: false });
const item = (id: string, more?: Partial<SetupStep>): SetupStep => ({ id, label: id, action: `Do ${id}`, done: false, ...more });
const need = (more?: Partial<SetupStep>) => item("acme", { required: true, order: 90, ...more });
const card = (over: Partial<SetupCardInput>) =>
  resolveSetupCard({ progress: fresh, settled: true, items: [], closedKnown: true, closed: false, ...over });
const ids = (progress: { steps: SetupStep[] } | null) => progress && progress.steps.map((s) => s.id).join(" ");

const OWN = "github device subscription thread";

describe("the card without added items", () => {
  test("open, closed, opened again from the menu, finished", () => {
    expect(ids(card({}).shown)).toBe(OWN);
    expect(card({}).closable).toBe(true);
    expect(card({ closed: true }).shown).toBeNull();
    expect(card({ closed: true }).all?.done).toBe(0); // the menu still counts them
    expect(ids(card({ closed: true, forced: true }).shown)).toBe(OWN);
    expect(card({ progress: finished }).shown).toBeNull();
    expect(card({ progress: finished, forced: true }).shown?.complete).toBe(true);
  });

  test("it waits for its data, and stands back for Connect your GitHub", () => {
    expect(card({ progress: unknown, settled: false })).toEqual({ all: null, shown: null, closable: false, first: true });
    expect(card({ progress: unknown }).shown).toBeNull();
    expect(card({ closedKnown: false }).shown).toBeNull();
    expect(card({ ownGitHub: true }).shown).toBeNull();
  });

  test("the Magpie card comes when it was closed or finished", () => {
    expect(card({}).first).toBe(true);
    expect(card({ closed: true }).first).toBe(false);
    expect(card({ progress: finished }).first).toBe(false);
  });
});

describe("an added item", () => {
  test("stands at its place, or last, and can be closed like the others", () => {
    expect(ids(card({ items: [item("x", { order: 25 })] }).shown)).toBe("github device x subscription thread");
    const last = card({ items: [item("x")] });
    expect(ids(last.shown)).toBe(`${OWN} x`);
    expect(last.closable).toBe(true);
    expect(card({ items: [item("x")], closed: true }).shown).toBeNull();
    expect(ids(card({ progress: finished, items: [item("x")] }).shown)).toBe("device subscription thread x");
  });
});

describe("a required item", () => {
  test("is the next step, and the card has no close button", () => {
    const open = card({ items: [need()] });
    expect(ids(open.shown)).toBe(`acme ${OWN}`);
    expect(open.shown?.next?.id).toBe("acme");
    expect(open.closable).toBe(false);
    expect(open.first).toBe(true);
  });

  test("who closed the card sees only the required ones, with the finished ones among them", () => {
    const closed = card({ closed: true, items: [need(), need({ id: "beta", order: 5, done: true }), item("x")] });
    expect(ids(closed.shown)).toBe("beta acme");
    expect(closed.shown?.done).toBe(1);
    expect(closed.closable).toBe(false);
    expect(closed.first).toBe(true);
    expect(closed.all?.total).toBe(7); // the menu counts all of them
    expect(ids(card({ closed: true, forced: true, items: [need()] }).shown)).toBe(`acme ${OWN}`);
  });

  test("shows next to Connect your GitHub, without the steps that this one stands for", () => {
    expect(ids(card({ ownGitHub: true, items: [need()] }).shown)).toBe("acme");
  });

  test("shows after everything else is finished", () => {
    expect(ids(card({ progress: finished, items: [need()] }).shown)).toBe("acme device subscription thread");
  });

  test("once done, the card is as before", () => {
    const done = [need({ done: true })];
    expect(card({ items: done }).closable).toBe(true);
    expect(card({ items: done, closed: true })).toMatchObject({ shown: null, first: false });
    expect(card({ items: done, progress: finished }).shown).toBeNull();
    expect(card({ items: done, ownGitHub: true }).shown).toBeNull();
  });

  test("a failed request of the card's own steps doesn't hide it; one that is under way does", () => {
    expect(card({ progress: unknown, settled: false, items: [need()] }).shown).toBeNull();
    const failed = card({ progress: unknown, items: [need(), item("x")] });
    expect(ids(failed.shown)).toBe("acme");
    expect(ids(failed.all)).toBe("acme");
    expect(card({ closedKnown: false, items: [need()] }).shown).toBeNull();
  });
});
