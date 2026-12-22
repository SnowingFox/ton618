import { afterEach, describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  useApi,
  useSetTurnHold,
  useTurnHold,
  type PlatformAdapter,
  type TurnHold,
} from "@ton618/core";
import { AdminUpdatesPage } from "./updates-page";

const PLATFORM = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://updates-page.test",
  wsBaseUrl: "ws://updates-page.test",
  openExternal() {},
  notify() {},
} as unknown as PlatformAdapter;

const clients: ReturnType<typeof createDefaultQueryClient>[] = [];
afterEach(() => clients.splice(0).forEach((c) => c.clear()));

/** The page after these answers of the server, in order (null: the request failed). */
async function pageAfter(answers: (TurnHold | null)[], checkedAt = Date.now()): Promise<string> {
  const client = createDefaultQueryClient();
  clients.push(client);
  for (const answer of answers) {
    await client
      .fetchQuery({ queryKey: queryKeys.admin.turnHold(), retry: false, staleTime: 0, queryFn: async () => answer ?? Promise.reject(new Error("status unavailable")) })
      .catch(() => {});
  }
  if (answers.at(-1)) client.setQueryData(queryKeys.admin.turnHold(), answers.at(-1), { updatedAt: checkedAt });
  return summary(client);
}

function summary(client: ReturnType<typeof createDefaultQueryClient>): string {
  const html = renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
      <AdminUpdatesPage />
    </CoreProvider>,
  );
  return /data-slot="turn-hold-summary"[^>]*>([^<]*)</.exec(html)?.[1] ?? "";
}

const ready: TurnHold = {
  active: true, ready: true, startedBy: "Sam", heldUntil: new Date(Date.now() + 600_000).toISOString(),
  runningTurns: 0, awaitingPerson: 0, startingSandboxes: 0, waitingMessages: 1, waitingThreads: 1,
};

describe("Admin > Updates (TON-386)", () => {
  test("recommends the update only on a fresh answer", async () => {
    expect(await pageAfter([ready])).toContain("you can install the update");
    expect(await pageAfter([{ ...ready, ready: false, runningTurns: 1, unsavedUpdates: 1 }])).toContain("1 crew update not saved yet");
    expect(await pageAfter([ready, null])).toContain("Can&#x27;t check the state right now");
    expect(await pageAfter([ready], Date.now() - 60_000)).toContain("Can&#x27;t check the state right now"); // a tab that slept
    expect(await pageAfter([{ ...ready, heldUntil: new Date(Date.now() - 1000).toISOString() }])).toContain("This hold is over");
  });
  test("a status that was asked for before Resume doesn't undo it", async () => {
    const client = createDefaultQueryClient();
    clients.push(client);
    client.setQueryData(queryKeys.admin.turnHold(), ready);
    let answer = (_: TurnHold) => {};
    const actions: { poll?: () => Promise<unknown>; resume?: () => Promise<unknown> } = {};
    function Actions() {
      const api = useApi();
      api.turnHold.status = () => new Promise<TurnHold>((resolve) => (answer = resolve));
      api.turnHold.resume = async () => ({ ...ready, active: false, ready: false, waitingMessages: 0, endedReason: "resumed" });
      const { refetch } = useTurnHold();
      const { mutateAsync } = useSetTurnHold();
      actions.poll = refetch;
      actions.resume = () => mutateAsync({ minutes: null });
      return null;
    }
    renderToStaticMarkup(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Actions />
      </CoreProvider>,
    );
    const earlier = actions.poll!();
    await actions.resume!();
    answer(ready);
    await earlier;
    expect(summary(client)).toBe("New turns start normally.");
  });
});
