/** What somebody types into a terminal while it has no connection (TON-581). */

const ESC = "\u001b";
/** What a terminal sends by itself: where its cursor is, what it can do, its colors, its focus, and the pointer. */
const BY_ITSELF = new RegExp(
  `^(?:${ESC}(?:\\[[IO]|\\[\\d+;\\d+R|\\[[?>=][\\d;]*[cuRn]|\\[\\d*n|\\[\\??[\\d;]*\\$y|\\[<[\\d;]+[Mm]|\\[M[^]{3}|\\][^\\u0007${ESC}]*(?:\\u0007|${ESC}\\\\)|P[^${ESC}]*${ESC}\\\\))+$`,
);

export function isTypedInput(data: string): boolean {
  return data.length > 0 && !BY_ITSELF.test(data);
}

/** What a terminal answers to a program. The pointer is the person's, and stays in its order with the keys. */
export function isTerminalReply(data: string): boolean {
  return data.length > 0 && !isTypedInput(data) && !data.includes(`${ESC}[<`) && !data.includes(`${ESC}[M`);
}

/** As much as the server takes at once would be 2 MB. Nobody types that, and a paste of that size is better done again. */
export const MAX_HELD_INPUT = 64 * 1024;
/** Ctrl and an arrow. Anything longer is a paste. */
const LONGEST_KEY = 6;

export class HeldInput {
  private parts: string[] = [];
  private size = 0;

  /** False: there is no room for it, and the person has to know. */
  add(data: string): boolean {
    if (this.size + data.length > MAX_HELD_INPUT) return false;
    this.parts.push(data);
    this.size += data.length;
    return true;
  }

  /** Whether somebody would miss it. woke: the first key only woke the sandbox, and nobody misses that one. */
  matters(woke: boolean): boolean {
    return this.parts.length > (woke && (this.parts[0]?.length ?? 0) <= LONGEST_KEY ? 1 : 0);
  }

  take(): string {
    const all = this.parts.join("");
    this.parts = [];
    this.size = 0;
    return all;
  }
}

export const NEW_SHELL_NOTE = "The earlier shell has ended. This is a new one.";
export const NOT_SENT = "What you typed meanwhile was not sent.";

/**
 * What happens with the held input once there is a shell. Only the shell it was typed for gets it: a new one would run what was
 * meant for an editor.
 */
export function settleHeldInput(
  held: HeldInput,
  shell: { reattached: boolean; hadShell: boolean; woke: boolean; message?: string },
): { send: string; note: string } {
  const lost = held.matters(shell.woke);
  const text = held.take();
  if (shell.reattached || !shell.hadShell) return { send: text, note: shell.message ?? "" };
  return { send: "", note: `${shell.message || NEW_SHELL_NOTE}${lost ? ` ${NOT_SENT}` : ""}` };
}

/** 1, 2, 4, 8 and then every 15 seconds: a server that starts again can take minutes. */
export function shellReconnectDelayMs(attempt: number): number {
  return Math.min(15_000, 1_000 * 2 ** Math.min(attempt, 10));
}
