import { afterAll, beforeAll, beforeEach, expect, test } from "bun:test";
import { flushSync } from "react-dom";
import { CoreProvider, createDefaultQueryClient, queryKeys, type ExecutionTarget } from "@ton618/core";
import { useFakeDom } from "../workspace-panel/fake-dom-fixtures";
import { projectSources } from "./project-sources";
import { useNewProjectFlow } from "./use-new-project-flow";

// One step can offer several choices. What is created comes from the last one alone.

const mac = { id: "mac", nodeId: "n", name: "Mac", kind: "local", status: "online", harnesses: [], isDefault: true, createdAt: "", updatedAt: "" } as ExecutionTarget;
const repo = { owner: "team", name: "app", fullName: "team/app", cloneUrl: "https://forge.example.com/team/app.git", defaultBranch: "trunk" };

const mount = useFakeDom();
const realFetch = globalThis.fetch;
let sent: Record<string, unknown>[] = [];
beforeAll(() => {
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input instanceof Request ? input.url : input)).pathname;
    if (path === "/api/projects/scoped") sent.push(JSON.parse(String(init?.body)));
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
});

type Flow = ReturnType<typeof useNewProjectFlow>;

async function created(...steps: ((f: Flow) => void)[]): Promise<Record<string, unknown>> {
  let flow!: Flow;
  function Dialog(): null {
    flow = useNewProjectFlow({ addLocationFor: null, addFoldersFor: null, locateFolder: null, onClose: () => undefined });
    return null;
  }
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.targets.all, [mac]);
  mount(
    <CoreProvider
      platform={{ isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined }}
      queryClient={queryClient}
      autoConnectWorkspaceEvents={false}
    >
      <Dialog />
    </CoreProvider>,
  );
  flushSync(() => flow.pickSource(projectSources.all()[0]!));
  for (const step of steps) flushSync(() => step(flow));
  flushSync(() => flow.patch({ name: "Latest", nameTouched: true }));
  for (let i = 0; i < 100 && sent.length === 0; i++) {
    flushSync(() => void flow.create());
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  queryClient.clear();
  expect(sent).toHaveLength(1);
  return sent[0]!;
}

const pickRepo = (f: Flow) => f.pickRepo(repo);
const back = (f: Flow) => f.back();
const pickFolder = [(f: Flow) => f.pickMachine(mac, "folder"), (f: Flow) => f.pickFolders("mac", ["~/story"])];
const pickEmpty = (f: Flow) => f.pickMachine(mac, "empty");
const folder = { name: "Latest", scope: "personal", cwd: "~/story", targetId: "mac" };
const empty = { name: "Latest", scope: "personal", cwd: "~/.ton618/workbench/latest", targetId: "mac", empty: true };

test("a folder after a repository", async () => {
  expect(await created(pickRepo, back, ...pickFolder)).toEqual(folder);
});
test("an empty project after a repository", async () => {
  expect(await created(pickRepo, back, pickEmpty)).toEqual(empty);
});
test("an empty project after a folder", async () => {
  expect(await created(...pickFolder, back, back, pickEmpty)).toEqual(empty);
});
test("a repository after a folder", async () => {
  expect(await created(...pickFolder, back, back, pickRepo)).toMatchObject({ targetId: "cloud", cwd: "", repoUrl: repo.cloneUrl, clone: true, defaultBranch: "trunk" });
});
test("an address after a repository", async () => {
  expect(await created(pickRepo, back, (f) => f.patch({ gitUrl: "https://git.example.org/a/b.git" }))).toEqual({
    name: "Latest", scope: "personal", cwd: "", targetId: "", repoUrl: "https://git.example.org/a/b.git", clone: false,
  });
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
