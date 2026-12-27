import { afterEach, describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, integrationKeys, queryKeys, type GitHubIntegration } from "@ton618/core";
import { SourceStep } from "./new-project-source-steps";
import { projectSources, type ProjectSource } from "./project-sources";

const undo: (() => void)[] = [];
afterEach(() => undo.splice(0).reverse().forEach((back) => back()));
const add = (source: ProjectSource) => undo.push(projectSources.add(source));

const forge: ProjectSource = { id: "forge", label: "Forge repository", icon: <i>forge</i>, order: 15, useRow: () => ({ hint: "forge.example.com" }), Step: () => null };

/** The rows as the dialog shows them: label and hint. `server`: what the server says about itself. */
function rows(github?: Partial<GitHubIntegration>, server: { codeProvider?: null; noPrivate?: boolean } = {}): string[] {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.bootstrap(), { workspace: { allowPrivateThreads: !server.noPrivate }, ...("codeProvider" in server ? { codeProvider: server.codeProvider } : {}) });
  if (github) {
    queryClient.setQueryData(integrationKeys.github(), { appConfigured: true, account: null, installations: [], needsUserAuth: true, canManage: false, ...github });
  }
  const html = renderToStaticMarkup(
    <CoreProvider
      platform={{ isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined }}
      queryClient={queryClient}
      autoConnectWorkspaceEvents={false}
    >
      <SourceStep sources={projectSources.all()} machines={[]} onPick={() => undefined} onClose={() => undefined} onSetUp={() => undefined} />
    </CoreProvider>,
  );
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

  test("every source of ours has a way on", () => {
    expect(projectSources.all().map((source) => source.opens ?? Boolean(source.Step))).toEqual([
      true, { kind: "machine", purpose: "folder" }, { kind: "machine", purpose: "empty" },
    ]);
  });
});
