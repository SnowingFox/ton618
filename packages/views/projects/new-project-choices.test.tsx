import { afterAll, beforeAll, beforeEach, expect, test } from "bun:test";
import { flushSync } from "react-dom";
import { CoreProvider, createDefaultQueryClient, type ExecutionTarget, type PairedDevice } from "@ton618/core";
import { useFakeDom } from "../workspace-panel/fake-dom-fixtures";
import { projectSources } from "./project-sources";
import { useNewProjectFlow } from "./use-new-project-flow";

// One step can offer several choices. What is created comes from the last one alone.

const mac = { id: "mac", nodeId: "n", name: "Mac", kind: "local", status: "online", harnesses: [], isDefault: true, createdAt: "", updatedAt: "" } as ExecutionTarget;
const noas = { ...mac, id: "noas", nodeId: "n2", name: "Noa's Mac", isDefault: false } as ExecutionTarget;
const devices = [
  { nodeId: "n", name: "Mac", kind: "device", access: "personal", ownerUserId: "u", online: true },
  { nodeId: "n2", name: "Noa's Mac", kind: "device", access: "shared", ownerUserId: "noa", online: true },
] as unknown as PairedDevice[];
const repo = { owner: "team", name: "app", fullName: "team/app", cloneUrl: "https://forge.example.com/team/app.git", defaultBranch: "trunk" };

const mount = useFakeDom();
const realFetch = globalThis.fetch;
let sent: Record<string, unknown>[] = [];
let cloudOn = true;
let targets: ExecutionTarget[] = [];
let slow: Promise<void> | undefined; // the answer about the cloud
beforeAll(() => {
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input instanceof Request ? input.url : input)).pathname;
    if (path === "/api/projects/scoped") sent.push(JSON.parse(String(init?.body)));
    const answer = { "/api/cloud": { enabled: cloudOn }, "/api/targets": targets, "/api/devices": devices, "/api/auth/me": { userId: "u" }, "/api/bootstrap": { authMode: "jwt", workspace: { allowPrivateThreads: true } } }[path];
    if (path === "/api/cloud") await slow;
    if (answer) return Response.json(answer);
    if (path === "/api/projects/check-folder") return Response.json({ onlyYou: false, check: { ok: true, status: "ok", message: "" } });
    if (path === "/api/projects/scoped") return Response.json({ id: "p", name: "p", slug: "p" });
    return new Promise<Response>(() => undefined);
  }) as typeof fetch;
});
afterAll(() => {
  globalThis.fetch = realFetch;
});
beforeEach(() => {
  sent = [];
  cloudOn = true;
  targets = [mac];
  slow = undefined;
});

type Flow = ReturnType<typeof useNewProjectFlow>;

/** The dialog, once it knows the computers and whether there is a cloud. */
async function opened(known = true): Promise<{ flow: () => Flow; end: () => void }> {
  let flow!: Flow;
  function Dialog(): null {
    flow = useNewProjectFlow({ addLocationFor: null, addFoldersFor: null, locateFolder: null, onClose: () => undefined });
    return null;
  }
  const queryClient = createDefaultQueryClient();
  mount(
    <CoreProvider
      platform={{ isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined }}
      queryClient={queryClient}
      autoConnectWorkspaceEvents={false}
    >
      <Dialog />
    </CoreProvider>,
  );
  for (let i = 0; known && i < 100 && (flow.machinesLoading || flow.cloudLoading); i++) {
    await new Promise((resolve) => setTimeout(resolve, 10));
    flushSync(() => undefined);
  }
  return { flow: () => flow, end: () => queryClient.clear() };
}

async function created(...steps: ((f: Flow) => void)[]): Promise<Record<string, unknown>> {
  const { flow, end } = await opened();
  flushSync(() => flow().pickScope("personal"));
  flushSync(() => flow().pickSource(projectSources.all()[0]!));
  for (const step of steps) flushSync(() => step(flow()));
  flushSync(() => flow().patch({ name: "Latest", nameTouched: true }));
  for (let i = 0; i < 100 && sent.length === 0; i++) {
    flushSync(() => void flow().create());
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  end();
  expect(sent).toHaveLength(1);
  return sent[0]!;
}

const pickRepo = (f: Flow) => f.pickRepo(repo);
const back = (f: Flow) => f.back();
const pickFolder = [(f: Flow) => f.pickMachine(mac, "folder"), (f: Flow) => f.pickFolders("mac", ["~/story"])];
const pickEmpty = (f: Flow) => f.pickMachine(mac, "empty");
const folder = { name: "Latest", scope: "personal", cwd: "~/story", targetId: "mac" };
const empty = { name: "Latest", scope: "personal", cwd: "~/.ton618/workbench/latest", targetId: "mac", empty: true };

test("Step 1 chooses scope before sources, and Workspace blocks machine-only sources (TON-593)", async () => {
  const { flow, end } = await opened();
  expect(flow().step).toEqual({ kind: "scope" });
  flushSync(() => flow().pickScope("workspace"));
  expect([flow().step, flow().scope]).toEqual([{ kind: "source" }, "workspace"]);
  const folderSrc = projectSources.find("folder")!;
  const emptySrc = projectSources.find("empty")!;
  flushSync(() => flow().pickSource(folderSrc));
  flushSync(() => flow().pickSource(emptySrc));
  expect(flow().step).toEqual({ kind: "source" });
  flushSync(() => flow().back());
  expect(flow().step).toEqual({ kind: "scope" });
  end();
});

test("a folder after a repository", async () => {
  expect(await created(pickRepo, back, ...pickFolder)).toEqual(folder);
});
test("an empty project after a repository", async () => {
  expect(await created(pickRepo, back, pickEmpty)).toEqual(empty);
});
test("an empty project after a folder", async () => {
  expect(await created(...pickFolder, back, back, pickEmpty)).toEqual(empty);
});
test("a repository after a folder binds no target or runtime", async () => {
  expect(await created(...pickFolder, back, back, pickRepo)).toMatchObject({ targetId: "", cwd: "", repoUrl: repo.cloneUrl, clone: true, defaultBranch: "trunk", scope: "personal" });
});
test("a workspace repository project binds no target or runtime, even with cloud off or no own computer", async () => {
  cloudOn = false;
  targets = [noas];
  const { flow, end } = await opened();
  flushSync(() => flow().pickScope("workspace"));
  flushSync(() => flow().pickSource(projectSources.find("github")!));
  flushSync(() => pickRepo(flow()));
  expect([flow().step.kind, flow().draft.targetId]).toEqual(["create", undefined]);
  flushSync(() => void flow().create());
  for (let i = 0; i < 100 && sent.length === 0; i++) {
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  expect(sent).toEqual([{ name: "app", scope: "workspace", cwd: "", targetId: "", repoUrl: repo.cloneUrl, clone: true, defaultBranch: "trunk" }]);
  end();
});
test("a repository picked before /api/cloud responds can still be created immediately without binding a target", async () => {
  const answer = Promise.withResolvers<void>();
  [cloudOn, targets, slow, sent] = [false, [noas], answer.promise, []];
  const { flow, end } = await opened(false);
  for (let i = 0; i < 100 && !flow().policyKnown; i++) {
    await new Promise((resolve) => setTimeout(resolve, 10));
    flushSync(() => undefined);
  }
  flushSync(() => flow().pickScope("personal"));
  flushSync(() => pickRepo(flow()));
  expect([flow().step.kind, flow().draft.targetId]).toEqual(["create", undefined]);
  flushSync(() => void flow().create());
  for (let i = 0; i < 100 && sent.length === 0; i++) {
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  expect(sent).toEqual([{ name: "app", scope: "personal", cwd: "", targetId: "", repoUrl: repo.cloneUrl, clone: true, defaultBranch: "trunk" }]);
  answer.resolve();
  end();
});
test("a name that was typed stays, one that came with a choice goes", async () => {
  let names: string[] = [];
  await created(pickRepo, (f) => names.push(f.draft.name), back, pickEmpty, (f) => names.push(f.draft.name));
  expect(names).toEqual(["app", ""]);
  names = [];
  sent = [];
  await created(pickRepo, (f) => f.patch({ name: "Mine", nameTouched: true }), back, pickEmpty, (f) => names.push(f.draft.name));
  expect(names).toEqual(["Mine"]);
});
