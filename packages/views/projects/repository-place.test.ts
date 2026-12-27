import { describe, expect, test } from "bun:test";
import type { ExecutionTarget } from "@ton618/core";
import { readyComputer, repositoryPlace } from "./repository-place";

const computer = (id: string, status = "online") => ({ id, name: id, kind: "local", status }) as ExecutionTarget;
const mac = computer("mac"), mini = computer("mini"), noas = computer("noas"), macOff = computer("mac", "offline");
const place = (more: Partial<Parameters<typeof repositoryPlace>[0]>) => repositoryPlace({ cloudOn: false, own: [], shared: [], lastIds: [], ...more });

describe("where a new project of a repository starts", () => {
  test("in the cloud where there is one, whatever computers there are", () => {
    expect(place({ cloudOn: true, own: [mac], shared: [noas], lastIds: ["mac"] })).toEqual({ kind: "cloud" });
  });

  test("else on an own computer that is online: the one used last, or the first", () => {
    expect(place({ own: [mac, mini], shared: [noas], lastIds: ["mini"] })).toEqual({ kind: "computer", computer: mini });
    expect(place({ own: [mac, mini], shared: [noas], lastIds: ["noas", "mini"] })).toEqual({ kind: "computer", computer: mini });
    expect(place({ own: [mac, mini], lastIds: [null, undefined] })).toEqual({ kind: "computer", computer: mac });
    expect(place({ own: [mini, macOff], lastIds: ["mac"] })).toEqual({ kind: "computer", computer: mini });
  });

  test("a shared computer is never taken by itself, also not when it is the only one or was used last", () => {
    for (const own of [[], [macOff]]) {
      const answer = place({ own, shared: [noas], lastIds: ["noas"] });
      expect(answer).toEqual({ kind: "choose", computers: [...own, noas], computer: undefined });
      expect(readyComputer(answer)).toBeUndefined();
    }
  });

  test("a choice holds when an own computer comes back", () => {
    expect(readyComputer(place({ own: [mac], shared: [noas], chosenId: "noas" }))).toBe(noas);
  });

  test("a choice that goes offline, or away, isn't used", () => {
    expect(readyComputer(place({ shared: [computer("noas", "offline")], chosenId: "noas" }))).toBeUndefined();
    expect(place({ own: [macOff], shared: [mini], chosenId: "noas" })).toMatchObject({ kind: "choose", computer: undefined });
  });

  test("the only computer is offline: it is shown, and nothing can be created", () => {
    const answer = place({ own: [macOff] });
    expect(answer).toEqual({ kind: "choose", computers: [macOff], computer: macOff });
    expect(readyComputer(answer)).toBeUndefined();
    expect(place({})).toEqual({ kind: "none" });
  });
});
