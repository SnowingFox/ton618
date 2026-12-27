import { expect, test } from "bun:test";
import { flushSync } from "react-dom";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, queryKeys, type PlatformAdapter } from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { useOnboardingWizard } from "./use-onboarding-wizard";

useHeadlessReactRoot();

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined } as PlatformAdapter;

test("who gets the imported skills follows Just me and My team until the folders were read (TON-535)", async () => {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.auth.me(), { kind: "local_owner", name: "Ada", userId: "u", workspaceId: "ws" });
  let wizard: ReturnType<typeof useOnboardingWizard>;
  function Harness(): null {
    wizard = useOnboardingWizard();
    return null;
  }
  const root = mountHeadless(
    <CoreProvider platform={PLATFORM} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <MemoryRouter><Harness /></MemoryRouter>
    </CoreProvider>,
  );
  try {
    for (const [kind, scope] of [["team", "workspace"], ["personal", "personal"], ["team", "workspace"]] as const) {
      flushSync(() => wizard!.setWorkspaceKind(kind));
      await new Promise((r) => setTimeout(r, 20));
      expect([wizard!.workspaceKind, wizard!.importScope]).toEqual([kind, scope]);
    }
  } finally {
    root.unmount();
  }
});
