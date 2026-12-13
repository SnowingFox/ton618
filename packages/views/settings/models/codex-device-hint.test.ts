import { describe, expect, test } from "bun:test";
import { codexPrerequisiteHint } from "./codex-device-hint";

describe("codexPrerequisiteHint", () => {
  test("stays hidden while idle, pending or connected", () => {
    expect(codexPrerequisiteHint({})).toBeNull();
    expect(codexPrerequisiteHint({ status: "pending" })).toBeNull();
    expect(codexPrerequisiteHint({ status: "connected" })).toBeNull();
    // Even a stray message must not surface it on a live or finished-ok session.
    expect(
      codexPrerequisiteHint({
        status: "pending",
        message: "Enable device code authorization for Codex",
      }),
    ).toBeNull();
  });

  test("stays hidden for the server's other failures", () => {
    expect(
      codexPrerequisiteHint({ status: "expired", message: "The code expired. Start again." }),
    ).toBeNull();
    expect(
      codexPrerequisiteHint({
        status: "error",
        message: "Couldn't reach OpenAI to finish the sign-in. Start again.",
      }),
    ).toBeNull();
    expect(
      codexPrerequisiteHint({
        status: "error",
        message: "Signed in, but the connection couldn't be saved.",
      }),
    ).toBeNull();
    expect(
      codexPrerequisiteHint({ error: "Couldn't start the ChatGPT sign-in. Try again." }),
    ).toBeNull();
    // A 403 on the user-code endpoint is about this server, not the account setting.
    expect(
      codexPrerequisiteHint({
        error: "OpenAI refused to start a device-code sign-in from this server.",
      }),
    ).toBeNull();
  });

  test("shows the personal hint when OpenAI refuses the code", () => {
    expect(
      codexPrerequisiteHint({
        status: "denied",
        message: "OpenAI refused the sign-in. Start again.",
      }),
    ).toBe("personal");
  });

  test("recognises OpenAI's own wording", () => {
    expect(
      codexPrerequisiteHint({
        status: "error",
        message:
          "Enable device code authorization for Codex in ChatGPT Security Settings, then run codex login --device-auth again.",
      }),
    ).toBe("personal");
    expect(
      codexPrerequisiteHint({
        error: "Please contact your workspace admin to enable device code authentication",
      }),
    ).toBe("workspace");
    expect(
      codexPrerequisiteHint({
        status: "denied",
        message: "Device-code sign-in is disabled by your workspace owner.",
      }),
    ).toBe("workspace");
  });
});
