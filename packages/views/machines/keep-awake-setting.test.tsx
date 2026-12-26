import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type NodeInfo, type PlatformAdapter } from "@ton618/core";
import { KeepAwakeSetting } from "./keep-awake-setting";

const platform: PlatformAdapter = {
  isDesktop: false,
  os: "macos",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const mac: NodeInfo = {
  id: "mac",
  name: "Studio",
  hostname: "studio.local",
  os: "darwin",
  arch: "arm64",
  embedded: false,
  status: "online",
  lastSeenAt: "2026-12-24T00:00:00Z",
};

function row(node: NodeInfo) {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.nodes.all, [node]);
  const children = <KeepAwakeSetting nodeId="mac" />;
  return renderToStaticMarkup(
    React.createElement(CoreProvider, { platform, queryClient, autoConnectWorkspaceEvents: false, children }),
  );
}

describe("Keep awake while agents work (TON-473)", () => {
  test("shows what is stored, and an explanation that isn't on the page", () => {
    expect(row({ ...mac, keepAwake: false })).toContain('aria-checked="false"');
    const on = row({ ...mac, keepAwake: true });
    expect(on).toContain('aria-checked="true"');
    expect(on).toContain('data-slot="hint"');
    expect(on).not.toContain("Only on the charger");
  });

  test("shows nothing where the server doesn't offer it", () => {
    expect(row(mac)).toBe("");
  });
});
