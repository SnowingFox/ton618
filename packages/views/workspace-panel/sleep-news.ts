import { formatDuration } from "@ton618/ui";

/** The server's word on when an open terminal or desktop lets its sandbox sleep (TON-583). */
export interface SleepNews {
  /** By this computer's clock. */
  at: number;
  /** No key changes it. */
  final: boolean;
  /** What runs in it ends then. */
  ends: boolean;
}

/** The frame `sleeps`: null = it stays awake. */
export function readSleepNews(frame: { sleepsIn?: unknown; final?: unknown; ends?: unknown }, now = Date.now()): SleepNews | null {
  if (typeof frame.sleepsIn !== "number" || frame.sleepsIn <= 0) return null;
  return { at: now + frame.sleepsIn * 1000, final: frame.final === true, ends: frame.ends === true };
}

/** A text frame of a desktop's connection. undefined = it says nothing about sleep. */
export function readDesktopFrame(raw: string): SleepNews | null | "asleep" | "too late" | undefined {
  try {
    const frame = JSON.parse(raw) as { type?: unknown; code?: unknown; unsent?: unknown; sleepsIn?: unknown; final?: unknown; ends?: unknown } | null;
    if (frame?.type === "sleeps") return readSleepNews(frame);
    if (frame?.type === "error" && frame.code === "sandbox_sleeping") return frame.unsent === true ? "too late" : "asleep";
  } catch {
    // Not ours.
  }
  return undefined;
}

/** The line before the sleep. The time is its end, so that nothing moves while it counts down. "" = it is over. */
export function sleepWords(news: SleepNews, screen: "shell" | "desktop", now: number): { text: string; time: string } {
  const left = Math.ceil((news.at - now) / 1000);
  let text = "Sleeps";
  if (news.ends) {
    if (screen === "shell") text = news.final ? "Files stay, this shell ends" : "Any key keeps this shell, else it ends";
    else text = news.final ? "Files stay, open programs end" : "Any key keeps it awake, else open programs end";
  } else if (!news.final) text = "Any key keeps it awake, else it sleeps";
  return { text, time: left > 0 ? formatDuration(left * 1000) : "" };
}

/** What the tab says while its sandbox sleeps. ended: what ran in it is gone. Any key or click wakes it. */
export function asleepWords(screen: "shell" | "desktop", ended: boolean): string {
  if (!ended) return "Asleep.";
  return screen === "shell" ? "Asleep. This shell has ended." : "Asleep. Open programs have ended.";
}

export const TOO_LATE = "Your last input came too late and was not sent.";

/** Whether a key says that somebody wants the sandbox back. A shortcut of the browser or a lone Shift doesn't. */
export function isWakingKey(ev: { key: string; metaKey: boolean; ctrlKey: boolean; altKey: boolean }): boolean {
  return !ev.metaKey && !ev.ctrlKey && !ev.altKey && !["Shift", "Control", "Alt", "Meta", "CapsLock", "Tab", "Escape"].includes(ev.key);
}
