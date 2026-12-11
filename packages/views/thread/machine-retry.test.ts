import { describe, expect, test } from "bun:test";
import type { TurnRecord } from "@ton618/core";
import {
  buildMachineRetryInput,
  canRetryMachineFailure,
} from "./machine-retry";

const latest = { isLatestTurn: true, threadBusy: false };

describe("canRetryMachineFailure", () => {
  test("sandbox failures on the latest turn can be retried", () => {
    for (const code of [
      "machine_disconnected",
      "machine_unavailable",
      "machine_error",
      "machine_crash_loop",
      " Machine_Disconnected ",
    ]) {
      expect(canRetryMachineFailure(code, latest)).toBe(true);
    }
  });

  test("credits, capacity and other failures keep their own actions", () => {
    for (const code of [
      "out_of_credits",
      "model_out_of_credits",
      "machine_capacity",
      "machine_deleted",
      "machine_asleep",
      "turn_failed",
      "",
      undefined,
    ]) {
      expect(canRetryMachineFailure(code, latest)).toBe(false);
    }
  });

  test("only the latest turn, and not while another turn runs", () => {
    expect(
      canRetryMachineFailure("machine_disconnected", { isLatestTurn: false, threadBusy: false }),
    ).toBe(false);
    expect(
      canRetryMachineFailure("machine_disconnected", { isLatestTurn: true, threadBusy: true }),
    ).toBe(false);
  });
});

describe("buildMachineRetryInput", () => {
  const base: TurnRecord = {
    id: "t1",
    threadId: "th",
    userMessage: "Fix the build",
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "official",
    status: "failed",
    startedAt: "2026-12-12T00:00:00Z",
  };

  test("replays the message and settings of the turn", () => {
    expect(
      buildMachineRetryInput({
        ...base,
        effort: "high",
        fastMode: false,
        planMode: false,
        permissionMode: "bypassPermissions",
      }),
    ).toEqual({
      message: "Fix the build",
      attachments: [],
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "official",
      effort: "high",
      fastMode: false,
      planMode: false,
      permissionMode: "bypassPermissions",
    });
  });

  test("omits settings the turn did not record", () => {
    const input = buildMachineRetryInput(base);
    expect("effort" in input).toBe(false);
    expect("fastMode" in input).toBe(false);
    expect("planMode" in input).toBe(false);
    expect("permissionMode" in input).toBe(false);
  });

  test("strips the stored /plan prefix of plan turns", () => {
    expect(
      buildMachineRetryInput({ ...base, userMessage: "/plan Fix the build", planMode: true })
        .message,
    ).toBe("Fix the build");
    expect(
      buildMachineRetryInput({ ...base, userMessage: "/plan Fix the build" }).message,
    ).toBe("/plan Fix the build");
  });

  test("sends stored images and files by reference, other attachments as they are", () => {
    const input = buildMachineRetryInput({
      ...base,
      attachments: [
        {
          id: "a1",
          kind: "image",
          name: "shot.png",
          mimeType: "image/png",
          size: 42,
          dataUrl: "data:image/png;base64,AAAA",
        },
        { id: "a2", kind: "file", name: "log.txt", path: "/tmp/log.txt", dataUrl: "data:,x" },
        { id: "a3", kind: "skill", name: "review" },
      ],
    });
    expect(input.attachments).toEqual([
      { id: "a1", kind: "image", name: "shot.png", mimeType: "image/png", size: 42, path: undefined },
      { id: "a2", kind: "file", name: "log.txt", mimeType: undefined, size: undefined, path: "/tmp/log.txt" },
      { id: "a3", kind: "skill", name: "review" },
    ]);
  });
});
