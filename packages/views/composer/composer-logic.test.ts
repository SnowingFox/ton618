import { describe, expect, test } from "bun:test";
import {
  BTW_PREFIX,
  PLAN_PREFIX,
  filterSlashCommands,
  resolveComposerPrimaryControl,
  resolveComposerSubmitAction,
} from "./composer-logic";

describe("composer slash commands & prefixes", () => {
  test("includes /btw in slash command menu", () => {
    const matches = filterSlashCommands("btw");
    expect(matches.map((m) => m.command)).toEqual(["/btw"]);
    expect(matches[0]?.description).toContain("without interrupting");
  });

  test("matches /plan and /btw prefixes with trailing whitespace", () => {
    expect(PLAN_PREFIX.test("/plan refactor auth")).toBe(true);
    expect(PLAN_PREFIX.test("/plan")).toBe(false);
    expect(BTW_PREFIX.test("/btw what port is postgres on?")).toBe(true);
    expect(BTW_PREFIX.test("/btw")).toBe(false);
  });
});

describe("resolveComposerSubmitAction", () => {
  test("routes btwMode to btw even while streaming", () => {
    expect(
      resolveComposerSubmitAction({
        value: "what is the config path?",
        btwMode: true,
        isStreaming: true,
        hasAttachments: false,
      }),
    ).toEqual({ type: "btw", question: "what is the config path?" });
  });

  test("routes pasted `/btw <question>` directly to btw even while streaming", () => {
    expect(
      resolveComposerSubmitAction({
        value: "/btw why did the build fail?",
        btwMode: false,
        isStreaming: true,
        hasAttachments: false,
      }),
    ).toEqual({ type: "btw", question: "why did the build fail?" });
  });

  test("does not submit empty btw question", () => {
    expect(
      resolveComposerSubmitAction({
        value: "   ",
        btwMode: true,
        isStreaming: false,
        hasAttachments: true,
      }),
    ).toEqual({ type: "none" });
  });

  test("routes normal message to steer while streaming and submit when idle", () => {
    expect(
      resolveComposerSubmitAction({
        value: "check the logs",
        btwMode: false,
        isStreaming: true,
        hasAttachments: false,
      }),
    ).toEqual({ type: "steer", text: "check the logs" });

    expect(
      resolveComposerSubmitAction({
        value: "check the logs",
        btwMode: false,
        isStreaming: false,
        hasAttachments: false,
      }),
    ).toEqual({ type: "submit", text: "check the logs" });
  });

  test("allows sending image-only message when idle", () => {
    expect(
      resolveComposerSubmitAction({
        value: "",
        btwMode: false,
        isStreaming: false,
        hasAttachments: true,
      }),
    ).toEqual({ type: "submit", text: "" });
  });
});

describe("resolveComposerPrimaryControl", () => {
  test("shows Stop only when streaming with no input, and Send otherwise", () => {
    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "",
        btwMode: false,
        hasAttachments: false,
      }),
    ).toBe("stop");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "steer this",
        btwMode: false,
        hasAttachments: false,
      }),
    ).toBe("send");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "   ",
        btwMode: false,
        hasAttachments: true,
      }),
    ).toBe("send");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "",
        btwMode: true,
        hasAttachments: true,
      }),
    ).toBe("stop");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: false,
        value: "",
        btwMode: false,
        hasAttachments: false,
      }),
    ).toBe("send");
  });
});
