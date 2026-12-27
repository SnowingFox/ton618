import { describe, expect, test } from "bun:test";
import { ShellPaste } from "./shell-paste";

function open() {
  const seen: string[] = [];
  const answers: ((text: string | null) => void)[] = [];
  let shell = 1;
  const paste = new ShellPaste({
    shell: () => shell,
    read: () => new Promise((resolve) => void answers.push(resolve)),
    paste: (text) => paste.input(`<${text}>`),
    send: (data) => seen.push(data),
    isReply: (data) => data === "reply",
    onLost: () => seen.push("lost"),
  });
  const answer = async (n: number, text: string | null) => {
    answers[n]!(text);
    await new Promise((resolve) => setTimeout(resolve, 0));
  };
  return { seen, paste, answer, replace: () => void (shell += 1) };
}

describe("a paste that takes a moment (TON-583)", () => {
  test("what is typed meanwhile comes after it", async () => {
    const { seen, paste, answer } = open();
    paste.input("a");
    void paste.start();
    paste.input("b");
    paste.input("reply");
    await answer(0, "text");
    paste.input("c");
    expect(seen).toEqual(["a", "reply", "<text>", "b", "c"]);
  });

  test("two pastes and the keys between them keep their order, whichever is read first", async () => {
    for (const order of [[0, 1], [1, 0]]) {
      const { seen, paste, answer } = open();
      void paste.start();
      paste.input("-");
      void paste.start();
      paste.input("\r");
      for (const n of order) await answer(n, ["A", "B"][n]!);
      expect(seen).toEqual(["<A>", "-", "<B>", "\r"]);
    }
  });

  test("another shell gets neither the paste nor the keys, and that is said once", async () => {
    const { seen, paste, answer, replace } = open();
    void paste.start();
    paste.input("b");
    replace();
    await answer(0, "text");
    paste.input("c");
    expect(seen).toEqual(["lost", "c"]);
  });

  for (const late of ["old text", "", null]) {
    test(`a paste for an earlier shell takes nothing from the line at the new one (${JSON.stringify(late)})`, async () => {
      const { seen, paste, answer, replace } = open();
      void paste.start();
      replace();
      paste.input("echo ");
      await answer(0, late);
      paste.input("date\r");
      expect(seen.filter((x) => x !== "lost").join("")).toBe("echo date\r");
      expect(seen.includes("lost")).toBe(Boolean(late));
    });
  }

  test("a paste at the new shell has nothing to do with the earlier one", async () => {
    const { seen, paste, answer, replace } = open();
    void paste.start();
    replace();
    void paste.start();
    paste.input("\r");
    await answer(0, "old");
    await answer(1, "new");
    expect(seen).toEqual(["lost", "<new>", "\r"]);
  });

  test("an empty clipboard loses no key", async () => {
    const { seen, paste, answer } = open();
    void paste.start();
    paste.input("b");
    await answer(0, null);
    expect(seen).toEqual(["b"]);
  });
});
