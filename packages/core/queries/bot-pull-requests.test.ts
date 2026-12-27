import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { BotPullRequestsResponse } from "../protocol/fleet";
import { readBotPRs } from "./issues";
import { queryKeys } from "./keys";

const pull = (number: number) => ({ number, title: `PR ${number}` }) as BotPullRequestsResponse["pullRequests"][number];
const KEY = queryKeys.bots.prs("bot");

/** A server that knows `known` and answers a full read with PR 2; `seen` = what the page shows when that read starts. */
function setup(known: BotPullRequestsResponse) {
  const client = new QueryClient();
  const asked: string[] = [];
  let seen: number[] | undefined;
  const api = {
    getBotPRs: async (_id: string, _refresh?: boolean, _signal?: AbortSignal, onlyKnown = false) => {
      asked.push(onlyKnown ? "known" : "hosts");
      if (onlyKnown) return known;
      seen = client.getQueryData<BotPullRequestsResponse>(KEY)?.pullRequests.map((p) => p.number);
      return { botId: "bot", pullRequests: [pull(2)] };
    },
  };
  const read = () => client.fetchQuery({ queryKey: KEY, queryFn: ({ signal }) => readBotPRs(api, client, "bot", signal), staleTime: 0 });
  return { asked, read, seen: () => seen };
}

describe("a captain's pull requests (TON-540)", () => {
  it("the known list is there while the hosts are asked, once", async () => {
    const s = setup({ botId: "bot", pullRequests: [pull(1)], stale: true });
    assert.deepEqual((await s.read()).pullRequests.map((p) => p.number), [2]);
    assert.deepEqual(s.seen(), [1]);
    await s.read();
    assert.deepEqual(s.asked, ["known", "hosts", "hosts"]);
  });

  it("a known list that is still fresh is the answer", async () => {
    const s = setup({ botId: "bot", pullRequests: [pull(1)] });
    assert.deepEqual((await s.read()).pullRequests.map((p) => p.number), [1]);
    assert.deepEqual(s.asked, ["known"]);
  });

  it("nothing known: no empty list in the meantime", async () => {
    const s = setup({ botId: "bot", pullRequests: [], stale: true });
    await s.read();
    assert.equal(s.seen(), undefined);
  });
});
