import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, type ChatBlock, type CheckoutPlace, type CloudSandbox, type PlatformAdapter, type ThreadCheckoutStatus, type TurnRecord } from "@ton618/core";
import { NavigationProvider } from "../navigation";
import { CloudPlaceNotice } from "./cloud-place-notice";
import { cloudProblem, isCloudProblem } from "./cloud-problem";
import { SandboxIdleLine } from "./cloud-transcript-lines";
import { failedToStart, resolveSetupAnchor, setupEnvironmentView, waitsForPlace } from "./setup-environment-model";
import { TurnView } from "./turn-view";

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined } as PlatformAdapter;
const noop = () => undefined;
const nav = { pathname: "/threads/th", searchParams: new URLSearchParams(), hash: "", push: noop, replace: noop, back: noop, forward: noop };
const html = (node: React.ReactElement) =>
  renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={nav}>{node}</NavigationProvider>
    </CoreProvider>,
  );
const plain = (markup: string) => markup.replace(/<[^>]+>/g, " ").replace(/&#x27;/g, "'").replace(/\s+/g, " ").trim();
const count = (markup: string, part: string) => markup.split(part).length - 1;

const FULL = "Cloud has no room for this sandbox right now. Try again later";
const turn = (patch: Partial<TurnRecord>) =>
  ({
    id: `t-${patch.errorCode}`, threadId: "th", userMessage: "Update the readme", harness: "claude-code", modelKey: "claude-opus-5-6", routeId: "r",
    status: "failed", startedAt: "2026-12-23T20:00:00Z", completedAt: "2026-12-23T20:00:04Z", ...patch,
  }) as TurnRecord;
const errorBlock = (t: TurnRecord, id = "e") =>
  ({ id, turnId: t.id, seq: 9, kind: "error", code: t.errorCode, message: t.errorMessage, createdAt: t.completedAt, updatedAt: t.completedAt }) as unknown as ChatBlock;
const failed = (error: string): ThreadCheckoutStatus =>
  ({ phase: "error", repo: "acme/web", error, steps: [{ id: "sandbox_request", label: "Request sandbox", status: "error" }], sandbox: { sandboxId: "s", requestId: "req_1" } }) as ThreadCheckoutStatus;

describe("one event is one line (TON-425)", () => {
  const t = turn({ errorCode: "cloud_full", errorMessage: FULL, sandboxRequestId: "req_1" });
  const view = setupEnvironmentView(failed(FULL), { isCloud: true });

  test("a refused start: the error blocks, the failed setup step and the Retry row become one notice", () => {
    const out = html(<TurnView threadId="th" isCloud turn={t} blocks={[errorBlock(t), errorBlock(t, "e2")]} setupView={view} />);
    expect(count(out, 'data-slot="notice"')).toBe(1);
    expect(count(out, ">Retry<")).toBe(1);
    expect(out).not.toContain('data-slot="turn-retry"');
    expect(out).not.toContain('data-slot="setup-error-line"');
    expect(plain(out)).toContain("Cloud has no room right now. Try again later.");
  });

  test("the same without an error block, as after a reload of an old turn", () => {
    expect(count(html(<TurnView threadId="th" isCloud turn={t} blocks={[]} setupView={view} />), 'data-slot="notice"')).toBe(1);
  });

  test("a Cloud error before a steered message is still shown, and a model error in the same turn too", () => {
    const steer = { id: "s1", steerId: "s1", turnId: t.id, seq: 10, kind: "steer", text: "And the title", createdAt: t.completedAt, updatedAt: t.completedAt } as unknown as ChatBlock;
    const model = { ...errorBlock(t, "m"), seq: 3, code: "user_gateway_error", message: "Your gateway (OpenRouter): 502" } as ChatBlock;
    const out = html(<TurnView threadId="th" isCloud turn={t} blocks={[model, errorBlock(t), steer]} setupView={view} />);
    expect(count(out, 'data-slot="notice"')).toBe(1);
    expect(count(out, 'data-slot="llm-error-notice"')).toBe(1);
    expect(out).toContain("And the title");
  });

  test("different errors across a steer each keep their place; only the last has Retry", () => {
    const steer = { id: "s1", steerId: "s1", turnId: t.id, seq: 5, kind: "steer", text: "Go on", createdAt: t.completedAt, updatedAt: t.completedAt } as unknown as ChatBlock;
    const at = (seq: number, code: string, message: string) => ({ ...errorBlock(t, `e${seq}`), seq, code, message }) as ChatBlock;
    const limit = at(3, "limit_reached", "Cloud stayed busy for 30 minutes, so this one didn't start. Try again later");
    const both = html(<TurnView threadId="th" isCloud turn={t} blocks={[limit, steer, at(9, "run_limit_reached", "It ran for 24 hours, so the agent stopped")]} setupView={view} />);
    expect(count(both, 'data-slot="notice"')).toBe(2);
    expect(count(both, ">Retry<")).toBe(1);
    expect(both.indexOf("stayed busy")).toBeLessThan(both.indexOf("Go on"));
    const other = html(<TurnView threadId="th" isCloud turn={t} blocks={[limit, steer, at(9, "limit_reached", "Your other cloud threads use all 200 GB")]} setupView={view} />);
    expect(count(other, 'data-slot="notice"')).toBe(2); // the same code, another event
    expect(count(other, ">Retry<")).toBe(1);
    const again = html(<TurnView threadId="th" isCloud turn={t} blocks={[limit, steer, at(9, "limit_reached", "Cloud stayed busy for 30 minutes, so this one didn't start. Try again later")]} setupView={view} />);
    expect(count(again, 'data-slot="notice"')).toBe(1);
    const mixed = html(<TurnView threadId="th" isCloud turn={t} blocks={[limit, steer, at(9, "user_gateway_error", "Your gateway (OpenRouter): 502")]} setupView={view} />);
    expect(count(mixed, 'data-slot="notice"')).toBe(1);
    expect(mixed).toContain('data-slot="llm-error-notice"');
    expect(mixed).toContain('data-slot="turn-retry"');
  });

  test("a harness that Cloud doesn't have: the fix, or Retry where the harness is locked", () => {
    const h = turn({ errorCode: "harness_missing", errorMessage: "OpenCode isn't available in this cloud sandbox" });
    for (const [isSideThread, action] of [[false, "Switch harness"], [true, "Retry"]] as const) {
      const out = plain(html(<TurnView threadId="th" isCloud turn={h} blocks={[errorBlock(h)]} setupView={setupEnvironmentView(failed(h.errorMessage!), { isCloud: true, isSideThread })} />));
      expect(out).toContain(`OpenCode isn't available in this cloud sandbox. ${action} Details`);
    }
  });

  test("the failed setup belongs to that turn, never to the end of the thread", () => {
    for (const errorCode of ["cloud_full", "limit_reached", "kept_limit_reached", "out_of_credits", "cloud_unavailable"]) {
      const one = turn({ errorCode });
      expect(resolveSetupAnchor(view, [one])).toEqual({ kind: "turn", turnId: one.id });
    }
  });

  test("the paused line says nothing beside a turn that never started", () => {
    const sandbox = { state: "paused", display: "paused", used: true } as CloudSandbox;
    expect(failedToStart(t)).toBe(true);
    expect(html(<SandboxIdleLine sandbox={sandbox} startFailed />)).toBe("");
    expect(plain(html(<SandboxIdleLine sandbox={sandbox} />))).toContain("The sandbox is paused");
  });
});

test("a failed start never hides that work is only in the sandbox", () => {
  const kept = { state: "paused", display: "paused", used: true, stateReason: "not_pushed", error: "Not pushed: .env", keepUntil: "2096-12-29T14:02:00Z" } as CloudSandbox;
  expect(plain(html(<SandboxIdleLine sandbox={kept} startFailed />))).toStartWith("Work in the sandbox isn't pushed.");
  expect(plain(html(<SandboxIdleLine sandbox={{ state: "killed", display: "ended", workLost: true } as CloudSandbox} startFailed />))).toStartWith("The sandbox was lost.");
});

describe("cloud codes", () => {
  test("ids, codes and raw messages are details, never the sentence", () => {
    const p = cloudProblem({ code: "sandbox_start_failed", message: "Couldn't start a cloud sandbox: dial tcp: timeout", requestId: "req_1" });
    expect(p.text).toBe("The cloud sandbox couldn't start. Try again.");
    expect(p.tone).toBe("error");
    expect(p.details.map((d) => d.label)).toEqual(["Message", "Request ID", "Code"]);
  });
  test("a sentence the server wrote for people is shown whole, once", () => {
    const p = cloudProblem({ code: "kept_limit_reached", message: "You have 100 sandboxes. End one to start a new one" });
    expect(p.text).toBe("You have 100 sandboxes. End one to start a new one.");
    expect(p.tone).toBe("neutral");
    expect(p.details.map((d) => d.label)).toEqual(["Code"]);
  });
  test("a code that machines share is Cloud's only in a cloud turn", () => {
    expect([isCloudProblem("out_of_credits", false), isCloudProblem("out_of_credits", true), isCloudProblem("cloud_full", false)]).toEqual([false, true, true]);
    for (const code of ["user_gateway_error", "device_offline", "toString", undefined]) expect(isCloudProblem(code, true)).toBe(false);
  });
});

describe("what is not Cloud stays as it was", () => {
  test("a failed model call keeps its card, its Retry row and no notice, also in Cloud", () => {
    const t = turn({ errorCode: "user_gateway_error", errorMessage: "Your gateway (OpenRouter): API Error: 502 Bad Gateway" });
    const out = html(<TurnView threadId="th" isCloud turn={t} blocks={[errorBlock(t)]} />);
    expect(out).toContain('data-slot="llm-error-notice"');
    expect(out).toContain('data-slot="turn-retry"');
    expect(out).not.toContain('data-slot="notice"');
  });
  test("a managed machine without credits keeps its card, also where the caller says cloud", () => {
    const t = turn({ errorCode: "out_of_credits", errorMessage: "Out of credits" });
    const out = html(<TurnView threadId="th" isCloud turn={t} blocks={[errorBlock(t)]} />);
    expect(out).toContain('data-slot="machine-failure"');
    expect(out).not.toContain('data-slot="notice"');
    expect(html(<TurnView threadId="th" isCloud turn={{ ...t, sandboxRequestId: "req_1" }} blocks={[errorBlock(t)]} />)).toContain('data-slot="notice"');
  });
  test("a checkout that failed on a device keeps its line", () => {
    const t = turn({ errorCode: "checkout_failed", errorMessage: "Couldn't clone acme/web: permission denied" });
    const view = setupEnvironmentView({ ...failed("Couldn't clone acme/web: permission denied"), sandbox: undefined }, {});
    const out = html(<TurnView threadId="th" turn={t} blocks={[]} setupView={view} />);
    expect(out).toContain('data-slot="setup-error-line"');
    expect(out).not.toContain('data-slot="notice"');
  });
});

describe("a turn that waits for its place (TON-424)", () => {
  const place = (p: Partial<CheckoutPlace>) => plain(html(<CloudPlaceNotice place={{ scope: "person", unit: "memory", until: "", ...p }} threadId="th" />));
  test("says how much is in use, or only that Cloud is busy, and offers Stop", () => {
    expect(place({ usedMb: 200_704, limitMb: 204_800 })).toBe("Your cloud threads use 196 of 200 GB. This one starts when one is done. Stop");
    expect(place({ unit: "count", used: 16, limit: 16 })).toBe("16 of 16 sandboxes running. This one starts when one is done. Stop");
    expect(place({ scope: "workspace", unit: "count", used: 5, limit: 5 })).toBe("5 of 5 sandboxes running in this workspace. This one starts when one is done. Stop");
    expect(place({ unit: "count", limit: 3 })).toBe("Your cloud threads are all working. This one starts when one is done. Stop"); // an older server
    expect(place({ scope: "service" })).toBe("Cloud is busy right now. This thread starts by itself when there is room. Stop");
  });
  test("it replaces the setup steps while it lasts", () => {
    const at = new Date().toISOString();
    const status = { phase: "preparing", updatedAt: at, startedAt: at, steps: [{ id: "sandbox_place_wait", label: "Waiting", status: "running" }], place: { scope: "service", unit: "memory", until: at } } as ThreadCheckoutStatus;
    expect(waitsForPlace(status)).toBe(true);
    expect(waitsForPlace({ ...status, phase: "error" })).toBe(false);
    const out = html(<TurnView threadId="th" isCloud isActiveTurn turn={turn({ status: "running", completedAt: undefined })} blocks={[]} setupView={setupEnvironmentView(status, { isCloud: true })} />);
    expect(count(out, 'data-slot="notice"')).toBe(1);
    expect(out).not.toContain("Starting environment");
  });
});
