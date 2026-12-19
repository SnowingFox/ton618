import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, type PlatformAdapter, type TurnRecord } from "@galaxia/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { TurnView } from "./turn-view";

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

const startedAt = new Date(Date.now() - 60_000).toISOString();

function turn(patch: Partial<TurnRecord>): TurnRecord {
  return {
    id: "turn_1",
    threadId: "th1",
    userMessage: "Refactor the billing module",
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "",
    status: "cancelled",
    startedAt,
    completedAt: startedAt,
    ...patch,
  } as TurnRecord;
}

describe("a turn a server update ended (TON-145)", () => {
  test("says it was interrupted by a server update and offers Retry, not a bare Cancelled", () => {
    const html = render(
      <TurnView
        threadId="th1"
        turn={turn({
          errorCode: "server_restarted",
          errorMessage: "Interrupted by a server update. Send a message or Retry to continue.",
        })}
        blocks={[]}
      />,
    );
    expect(html).toContain("Interrupted by a server update");
    expect(html).toContain('data-slot="turn-retry"');
    expect(html).toContain("Retry");
    expect(html).not.toContain("Cancelled");
    // Quiet styling: no destructive error card.
    expect(html).not.toContain("text-destructive");
  });

  test("a turn the user stopped still reads Cancelled, without Retry", () => {
    const html = render(<TurnView threadId="th1" turn={turn({})} blocks={[]} />);
    expect(html).toContain("Cancelled");
    expect(html).not.toContain('data-slot="turn-retry"');
    expect(html).not.toContain("server update");
  });

  test("an older interrupted turn keeps the quiet note but no Retry", () => {
    const html = render(
      <TurnView threadId="th1" turn={turn({ errorCode: "server_restarted" })} blocks={[]} isLatestTurn={false} />,
    );
    expect(html).toContain("Interrupted by a server update");
    expect(html).not.toContain('data-slot="turn-retry"');
  });
});
