import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type FleetSummary,
  type Flow,
  type FlowStep,
  type PlatformAdapter,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { StepHoverBody, FlowHoverBody } from "./flow-hover";
import { workingStepKeys } from "./flow-live";
import { isStepWorking, layoutRun, stepCrew, stepThreads } from "./flow-model";
import { JobCard, fitGeo, wantsTallJobs } from "./flow-runs";
import { RunHeader } from "./flow-run-header";
import { FlowsSituation } from "./flows-tab";

/*
 * TON-151: a job whose step is in progress with its crew working shows the shared pixel loader
 * (TON-138's DotGridLoader) beside its running time, under the title, and keeps its in-progress
 * glyph. A step's hover lists its issue and its threads with their live status, each openable.
 */

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function render(element: React.ReactElement, queryClient = createDefaultQueryClient()): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>{element}</TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const NOW = Date.parse("2026-12-15T12:00:00Z");
const crew = (id: string, code: string, status: string) => ({ id, code, title: `Crew ${code}`, status });

function step(key: string, status: FlowStep["status"], extra: Partial<FlowStep> = {}): FlowStep {
  return { id: key, key, title: `Step ${key}`, position: 1, status, after: [], updatedAt: "2026-12-15T10:00:00Z", ...extra };
}

function flow(steps: FlowStep[], extra: Partial<Flow> = {}): Flow {
  return {
    id: "flow-1",
    captainId: "cap-1",
    code: "FL-7",
    number: 7,
    title: "Paste fix + HEIC",
    request: { turnIndex: -1, text: "fix paste" },
    state: "active",
    progress: { total: steps.length, done: 0, inProgress: 1, needsYou: 0, todo: 0 },
    steps,
    createdAt: "2026-12-15T05:00:00Z",
    updatedAt: "2026-12-15T05:00:00Z",
    lastActivityAt: "2026-12-15T05:00:00Z",
    ...extra,
  };
}

const LOADER = 'data-slot="dot-grid-loader"';
const loaders = (html: string) => html.split(LOADER).length - 1;

const heic = step("heic", "in_progress", {
  title: "Convert HEIC before upload",
  startedAt: "2026-12-15T05:14:04Z",
  thread: crew("th-405", "TH-405", "running"),
  issue: { id: "iss-95", code: "TON-95", title: "Support HEIC uploads", status: "in_progress" },
});
const done = step("fix", "done", {
  title: "Fix the paste handler",
  startedAt: "2026-12-15T04:00:00Z",
  finishedAt: "2026-12-15T05:00:00Z",
  thread: crew("th-398", "TH-398", "idle"),
});

function card(s: FlowStep, working: boolean, tall = true): string {
  const geo = fitGeo(720, layoutRun([s]), tall);
  return render(<JobCard step={s} geo={geo} now={NOW} working={working} />);
}

describe("job card (TON-151)", () => {
  test("an in-progress step with its crew working shows the loader beside the running time, under the title", () => {
    const html = card(heic, true);
    expect(loaders(html)).toBe(1);
    expect(html).toContain('data-working="true"');
    // The in-progress status glyph stays on the left.
    expect(html).toContain('data-status="in_progress"');
    // Meta line: loader, then the ticking time (6h 45m 56s since it started).
    const meta = html.slice(html.indexOf('data-slot="job-meta"'));
    expect(meta.indexOf(LOADER)).toBeGreaterThan(-1);
    expect(meta.indexOf(LOADER)).toBeLessThan(meta.indexOf('data-slot="duration-roll"'));
    expect(html).toContain("Convert HEIC before upload");
  });

  test("a done step does not show the loader", () => {
    const html = card(done, false);
    expect(loaders(html)).toBe(0);
    expect(html).not.toContain("data-working");
    expect(html).toContain('data-status="done"');
  });

  test("an in-progress step whose crew stopped keeps its glyph and shows its ref, no loader", () => {
    const html = card(heic, false);
    expect(loaders(html)).toBe(0);
    expect(html).toContain('data-status="in_progress"');
    expect(html).toContain("TH-405");
    expect(html).not.toContain('data-slot="duration-roll"');
  });

  test("one-line jobs (nothing linked) still show the loader while working", () => {
    const bare = step("solo", "in_progress", { startedAt: "2026-12-15T11:00:00Z" });
    expect(loaders(card(bare, true, false))).toBe(1);
    expect(loaders(card(bare, false, false))).toBe(0);
  });

  test("runs switch to two-line jobs only when a job has something to say under its title", () => {
    expect(wantsTallJobs(flow([heic]), new Set())).toBe(true);
    const bare = step("solo", "todo");
    expect(wantsTallJobs(flow([bare]), new Set())).toBe(false);
    expect(wantsTallJobs(flow([{ ...bare, status: "in_progress" }]), new Set(["solo"]))).toBe(true);
    // A done step's ref or a note counts too (TON-157: the meta line carries it).
    expect(wantsTallJobs(flow([done]), new Set())).toBe(true);
    expect(wantsTallJobs(flow([{ ...bare, note: "blocked on review" }]), new Set())).toBe(true);
  });
});

describe("compact job card (TON-157)", () => {
  const long = step("ctx", "in_progress", {
    title: "Context（含知识包自进化）with a title long enough to wrap twice in the old card",
    startedAt: "2026-12-15T05:14:04Z",
    thread: crew("th-383", "TH-383", "running"),
    issue: { id: "iss-1", code: "ARC-1", title: "Context", status: "in_progress" },
  });
  const titleOf = (html: string) => html.slice(html.indexOf('data-slot="job-title"') - 200, html.indexOf('data-slot="job-title"') + 200);

  test("the title is a single truncated line, never clamped to two", () => {
    for (const tall of [true, false]) {
      const html = card(long, true, tall);
      expect(html).toContain('data-slot="job-title"');
      expect(titleOf(html)).toMatch(/class="[^"]*\btruncate\b/);
      expect(html).not.toContain("line-clamp");
    }
  });

  test("the meta line shows the loader and the time only while at work; otherwise the ref", () => {
    const atWork = card(long, true);
    const meta = atWork.slice(atWork.indexOf('data-slot="job-meta"'));
    expect(meta).toContain(LOADER);
    expect(meta).toContain('data-slot="duration-roll"');

    const stopped = card(long, false);
    expect(loaders(stopped)).toBe(0);
    const quiet = stopped.slice(stopped.indexOf('data-slot="job-meta"'));
    expect(quiet).toContain("TH-383");
    expect(quiet).not.toContain('data-slot="duration-roll"');

    // Done steps keep their ref (muted) on the meta line, never the loader.
    const finished = card(done, false);
    expect(loaders(finished)).toBe(0);
    expect(finished.slice(finished.indexOf('data-slot="job-meta"'))).toContain("TH-398");

    // A needs-you step with only a note shows the note; nothing linked and no note: no meta line.
    const noted = card(step("ask", "needs_you", { note: "pick a  vendor\n first" }), false);
    expect(noted).toContain("pick a vendor first");
    expect(card(step("bare", "todo"), false)).not.toContain('data-slot="job-meta"');
  });

  test("jobs stay small: short, and they do not stretch to fill a wide column", () => {
    const one = fitGeo(1200, layoutRun([long]), true);
    expect(one.nodeH).toBeLessThanOrEqual(40);
    expect(one.nodeW).toBeLessThanOrEqual(152);
    // FL-12's shape: three stages fit comfortably in a narrow graph column.
    const fl12 = [
      step("a", "done"),
      step("b", "done"),
      step("c", "in_progress"),
      step("d", "done", { after: ["b"] }),
      step("e", "needs_you", { after: ["a", "c", "d"] }),
    ];
    const geo = fitGeo(560, layoutRun(fl12), true);
    expect(geo.stageW.every((w) => w === geo.nodeW)).toBe(true);
  });
});

describe("which steps work (TON-151)", () => {
  test("in progress and its crew thread running; the live status wins over the saved one", () => {
    expect(isStepWorking(heic)).toBe(true);
    expect(isStepWorking(heic, "idle")).toBe(false);
    expect(isStepWorking({ ...heic, thread: crew("th-405", "TH-405", "idle") }, "running")).toBe(true);
    expect(isStepWorking(done)).toBe(false);
    expect(isStepWorking({ ...heic, status: "needs_you" }, "running")).toBe(false);
    // No crew thread: the status is all there is.
    expect(isStepWorking(step("solo", "in_progress"))).toBe(true);
  });

  test("the issue's assignee is the crew when the step has no thread; the captain never is", () => {
    const viaIssue = step("land", "in_progress", {
      issue: { id: "i", code: "TON-9", title: "t", status: "in_progress", assignee: crew("th-9", "TH-9", "running") },
    });
    expect(stepCrew(viaIssue)?.id).toBe("th-9");
    expect(isStepWorking(viaIssue)).toBe(true);
    expect(isStepWorking(viaIssue, "idle")).toBe(false);
    // An issue assigned to the captain itself: the captain's activity says nothing about the step.
    const onCaptain = step("c", "in_progress", {
      issue: { id: "i", code: "TON-9", title: "t", status: "in_progress", assignee: crew("cap-1", "TH-1", "idle") },
    });
    expect(stepCrew(onCaptain, "cap-1")).toBeUndefined();
    expect(isStepWorking(onCaptain, undefined, "cap-1")).toBe(true);
    // Both threads listed once in the hover.
    const both = { ...viaIssue, thread: crew("th-9", "TH-9", "running") };
    expect(stepThreads(both).map((t) => t.id)).toEqual(["th-9"]);
  });

  test("workingStepKeys follows the crew threads' live statuses", () => {
    const f = flow([heic, done]);
    expect([...workingStepKeys(f, new Map())]).toEqual(["heic"]);
    expect([...workingStepKeys(f, new Map([["th-405", "idle"]]))]).toEqual([]);
    expect([...workingStepKeys(f, new Map([["th-405", "running"]]))]).toEqual(["heic"]);
  });
});

describe("step hover (TON-151)", () => {
  const withAssignee = step("land", "in_progress", {
    title: "Review & land",
    startedAt: "2026-12-15T11:00:00Z",
    thread: crew("th-405", "TH-405", "running"),
    issue: { id: "iss-95", code: "TON-95", title: "Support HEIC uploads", status: "in_progress", assignee: crew("th-410", "TH-410", "idle") },
    prs: [{ url: "https://github.com/acme/web/pull/73", number: 73, repo: "acme/web" }],
  });

  test("lists the issue (code, title, status, opens it) and every thread with its live status", () => {
    const html = render(
      <StepHoverBody
        flow={flow([withAssignee])}
        step={withAssignee}
        working
        prIndex={new Map()}
        onNavigateThread={() => undefined}
        onOpenIssue={() => undefined}
      />,
    );
    // The issue row is a button that opens the issue.
    expect(html).toContain('data-slot="step-issue"');
    expect(html).toContain('title="Open TON-95"');
    expect(html).toContain("TON-95");
    expect(html).toContain("Support HEIC uploads");
    expect(html).toContain("In progress");
    // Both threads as ThreadEntityChips: the crew thread (running, loader) and the assignee (idle),
    // each with its live status in words.
    expect(html.split('data-slot="thread-entity-chip"').length - 1).toBe(2);
    expect(html.split('data-slot="step-thread"').length - 1).toBe(2);
    expect(html).toContain('data-thread-status="running"');
    expect(html).toContain('data-thread-status="idle"');
    expect(html).toMatch(/TH-405[\s\S]*Working[\s\S]*TH-410[\s\S]*Idle/);
    expect(html).toContain("TH-405");
    expect(html).toContain("TH-410");
    expect(html).toContain('href="/threads/th-405"');
    // The PR.
    expect(html).toContain("#73");
    // Header loader + the running thread's glyph loader.
    expect(loaders(html)).toBe(2);
  });

  test("thread chips follow the threads' live status from the caches", () => {
    const client = createDefaultQueryClient();
    client.setQueryData<FleetSummary>(queryKeys.fleet.summary(), {
      threads: [
        { threadId: "th-405", code: "TH-405", status: "idle" },
        { threadId: "th-410", code: "TH-410", status: "running" },
      ],
      captains: [],
    } as unknown as FleetSummary);
    const html = render(
      <StepHoverBody flow={flow([withAssignee])} step={withAssignee} working={false} prIndex={new Map()} />,
      client,
    );
    // The thread the flow carried as running is idle now; the assignee runs.
    expect(html).toMatch(/data-thread-id="th-405"[^>]*data-thread-status="idle"/);
    expect(html).toMatch(/data-thread-id="th-410"[^>]*data-thread-status="running"/);
    expect(html).toMatch(/TH-405[\s\S]*Idle[\s\S]*TH-410[\s\S]*Working/);
    // Without an opener the issue row is plain text, not a button.
    expect(html).toContain('<div data-slot="step-issue"');
  });

  test("a done step's hover shows no loader", () => {
    const html = render(<StepHoverBody flow={flow([done])} step={done} working={false} prIndex={new Map()} />);
    expect(loaders(html)).toBe(0);
    expect(html).toContain("TH-398");
  });
});

describe("flow level (TON-151)", () => {
  test("the run hover and the Flows header say how many jobs work, with the loader", () => {
    const f = flow([heic, done]);
    const hover = render(<FlowHoverBody flow={f} prIndex={new Map()} working={1} />);
    expect(hover).toContain("1 at work");
    expect(loaders(hover)).toBe(1);
    expect(loaders(render(<FlowHoverBody flow={f} prIndex={new Map()} working={0} />))).toBe(0);

    const header = render(<FlowsSituation flows={[f]} captainName="Atlas" />);
    expect(header).toContain("1 job running");
    expect(loaders(header)).toBe(1);

    // The crew stopped (live cache): no running count, no loader.
    const client = createDefaultQueryClient();
    client.setQueryData<FleetSummary>(queryKeys.fleet.summary(), {
      threads: [{ threadId: "th-405", status: "idle" }],
      captains: [],
    } as unknown as FleetSummary);
    const quiet = render(<FlowsSituation flows={[f]} captainName="Atlas" />, client);
    expect(quiet).not.toContain("running");
    expect(loaders(quiet)).toBe(0);
  });
});

describe("run header (TON-157/158)", () => {
  const fl12 = flow(
    [
      step("pmo", "done", { title: "PMO 模板自进化", position: 1 }),
      step("rsi", "done", { title: "交付工作流 RSI", position: 2 }),
      step("ctx", "in_progress", { title: "Context（含知识包自进化）", position: 3, thread: crew("th-383", "TH-383", "running") }),
      step("quality", "done", { title: "质量是否真的提升", position: 4, after: ["rsi"] }),
      step("report", "needs_you", { title: "汇报材料与下一步", position: 5, after: ["pmo", "ctx", "quality"] }),
    ],
    {
      code: "FL-12",
      title: "Multica 线上数据回收",
      request: { turnIndex: -1, text: "回收 Multica 线上自进化与 Context 的数据" },
      progress: { total: 5, done: 3, inProgress: 1, needsYou: 1, todo: 0 },
    },
  );
  const header = (f: Flow, live = true, finished = false, ms = 60_000) => render(<RunHeader flow={f} finished={finished} live={live} ms={ms} />);
  const fillWidth = (html: string) => html.match(/data-slot="run-progress-fill"[^>]*style="width:\s*([\d.]+)%"/)?.[1];

  test("one plain bar filled to done/total: no per-step segments, no status colors", () => {
    const html = header(fl12);
    expect(html.split('data-slot="run-progress"').length - 1).toBe(1);
    expect(html.split('data-slot="run-progress-fill"').length - 1).toBe(1);
    expect(fillWidth(html)).toBe("60");
    expect(html).toContain('aria-valuenow="3"');
    expect(html).toContain('aria-valuemax="5"');
    expect(html).not.toContain("data-segment");
    for (const color of ["bg-complete", "bg-success", "bg-warning-fg", "bg-destructive"]) expect(html).not.toContain(color);
    expect(html).toContain("3/5");
    // Cancelled steps count as finished; empty plans show an empty track.
    expect(fillWidth(header(flow([step("a", "done"), step("b", "cancelled")], { progress: { total: 2, done: 1, cancelled: 1, inProgress: 0, needsYou: 0, todo: 0 } })))).toBe("100");
    expect(fillWidth(header(flow([], { progress: { total: 0, done: 0, inProgress: 0, needsYou: 0, todo: 0 } })))).toBe("0");
  });

  test("no needs-you count badge after the title", () => {
    const html = header(fl12);
    expect(html).toContain("Multica 线上数据回收");
    expect(html).not.toContain("bg-destructive-soft");
    expect(html).not.toMatch(/title="1 needs? you"/);
  });

  test("the loader sits beside the time only while a job works", () => {
    expect(loaders(header(fl12, true))).toBe(1);
    expect(loaders(header(fl12, false))).toBe(0);
    // Finished runs: a static time, no loader, no ticking roll.
    const closed = header(fl12, false, true, 3_600_000);
    expect(loaders(closed)).toBe(0);
    expect(closed).not.toContain('data-slot="duration-roll"');
    expect(closed).toContain("1h 0m 0s");
  });

  test("the quoted request and the FL code are not in the header (they are in the run hover)", () => {
    const html = header(fl12);
    expect(html).not.toContain("回收 Multica 线上自进化与 Context 的数据");
    expect(html).not.toContain("FL-12");
    const hover = render(<FlowHoverBody flow={fl12} prIndex={new Map()} working={1} />);
    expect(hover).toContain("回收 Multica 线上自进化与 Context 的数据");
    expect(hover).toContain("FL-12");
  });
});
