import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  useWorkspaceStore,
  type ExecutionTarget,
  type PlatformAdapter,
  type Project,
  type Thread,
  type ThreadDetail,
  type WorkspaceEvent,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { ComposerCard } from "../composer/composer-card";
import { WebNavigationProvider } from "../navigation/web";
import { useFakeDom, type FakeNode } from "../workspace-panel/fake-dom-fixtures";
import { WorkspacePanel } from "../workspace-panel/workspace-panel";
import { PanelDocumentTabs } from "../workspace-panel/panel-document-tabs";
import { defaultWorkspacePanelState, getWorkspacePanelStore } from "../workspace-panel/workspace-panel-store";
import { GitDiffDrawer } from "./git-diff-drawer";
import { TargetFooterPopover } from "./target-footer-popover";
import { useThreadDerived } from "./use-thread-derived";

// TON-367: the thread still names the device's default folder D, its project lives in P. The server
// says where the thread works; until it has, and when it can't, no view reads or shows D.

const D = "/home/ada/default";
const P = "/home/ada/dev/web";
const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const LAPTOP = {
  id: "laptop", workspaceId: "ws", nodeId: "n1", name: "MacBook", kind: "local", status: "online", defaultCwd: D,
} as ExecutionTarget;
const WEB = { id: "p1", workspaceId: "ws", name: "web", targetId: "laptop", cwd: P } as Project;
const AT = "2026-12-22T10:00:00Z";
const THREAD = {
  id: "t1", workspaceId: "ws", projectId: "p1", targetId: "laptop", cwd: D, title: "Fix the header",
  harness: "claude-code", modelKey: "m", routeId: "r", effort: "high", status: "idle",
  createdAt: AT, updatedAt: AT, lastActivityAt: AT,
} as Thread;

const mount = useFakeDom();
const realFetch = globalThis.fetch;
type Answer = { status: number; body: unknown };
const names = (effectiveCwd: string): Answer => ({ status: 200, body: { threadId: "t1", effectiveCwd } });
/** An error as the server writes it (writeError). */
const fails = (status: number, code: string, message: string): Answer => ({ status, body: { code, error: message, message } });
const OFFLINE = fails(503, "node_offline", "Your device is offline");

let targets: ExecutionTarget[];
/** The server's answer about the thread's folder; undefined holds the request in `held`. */
let answer: Answer | undefined;
/** An error of the request for the changes. */
let gitAnswer: Answer | undefined;
let held: ((answer: Answer) => void)[];
let requests: URL[];

beforeEach(() => {
  targets = [LAPTOP];
  answer = undefined;
  gitAnswer = undefined;
  held = [];
  requests = [];
  useWorkspaceStore.getState().clear(); // no person of an earlier test file: this server names nobody
  getWorkspacePanelStore().resetAll();
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input));
    requests.push(url);
    const reply = (body: unknown, status = 200) =>
      new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
    const path = url.pathname;
    if (path === "/api/threads/t1/git") {
      const said = answer ?? (await new Promise<Answer>((resolve) => held.push(resolve)));
      return reply(said.body, said.status);
    }
    if (path === "/api/targets") return reply(targets);
    if (path === "/api/projects") return reply([WEB]);
    if (path.endsWith("/files")) return reply([{ path: "README.md", size: 3 }]);
    if (path.endsWith("/file")) return reply({ path: "README.md", content: "# web", size: 5 });
    if (path.startsWith("/api/targets/") && path.endsWith("/git"))
      return gitAnswer ? reply(gitAnswer.body, gitAnswer.status) : reply({ isRepo: true, branch: "main", files: [], diffs: [], dirty: false });
    if (path.endsWith("/skills")) return reply([]);
    return reply({});
  }) as typeof fetch;
});
afterEach(() => {
  globalThis.fetch = realFetch;
  getWorkspacePanelStore().resetAll();
});

const settle = async () => {
  for (let i = 0; i < 25; i++) await new Promise((resolve) => setTimeout(resolve, 0));
};
/** Every folder the views asked the device about; "default" is a request that names none. */
const foldersAsked = () => [
  ...new Set(
    requests
      .filter((u) => /^\/api\/targets\/[^/]+\/(git|files|file|skills)$/.test(u.pathname))
      .map((u) => u.searchParams.get("cwd") || "default"),
  ),
];
const askedAboutThread = () => requests.filter((u) => u.pathname === "/api/threads/t1/git").length;

type Derived = ReturnType<typeof useThreadDerived>;

const PANEL = { isBot: false, canEdit: true, defaults: {}, state: defaultWorkspacePanelState() };

/** The views of the thread page that work in the thread's folder, wired as the page wires them. */
function PageViews({ thread, onDerived }: { thread: Thread; onDerived?: (d: Derived) => void }) {
  const detail = React.useMemo(() => ({ thread, turns: [], blocks: [] }) as unknown as ThreadDetail, [thread]);
  const d = useThreadDerived({ threadId: thread.id, chatRouteKind: null, detail, stream: undefined });
  onDerived?.(d);
  return (
    <>
      <div data-view="changes">
        <GitDiffDrawer targetId={thread.targetId} folder={d.folder} expanded onClose={() => undefined} />
      </div>
      <div data-view="files">
        <PanelDocumentTabs {...PANEL} threadId={thread.id} thread={thread} folder={d.filesFolder} activeTab="files" />
      </div>
      <div data-view="file">
        <PanelDocumentTabs {...PANEL} threadId={thread.id} thread={thread} folder={d.filesFolder} activeTab={`file:${P}/README.md`} />
      </div>
      <div data-view="footer">
        <TargetFooterPopover thread={thread} target={d.target} project={d.project} folder={d.folder} />
      </div>
      <div data-view="composer">
        <ComposerCard
          threadId={thread.id} draftKey={thread.id} fileTargetId={thread.targetId} target={d.target} cwd={d.composerCwd} harness="claude-code"
          onHarnessChange={() => undefined} modelKey="m" routeId="r" onSelectModel={() => undefined}
          effort="high" onEffortChange={() => undefined} fastMode={false} onFastModeChange={() => undefined}
          planMode={false} onPlanModeChange={() => undefined} onSubmit={() => undefined}
        />
      </div>
    </>
  );
}

function show(element: React.ReactNode) {
  const client = createDefaultQueryClient();
  const container = mount(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>{element}</TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
  return { client, text: (view: string) => (container.querySelector(`[data-view="${view}"]`) as FakeNode).textContent };
}

/** The right panel on one tab; the page hands it the folders it had before: the stored ones. */
function panel(tab: "changes" | "files", thread: Thread = THREAD) {
  getWorkspacePanelStore().openTab(thread.id, tab, { isBot: false, hasProject: true });
  return show(
    <div data-view="panel">
      <WorkspacePanel threadId={thread.id} thread={thread} cwd={D} filesCwd={D} isBot={false} open onClose={() => undefined} />
    </div>,
  );
}

/** Answer the requests held so far; later ones follow `answer`. */
const answerHeld = async (said: Answer) => {
  for (const reply of held.splice(0)) reply(said);
  await settle();
};
const answerNow = (next: Answer) => {
  answer = next;
  return answerHeld(next);
};
const deviceBack = (client: ReturnType<typeof createDefaultQueryClient>) =>
  applyWorkspaceEventToQueryClient(client, { type: "node.status", nodeId: "n1", status: "online" });

describe("the right panel of a project's thread", () => {
  for (const tab of ["changes", "files"] as const) {
    test(`${tab}: nothing until the server answers, the reason when it can't, then the project's folder`, async () => {
      const view = panel(tab);
      await settle();
      expect(askedAboutThread()).toBe(1);
      expect(foldersAsked()).toEqual([]);
      expect(view.text("panel")).not.toContain("No working directory");
      if (tab === "changes") expect(view.text("panel")).toContain("Loading uncommitted changes");

      await answerNow(OFFLINE);
      expect(view.text("panel")).toContain("Your device is offline");
      expect(foldersAsked()).toEqual([]);

      answer = names(P);
      deviceBack(view.client);
      await settle();
      expect(foldersAsked()).toEqual([P]);
      expect(view.text("panel")).toContain(tab === "changes" ? "Working tree clean" : "README.md");
    });

    test(`${tab}: a project that isn't on the device has no folder`, async () => {
      answer = names("");
      const view = panel(tab);
      await settle();
      expect(foldersAsked()).toEqual([]);
      expect(view.text("panel")).toContain("This project has no folder on this device yet.");
    });
  }
});

describe("the changes of a thread in the cloud", () => {
  const drawer = (folder: { threadId?: string; cwd?: string }) =>
    show(
      <div data-view="changes">
        <GitDiffDrawer
          targetId="cloud"
          folder={{ byServer: false, isLoading: false, error: null, retry: () => undefined, ...folder }}
          expanded
          onClose={() => undefined}
        />
      </div>,
    );
  for (const [name, error, text] of [
    ["a sandbox that sleeps", fails(409, "sandbox_not_running", "the sandbox is not running"), "asleep"],
    ["a device that is away", fails(503, "node_unavailable", "Your device is offline"), "offline"],
  ] as const) {
    test(`${name} is said, not "no repository"`, async () => {
      gitAnswer = error;
      const view = drawer({ threadId: "t1", cwd: "/workspace/web" });
      // An error of the server is asked for once more after a second.
      for (let i = 0; i < 100 && view.text("changes").includes("Loading"); i++) await new Promise((resolve) => setTimeout(resolve, 50));
      expect(view.text("changes")).toContain(text);
      expect(view.text("changes")).not.toContain("not a git repository");
    });
  }
});

describe("a change while the first read of the folder is still running", () => {
  const changes: Record<string, { event: WorkspaceEvent; before: Answer }> = {
    "the project's folder is connected": { event: { type: "projects.updated" }, before: names("") },
    "the project moves away from the default folder": { event: { type: "projects.updated" }, before: names(D) },
    "the clone is ready": {
      event: { type: "thread.checkout", threadId: "t1", checkout: { phase: "ready", updatedAt: AT } },
      before: names(""),
    },
    "the device comes back": { event: { type: "node.status", nodeId: "n1", status: "online" }, before: OFFLINE },
  };
  for (const tab of ["changes", "files"] as const) {
    for (const [name, { event, before }] of Object.entries(changes)) {
      test(`${tab}: ${name}`, async () => {
        const view = panel(tab);
        await settle();
        for (let i = 0; i < 3; i++) applyWorkspaceEventToQueryClient(view.client, event);
        await settle();
        expect(askedAboutThread()).toBe(1); // it is waited for, not cancelled

        await answerHeld(before); // the answer from before the change
        expect(askedAboutThread()).toBe(2); // one more read for the three events
        expect(foldersAsked()).toEqual([]);
        expect(view.text("panel")).not.toContain("no folder on this device");
        expect(view.text("panel")).not.toContain("offline");

        await answerNow(names(P));
        expect(askedAboutThread()).toBe(2);
        expect(foldersAsked()).toEqual([P]);
        expect(view.text("panel")).toContain(tab === "changes" ? "Working tree clean" : "README.md");
      });
    }
  }
});

describe("the page of a project's thread", () => {
  test("no view reads the default folder before the answer or after an error", async () => {
    const view = show(<PageViews thread={THREAD} />);
    await settle();
    expect(foldersAsked()).toEqual([]);
    expect(view.text("changes")).toContain("Loading uncommitted changes");
    expect(view.text("files") + view.text("file")).not.toContain("No working directory");

    await answerNow(OFFLINE);
    expect(foldersAsked()).toEqual([]);
    expect(view.text("changes")).toContain("Changes appear when the device reconnects");
    expect(view.text("files")).toContain("Files appear when the device reconnects");
    expect(view.text("file")).toContain("Files appear when the device reconnects");
    expect(view.text("footer")).toContain("MacBook");

    answer = names(P);
    deviceBack(view.client);
    await settle();
    expect(foldersAsked()).toEqual([P]);
    expect(view.text("changes")).toContain("Working tree clean");
    expect(view.text("file")).toContain("web");
    expect(requests.filter((u) => u.pathname.endsWith("/file")).map((u) => u.searchParams.get("path"))).toContain("README.md");
  });

  test("an error of the folder itself shows its reason", async () => {
    answer = fails(409, "project_folder_unavailable", "Couldn't check web's folder on MacBook");
    const view = show(<PageViews thread={THREAD} />);
    await settle();
    expect(foldersAsked()).toEqual([]);
    for (const name of ["changes", "files", "file"]) expect(view.text(name)).toContain("Couldn't check web's folder on MacBook");
  });
});

describe("threads whose folder isn't the project's to decide", () => {
  const stored = async (thread: Thread) => {
    let last: Derived | undefined;
    show(<PageViews thread={thread} onDerived={(d) => (last = d)} />);
    await settle();
    return last!;
  };

  test("a captain, a thread without a project: the folder they name, and nobody is asked", async () => {
    for (const patch of [{ isCaptain: true, projectId: undefined }, { isCaptain: true }, { projectId: undefined }]) {
      requests = [];
      const d = await stored({ ...THREAD, ...patch });
      expect([d.effectiveCwd, d.filesCwd, d.composerCwd]).toEqual([D, D, D]);
      expect(askedAboutThread()).toBe(0);
      expect(foldersAsked()).toEqual([D]);
    }
  });

  test("a hidden cloud target uses the owning thread for both listing and preview", async () => {
    targets = [];
    const thread = { ...THREAD, targetId: "cloud:ws", cwd: "/workspace", worktreePath: P, runOn: "cloud" } as Thread;
    await stored(thread);
    const files = requests.filter((url) => /\/targets\/[^/]+\/files?$/.test(url.pathname));
    expect(files.some((url) => url.pathname.endsWith("/files"))).toBe(true);
    expect(files.some((url) => url.pathname.endsWith("/file"))).toBe(true);
    for (const url of files) {
      expect(url.searchParams.get("threadId")).toBe(thread.id);
      expect(url.searchParams.get("cwd")).toBe(P);
    }
  });

  test("a thread in the cloud keeps its workspace", async () => {
    targets = [{ ...LAPTOP, id: "cloud:ws", kind: "cloud", defaultCwd: "/workspace" } as ExecutionTarget];
    const d = await stored({ ...THREAD, targetId: "cloud:ws", cwd: "/workspace", runOn: "cloud" } as Thread);
    expect([d.effectiveCwd, d.filesCwd]).toEqual(["/workspace", "/workspace"]);
    expect(askedAboutThread()).toBe(0);
  });
});
