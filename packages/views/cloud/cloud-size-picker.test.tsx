import { expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, type PlatformAdapter } from "@galaxia/core";
import { fixtureCloudConfigOn } from "@galaxia/core/fixtures/cloud";
import { CloudSizePicker } from "./cloud-size-picker";

test("only a workspace admin gets a picker; specs are never in the closed row", () => {
  const platform: PlatformAdapter = {
    isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined,
  };
  for (const canSetDefaultSize of [false, true]) {
    const html = renderToStaticMarkup(
      <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
        <CloudSizePicker config={{ ...fixtureCloudConfigOn, defaultSize: "xlarge", canSetDefaultSize }} />
      </CoreProvider>,
    );
    expect(html).toContain("XL");
    expect(html).not.toContain("vCPU");
    expect(html.includes("<button")).toBe(canSetDefaultSize);
  }
});
