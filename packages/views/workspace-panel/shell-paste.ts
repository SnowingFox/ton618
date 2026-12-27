/**
 * A paste from the clipboard takes a moment to read, and by then the shell can be another one (TON-583). Everything stays in
 * the order in which the person did it, and what was meant for one shell never reaches another or takes something from it.
 */
export interface ShellPasteOptions {
  /** Another number means another shell. */
  shell: () => number;
  read: () => Promise<string | null>;
  paste: (text: string) => void;
  send: (data: string) => void;
  /** What the terminal answers by itself doesn't wait: a program may be asking for it. */
  isReply: (data: string) => boolean;
  /** Something was dropped. */
  onLost: () => void;
}

/** The browser can ask the person first. After that the paste and what was typed behind it are dropped, and that is said. */
export const PASTE_WAITS_MS = 10_000;

type Entry = { keys: string } | { read: "waits" | "done"; text: string };

/** What waits for one shell, behind a paste that is still read. */
interface Queue {
  shell: number;
  entries: Entry[];
  told: boolean;
}

export class ShellPaste {
  private queue: Queue | null = null;
  private writes = false;

  constructor(private readonly options: ShellPasteOptions) {}

  async start(): Promise<void> {
    const queue = (this.queue = this.current() ?? { shell: this.options.shell(), entries: [], told: false });
    const entry: Entry = { read: "waits", text: "" };
    queue.entries.push(entry);
    const timer = setTimeout(() => this.drop(queue, true), PASTE_WAITS_MS);
    entry.text = (await this.options.read()) ?? "";
    clearTimeout(timer);
    entry.read = "done";
    if (this.current() === queue) this.goOn(queue);
    else this.drop(queue, entry.text !== "");
  }

  /** What the terminal wants to send. */
  input(data: string): void {
    const queue = this.writes || this.options.isReply(data) ? null : this.current();
    if (queue) queue.entries.push({ keys: data });
    else this.options.send(data);
  }

  /** The queue of the shell that is there now. That of an earlier one goes. */
  private current(): Queue | null {
    const queue = this.queue;
    if (queue && queue.shell !== this.options.shell()) this.drop(queue, queue.entries.some((entry) => "keys" in entry));
    return this.queue;
  }

  private goOn(queue: Queue): void {
    for (let first = queue.entries[0]; first; first = queue.entries[0]) {
      if ("read" in first && first.read === "waits") return;
      queue.entries.shift();
      if ("keys" in first) this.options.send(first.keys);
      else if (first.text) {
        this.writes = true; // the terminal hands the text back to input
        try {
          this.options.paste(first.text);
        } finally {
          this.writes = false;
        }
      }
    }
    this.queue = null;
  }

  private drop(queue: Queue, lost: boolean): void {
    if (this.queue === queue) this.queue = null;
    queue.entries = [];
    if (!lost || queue.told) return;
    queue.told = true;
    this.options.onLost();
  }
}
