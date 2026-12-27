/**
 * A paste from the clipboard takes a moment to read, and by then the shell can be another one (TON-583). It goes only to the
 * shell it was meant for, and what is typed meanwhile comes after it.
 */
export interface ShellPasteOptions {
  /** Another number means another shell. */
  shell: () => number;
  read: () => Promise<string | null>;
  paste: (text: string) => void;
  send: (data: string) => void;
  /** Something was dropped. */
  onLost: () => void;
}

/** The browser can ask the person first. Nobody's keys wait for that. */
export const PASTE_HOLDS_KEYS_MS = 1_000;

export class ShellPaste {
  private waiting: string[] | null = null;

  constructor(private readonly options: ShellPasteOptions) {}

  async start(): Promise<void> {
    const { shell, read, paste, onLost } = this.options;
    const meantFor = shell();
    const keys: string[] = [];
    this.waiting ??= keys;
    const letGo = () => {
      if (this.waiting !== keys) return;
      this.waiting = null;
      if (shell() === meantFor) for (const key of keys) this.options.send(key);
      else if (keys.length > 0) onLost();
    };
    const timer = setTimeout(letGo, PASTE_HOLDS_KEYS_MS);
    const text = await read();
    clearTimeout(timer);
    if (text && shell() === meantFor) {
      const held = this.waiting;
      this.waiting = null; // what it writes itself doesn't wait
      paste(text);
      this.waiting = held;
    } else if (text) {
      onLost();
      if (this.waiting === keys) keys.length = 0; // said once
    }
    letGo();
  }

  /** What the terminal wants to send. */
  input(data: string): void {
    if (this.waiting) this.waiting.push(data);
    else this.options.send(data);
  }
}
