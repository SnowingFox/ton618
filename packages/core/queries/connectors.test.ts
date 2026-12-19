import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import type { LarkRegistrationSession } from "../protocol/connectors";
import { queryKeys } from "./keys";
import {
  LARK_REGISTRATION_POLL_MS,
  larkRegistrationKeys,
  larkRegistrationQueryOptions,
  larkRegistrationRefetchInterval,
} from "./connectors";

function session(status: LarkRegistrationSession["status"], extra: Partial<LarkRegistrationSession> = {}): LarkRegistrationSession {
  return {
    sessionId: "s1",
    status,
    region: "feishu",
    botId: "bot-1",
    qrUrl: "https://accounts.feishu.cn/x",
    expiresAt: "2026-12-14T12:00:00Z",
    interval: 5,
    ...extra,
  };
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

describe("lark registration polling (TON-72)", () => {
  test("the session key is outside the connectors namespace", () => {
    const key = larkRegistrationKeys.session("s1");
    assert.notEqual(key[0], queryKeys.connectors.all[0]);
  });

  test("polls every second while pending, stops when finished", () => {
    assert.equal(larkRegistrationRefetchInterval(session("pending")), LARK_REGISTRATION_POLL_MS);
    assert.equal(LARK_REGISTRATION_POLL_MS <= 1000, true);
    assert.equal(larkRegistrationRefetchInterval(session("success")), false);
    assert.equal(larkRegistrationRefetchInterval(session("error", { reason: "expired" })), false);
    assert.equal(larkRegistrationRefetchInterval(undefined), false);
  });

  for (const final of [
    session("success", { botName: "galaxia · Galaxia", connector: { id: "c1" } as never }),
    session("error", { reason: "expired" }),
    session("error", { reason: "access_denied" }),
    session("error", { reason: "protocol_error", message: "boom" }),
  ]) {
    test(`a pending session that turns ${final.status}${final.reason ? `/${final.reason}` : ""} is stored and polling stops`, async () => {
      const qc = new QueryClient();
      // A connectors list query is live, the way the integration page and the dialog keep one.
      let connectorFetches = 0;
      const connectors = new QueryObserver(qc, {
        queryKey: queryKeys.connectors.all,
        queryFn: async () => {
          connectorFetches++;
          return [];
        },
      });
      const unsubConnectors = connectors.subscribe(() => undefined);

      const answers: LarkRegistrationSession[] = [session("pending"), session("pending"), final];
      let calls = 0;
      const api = {
        getLarkRegistration: async () => {
          await sleep(2);
          const next = answers[Math.min(calls, answers.length - 1)]!;
          calls++;
          return next;
        },
      };
      const opts = larkRegistrationQueryOptions(api as never, qc, "s1");
      // query-core disables refetchInterval without a window, so the test plays the timer: it
      // refetches while the options' interval says "keep polling".
      const observer = new QueryObserver(qc, opts as never);
      const seen: string[] = [];
      const unsub = observer.subscribe((r) => {
        const d = r.data as LarkRegistrationSession | undefined;
        if (d) seen.push(d.status);
      });
      for (let i = 0; i < 20; i++) {
        await sleep(10);
        const d = observer.getCurrentResult().data as LarkRegistrationSession | undefined;
        if (!d || observer.getCurrentResult().isFetching) continue;
        if (opts.refetchInterval({ state: { data: d } }) === false) break;
        void observer.refetch();
      }
      await sleep(60);
      const data = qc.getQueryData<LarkRegistrationSession>(larkRegistrationKeys.session("s1"));
      assert.equal(data?.status, final.status);
      assert.equal(data?.reason, final.reason);
      // Exactly the three answers were read: no self-cancelling refetch loop after the last one.
      assert.equal(calls, 3);
      assert.ok(seen.includes("pending"));
      if (final.status === "success") assert.ok(connectorFetches >= 2, "success refreshes the connectors list");
      unsub();
      unsubConnectors();
      qc.clear();
    });
  }
});

import { applyWorkspaceEventToQueryClient } from "./keys";

describe("connectors.updated refreshes open QR sessions", () => {
  test("invalidates the session query", async () => {
    const qc = new QueryClient();
    qc.setQueryData(larkRegistrationKeys.session("s1"), session("pending"));
    assert.equal(qc.getQueryState(larkRegistrationKeys.session("s1"))?.isInvalidated, false);
    applyWorkspaceEventToQueryClient(qc, { type: "connectors.updated" } as never);
    assert.equal(qc.getQueryState(larkRegistrationKeys.session("s1"))?.isInvalidated, true);
  });
});
