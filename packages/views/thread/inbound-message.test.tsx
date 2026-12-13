import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, type PlatformAdapter } from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import {
  InboundMessageCard,
  parseCrewUpdateLine,
  resolveInboundMessage,
} from "./inbound-message";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

const STUB_NAV: NavigationAdapter = {
  pathname: "/",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};

function render(element: React.ReactElement): string {
  return renderToStaticMarkup(
    <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={STUB_NAV}>{element}</NavigationProvider>
    </CoreProvider>,
  );
}

const CREW_TEXT = [
  "[crew update]",
  '- TH-78 "README refresh (TON-57)" [completed] TON-57 in_progress (branch: ton618/ton-57-readme) — - Mark #37 ready and wait for your go before merging.',
  '- TH-80 "Docs \\"site\\"" [failed]',
].join("\n");

describe("resolveInboundMessage", () => {
  test("returns null for a normal owner message", () => {
    expect(resolveInboundMessage("fix the sidebar please")).toBeNull();
    expect(resolveInboundMessage("[wip] notes from me")).toBeNull();
    expect(resolveInboundMessage("")).toBeNull();
  });

  test("parses a legacy crew update into rows", () => {
    const msg = resolveInboundMessage(CREW_TEXT);
    expect(msg?.kind).toBe("crew_update");
    expect(msg?.body).toBe("");
    expect(msg?.items).toHaveLength(2);
    expect(msg?.items[0]).toMatchObject({
      threadCode: "TH-78",
      title: "README refresh (TON-57)",
      status: "completed",
      issueCode: "TON-57",
      issueStatus: "in_progress",
      branch: "ton618/ton-57-readme",
      summary: "- Mark #37 ready and wait for your go before merging.",
    });
    expect(msg?.items[1]).toMatchObject({ threadCode: "TH-80", title: 'Docs "site"', status: "failed" });
  });

  test("parses a crew line with only a code", () => {
    expect(parseCrewUpdateLine("- TH-1")).toMatchObject({ threadCode: "TH-1" });
    expect(parseCrewUpdateLine("- 3f2a9c1e-uuid [idle]")).toMatchObject({
      threadId: "3f2a9c1e-uuid",
      status: "idle",
    });
  });

  test("parses a thread message and strips the header", () => {
    const msg = resolveInboundMessage('[message from TH-74 "ton618"]\nTON-57 is ready.\nSecond line.');
    expect(msg).toMatchObject({
      kind: "thread",
      threadCode: "TH-74",
      title: "ton618",
      body: "TON-57 is ready.\nSecond line.",
    });
  });

  test("parses an issue comment and drops the reply hint", () => {
    const text =
      '[issue comment] TON-57 "README refresh" (status: in_review) — Local Owner commented:\nLooks good, ship it.\n\nReply directly on the issue with `ton issues comment TON-57 "..."` (and update its status if needed).';
    const msg = resolveInboundMessage(text);
    expect(msg).toMatchObject({
      kind: "issue_comment",
      issueCode: "TON-57",
      title: "README refresh",
      issueStatus: "in_review",
      author: "Local Owner",
      body: "Looks good, ship it.",
    });
  });

  test("parses a connector message", () => {
    const msg = resolveInboundMessage("[via lark · conversation c-1 · from Alice · Ops group]\nis prod down?");
    expect(msg).toMatchObject({
      kind: "connector",
      via: "lark",
      author: "Alice",
      title: "Ops group",
      body: "is prod down?",
    });
  });

  test("prefers structured source over parsed header", () => {
    const msg = resolveInboundMessage('[message from TH-74 "old"]\nhello', {
      kind: "thread",
      threadId: "bot-1",
      threadCode: "TH-74",
      title: "ton618",
      isBot: true,
    });
    expect(msg).toMatchObject({
      kind: "thread",
      threadId: "bot-1",
      title: "ton618",
      isBot: true,
      body: "hello",
    });
  });

  test("source without a header still renders as inbound", () => {
    const msg = resolveInboundMessage("plain body", {
      kind: "crew_update",
      items: [{ threadId: "t-1", threadCode: "TH-1", status: "completed" }],
    });
    expect(msg?.kind).toBe("crew_update");
    expect(msg?.items[0]?.threadId).toBe("t-1");
    expect(msg?.body).toBe("");
  });
});

describe("InboundMessageCard", () => {
  test("crew update renders compact rows, not the raw header", () => {
    const msg = resolveInboundMessage(CREW_TEXT, {
      kind: "crew_update",
      items: [
        {
          threadId: "t-78",
          threadCode: "TH-78",
          title: "README refresh (TON-57)",
          status: "completed",
          branch: "ton618/ton-57-readme",
          summary: "Mark #37 ready",
        },
      ],
    })!;
    const html = render(<InboundMessageCard message={msg} />);
    expect(html).toContain('data-slot="inbound-message"');
    expect(html).toContain("Crew update");
    expect(html).toContain("TH-78");
    expect(html).toContain("README refresh (TON-57)");
    expect(html).toContain('href="/threads/t-78"');
    expect(html).not.toContain("[crew update]");
  });

  test("thread message shows the sender, not the owner", () => {
    const msg = resolveInboundMessage('[message from TH-74 "ton618"]\nping', {
      kind: "thread",
      threadId: "bot-1",
      threadCode: "TH-74",
      title: "ton618",
    })!;
    const html = render(<InboundMessageCard message={msg} />);
    expect(html).toContain("TH-74");
    expect(html).toContain("ton618");
    expect(html).toContain("sent a message");
    expect(html).toContain("ping");
    expect(html).not.toContain("[message from");
  });
});
