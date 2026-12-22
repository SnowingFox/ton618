import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, type PlatformAdapter, type ThreadWaiting } from "@ton618/core";
import { WaitingLine } from "./waiting-line";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

const line = (waiting: ThreadWaiting): string =>
  renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} autoConnectWorkspaceEvents={false}>
      <WaitingLine threadId="t1" waiting={waiting} />
    </CoreProvider>,
  );

describe("WaitingLine", () => {
  const until = "2026-12-22T15:00:00Z";

  test("a thread that goes on after a restart waits for its device, not for a time", () => {
    const html = line({ until, reason: "Continues after the server restart", source: "restart", wakeupId: "restart-t1" });
    expect(html).toContain("Continues after the server restart");
    expect(html).not.toContain("Waiting until");
    expect(html).toContain("Stop");
  });

  test("a reminder names its time", () => {
    expect(line({ until, reason: "Reminder you set", source: "timer", wakeupId: "w1" })).toContain("Waiting until");
  });
});
