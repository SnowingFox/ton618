import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import type { CloudSandbox } from "@ton618/core";
import { CloudProblemLine } from "./cloud-problem-line";

const says = (more: Partial<CloudSandbox>) =>
  renderToStaticMarkup(<CloudProblemLine sandbox={{ id: "sbx_1", state: "running", display: "running", used: true, ...more } as CloudSandbox} />).replace(/<[^>]+>/g, "").replaceAll("&#x27;", "'");

describe("the line about a sandbox in Cloud history (TON-640)", () => {
  test("readers who get no names and no reason never read that a sandbox which runs couldn't start", () => {
    for (const state of ["running", "paused"] as const) {
      expect(says({ state, display: state, stateReason: "left_out", pushed: "all" })).toBe("Some files are only here.");
      expect(says({ state, display: state, stateReason: "unproven" })).toBe("Maybe not everything is saved.");
    }
  });
  test("its person reads the server's words, and a start that failed is still named", () => {
    expect(says({ stateReason: "unproven", error: "Maybe not everything is saved: there is a stash" })).toBe("Maybe not everything is saved: there is a stash.");
    expect(says({ state: "failed", display: "failed" })).toBe("Couldn't start.");
  });
});
