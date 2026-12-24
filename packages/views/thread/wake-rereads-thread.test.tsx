import { afterEach, expect, test } from "bun:test";
import { flushSync } from "react-dom";
import { CoreProvider, createDefaultQueryClient, queryKeys, useThreadSandbox, useWakeThreadSandbox, type CloudSandbox, type PlatformAdapter } from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

useHeadlessReactRoot();

const PLATFORM: PlatformAdapter = { isDesktop: false, os: "web", apiBaseUrl: "https://fixture.invalid", wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };
const THREAD = "th_wake_rereads";
const KEY = queryKeys.cloud.thread(THREAD);
const sandbox = (id: string, state: string) => ({ id, state, display: state, kind: "thread", threadId: THREAD, requestedAt: "2026-12-20T10:00:00Z" }) as CloudSandbox;
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const origFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = origFetch;
});

/** A page that shows the sandbox of THREAD. `read` answers its reads, one after the other, `wake` its one wake. */
async function openThread({ shown, read, wake }: { shown?: CloudSandbox; read: (n: number) => Response | Promise<Response>; wake: () => Response }) {
  const seen = { reads: 0, wakes: 0 };
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const path = new URL(input instanceof Request ? input.url : input).pathname;
    if (path.endsWith("/sandbox/wake")) return (seen.wakes++, wake());
    if (path.endsWith(`/${THREAD}/sandbox`)) return read(++seen.reads);
    return json({});
  }) as typeof fetch;
  const client = createDefaultQueryClient();
  if (shown) client.setQueryData(KEY, shown);
  let send!: ReturnType<typeof useWakeThreadSandbox>["mutateAsync"];
  function Page(): null {
    useThreadSandbox(THREAD);
    send = useWakeThreadSandbox().mutateAsync;
    return null;
  }
  const root = mountHeadless(null);
  flushSync(() => root.render(<CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}><Page /></CoreProvider>));
  const settle = () => new Promise((done) => setTimeout(done, 40));
  await settle();
  return { client, seen, settle, wake: () => send({ threadId: THREAD }), close: () => (root.unmount(), client.clear()) };
}

test("a wake that answers before the thread's first read is followed by a new read", async () => {
  let first!: (answer: Response) => void;
  const t = await openThread({
    read: (n) => (n === 1 ? new Promise<Response>((done) => { first = done; }) : json(sandbox("sbx_new", "running"))),
    wake: () => json(sandbox("sbx_new", "running")),
  });
  await t.wake();
  first(new Response(null, { status: 204 }));
  await t.settle();
  expect([t.client.getQueryData<CloudSandbox | null>(KEY)?.id, t.seen]).toEqual(["sbx_new", { reads: 2, wakes: 1 }]);
  t.close();
});

test("a wake that is refused reads the thread's sandbox again, and wakes nothing more", async () => {
  const t = await openThread({
    shown: sandbox("sbx_old", "paused"),
    read: () => json(sandbox("sbx_now", "running")),
    wake: () => json({ code: "cloud_action_failed", error: "No longer paused" }, 409),
  });
  const before = t.seen.reads;
  await expect(t.wake()).rejects.toThrow();
  await t.settle();
  expect([t.client.getQueryData<CloudSandbox | null>(KEY)?.id, t.seen.reads - before, t.seen.wakes]).toEqual(["sbx_now", 1, 1]);
  t.close();
});
