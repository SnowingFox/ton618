import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { ShellCloudError } from "./shell-cloud-error";
import { shellWakeErrorCode, shouldOfferShellWake } from "./shell-model";

const html = (code: string, message: string, retry = true) =>
  renderToStaticMarkup(<ShellCloudError code={code} message={message} onRetry={retry ? () => {} : undefined} />);

describe("a terminal that didn't open", () => {
  test("a sleeping sandbox offers a wake, and only to somebody who may", () => {
    const out = html("sandbox_sleeping", "Machine is sleeping");
    expect(out).toContain("The sandbox is asleep.");
    expect(out).toContain(">Wake<");
    expect(out).not.toContain("sandbox_sleeping");
    expect(html("sandbox_sleeping", "Machine is sleeping", false)).not.toContain(">Wake<");
  });

  test("a sandbox that can't have one says so, without a button or a code", () => {
    const out = html("no_terminal", "This sandbox can&#39;t get one.");
    expect(out).toContain("get one.");
    expect(out).not.toContain("<button");
    expect(out).not.toContain("no_terminal");
    expect(shouldOfferShellWake("no_terminal")).toBe(false);
  });

  test("a sandbox with an older agent says when it gets one", () => {
    const out = html("old_agent", "It is there after the sandbox starts again.");
    expect(out).toContain("It is there after the sandbox starts again.");
    expect(out).not.toContain("old_agent");
  });

  test("a failure keeps its code and Try again", () => {
    const out = html("start_failed", "failed to start shell");
    expect(out).toContain("Try again");
    expect(out).toContain("couldn");
  });

  test("a refused wake", () => {
    expect(shellWakeErrorCode({ code: "no_terminal" })).toBe("no_terminal");
    expect(shellWakeErrorCode(new Error("x"))).toBe("wake_failed");
    expect(shellWakeErrorCode(null)).toBe("wake_failed");
  });
});
