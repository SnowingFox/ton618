import { afterEach, describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, integrationKeys, queryKeys, type GitHubIntegration, type ProjectScope } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { PERSONAL_ONLY_FOLDER_TOOLTIP } from "./new-project-scope";
import { SourceStep } from "./new-project-source-steps";
import { projectSources, type ProjectSource } from "./project-sources";

const undo: (() => void)[] = [];
afterEach(() => undo.splice(0).reverse().forEach((back) => back()));
const add = (source: ProjectSource) => undo.push(projectSources.add(source));

const forge: ProjectSource = { id: "forge", label: "Forge repository", icon: <i>forge</i>, order: 15, useRow: () => ({ hint: "forge.example.com" }), Step: () => null };

function renderSources(github?: Partial<GitHubIntegration>, server: { codeProvider?: null; noPrivate?: boolean; scope?: ProjectScope } = {}): string {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.bootstrap(), { workspace: { allowPrivateThreads: !server.noPrivate }, ...("codeProvider" in server ? { codeProvider: server.codeProvider } : {}) });
  if (github) {
    queryClient.setQueryData(integrationKeys.github(), { appConfigured: true, account: null, installations: [], needsUserAuth: true, canManage: false, ...github });
  }
  return renderToStaticMarkup(
    <CoreProvider
      platform={{ isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined }}
      queryClient={queryClient}
      autoConnectWorkspaceEvents={false}
    >
      <TooltipProvider>
        <SourceStep sources={projectSources.all()} scope={server.scope} machines={[]} onPick={() => undefined} onClose={() => undefined} onSetUp={() => undefined} />
      </TooltipProvider>
    </CoreProvider>,
  );
}

/** The rows as the dialog shows them: label and hint. `server`: what the server says about itself. */
function rows(github?: Partial<GitHubIntegration>, server: { codeProvider?: null; noPrivate?: boolean; scope?: ProjectScope } = {}): string[] {
  const html = renderSources(github, server);
  return html.split('role="option"').slice(1).map((row) => row.split("</div>")[0]!.replace(/<svg.*?<\/svg>/g, "").replace(/<[^>]+>/g, "|").split("|").slice(1).filter(Boolean).join(" · "));
}

const REST = ["Folder on a machine · No machine yet", "Empty project · No repository yet"];

describe("the sources of a new project", () => {
  test("ours, in their order", () => {
    expect(rows()).toEqual(["GitHub repository", ...REST]); // its hint is still loading
    expect(rows({})).toEqual(["GitHub repository · Connect", ...REST]);
    expect(rows({ appConfigured: false })).toEqual(["GitHub repository · Not set up", ...REST]);
  });

  test("another one, at its place", () => {
    add(forge);
    expect(rows({})).toEqual(["GitHub repository · Connect", "forge · Forge repository · forge.example.com", ...REST]);
  });

  test("one in the place of GitHub", () => {
    add({ ...forge, order: undefined, replaces: "github" });
    expect(rows({})).toEqual(["forge · Forge repository · forge.example.com", ...REST]);
  });

  test("one that isn't offered here has no row", () => {
    add({ ...forge, useRow: () => null });
    expect(rows({})).toEqual(["GitHub repository · Connect", ...REST]);
  });

  test("a server without a code provider has no row for one", () => {
    expect(rows(undefined, { codeProvider: null })).toEqual(REST);
  });

  test("without private threads there is nothing on a computer", () => {
    expect(rows({}, { noPrivate: true })).toEqual(["GitHub repository · Connect"]);
  });

  test("Workspace scope disables Folder on a machine and Empty project with an info icon", () => {
    const html = renderSources({}, { scope: "workspace" });
    expect(rows({}, { scope: "workspace" })).toEqual([
      "GitHub repository · Connect",
      "Folder on a machine · Personal only",
      "Empty project · Personal only",
    ]);
    const options = html.split('role="option"').slice(1);
    expect(options[0]).not.toContain('aria-disabled="true"');
    expect(options[1]).toContain('aria-disabled="true"');
    expect(options[1]).toContain(PERSONAL_ONLY_FOLDER_TOOLTIP);
    expect(options[2]).toContain('aria-disabled="true"');
    expect(options[2]).toContain(PERSONAL_ONLY_FOLDER_TOOLTIP);
  });

  test("every source of ours has a way on", () => {
    expect(projectSources.all().map((source) => source.opens ?? Boolean(source.Step))).toEqual([
      true, { kind: "machine", purpose: "folder" }, { kind: "machine", purpose: "empty" },
    ]);
  });
});
