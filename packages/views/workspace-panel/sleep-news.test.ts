import { describe, expect, test } from "bun:test";
import { asleepWords, isWakingKey, readDesktopFrame, readSleepNews, sleepWords } from "./sleep-news";
import { askForScreen, wasScreenAskedFor } from "./screen-asks";

const line = (news: Parameters<typeof sleepWords>[0], screen: "shell" | "desktop", now = 0) => {
  const w = sleepWords(news, screen, now);
  return `${w.text} ${w.time ? `in ${w.time}` : "now"}`;
};

describe("the line before a sandbox sleeps (TON-583)", () => {
  test("it says what is true for this sandbox", () => {
    const news = { at: 120_000, final: false, ends: true };
    expect(line(news, "shell")).toBe("Any key keeps this shell, else it ends in 2m 0s");
    expect(line(news, "desktop")).toBe("Any key keeps it awake, else open programs end in 2m 0s");
    expect(line({ ...news, ends: false }, "shell", 61_000)).toBe("Any key keeps it awake, else it sleeps in 59s");
    expect(line({ ...news, final: true }, "shell")).toBe("Files stay, this shell ends in 2m 0s");
    expect(line({ ...news, final: true }, "desktop")).toBe("Files stay, open programs end in 2m 0s");
    expect(line({ ...news, final: true, ends: false }, "shell")).toBe("Sleeps in 2m 0s");
    expect(line(news, "shell", 130_000)).toBe("Any key keeps this shell, else it ends now");
    expect(asleepWords("shell", true)).toBe("Asleep. This shell has ended.");
    expect(asleepWords("desktop", true)).toBe("Asleep. Open programs have ended.");
    expect(asleepWords("desktop", false)).toBe("Asleep.");
  });

  test("the server's frames", () => {
    expect(readSleepNews({ sleepsIn: 120, ends: true }, 1000)).toEqual({ at: 121_000, final: false, ends: true });
    expect(readSleepNews({})).toBeNull();
    expect(readDesktopFrame('{"type":"sleeps"}')).toBeNull();
    expect(readDesktopFrame('{"type":"error","code":"sandbox_sleeping"}')).toBe("asleep");
    expect(readDesktopFrame('{"type":"error","code":"sandbox_sleeping","unsent":true}')).toBe("too late");
    expect([readDesktopFrame("{"), readDesktopFrame("null"), readDesktopFrame('{"type":"pong"}')]).toEqual([undefined, undefined, undefined]);
  });

  test("a shortcut of the browser wakes nothing", () => {
    const key = (k: string, mod = {}) => isWakingKey({ key: k, metaKey: false, ctrlKey: false, altKey: false, ...mod });
    expect([key("a"), key("Enter"), key(" "), key("ArrowUp")]).toEqual([true, true, true, true]);
    expect([key("r", { metaKey: true }), key("Shift"), key("Tab"), key("t", { ctrlKey: true })]).toEqual([false, false, false, false]);
  });

  test("a click counts for the tab it opened, and only right then", () => {
    askForScreen("t", "shell", "sbx_1", 1000);
    expect(wasScreenAskedFor("t", "shell", "sbx_1", 1500)).toBe(true);
    expect(wasScreenAskedFor("t", "desktop", "sbx_1", 1500)).toBe(false);
    expect(wasScreenAskedFor("t", "shell", "sbx_2", 1500)).toBe(false);
    expect(wasScreenAskedFor("t", "shell", "sbx_1", 5000)).toBe(false);
    askForScreen("t", "shell", null);
    expect(wasScreenAskedFor("t", "shell", null)).toBe(false);
  });
});
