import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type ChatBlock, type CheckoutPlace, type CloudSandbox, type PlatformAdapter, type ThreadCheckoutStatus, type TurnRecord } from "@ton618/core";
import { NavigationProvider } from "../navigation";
import { ButtonSendContext } from "./button-send";
import { CloudPlaceNotice, placeHint } from "./cloud-place-notice";
import { cloudProblem, isCloudProblem } from "./cloud-problem";
import { SandboxIdleLine } from "./cloud-transcript-lines";
import { failedToStart, resolveSetupAnchor, setupEnvironmentView, waitsForPlace } from "./setup-environment-model";
import { ThreadReadOnlyContext } from "./thread-read-only";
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
    expect(plain(out)).toContain("Cloud is full");
  });

  test("the same without an error block, as after a reload of an old turn", () => {
    expect(count(html(<TurnView threadId="th" isCloud turn={t} blocks={[]} setupView={view} />), 'data-slot="notice"')).toBe(1);
  });

  test("a Cloud error before a steered message is still shown, and a model error in the same turn too", () => {
    const steer = { id: "s1", steerId: "s1", turnId: t.id, seq: 10, kind: "steer", text: "And the title", createdAt: t.completedAt, updatedAt: t.completedAt } as unknown as ChatBlock;
    const model = { ...errorBlock(t, "m"), seq: 3, code: "user_gateway_error", message: "Your gateway (OpenRouter): 502" } as ChatBlock;
    const out = html(<TurnView threadId="th" isCloud turn={t} blocks={[model, errorBlock(t), steer]} setupView={view} />);
    expect(count(out, 'data-slot="notice"')).toBe(1);
    expect(count(out, 'data-slot="turn-error-card"')).toBe(1);
    expect(out).toContain("And the title");
  });

  test("different errors across a steer each keep their place; only the last has Retry", () => {
    const steer = { id: "s1", steerId: "s1", turnId: t.id, seq: 5, kind: "steer", text: "Go on", createdAt: t.completedAt, updatedAt: t.completedAt } as unknown as ChatBlock;
    const at = (seq: number, code: string, message: string) => ({ ...errorBlock(t, `e${seq}`), seq, code, message }) as ChatBlock;
    const limit = at(3, "limit_reached", "Cloud stayed busy for 30 minutes, so this one didn't start. Try again later");
    const both = html(<TurnView threadId="th" isCloud turn={t} blocks={[limit, steer, at(9, "run_limit_reached", "It ran for 24 hours, so the agent stopped")]} setupView={view} />);
    expect(count(both, 'data-slot="notice"')).toBe(2);
    expect(both).not.toContain(">Retry<"); // it would drop what the agent did
    expect(both.indexOf("stayed busy")).toBeLessThan(both.indexOf("Go on"));
    const other = html(<TurnView threadId="th" isCloud turn={t} blocks={[limit, steer, at(9, "limit_reached", "Your other cloud threads use all 200 GB")]} setupView={view} />);
    expect(count(other, 'data-slot="notice"')).toBe(2); // the same code, another event
    expect(count(other, ">Retry<")).toBe(1);
    const again = html(<TurnView threadId="th" isCloud turn={t} blocks={[limit, steer, at(9, "limit_reached", "Cloud stayed busy for 30 minutes, so this one didn't start. Try again later")]} setupView={view} />);
    expect(count(again, 'data-slot="notice"')).toBe(1);
    const mixed = html(<TurnView threadId="th" isCloud turn={t} blocks={[limit, steer, at(9, "user_gateway_error", "Your gateway (OpenRouter): 502")]} setupView={view} />);
    expect(count(mixed, 'data-slot="notice"')).toBe(1);
    expect(mixed).toContain('data-slot="turn-error-card"');
    expect(count(mixed, ">Retry<")).toBe(1);
    expect(mixed).not.toContain('data-slot="turn-retry"');
  });

  test("a harness that Cloud doesn't have: the fix, or Retry where the harness is locked", () => {
    const h = turn({ errorCode: "harness_missing", errorMessage: "OpenCode isn't available in this cloud sandbox" });
    for (const [isSideThread, action] of [[false, "Switch harness"], [true, "Retry"]] as const) {
      const out = plain(html(<TurnView threadId="th" isCloud turn={h} blocks={[errorBlock(h)]} setupView={setupEnvironmentView(failed(h.errorMessage!), { isCloud: true, isSideThread })} />));
      expect(out).toContain(`OpenCode isn't available in this cloud sandbox. ${action} Details`);
    }
  });

  test("the failed setup belongs to that turn, never to the end of the thread", () => {
    for (const errorCode of ["cloud_full", "limit_reached", "kept_limit_reached", "out_of_credits", "cloud_unavailable", "project_device_only"]) {
      const one = turn({ errorCode });
      expect(resolveSetupAnchor(view, [one])).toEqual({ kind: "turn", turnId: one.id });
    }
  });

  test("the paused line says nothing beside a turn that never started", () => {
    const sandbox = { state: "paused", display: "paused", used: true } as CloudSandbox;
    expect(failedToStart(t)).toBe(true);
    expect(html(<SandboxIdleLine sandbox={{ ...sandbox, keepUntil: "2020-01-01T00:00:00Z" }} startFailed />)).toBe("");
    expect(plain(html(<SandboxIdleLine sandbox={{ ...sandbox, keepUntil: "2020-01-01T00:00:00Z" }} />))).toContain("can be deleted soon");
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
  test("a spending cap says who can raise it, and never asks for credits (TON-626)", () => {
    const message = "A personal spending cap is reached, so the agent stopped. The files are kept. Send a message to continue once it is raised. Ada can raise it.";
    for (const code of ["member_cap", "organization_cap"]) {
      const p = cloudProblem({ code, message });
      expect([isCloudProblem(code, true), p.text, p.tone, p.fix]).toEqual([true, message, "neutral", "continue"]);
      expect(cloudProblem({ code }).text).toContain("spending cap is reached");
      const t = turn({ errorCode: code, errorMessage: message, sandboxRequestId: "req_1" });
      const out = plain(html(<TurnView threadId="th" isCloud turn={t} blocks={[errorBlock(t)]} />));
      expect(out).toContain("Ada can raise it.");
      expect(out).not.toContain("Add credits");
    }
  });
  test("the longest run: how long it was is the line, the rest its tooltip", () => {
    const p = (message: string) => cloudProblem({ code: "run_limit_reached", message });
    const free = p("On free Cloud time a sandbox runs for at most 1 hour without a pause, so the agent stopped. The files are kept. Send a message to continue.");
    expect([free.text, free.hint, free.fix]).toEqual(["Paused after 1 hour", "On free Cloud time a sandbox runs for at most 1 hour without a pause. The files are kept.", "continue"]);
    expect(p("A cloud sandbox runs for at most 24 hours without a pause, so the agent stopped.").text).toBe("Paused after 24 hours");
    expect(p("Something else").text).toBe("Paused after the longest run");
  });
  test("a code that machines share is Cloud's only in a cloud turn", () => {
    expect([isCloudProblem("out_of_credits", false), isCloudProblem("out_of_credits", true), isCloudProblem("cloud_full", false)]).toEqual([false, true, true]);
    for (const code of ["user_gateway_error", "device_offline", "toString", undefined]) expect(isCloudProblem(code, true)).toBe(false);
  });
});

describe("Continue after the longest run (TON-535)", () => {
  const t = turn({ errorCode: "run_limit_reached", errorMessage: "A cloud sandbox runs for at most 1 hour without a pause, so the agent stopped.", sandboxRequestId: "req_1" });
  const view = (node: React.ReactElement, send: (() => void) | null = noop) => plain(html(<ButtonSendContext.Provider value={send}>{node}</ButtonSendContext.Provider>));
  test("it is there instead of Retry, only under the last turn, and where a message can be sent", () => {
    expect(view(<TurnView threadId="th" isCloud isLatestTurn turn={t} blocks={[errorBlock(t)]} />)).toContain("Paused after 1 hour Continue");
    expect(view(<TurnView threadId="th" isCloud isLatestTurn turn={t} blocks={[errorBlock(t)]} />)).not.toContain("Retry");
    for (const props of [{ isLatestTurn: false }, { isLatestTurn: true, threadBusy: true }]) {
      expect(view(<TurnView threadId="th" isCloud turn={t} blocks={[errorBlock(t)]} {...props} />)).not.toContain("Continue");
    }
    expect(view(<TurnView threadId="th" isCloud isLatestTurn turn={t} blocks={[errorBlock(t)]} />, null)).not.toContain("Continue");
    expect(view(<ThreadReadOnlyContext.Provider value><TurnView threadId="th" isCloud isLatestTurn turn={t} blocks={[errorBlock(t)]} /></ThreadReadOnlyContext.Provider>)).not.toContain("Continue");
  });
  test("also when another thread's message started the turn: nobody has to send that one again", () => {
    const crew = { ...t, source: { kind: "thread", threadId: "th-11", threadCode: "TH-11", title: "Sidebar" } } as TurnRecord;
    expect(view(<TurnView threadId="th" isCloud isLatestTurn turn={crew} blocks={[errorBlock(crew)]} />)).toContain("Continue");
  });
});

describe("a project that can't run where its thread is (TON-576)", () => {
  const why = "notes has no folder on a computer any more, so nothing can run in it";
  const t = turn({ errorCode: "project_device_only", errorMessage: why });
  const client = createDefaultQueryClient();
  client.setQueryData(queryKeys.threads.detail("th"), { thread: { id: "th", projectId: "p" }, turns: [t], blocks: [] });
  const page = (node: React.ReactElement) =>
    renderToStaticMarkup(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <NavigationProvider adapter={nav}>{node}</NavigationProvider>
      </CoreProvider>,
    );
  test("the server's reason in one neutral line, with the project and without Retry, in Cloud and on a computer", () => {
    for (const isCloud of [true, false]) {
      for (const blocks of [[errorBlock(t)], []]) {
        const out = page(<TurnView threadId="th" isCloud={isCloud} isLatestTurn turn={t} blocks={blocks} />);
        expect(plain(out)).toContain("Notes has no folder on a computer any more, so nothing can run in it. Open project Details");
        expect([count(out, 'data-slot="notice"'), count(out, 'data-tone="neutral"'), count(out, "Retry")]).toEqual([1, 1, 0]);
      }
    }
  });
  test("somebody who only reads gets the reason", () => {
    const out = page(<ThreadReadOnlyContext.Provider value><TurnView threadId="th" isCloud isLatestTurn turn={t} blocks={[errorBlock(t)]} /></ThreadReadOnlyContext.Provider>);
    expect(plain(out)).toContain("nothing can run in it.");
    expect(out).not.toContain("Open project");
  });
});

describe("a computer that went offline, and blocked permissions (TON-535)", () => {
  test("one card with Retry in it, and no Retry below", () => {
    const t = turn({ errorCode: "device_offline", errorMessage: "demo-mac went offline during this turn, so the agent stopped. Send again once it's back online." });
    const out = html(<TurnView threadId="th" isLatestTurn turn={t} blocks={[errorBlock(t)]} />);
    expect(plain(out)).toContain("demo-mac went offline The agent stopped. Try again once it's back online. Retry");
    expect(count(out, ">Retry<")).toBe(1);
    expect(out).not.toContain('data-slot="turn-retry"');
  });
  test("Turn on is the one action", () => {
    const t = turn({ errorCode: "bypass_permissions_disabled", errorMessage: "bypassPermissions mode is disabled" });
    const out = html(<TurnView threadId="th" targetId="local" isLatestTurn turn={t} blocks={[errorBlock(t)]} />);
    expect(plain(out)).toContain("Skip permissions is off on this computer Turn on Details");
    expect(out).not.toContain(">Retry<");
  });
});

describe("what is not Cloud stays as it was", () => {
  test("a failed model call has its card with Retry in it and no notice, also in Cloud", () => {
    const t = turn({ errorCode: "user_gateway_error", errorMessage: "Your gateway (OpenRouter): API Error: 502 Bad Gateway" });
    const out = html(<TurnView threadId="th" isCloud turn={t} blocks={[errorBlock(t)]} />);
    expect(out).toContain('data-slot="turn-error-card"');
    expect(count(out, ">Retry<")).toBe(1);
    expect(out).not.toContain('data-slot="turn-retry"');
    expect(out).not.toContain('data-slot="notice"');
  });
  test("a managed machine without credits keeps its card, also where the caller says cloud", () => {
    const t = turn({ errorCode: "out_of_credits", errorMessage: "Out of credits" });
    const out = html(<TurnView threadId="th" isCloud turn={t} blocks={[errorBlock(t)]} />);
    expect(out).toContain('data-slot="turn-error-card"');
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
  const wait = (p: Partial<CheckoutPlace>): CheckoutPlace => ({ scope: "person", unit: "memory", until: "", ...p });
  test("one short line with Cancel; its tooltip says how much is in use, or only that Cloud is busy", () => {
    expect(plain(html(<CloudPlaceNotice place={wait({ unit: "count", used: 16, limit: 16 })} threadId="th" />))).toBe("Waiting for a machine Cancel");
    expect(plain(html(<CloudPlaceNotice place={wait({ scope: "workspace", ahead: 0 })} threadId="th" />))).toBe("Waiting for a machine Cancel");
    expect(plain(html(<CloudPlaceNotice place={wait({ scope: "workspace", ahead: 2 })} threadId="th" />)).replace(/\s+/g, " ")).toMatch(/^Waiting for a machine · 2 ahead of you Cancel$/);
    expect(placeHint(wait({ scope: "workspace", usedMb: 8192, limitMb: 8192 }))).toBe("The machines of this workspace use 8 of the 8 GB in its plan. This one starts by itself when there is room.");
    expect(placeHint(wait({ usedMb: 200_704, limitMb: 204_800 }))).toBe("Your cloud threads use 196 of 200 GB. This one starts by itself when one is done.");
    expect(placeHint(wait({ unit: "count", used: 16, limit: 16 }))).toBe("16 of 16 sandboxes are running. This one starts by itself when one is done.");
    expect(placeHint(wait({ scope: "workspace", unit: "count", used: 5, limit: 5 }))).toBe("5 of 5 sandboxes are running in this workspace. This one starts by itself when one is done.");
    expect(placeHint(wait({ unit: "count", limit: 3 }))).toBe("Your cloud threads are all working. This one starts by itself when one is done."); // an older server
    expect(placeHint(wait({ scope: "service" }))).toBe("Cloud is busy right now. This thread starts by itself when there is room.");
  });
  test("without credits it says so, and who can add some", () => {
    const pause = { code: "out_of_credits" as const, message: "Paused, no credits", raisedBy: [{ userId: "a", name: "Ada" }, { userId: "b", name: "Bo" }] };
    expect(plain(html(<CloudPlaceNotice place={wait({ scope: "credits", unit: "count", pause })} threadId="th" />))).toBe("Paused, no credits Cancel");
    expect(placeHint(wait({ scope: "credits", unit: "count", pause }))).toBe("It goes on by itself after a top-up. Ada or Bo can add credits.");
    expect(placeHint(wait({ scope: "credits", unit: "count", pause: { ...pause, code: "member_cap", resetsAt: "2027-01-01T00:00:00Z", raisedBy: undefined } }))).toBe("It goes on by itself after a higher cap, or on Jan 1.");
  });
  test("it stays on the page however long it lasts", () => {
    const status = { phase: "preparing", updatedAt: "2026-12-20T08:00:00Z", startedAt: "2026-12-20T08:00:00Z", steps: [{ id: "sandbox_place_wait", label: "Waiting", status: "running" }], place: wait({ scope: "workspace", ahead: 1 }) } as ThreadCheckoutStatus;
    expect(setupEnvironmentView(status, { isCloud: true, now: Date.parse("2026-12-20T12:00:00Z") })?.place?.ahead).toBe(1);
    expect(setupEnvironmentView({ ...status, place: undefined }, { isCloud: true, now: Date.parse("2026-12-20T12:00:00Z") })).toBeNull();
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
