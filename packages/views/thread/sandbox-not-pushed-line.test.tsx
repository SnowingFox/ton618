import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { CloudSandbox } from "@ton618/core";
import { SandboxIdleLine } from "./cloud-transcript-lines";

const text = (sandbox: Partial<CloudSandbox>) =>
  renderToStaticMarkup(<SandboxIdleLine sandbox={sandbox as CloudSandbox} />)
    .replace(/<[^>]+>/g, " ")
    .replace(/&#x27;/g, "'")
    .replace(/\s+/g, " ")
    .trim();

const KEPT: Partial<CloudSandbox> = {
  state: "paused",
  display: "paused",
  stateReason: "not_pushed",
  error: "Not pushed: commits on this branch contain .env, deploy/id_rsa",
  expiresAt: new Date(2026, 11, 29, 14, 2).toISOString(),
};

describe("a sandbox whose branch ton618 refused to push (TON-377)", () => {
  test("names the files and says until when the work is kept", () => {
    expect(text(KEPT)).toBe(
      "Work in the sandbox isn't pushed Commits on this branch contain .env, deploy/id_rsa. The sandbox is paused and keeps the work until Dec 29, 14:02. The next message in Cloud wakes it.",
    );
  });
  test("still says it while the sandbox runs, without a date", () => {
    const line = text({ ...KEPT, state: "running", display: "running" });
    expect(line).toContain(".env, deploy/id_rsa");
    expect(line).not.toContain("until");
  });
  test("an ended or a normally paused sandbox reads as before", () => {
    expect(text({ ...KEPT, state: "killed", display: "ended" })).toStartWith("Sandbox ended");
    expect(text({ state: "paused", display: "paused" })).toBe("Sandbox paused · resumes on next message");
  });
});
