import { afterEach, describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, integrationKeys, queryKeys } from "@ton618/core";
import { WebNavigationProvider } from "../navigation/web";
import { MemoryRouter } from "react-router-dom";
import { CreateProject } from "./create-project";
import { projectSources, type ProjectSource } from "./project-sources";

const undo: (() => void)[] = [];
afterEach(() => undo.splice(0).reverse().forEach((back) => back()));
const forge: ProjectSource = { id: "forge", label: "Forge", icon: <i />, Tab: ({ chosenScope }) => <p>{`The forge, ${chosenScope}`}</p> };

/** The tabs of New project (or the one name that stands there) and all of its text, on a server with this provider. */
function dialog(codeProvider: unknown, allowPrivateThreads = true) {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.bootstrap(), { workspace: { id: "w", allowPrivateThreads }, ...(codeProvider === undefined ? {} : { codeProvider }) });
  queryClient.setQueryData(integrationKeys.github(), { appConfigured: true, account: null, installations: [], needsUserAuth: true, canManage: false });
  const html = renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider
          platform={{ isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined }}
          queryClient={queryClient}
          autoConnectWorkspaceEvents={false}
        >
          <CreateProject onClose={() => undefined} />
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
  return { tabs: html.split('role="tab"').slice(1).map((t) => t.split("</button>")[0]!.replace(/^[^>]*>/, "").replace(/<[^>]+>/g, "")), text: html.replace(/<svg.*?<\/svg>/g, "").replace(/<[^>]+>/g, "|").split("|").map((t) => t.trim()).filter(Boolean) };
}

describe("where a new project can come from", () => {
  test("GitHub and a local folder, also on a server that says nothing yet", () => {
    expect(dialog(undefined).tabs).toEqual(["GitHub", "Local folder"]);
    expect(dialog({ id: "github", name: "GitHub" }).tabs).toEqual(["GitHub", "Local folder"]);
  });

  test("not connected: one button, nothing else", () => {
    expect(dialog(undefined).text).toEqual(["GitHub", "Local folder", "Connect GitHub"]);
  });

  test("the provider of the server alone, when another package brings it", () => {
    undo.push(projectSources.add(forge));
    expect(dialog({ id: "forge", name: "Forge" })).toEqual({ tabs: ["Forge", "Local folder"], text: ["Forge", "Local folder", "The forge, personal"] });
    expect(dialog(undefined).tabs).toEqual(["GitHub", "Local folder"]);
  });

  test("no provider: no tabs, only the folder", () => {
    const { tabs, text } = dialog(null);
    expect([tabs, text]).toEqual([[], ["Local folder"]]);
  });

  test("an admin's rule against private threads: no local folder, and the project is the workspace's", () => {
    undo.push(projectSources.add(forge));
    expect(dialog({ id: "forge", name: "Forge" }, false)).toEqual({ tabs: [], text: ["Forge", "The forge, workspace"] });
    expect(dialog(null, false).text).toEqual(["This workspace doesn't allow private threads, so a folder can't be added."].map((t) => t.replace("'", "&#x27;").replace("'", "&#x27;")));
  });
});
