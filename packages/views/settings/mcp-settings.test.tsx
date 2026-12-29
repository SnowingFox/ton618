import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  queryKeys,
  useCore,
  workspaceKeys,
  type AuthMe,
  type MCPServer,
  type PlatformAdapter,
  type WorkspaceSkill,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { InstructionsSettings } from "./instructions-settings";
import { McpSettings } from "./mcp-settings";

// TON-126: shared skills and MCP servers are read-only for plain members, with one quiet line.

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function me(role: "owner" | "admin" | "member"): AuthMe {
  return {
    kind: "user",
    workspaceId: "team",
    activeWorkspaceId: "team",
    role,
    signedIn: true,
    workspaces: [
      { id: "team", name: "Team", slug: "team", role, allowPrivateThreads: true, createdAt: "", updatedAt: "" },
    ],
  };
}

const SERVERS: MCPServer[] = [
  { id: "m1", name: "team-linear", transport: "stdio", scope: "workspace", command: "linear-mcp", enabled: true, status: "unknown", createdAt: "", updatedAt: "" },
  { id: "m2", name: "max-tools", transport: "stdio", scope: "personal", ownerUserId: "max", command: "tools", enabled: true, status: "unknown", createdAt: "", updatedAt: "" },
];
const SKILLS: WorkspaceSkill[] = [
  { id: "s1", workspaceId: "team", scope: "workspace", name: "team-review", content: "x", enabled: true, createdAt: "", updatedAt: "" },
  { id: "s2", workspaceId: "team", scope: "personal", ownerUserId: "max", name: "max-notes", content: "x", enabled: true, createdAt: "", updatedAt: "" },
];

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function render(role: "owner" | "admin" | "member"): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed
              entries={[
                [queryKeys.auth.me(), me(role)],
                [queryKeys.mcpServers.all, SERVERS],
                [workspaceKeys.skills, SKILLS],
              ]}
            />
            <InstructionsSettings />
            <McpSettings />
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const count = (html: string, needle: string) => html.split(needle).length - 1;

describe("McpSettings for members (TON-126)", () => {
  test("a member sees shared rows read-only with one quiet line per section, and keeps their own", () => {
    const html = render("member");
    expect(count(html, 'data-slot="admin-only-note"')).toBe(2);
    expect(html).toContain("Only admins can change this");
    // Their own personal server and skill keep the remove buttons; shared ones lose them.
    expect(html).toContain('aria-label="Remove max-tools"');
    expect(html).not.toContain('aria-label="Remove team-linear"');
    expect(html).toContain('aria-label="Delete max-notes"');
    expect(html).not.toContain('aria-label="Delete team-review"');
    // Never the destructive (red) tone for the note.
    expect(html).not.toMatch(/admin-only-note"[^>]*text-destructive/);
  });

  test("owners and admins get every control and no note", () => {
    for (const role of ["owner", "admin"] as const) {
      const html = render(role);
      expect(count(html, 'data-slot="admin-only-note"')).toBe(0);
      expect(html).toContain('aria-label="Remove team-linear"');
      expect(html).toContain('aria-label="Delete team-review"');
    }
  });
});
