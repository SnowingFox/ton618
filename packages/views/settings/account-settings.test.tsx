import { expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type PlatformAdapter } from "@ton618/core";
import { AccountSettings } from "./account-settings";

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined } as PlatformAdapter;

function page(me?: object): string {
  const queryClient = createDefaultQueryClient();
  if (me) queryClient.setQueryData(queryKeys.auth.me(), me);
  return renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <AccountSettings />
    </CoreProvider>,
  );
}

test("a server without sign-in says so in one line, not with an empty page (TON-535)", () => {
  const html = page({ userId: "local", kind: "local", role: "owner" });
  expect(html).toContain("This server runs without sign-in.");
  expect(html).not.toContain("Sessions");
  for (const other of [page(), page({ userId: "u", kind: "user", role: "owner", name: "Ada", signedIn: true })]) {
    expect(other).toContain("Sessions");
    expect(other).not.toContain("without sign-in");
  }
});
