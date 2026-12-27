import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, useHasGitHub } from "@ton618/core";
import { useAutomationTemplates } from "./automation-templates";

function Seen(): React.JSX.Element {
  return <p>{`${useHasGitHub()} ${useAutomationTemplates().map((t) => t.id).join(" ")}`}</p>;
}

function seen(bootstrap?: object): string {
  const queryClient = createDefaultQueryClient();
  if (bootstrap) queryClient.setQueryData(queryKeys.bootstrap(), bootstrap);
  return renderToStaticMarkup(
    <CoreProvider
      platform={{ isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined }}
      queryClient={queryClient}
      autoConnectWorkspaceEvents={false}
    >
      <Seen />
    </CoreProvider>,
  );
}

describe("templates of automations", () => {
  test("the one about GitHub is only there on a server with GitHub", () => {
    expect(seen({ codeProvider: { id: "github" } })).toContain("github-issue-pr");
    expect(seen({})).toMatch(/true .*github-issue-pr/); // a server from before the setting
    expect(seen({ codeProvider: null })).toMatch(/false .*release-notes/);
    expect(seen({ codeProvider: null })).not.toContain("github-issue-pr");
    expect(seen({ codeProvider: { id: "forge" } })).not.toContain("github-issue-pr");
  });

  test("nothing disappears before it is known", () => {
    expect(seen()).toMatch(/undefined .*github-issue-pr/);
  });
});
