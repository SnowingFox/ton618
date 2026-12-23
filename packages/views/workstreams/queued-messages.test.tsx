import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type PlatformAdapter, type QueuedMessage } from "@ton618/core";
import { ThreadReadOnlyContext } from "../thread/thread-read-only";
import { QueuedMessages } from "./queued-messages";
import { afterCutNotice, groupQueued } from "./workstream-model";

const platform: PlatformAdapter = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined,
};

const q = (over: Partial<QueuedMessage>): QueuedMessage => ({
  id: "q", threadId: "t", senderUserId: "me", message: "ship it", createdAt: "2026-12-23T10:00:00Z", ...over,
});

function render(queue: QueuedMessage[], { readOnly = false, viewer = "me", canModerate = false } = {}): string {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.auth.me(), { userId: viewer });
  return renderToStaticMarkup(
    <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <ThreadReadOnlyContext.Provider value={readOnly}>
        <QueuedMessages threadId="t" queue={queue} members={[]} canModerate={canModerate} />
      </ThreadReadOnlyContext.Provider>
    </CoreProvider>,
  );
}

const buttons = (html: string) => [...html.matchAll(/<button[^>]*>(?:<[^>]*>)*([A-Z][a-z]+)</g)].map((m) => m[1]);

describe("messages that wait after an interrupted run (TON-374)", () => {
  test("say what to do, with Remove beside Send", () => {
    const html = render([q({ afterCut: "turn-1" })]);
    expect(html).toContain("Check what the last run did, then send");
    expect(html).toContain("ship it");
    expect(buttons(html)).toEqual(["Remove", "Send"]);
  });

  test("whoever may write can send; only the sender or a moderator can remove", () => {
    const theirs = [q({ afterCut: "turn-1", senderUserId: "other" })];
    expect(buttons(render(theirs))).toEqual(["Send"]);
    expect(buttons(render(theirs, { canModerate: true }))).toEqual(["Remove", "Send"]);
    expect(buttons(render(theirs, { readOnly: true }))).toEqual([]);
  });

  test("an automatic message has no row, and the line says that it waits", () => {
    const html = render([q({ afterCut: "turn-1", source: { kind: "timer" } })]);
    expect(html).toContain("Automatic messages wait. Check what the last run did, then send");
    expect(buttons(html)).toEqual(["Send"]);
  });

  test("a message that waits for a running turn looks as before", () => {
    const html = render([q({})]);
    expect(html).toContain("Up next");
    expect(buttons(html)).toEqual([]);
  });

  test("the button belongs to the latest cut, and both kinds of waiting stay apart", () => {
    expect(afterCutNotice([q({ afterCut: "a" }), q({ id: "2", afterCut: "b" }), q({ id: "3" })])?.turnId).toBe("b");
    expect(afterCutNotice([q({})])).toBeNull();
    expect(groupQueued([q({ afterCut: "a" }), q({ id: "2" })])).toHaveLength(2);
  });
});
