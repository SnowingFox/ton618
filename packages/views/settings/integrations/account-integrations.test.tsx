import { describe, expect, test } from "bun:test";
import type * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  integrationKeys,
  queryKeys,
  type GitHubIntegration,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../../navigation/web";
import { GitHubIntegrationPage } from "./github-integration-page";
import { AccountIntegrationsPage, IntegrationsPage } from "./integrations-page";

function render(page: React.ReactNode, data: { github?: GitHubIntegration; provider?: null } = {}): string {
  const queryClient = createDefaultQueryClient();
  if (data.github) queryClient.setQueryData(integrationKeys.github(), data.github);
  queryClient.setQueryData(queryKeys.bootstrap(), { workspace: { id: "w" }, ...(data.provider === null ? { codeProvider: null } : {}) });
  queryClient.setQueryData(integrationKeys.list(), []);
  queryClient.setQueryData(integrationKeys.githubRepos("", undefined), []);
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider
          platform={{ isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined }}
          queryClient={queryClient}
          autoConnectWorkspaceEvents={false}
        >
          <TooltipProvider>{page}</TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const base: GitHubIntegration = {
  appConfigured: true, account: null, installations: [], installRequests: [], needsUserAuth: true, canManage: false,
};
const connected: GitHubIntegration = {
  ...base, needsUserAuth: false, account: { login: "ada-gh", connected: true },
};
const acme = {
  id: 1, account: "acme", accountType: "Organization", repositorySelection: "all", repositoryCount: 1283,
  suspended: false, manageUrl: "https://github.com/organizations/acme/settings/installations/1",
};

describe("Settings → Account → Integrations", () => {
  test("the account has the code provider of the server, the workspace has Lark, and neither explains itself", () => {
    const account = render(<AccountIntegrationsPage />);
    expect(account).toContain('href="/settings/account/integrations/github"');
    expect(account).not.toMatch(/Lark|GitLab|<p[ >]/);
    const workspace = render(<IntegrationsPage />);
    expect(workspace).toContain('href="/settings/integrations/lark"');
    expect(workspace).not.toMatch(/github|<p[ >]/);
    expect(render(<AccountIntegrationsPage />, { provider: null })).not.toContain("integration-row");
  });

  test("GitHub, not connected: one main action, and nothing about anybody else", () => {
    const html = render(<GitHubIntegrationPage />, { github: base });
    expect(html).toContain("Not connected");
    expect(html).toContain("Public ones clone without it");
    expect((html.match(/>Connect GitHub</g) ?? []).length).toBe(1);
    expect(html).toContain("Connect your account to see where the app is installed.");
    expect(html).not.toContain("Install on");
    expect(html).not.toContain(">Repositories</span></h2>");
  });

  test("GitHub, connected: the account, each installation with its repositories, and installing elsewhere", () => {
    const html = render(<GitHubIntegrationPage />, { github: { ...connected, installations: [acme] } });
    expect(html).toContain("Personal GitHub account");
    expect(html).toContain("@ada-gh");
    expect(html).toContain("Connected");
    expect(html).toContain("1,283");
    expect(html).toContain("Organization");
    expect(html).toContain("Install on another account");
    expect(html).toContain('aria-label="Search repositories"');
    expect(html).not.toContain('data-variant="primary"');
    // Out of scope by decision, and no workspace-level controls (points A and H).
    for (const gone of ["Dependency reader", "Secondary app", "Unlink", "Agents push as", "Workspace app"]) {
      expect(html).not.toContain(gone);
    }
  });

  test("GitHub: every state that needs somebody says who has to do what", () => {
    const stale = render(<GitHubIntegrationPage />, { github: { ...base, account: { login: "ada-gh", connected: false } } });
    expect(stale).toContain("Reconnect needed");
    expect(stale).toContain("expired or was revoked on GitHub");
    const none = render(<GitHubIntegrationPage />, { github: connected });
    expect(none).toContain("Not installed on any of your accounts yet");
    expect(none).toContain("Install on GitHub");
    const asked = render(<GitHubIntegrationPage />, {
      github: { ...connected, installRequests: [{ account: "beta", accountType: "Organization", accountId: 2, requestedAt: "" }] },
    });
    expect(asked).toContain("Waiting for an owner of beta to approve it on GitHub");
    const permissions = render(<GitHubIntegrationPage />, { github: { ...connected, installations: [{ ...acme, pendingPermissions: ["checks"] }] } });
    expect(permissions).toContain("An owner of acme has to accept them");
    expect(permissions).toContain("Review on GitHub");
    const suspended = render(<GitHubIntegrationPage />, { github: { ...connected, installations: [{ ...acme, suspended: true }] } });
    expect(suspended).toContain("Suspended on GitHub");
    const down = render(<GitHubIntegrationPage />, { github: { ...connected, installationsError: "GitHub didn't answer." } });
    expect(down).toContain("Try again");
    expect(down).not.toContain("Not installed on any");
  });
});
