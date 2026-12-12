import { describe, expect, test } from "bun:test";
import { markdownBlockPropsEqual, markdownPropsEqual } from "./markdown-memo";

const onUrlClick = (_url: string) => {};
const onFileClick = (_path: string) => {};

describe("markdown memo equality", () => {
  test("same content, mode, class and handlers stay memoized", () => {
    expect(
      markdownPropsEqual(
        { children: "hello", mode: "full", className: "x", onUrlClick, onFileClick },
        { children: "hello", mode: "full", className: "x", onUrlClick, onFileClick },
      ),
    ).toBe(true);
  });

  test("a changed handler identity forces a re-render (no stale closure)", () => {
    expect(
      markdownPropsEqual(
        { children: "hello", onUrlClick },
        { children: "hello", onUrlClick: (_url: string) => {} },
      ),
    ).toBe(false);
    expect(
      markdownPropsEqual(
        { children: "hello", onFileClick },
        { children: "hello", onFileClick: (_path: string) => {} },
      ),
    ).toBe(false);
  });

  test("content and id changes force a re-render", () => {
    expect(markdownPropsEqual({ children: "a" }, { children: "b" })).toBe(false);
    expect(markdownPropsEqual({ id: "a", children: "x" }, { id: "b", children: "x" })).toBe(false);
  });

  test("streaming blocks compare content plus handlers", () => {
    expect(markdownBlockPropsEqual({ content: "a", onUrlClick }, { content: "a", onUrlClick })).toBe(
      true,
    );
    expect(markdownBlockPropsEqual({ content: "a", onUrlClick }, { content: "b", onUrlClick })).toBe(
      false,
    );
    expect(
      markdownBlockPropsEqual(
        { content: "a", onUrlClick },
        { content: "a", onUrlClick: (_url: string) => {} },
      ),
    ).toBe(false);
  });
});
