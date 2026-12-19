import { describe, expect, test } from "bun:test";
import type { Thread } from "@galaxia/core";
import {
  activeFilterKinds,
  parseThreadsQuery,
  automationsChipValue,
  filterThreadsClient,
  filtersFromSearch,
  groupThreadsForPage,
  lastRemovableFilter,
  parseThreadsView,
  removeFilter,
  setParticipant,
  statusBucket,
  threadsPageHref,
  threadsQueryParams,
} from "./threads-page-model";

function t(overrides: Partial<Thread> & { id: string }): Thread {
  return {
    targetId: "tgt",
    cwd: "/w",
    title: overrides.id,
    harness: "claude-code",
    modelKey: "claude-sonnet-5-5",
    routeId: "default",
    effort: "high",
    status: "idle",
    createdAt: "2026-12-10T00:00:00Z",
    updatedAt: "2026-12-10T00:00:00Z",
    lastActivityAt: "2026-12-10T00:00:00Z",
    ...overrides,
  };
}

describe("threadsQueryParams", () => {
  test("My threads asks the server for participant=me, not archived", () => {
    expect(threadsQueryParams("mine", {})).toEqual({ limit: 200, participant: "me", archived: false });
  });

  test("All threads sends no participant unless one is chosen", () => {
    expect(threadsQueryParams("all", {})).toEqual({ limit: 200, archived: false });
    expect(threadsQueryParams("all", { participant: "u-2" })).toEqual({
      limit: 200,
      archived: false,
      participant: "u-2",
    });
  });

  test("Archived asks for archived only and keeps a participant", () => {
    expect(threadsQueryParams("archived", { participant: "me" })).toEqual({
      limit: 200,
      archived: "only",
      participant: "me",
    });
  });

  test("project, device and captain go to the server; status stays local", () => {
    expect(
      threadsQueryParams("all", { projectId: "p", targetId: "d", captainId: "c", status: "working" }),
    ).toEqual({ limit: 200, archived: false, projectId: "p", targetId: "d", captainId: "c" });
  });
});

describe("statusBucket / filterThreadsClient", () => {
  test("awaiting_* statuses are Needs you", () => {
    expect(statusBucket("awaiting_plan")).toBe("needs-you");
    expect(statusBucket("awaiting_question")).toBe("needs-you");
    expect(statusBucket("running")).toBe("working");
    expect(statusBucket(undefined)).toBe("idle");
  });

  test("status uses the live status when there is one", () => {
    const list = [t({ id: "a", status: "idle" }), t({ id: "b", status: "idle" })];
    const out = filterThreadsClient(list, {
      view: "all",
      status: "working",
      liveStatus: (x) => (x.id === "b" ? "running" : undefined),
    });
    expect(out.map((x) => x.id)).toEqual(["b"]);
  });

  test("archived view keeps only archived rows, the others never show them", () => {
    const list = [t({ id: "a" }), t({ id: "b", archived: true })];
    expect(filterThreadsClient(list, { view: "archived" }).map((x) => x.id)).toEqual(["b"]);
    expect(filterThreadsClient(list, { view: "mine" }).map((x) => x.id)).toEqual(["a"]);
  });

  test("search matches title, code and model", () => {
    const list = [t({ id: "a", title: "Fix sidebar" }), t({ id: "b", code: "TH-12" }), t({ id: "c" })];
    expect(filterThreadsClient(list, { view: "all", query: "sidebar" }).map((x) => x.id)).toEqual(["a"]);
    expect(filterThreadsClient(list, { view: "all", query: "th-12" }).map((x) => x.id)).toEqual(["b"]);
  });
});

describe("groupThreadsForPage", () => {
  test("captains, threads, crew; pinned first then recent; empty groups dropped", () => {
    const groups = groupThreadsForPage([
      t({ id: "old", lastActivityAt: "2026-12-01T00:00:00Z" }),
      t({ id: "cap", isCaptain: true }),
      t({ id: "new", lastActivityAt: "2026-12-12T00:00:00Z" }),
      t({ id: "pin", pinned: true, lastActivityAt: "2026-11-01T00:00:00Z" }),
      t({ id: "crew", captainId: "cap", crewOfCaptain: true }),
    ]);
    expect(groups.map((g) => g.key)).toEqual(["captains", "threads", "crew"]);
    expect(groups[1]!.threads.map((x) => x.id)).toEqual(["pin", "new", "old"]);
    expect(groupThreadsForPage([t({ id: "x" })]).map((g) => g.key)).toEqual(["threads"]);
  });

  test("a helper thread of an ordinary thread stays with the people's threads", () => {
    const groups = groupThreadsForPage([t({ id: "helper", captainId: "parent", crewOfCaptain: false })]);
    expect(groups.map((g) => g.key)).toEqual(["threads"]);
  });
});

describe("filter chips", () => {
  test("My view shows an implicit Participant chip; removing it moves to All", () => {
    expect(activeFilterKinds("mine", {})).toEqual(["participant", "automations"]);
    expect(removeFilter("mine", {}, "participant")).toEqual({ view: "all", filters: {} });
  });

  test("automation runs are hidden by default; × shows them, × again hides them (TON-168)", () => {
    expect(activeFilterKinds("archived", {})).toEqual([]);
    expect(automationsChipValue({})).toBe("Hidden");
    const shown = removeFilter("all", {}, "automations");
    expect(shown.filters).toEqual({ automations: "shown" });
    expect(threadsQueryParams("all", shown.filters)).toEqual({ limit: 200, archived: false, automations: "shown" });
    expect(removeFilter("all", shown.filters, "automations").filters).toEqual({});
    expect(threadsQueryParams("all", { automationId: "a-1" })).toEqual({ limit: 200, archived: false, automationId: "a-1" });
    // The default Hidden chip is not something Esc removes.
    expect(lastRemovableFilter("all", {})).toBeNull();
    expect(filtersFromSearch(new URLSearchParams(threadsPageHref("all", { automationId: "a-1" }).split("?")[1]))).toMatchObject({ automationId: "a-1" });
  });

  test("choosing Me on All switches to My; choosing someone on My switches to All", () => {
    expect(setParticipant("all", { projectId: "p" }, "me")).toEqual({ view: "mine", filters: { projectId: "p" } });
    expect(setParticipant("mine", {}, "u-2")).toEqual({ view: "all", filters: { participant: "u-2" } });
    expect(setParticipant("archived", {}, "me")).toEqual({ view: "archived", filters: { participant: "me" } });
  });

  test("Esc removes the last chip but never the My view's Me", () => {
    expect(lastRemovableFilter("mine", {})).toBeNull();
    expect(lastRemovableFilter("mine", { projectId: "p", status: "idle" })).toBe("status");
    expect(lastRemovableFilter("all", { participant: "u-2" })).toBe("participant");
  });
});

describe("URL round trip", () => {
  test("view and filters survive the URL", () => {
    const href = threadsPageHref("all", { projectId: "p", status: "needs-you", participant: "u-2" });
    expect(href).toBe("/threads?view=all&participant=u-2&project=p&status=needs-you");
    const sp = new URL(`http://x${href}`).searchParams;
    expect(parseThreadsView(sp.get("view"))).toBe("all");
    expect(filtersFromSearch(sp)).toEqual({
      participant: "u-2",
      projectId: "p",
      targetId: undefined,
      status: "needs-you",
      captainId: undefined,
      modelKey: undefined,
    });
  });

  test("the default view is plain /threads; junk values fall back", () => {
    expect(threadsPageHref("mine", {})).toBe("/threads");
    expect(parseThreadsView("bogus")).toBe("mine");
    expect(filtersFromSearch(new URLSearchParams("status=nope")).status).toBeUndefined();
  });
});

describe("search tokens and model filter (TON-170)", () => {
  const list = [
    t({ id: "a", title: "Fix CI", modelKey: "claude-opus-5-5", status: "running" }),
    t({ id: "b", title: "Docs", modelKey: "gpt-6.3", status: "idle", projectId: "p1" }),
  ];
  test("parseThreadsQuery splits tokens from free text, quotes allowed", () => {
    expect(parseThreadsQuery('status:working fix project:"web app"')).toEqual({
      text: "fix",
      tokens: { status: "working", project: "web app" },
    });
    expect(parseThreadsQuery("repo:x hello")).toEqual({ text: "repo:x hello", tokens: {} });
  });
  test("tokens narrow like the menu; model filter is exact", () => {
    expect(filterThreadsClient(list, { view: "all", query: "status:work" }).map((x) => x.id)).toEqual(["a"]);
    expect(filterThreadsClient(list, { view: "all", query: "model:gpt" }).map((x) => x.id)).toEqual(["b"]);
    expect(
      filterThreadsClient(list, {
        view: "all",
        query: "project:web",
        names: { project: (x) => (x.projectId === "p1" ? "Web app" : "") },
      }).map((x) => x.id),
    ).toEqual(["b"]);
    expect(filterThreadsClient(list, { view: "all", modelKey: "claude-opus-5-5" }).map((x) => x.id)).toEqual(["a"]);
  });
  test("model chip round-trips through the URL and removes cleanly", () => {
    const href = threadsPageHref("all", { modelKey: "gpt-6.3" });
    expect(href).toBe("/threads?view=all&model=gpt-6.3");
    expect(filtersFromSearch(new URL(`http://x${href}`).searchParams).modelKey).toBe("gpt-6.3");
    expect(activeFilterKinds("all", { modelKey: "m", status: "idle" })).toEqual(["model", "automations", "status"]);
    expect(removeFilter("all", { modelKey: "m" }, "model")).toEqual({ view: "all", filters: {} });
  });
});
