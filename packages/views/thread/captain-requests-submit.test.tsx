import { afterEach, describe, expect, test } from "bun:test";
import {
  CoreProvider, createDefaultQueryClient, createMemoryStorage, getCoreStorageAdapter, queryKeys, setCoreStorageAdapter,
  isSubmissionRefused, useSubmitIssueAnswers, useWorkspaceStore, type Issue, type IssueAnswerItem, type IssueAnswerResult, type PlatformAdapter,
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
  let submit!: () => Promise<IssueAnswerResult[]>;
  function Tray() {
    const mutation = useSubmitIssueAnswers();
    submit = () => mutation.mutateAsync({ id: "one", items });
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
    expect(app.bodies).toEqual([{ submissionId: "one", items }]);
    expect(app.statuses()).toEqual(["in_progress", "done"]);
    app.root.unmount();
  });

  test("a lost reply sends the same submission once more", async () => {
    for (const lost of [() => new TypeError("Failed to fetch"), () => new Response("bad gateway", { status: 502 })]) {
      const app = mount([lost, sent]);
      expect((await app.submit()).map((r) => r.status)).toEqual(["sent", "taken"]);
      expect(app.bodies).toEqual([{ submissionId: "one", items }, { submissionId: "one", items }]);
      app.root.unmount();
    }
  });

  test("only a refusal of the first request says that nothing was sent", async () => {
    const refuse = () => Response.json({ code: "forbidden", message: "read-only key" }, { status: 403 });
    for (const [replies, refused] of [
      [[refuse], true],
      [[() => new TypeError("Failed to fetch"), refuse], false],
      [[() => new Response("<html>", { status: 200 }), () => new Response("", { status: 503 })], false],
    ] as const) {
      const app = mount([...replies]);
      const error = await app.submit().catch((e: unknown) => e);
      expect([isSubmissionRefused(error), app.bodies.length]).toEqual([refused, replies.length]);
      app.root.unmount();
    }
  });

  test("a refusal is not repeated", async () => {
    const app = mount([() => Response.json({ code: "forbidden", message: "read-only key" }, { status: 403 })]);
    await expect(app.submit()).rejects.toThrow("read-only key");
    expect(app.bodies).toHaveLength(1);
    app.root.unmount();
  });
});
