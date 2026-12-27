import { describe, expect, test } from "bun:test";
import { ShellPaste } from "./shell-paste";

function open() {
  const seen: string[] = [];
  let shell = 1;
  let answer: (text: string | null) => void = () => undefined;
  const paste = new ShellPaste({
    shell: () => shell,
    read: () => new Promise((resolve) => { answer = resolve; }),
    paste: (text) => paste.input(`<${text}>`),
    send: (data) => seen.push(data),
    onLost: () => seen.push("lost"),
  });
  return { seen, paste, replace: () => { shell += 1; }, answer: (text: string | null) => answer(text) };
}

describe("a paste that takes a moment (TON-583)", () => {
  test("what is typed meanwhile comes after it", async () => {
    const { seen, paste, answer } = open();
    paste.input("a");
    const done = paste.start();
    paste.input("b");
    answer("text");
    await done;
    paste.input("c");
    expect(seen).toEqual(["a", "<text>", "b", "c"]);
  });

  test("another shell gets neither the paste nor the keys, and that is said once", async () => {
    const { seen, paste, answer, replace } = open();
    const done = paste.start();
    paste.input("b");
    replace();
    answer("text");
    await done;
    paste.input("c");
    expect(seen).toEqual(["lost", "c"]);
  });

  test("an empty clipboard loses no key", async () => {
    const { seen, paste, answer } = open();
    const done = paste.start();
    paste.input("b");
    answer(null);
    await done;
    expect(seen).toEqual(["b"]);
  });
});
