import { afterEach, describe, expect, test } from "bun:test";
import {
  CoreProvider, createDefaultQueryClient, createMemoryStorage, getCoreStorageAdapter, queryKeys,
  resetClientStateForAuthChange, resetClientStateForWorkspaceSwitch, setCoreStorageAdapter,
  useAnswerIssueAsk, useAskIssue, useWorkspaceStore, type Issue,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

useHeadlessReactRoot();

const originalFetch = globalThis.fetch;
const originalStorage = getCoreStorageAdapter();
afterEach(() => {
  globalThis.fetch = originalFetch;
  useWorkspaceStore.getState().clear();
  setCoreStorageAdapter(originalStorage);
});

function gate() {
  let open!: () => void;
  const ready = new Promise<void>((resolve) => { open = resolve; });
  return { ready, open };
}

const issue: Issue = {
  id: "issue-a", workspaceId: "a", number: 1, code: "ISS-1", title: "Original",
  status: "needs_you", priority: "normal", createdAt: "2026-12-20T10:00:00Z", updatedAt: "2026-12-20T10:00:00Z",
};
const list = queryKeys.issues.list();
const detail = queryKeys.issues.detail(issue.code);

function mountAsk(conflict = false) {
  const storage = createMemoryStorage();
  setCoreStorageAdapter(storage);
  useWorkspaceStore.getState().setLastUserId("alex");
  useWorkspaceStore.getState().setActiveWorkspaceId("a");
  const client = createDefaultQueryClient();
  const started = gate();
  const release = gate();
  const requests: string[] = [];
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    requests.push(new Headers(init?.headers).get("X-Workspace-ID") + new URL(String(url)).pathname);
    started.open();
    await release.ready;
    if (conflict) return Response.json({ code: "ask_conflict", message: "Question changed" }, { status: 409 });
    return Response.json({ ...issue, title: "Response from A" });
  }) as typeof fetch;

  let answer!: () => Promise<Issue>;
  let ask!: () => Promise<Issue>;
  function Dock() {
    const mutation = useAnswerIssueAsk();
    answer = () => mutation.mutateAsync({ idOrCode: issue.id, input: { askId: "ask-a", answer: "Yes" } });
    return null;
  }
  function Shell() {
    // Exercise a persistent observer and the dock remount across a workspace switch.
    const mutation = useAskIssue();
    ask = () => mutation.mutateAsync({ idOrCode: issue.code, input: { question: "Ready?" } });
    const workspace = useWorkspaceStore((s) => s.activeWorkspaceId);
    return <Dock key={workspace} />;
  }
  const root = mountHeadless(
    <CoreProvider platform={{
      isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1",
      wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined,
    }} queryClient={client} storage={storage} autoConnectWorkspaceEvents={false}>
      <Shell />
    </CoreProvider>,
  );
  return {
    client, started, release, requests,
    answer: () => answer(), ask: () => ask(),
    switchTo: (nextWorkspaceId: string) => resetClientStateForWorkspaceSwitch({ queryClient: client, nextWorkspaceId }),
    close() {
      release.open();
      root.unmount();
      client.clear();
    },
  };
}

describe("Issue Ask session isolation", () => {
  for (const action of ["ask", "answer", "conflict"] as const) {
    for (const change of ["workspace", "switch back", "user"] as const) {
      test(`late ${action} after a ${change} cannot patch or invalidate the new session`, async () => {
        const app = mountAsk(action === "conflict");
        try {
          const pending = Promise.allSettled([action === "ask" ? app.ask() : app.answer()]);
          await app.started.ready;
          if (change === "user") {
            resetClientStateForAuthChange({ queryClient: app.client, nextSession: { userId: "sam", workspaceId: "a" } });
          } else {
            app.switchTo("b");
            if (change === "switch back") app.switchTo("a");
          }
          const current = change === "workspace"
            ? { ...issue, workspaceId: "b", id: "issue-b", title: "B" }
            : { ...issue, title: "Fresh A" };
          const snapshot = { issue: current, subIssues: [], comments: [], links: [] };
          app.client.setQueryData(list, [current]);
          app.client.setQueryData(detail, snapshot);
          app.release.open();
          const [result] = await pending;
          expect(app.requests).toEqual([action === "ask" ? "a/api/issues/ISS-1/ask" : "a/api/issues/issue-a/answer"]);
          expect(app.client.getQueryData(detail)).toEqual(snapshot);
          expect(app.client.getQueryData(list)).toEqual([current]);
          for (const key of [list, detail]) expect(app.client.getQueryState(key)?.isInvalidated).toBe(false);
          expect(result.status).toBe("rejected");
        } finally {
          app.close();
        }
      });
    }
  }

  test("current success patches only the matching workspace and ID across aliases and subissues", async () => {
    const app = mountAsk();
    try {
      const other = { ...issue, id: "different-id" };
      const elsewhere = { ...issue, workspaceId: "b" };
      const alias = queryKeys.issues.detail(issue.id);
      app.client.setQueryData(list, [issue, other, elsewhere]);
      app.client.setQueryData(detail, { issue: other, subIssues: [issue, elsewhere] });
      app.client.setQueryData(alias, { issue, subIssues: [] });
      const pending = app.ask();
      await app.started.ready;
      app.release.open();
      const updated = await pending;
      expect(app.client.getQueryData(list)).toEqual([updated, other, elsewhere]);
      expect(app.client.getQueryData(detail)).toEqual({ issue: other, subIssues: [updated, elsewhere] });
      expect(app.client.getQueryData(alias)).toEqual({ issue: updated, subIssues: [] });
    } finally {
      app.close();
    }
  });

  test("an answer updates the open outcomes that link the issue, and no others (TON-361)", async () => {
    const app = mountAsk();
    try {
      const linked = { id: "o1", links: [{ kind: "issue", id: issue.id, code: issue.code, title: issue.title, status: "needs_you" }] };
      const [open, other] = [queryKeys.outcomes.detail("OC-1"), queryKeys.outcomes.detail("OC-2")];
      app.client.setQueryData(open, { outcome: linked, readings: [], events: [] });
      app.client.setQueryData(other, { outcome: { id: "o2", links: [] }, readings: [], events: [] });
      const pending = app.answer();
      await app.started.ready;
      app.release.open();
      await pending;
      expect(app.client.getQueryState(open)?.isInvalidated).toBe(true);
      expect(app.client.getQueryState(other)?.isInvalidated).toBe(false);
    } finally {
      app.close();
    }
  });

  test("current 409 refreshes the issue list and detail without retrying", async () => {
    const app = mountAsk(true);
    try {
      app.client.setQueryData(list, [issue]);
      app.client.setQueryData(detail, { issue, subIssues: [] });
      const pending = app.answer();
      await app.started.ready;
      app.release.open();
      await expect(pending).rejects.toMatchObject({ status: 409 });
      for (const key of [list, detail]) expect(app.client.getQueryState(key)?.isInvalidated).toBe(true);
      expect(app.requests).toHaveLength(1);
    } finally {
      app.close();
    }
  });
});
