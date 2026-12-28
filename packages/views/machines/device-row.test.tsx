import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type AuthMe,
  type ExecutionTarget,
  type NodeInfo,
  type PairedDevice,
  type PlatformAdapter,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { DeviceRow, LocalRow } from "./device-row";
import { DeviceFacts } from "./device-settings-cards";

const platform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

const me: AuthMe = {
  kind: "user",
  signedIn: true,
  userId: "user-1",
  role: "owner",
  name: "Alex Kim",
  avatarUrl: "https://avatars.example.test/alex.png",
  workspaceId: "ws-1",
  activeWorkspaceId: "ws-1",
};

function renderWithAuth(node: React.ReactNode, auth: AuthMe | undefined = me): string {
  const qc = createDefaultQueryClient();
  if (auth) qc.setQueryData(queryKeys.auth.me(), auth);
  return renderToStaticMarkup(
    <CoreProvider platform={platform} queryClient={qc} autoConnectWorkspaceEvents={false}>
      <TooltipProvider>{node}</TooltipProvider>
    </CoreProvider>,
  );
}

function makeDevice(overrides: Partial<PairedDevice> = {}): PairedDevice {
  return {
    nodeId: "dev-1",
    name: "Studio Mac",
    hostname: "studio-mac.local",
    os: "darwin",
    arch: "arm64",
    kind: "device",
    access: "personal",
    ownerUserId: "user-1",
    ownerName: "Alex Kim",
    ownerAvatarUrl: "https://avatars.example.test/alex.png",
    online: true,
    createdAt: "2026-12-28T00:00:00Z",
    ...overrides,
  };
}

describe("Devices owner avatar in list rows and drawer", () => {
  test("DeviceRow renders owner avatar with tooltip before scope and reserves aligned gap when unowned", () => {
    const ownedHtml = renderWithAuth(<DeviceRow device={makeDevice()} onOpen={() => undefined} />);
    expect(ownedHtml).toContain('data-slot="list-line-owner"');
    expect(ownedHtml).toContain('data-slot="device-owner-avatar"');
    expect(ownedHtml).toContain('aria-label="Owned by Alex Kim"');
    expect(ownedHtml).toContain('src="https://avatars.example.test/alex.png"');
    // Owner avatar slot sits before the scope label ("Personal").
    expect(ownedHtml.indexOf('data-slot="list-line-owner"')).toBeLessThan(ownedHtml.indexOf("Personal"));

    const generatedFaceHtml = renderWithAuth(
      <DeviceRow
        device={makeDevice({
          nodeId: "dev-2",
          name: "Build Server",
          access: "shared",
          ownerUserId: "user-2",
          ownerName: "Noa Weiss",
          ownerAvatarUrl: undefined,
        })}
        onOpen={() => undefined}
      />,
    );
    expect(generatedFaceHtml).toContain('data-slot="person-face"');
    expect(generatedFaceHtml).toContain('aria-label="Owned by Noa Weiss"');

    const unownedHtml = renderWithAuth(
      <DeviceRow
        device={makeDevice({
          nodeId: "dev-pool",
          name: "CI Runner",
          kind: "pool",
          access: "shared",
          ownerUserId: undefined,
          ownerName: undefined,
          ownerAvatarUrl: undefined,
        })}
        onOpen={() => undefined}
      />,
    );
    expect(unownedHtml).toContain('data-slot="list-line-owner"');
    expect(unownedHtml).not.toContain('data-slot="device-owner-avatar"');
  });

  test("LocalRow renders current user's avatar", () => {
    const target: ExecutionTarget = {
      id: "local-1",
      workspaceId: "ws-1",
      nodeId: "node-local",
      name: "This Mac",
      kind: "local",
      status: "online",
      defaultCwd: "/Users/alex",
      harnesses: [],
      createdAt: "2026-12-28T00:00:00Z",
      updatedAt: "2026-12-28T00:00:00Z",
    };
    const node: NodeInfo = {
      id: "node-local",
      name: "This Mac",
      hostname: "this-mac.local",
      kind: "local",
      status: "online",
      embedded: true,
      os: "darwin",
      arch: "arm64",
      lastSeenAt: "2026-12-28T00:00:00Z",
    };
    const html = renderWithAuth(<LocalRow target={target} node={node} onOpen={() => undefined} />);
    expect(html).toContain('data-slot="device-owner-avatar"');
    expect(html).toContain('aria-label="Owned by Alex Kim"');
    expect(html).toContain('src="https://avatars.example.test/alex.png"');
  });

  test("DeviceFacts shows Owner row when ownerUserId is present and omits it when unowned", () => {
    const owned = renderWithAuth(
      <DeviceFacts
        device={makeDevice({
          ownerUserId: "user-2",
          ownerName: "Noa Weiss",
          ownerAvatarUrl: "https://avatars.example.test/noa.png",
        })}
        editable={false}
      />,
    );
    expect(owned).toContain(">Owner<");
    expect(owned).toContain("Noa Weiss");
    expect(owned).toContain('src="https://avatars.example.test/noa.png"');

    const unowned = renderWithAuth(
      <DeviceFacts
        device={makeDevice({
          ownerUserId: undefined,
          ownerName: undefined,
          ownerAvatarUrl: undefined,
        })}
        editable={false}
      />,
    );
    expect(unowned).not.toContain(">Owner<");
  });
});
