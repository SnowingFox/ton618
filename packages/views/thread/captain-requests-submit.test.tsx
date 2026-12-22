import { afterEach, describe, expect, test } from "bun:test";
import {
  CoreProvider, createDefaultQueryClient, createMemoryStorage, getCoreStorageAdapter, queryKeys, setCoreStorageAdapter,
  useSubmitIssueAnswers, useWorkspaceStore, type Issue, type IssueAnswerItem, type IssueAnswerResult, type PlatformAdapter,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

useHeadlessReactRoot();

const platform: PlatformAdapter = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined,
};
const issue = (id: string, status: Issue["status"]): Issue => ({
  id, workspaceId: "a", number: 1, code: id.toUpperCase(), title: id, status, priority: "normal",
  createdAt: "2026-12-22T10:00:00Z", updatedAt: "2026-12-22T10:00:00Z",
});
const items: IssueAnswerItem[] = [{ issueId: "i1", askId: "a1", answer: "Yes" }, { issueId: "i2", askId: "a2", skipped: true }];
const originalFetch = globalThis.fetch;
const originalStorage = getCoreStorageAdapter();
afterEach(() => {
  globalThis.fetch = originalFetch;
  useWorkspaceStore.getState().clear();
  setCoreStorageAdapter(originalStorage);
});

/** Submit against `replies`, one per request; an Error is a connection that broke. */
function mount(replies: Array<() => Response | Error>) {
  setCoreStorageAdapter(createMemoryStorage());
  useWorkspaceStore.getState().setActiveWorkspaceId("a");
  const client = createDefaultQueryClient();
  client.setQueryData(queryKeys.issues.list(), [issue("i1", "needs_you"), issue("i2", "needs_you")]);
  const bodies: Array<{ submissionId: string; items: unknown }> = [];
  globalThis.fetch = (async (_url: RequestInfo | URL, init?: RequestInit) => {
    bodies.push(JSON.parse(String(init?.body)));
    const reply = replies[bodies.length - 1]!();
    if (reply instanceof Error) throw reply;
    return reply;
  }) as typeof fetch;
  let submit!: (send?: IssueAnswerItem[]) => Promise<IssueAnswerResult[]>;
  function Tray() {
    const mutation = useSubmitIssueAnswers();
    submit = (send = items) => mutation.mutateAsync(send);
    return null;
  }
  const root = mountHeadless(<CoreProvider platform={platform} queryClient={client} autoConnectWorkspaceEvents={false}><Tray /></CoreProvider>);
  return { submit, bodies, statuses: () => client.getQueryData<Issue[]>(queryKeys.issues.list())!.map((i) => i.status), root };
}

const sent = () => Response.json({ results: [
  { issueId: "i1", askId: "a1", status: "sent", issue: issue("i1", "in_progress") },
  { issueId: "i2", askId: "a2", status: "taken", by: "Alice", issue: issue("i2", "done") },
] });

describe("sending several answers (TON-387)", () => {
  test("one request with every item, and each issue is updated from its own result", async () => {
    const app = mount([sent]);
    expect((await app.submit()).map((r) => r.status)).toEqual(["sent", "taken"]);
    expect(app.bodies.map((b) => b.items)).toEqual([items]);
    expect(app.statuses()).toEqual(["in_progress", "done"]);
    app.root.unmount();
  });

  test("a lost reply sends the same submission once more", async () => {
    for (const lost of [() => new TypeError("Failed to fetch"), () => new Response("bad gateway", { status: 502 })]) {
      const app = mount([lost, sent]);
      expect((await app.submit()).map((r) => r.status)).toEqual(["sent", "taken"]);
      expect(app.bodies.map((b) => b.items)).toEqual([items, items]);
      expect(app.bodies[0]!.submissionId).toBeTruthy();
      expect(app.bodies[1]!.submissionId).toBe(app.bodies[0]!.submissionId);
      app.root.unmount();
    }
  });

  test("Submit after no reply at all is still the same submission; other answers or a reply start a new one", async () => {
    const broken = () => new TypeError("Failed to fetch");
    const app = mount([broken, broken, sent, sent, broken, broken, sent]);
    await expect(app.submit()).rejects.toThrow("Failed to fetch");
    await app.submit();
    await app.submit();
    await expect(app.submit()).rejects.toThrow("Failed to fetch");
    await app.submit(items.slice(0, 1));
    const ids = app.bodies.map((b) => b.submissionId);
    expect(ids.map((id) => ids.indexOf(id))).toEqual([0, 0, 0, 3, 4, 4, 6]);
    app.root.unmount();
  });

  test("a refusal is not repeated", async () => {
    const app = mount([() => Response.json({ code: "forbidden", message: "read-only key" }, { status: 403 })]);
    await expect(app.submit()).rejects.toThrow("read-only key");
    expect(app.bodies).toHaveLength(1);
    app.root.unmount();
  });
});
