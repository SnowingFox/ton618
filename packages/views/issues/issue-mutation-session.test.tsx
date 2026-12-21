import { afterEach, describe, expect, test } from "bun:test";
import * as React from "react";
import {
  CoreProvider, createDefaultQueryClient, createMemoryStorage, queryKeys, useCreateIssue,
  useSwitchWorkspace, useUpdateIssue, useWorkspaceStore, type Issue, type IssueDetail,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

useHeadlessReactRoot();

const list = queryKeys.issues.list({ limit: 300 });
const detail = queryKeys.issues.detail("APP-1");
const parent = queryKeys.issues.detail("APP-2");
const originalFetch = globalThis.fetch;
const platform = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
} as const;

afterEach(() => {
  globalThis.fetch = originalFetch;
  useWorkspaceStore.getState().clear();
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { resolve, promise };
}

function issue(workspaceId: string, id: string): Issue {
  return {
    workspaceId, id, title: id, code: "APP-1", number: 1, status: "todo", priority: "normal",
    createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:00Z",
  };
}

function setup() {
  const client = createDefaultQueryClient();
  const store = useWorkspaceStore.getState();
  store.setLastUserId("alice");
  store.setActiveWorkspaceId("a");
  const started = deferred<void>();
  const response = deferred<Response>();
  let writes = 0;
  globalThis.fetch = (async (url, init) => {
    if (String(url).endsWith("/switch")) {
      return Response.json({ id: JSON.parse(String(init?.body)).workspaceId });
    }
    if (!String(url).includes("/api/issues")) throw new Error("Unexpected request");
    writes++;
    started.resolve();
    return response.promise;
  }) as typeof fetch;

  function useActions() {
    return { create: useCreateIssue(), update: useUpdateIssue(), switchTo: useSwitchWorkspace() };
  }
  let actions!: ReturnType<typeof useActions>;
  function Observer() {
    actions = useActions();
    return null;
  }
  function Session() {
    const key = useWorkspaceStore((s) => [s.activeWorkspaceId, s.lastUserId].join("/"));
    return <Observer key={key} />;
  }
  const root = mountHeadless(
    <CoreProvider platform={platform} storage={createMemoryStorage()} queryClient={client} autoConnectWorkspaceEvents={false}>
      <Session />
    </CoreProvider>,
  );
  function seed(row: Issue) {
    const data: IssueDetail = { issue: row, subIssues: [], comments: [], links: [] };
    client.setQueryData(list, [row]);
    client.setQueryData(detail, data);
    client.setQueryData(parent, { ...data, issue: { ...row, id: "parent", code: "APP-2" }, subIssues: [row] });
  }
  function check(row: Issue) {
    expect(client.getQueryData(list)).toEqual([row]);
    expect(client.getQueryData<IssueDetail>(detail)?.issue).toEqual(row);
    expect(client.getQueryData<IssueDetail>(parent)?.subIssues).toEqual([row]);
    for (const key of [list, detail, parent]) expect(client.getQueryState(key)?.isInvalidated).toBe(false);
  }
  const first = issue("a", "first");
  seed(first);
  return {
    first, client, started, response, seed, check, writes: () => writes,
    submit: (action: string) => (action === "create"
      ? actions.create.mutateAsync({ title: "New" })
      : actions.update.mutateAsync({ id: first.id, patch: { status: "done" } })).catch(() => undefined),
    switchTo: (id: string) => actions.switchTo.mutateAsync(id),
    close() { root.unmount(); client.clear(); },
  };
}

describe("Issue mutations stay in the initiating session", () => {
  for (const change of ["workspace", "return", "user"]) {
    for (const action of ["create", "update", "failed update"]) {
      test(`${action} after ${change} change`, async () => {
        const env = setup();
        try {
          const pending = env.submit(action);
          await env.started.promise;
          if (change === "user") {
            useWorkspaceStore.getState().setLastUserId("river");
            env.client.clear();
          } else {
            await env.switchTo("b");
            if (change === "return") await env.switchTo("a");
          }
          const current = change === "workspace" ? issue("b", "other") : { ...env.first, title: "Fresh data" };
          env.seed(current);
          env.response.resolve(action === "failed update"
            ? Response.json({ error: "Failed" }, { status: 422 })
            : Response.json({ ...env.first, id: action === "create" ? "new" : "first", status: "done" }));
          await pending;
          env.check(current);
        } finally { env.close(); }
      });
    }
  }

  test("switching while cancellation is pending prevents an optimistic write and dispatch", async () => {
    const env = setup();
    const waiting = deferred<void>();
    const resume = deferred<void>();
    const cancel = env.client.cancelQueries.bind(env.client);
    env.client.cancelQueries = () => {
      env.client.cancelQueries = cancel;
      waiting.resolve();
      return resume.promise;
    };
    try {
      const pending = env.submit("update");
      await waiting.promise;
      await env.switchTo("b");
      const current = issue("b", "first");
      env.seed(current);
      env.response.resolve(Response.json(env.first));
      resume.resolve();
      await pending;
      expect(env.writes()).toBe(0);
      env.check(current);
    } finally { env.close(); }
  });

  test("current-session create and update populate the list, detail and parent by ID", async () => {
    for (const action of ["create", "update"]) {
      const env = setup();
      try {
        const pending = env.submit(action);
        await env.started.promise;
        const next = action === "create"
          ? { ...issue("a", "new"), code: "APP-3" }
          : { ...env.first, status: "done" };
        env.response.resolve(Response.json(next));
        expect(await pending).toMatchObject(next);
        expect(env.client.getQueryData<Issue[]>(list)?.[0]).toMatchObject(next);
        if (action === "update") {
          expect(env.client.getQueryData<IssueDetail>(detail)?.issue).toMatchObject(next);
          expect(env.client.getQueryData<IssueDetail>(parent)?.subIssues[0]).toMatchObject(next);
        }
        expect(env.client.getQueryState(list)?.isInvalidated).toBe(true);
      } finally { env.close(); }
    }
  });

  test("same ID in a foreign workspace is never patched", async () => {
    const env = setup();
    try {
      const other = issue("b", env.first.id);
      env.seed(other);
      const pending = env.submit("update");
      await env.started.promise;
      env.check(other);
      env.response.resolve(Response.json({ ...env.first, status: "done" }));
      await pending;
      expect(env.client.getQueryData(list)).toEqual([other]);
      expect(env.client.getQueryData<IssueDetail>(detail)?.issue).toEqual(other);
      expect(env.client.getQueryData<IssueDetail>(parent)?.subIssues).toEqual([other]);
    } finally { env.close(); }
  });

  test("a mismatched response cannot enter the initiating workspace", async () => {
    const env = setup();
    try {
      const pending = env.submit("create");
      await env.started.promise;
      env.response.resolve(Response.json(issue("b", "wrong-workspace")));
      expect(await pending).toBeUndefined();
      env.check(env.first);
    } finally { env.close(); }
  });

  test("a same-code detail with a different ID is not overwritten by the response", async () => {
    const env = setup();
    try {
      const pending = env.submit("update");
      await env.started.promise;
      expect(env.client.getQueryData<IssueDetail>(detail)?.issue.status).toBe("done");
      const other = issue("a", "other");
      env.seed(other);
      env.response.resolve(Response.json({ ...env.first, status: "done" }));
      expect(await pending).toMatchObject({ id: "first" });
      expect(env.client.getQueryData<IssueDetail>(detail)?.issue).toEqual(other);
    } finally { env.close(); }
  });
});
