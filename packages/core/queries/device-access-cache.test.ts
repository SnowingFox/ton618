import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import type { ExecutionTarget, Project, ProjectLocation } from "../protocol/targets";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";

// The server's two answers for one project on a shared device (TON-331 M2): while the caller
// may use the device, the primary target and path are present; after access is removed, project
// list, detail and bootstrap all clear them and drop the location.
const studio = { id: "studio-target", name: "Studio", kind: "local", status: "online" } as ExecutionTarget;
const home: ProjectLocation = { targetId: studio.id, path: "/Users/sam/acme", primary: true };

function project(allowed: boolean): Project {
  return {
    id: "acme",
    name: "acme",
    targetId: allowed ? studio.id : "",
    cwd: allowed ? home.path : "",
    locations: allowed ? [home] : [],
    createdAt: "2026-12-21T00:00:00Z",
    updatedAt: "2026-12-21T00:00:00Z",
  };
}

type Seen = { targets: number; list?: string; detail?: string; bootstrap?: string };

function mountProjectViews(server: { allowed: boolean }) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  const observers = {
    targets: new QueryObserver(queryClient, {
      queryKey: queryKeys.targets.all,
      queryFn: async () => (server.allowed ? [studio] : []),
    }),
    list: new QueryObserver(queryClient, {
      queryKey: queryKeys.projects.all,
      queryFn: async () => [project(server.allowed)],
    }),
    detail: new QueryObserver(queryClient, {
      queryKey: queryKeys.projects.detail("acme"),
      queryFn: async () => project(server.allowed),
    }),
    bootstrap: new QueryObserver(queryClient, {
      queryKey: queryKeys.bootstrap(),
      queryFn: async () => ({ projects: [project(server.allowed)] }),
    }),
  };
  const unsubscribe = Object.values(observers).map((observer) => observer.subscribe(() => {}));
  const seen = (): Seen => {
    const list = observers.list.getCurrentResult().data?.[0];
    const detail = observers.detail.getCurrentResult().data;
    const boot = observers.bootstrap.getCurrentResult().data?.projects[0];
    const where = (p?: Project) => (p ? `${p.targetId}:${p.cwd}:${p.locations?.length ?? 0}` : undefined);
    return {
      targets: observers.targets.getCurrentResult().data?.length ?? -1,
      list: where(list),
      detail: where(detail),
      bootstrap: where(boot),
    };
  };
  const settle = async () => {
    for (let i = 0; i < 20 && queryClient.isFetching() > 0; i++) await new Promise((r) => setTimeout(r, 5));
  };
  return {
    queryClient,
    seen,
    settle,
    unmount: () => {
      for (const stop of unsubscribe) stop();
      queryClient.clear();
    },
  };
}

describe("devices.changed refreshes mounted project views (TON-331 L3)", () => {
  it("clears and restores the primary target in list, detail and bootstrap without navigation", async () => {
    const server = { allowed: true };
    const views = mountProjectViews(server);
    try {
      await views.settle();
      const allowed = `${studio.id}:${home.path}:1`;
      assert.deepEqual(views.seen(), { targets: 1, list: allowed, detail: allowed, bootstrap: allowed });

      // An admin removes the invitation; the former viewer gets a neutral event.
      server.allowed = false;
      applyWorkspaceEventToQueryClient(views.queryClient, { type: "devices.changed" });
      await views.settle();
      assert.deepEqual(views.seen(), { targets: 0, list: "::0", detail: "::0", bootstrap: "::0" });

      // Re-granting access brings the folder back in every mounted view.
      server.allowed = true;
      applyWorkspaceEventToQueryClient(views.queryClient, { type: "devices.changed" });
      await views.settle();
      assert.deepEqual(views.seen(), { targets: 1, list: allowed, detail: allowed, bootstrap: allowed });
    } finally {
      views.unmount();
    }
  });
});
