import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import type { CodeProvider } from "@ton618/core";
import { WebNavigationProvider } from "../navigation/web";
import { OnboardingGitHubStep } from "./onboarding-github-step";

const nothing = () => undefined;
const forge: CodeProvider = { id: "forge", name: "Forge", connect: { label: "Connect Forge", page: "/settings/account/integrations/forge" } };
const gitHub: CodeProvider = { id: "github", name: "GitHub", connect: { label: "Connect GitHub", page: "/settings/account/integrations/github" } };

function step(codeProvider: CodeProvider | null | undefined): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <OnboardingGitHubStep
          codeProvider={codeProvider} githubConnected={false} githubAvailable githubConnectHref="/settings/account/integrations/github" githubConnecting={false}
          isGithubExternalInstall={false} onStartGitHubConnect={nothing} themeMode="system" onThemeModeChange={nothing} bgEffect="none" onBgEffectChange={nothing}
          workspaceKind="personal" inviteInput="" onInviteInputChange={nothing} onCommitInviteTokens={nothing} inviteEmails={[]} onRemoveInviteEmail={nothing}
          isDesktop={false} os="web" relayOnline={false}
        />
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

describe("the step that connects the Git host", () => {
  test("offers the host of the server, and no other one", () => {
    expect(step(gitHub)).toContain("Connect GitHub &amp; essentials");
    const other = step({ ...forge, status: "not_connected" });
    expect(other).toContain("Connect Forge &amp; essentials");
    expect(other).toContain('href="/settings/account/integrations/forge"');
    expect(other).not.toContain("GitHub");
  });

  test("says who is connected", () => {
    const connected = step({ ...forge, status: "connected", account: "@ada" });
    expect(connected).toContain("Connected · @ada");
    expect(connected).not.toContain('href="/settings/account/integrations/forge"');
  });

  test("leaves the card out on a server without one, and keeps its place until that is known", () => {
    const none = step(null);
    expect(none).toContain("Essentials");
    expect(none).toContain("Theme");
    expect(none).not.toContain("Repository access");
    expect(none).not.toContain("GitHub");
    expect(step(undefined)).toContain("h-[158px]");
  });
});
