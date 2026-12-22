import { afterEach, beforeEach, describe, expect, jest, test } from "bun:test";
import { createSessionWatch, SESSION_HINT_COOLDOWN_MS, type SessionCheck } from "@ton618/core";

// TON-383: other tabs of a signed-out browser stayed on the app. Only a confirmed 401 may move them.
describe("session watch", () => {
  beforeEach(() => void jest.useFakeTimers());
  afterEach(() => void jest.useRealTimers());
  const settle = async () => {
    for (let i = 0; i < 10; i += 1) await Promise.resolve();
  };

  function setup(answers: Array<SessionCheck | Error>) {
    const seen = { checks: 0, ended: 0 };
    const watch = createSessionWatch({
      check: async () => {
        const answer = answers[Math.min(seen.checks, answers.length - 1)]!;
        seen.checks += 1;
        if (answer instanceof Error) throw answer;
        return answer;
      },
      onEnded: () => void (seen.ended += 1),
    });
    return { watch, seen };
  }

  test("a confirmed end is reported once, whatever comes after", async () => {
    const { watch, seen } = setup(["ended"]);
    watch.checkNow();
    watch.checkNow();
    watch.checkSoon();
    await settle();
    watch.checkNow();
    jest.advanceTimersByTime(60_000);
    await settle();
    expect(seen).toEqual({ checks: 1, ended: 1 });
  });

  test("a server that is away signs nobody out, and is asked again until it answers", async () => {
    const { watch, seen } = setup(["unknown", new Error("network"), "unknown", "ended"]);
    watch.checkNow();
    await settle();
    expect(seen).toEqual({ checks: 1, ended: 0 });
    for (const wait of [2_000, 4_000]) {
      jest.advanceTimersByTime(wait);
      await settle();
    }
    expect(seen).toEqual({ checks: 3, ended: 0 });
    jest.advanceTimersByTime(8_000);
    await settle();
    expect(seen).toEqual({ checks: 4, ended: 1 });
  });

  test("a burst of 401s asks once per cooldown, and the last hint is never lost", async () => {
    const { watch, seen } = setup(["active", "ended"]);
    watch.checkSoon();
    await settle();
    for (let i = 0; i < 40; i += 1) watch.checkSoon();
    await settle();
    expect(seen).toEqual({ checks: 1, ended: 0 });
    jest.advanceTimersByTime(SESSION_HINT_COOLDOWN_MS);
    await settle();
    expect(seen).toEqual({ checks: 2, ended: 1 });
  });

  test("a change while a check is under way is checked again: that answer may be older", async () => {
    const { watch, seen } = setup(["active", "ended"]);
    watch.checkNow();
    watch.checkNow();
    await settle();
    expect(seen).toEqual({ checks: 2, ended: 1 });
  });

  test("a hint while the running check answers `active` still counts", async () => {
    const { watch, seen } = setup(["active", "ended"]);
    watch.checkNow();
    watch.checkSoon();
    await settle();
    jest.advanceTimersByTime(SESSION_HINT_COOLDOWN_MS);
    await settle();
    expect(seen).toEqual({ checks: 2, ended: 1 });
  });

  test("a stopped watch does nothing", async () => {
    const { watch, seen } = setup(["unknown", "ended"]);
    watch.checkNow();
    await settle();
    watch.stop();
    jest.advanceTimersByTime(60_000);
    watch.checkNow();
    await settle();
    expect(seen).toEqual({ checks: 1, ended: 0 });
  });
});
