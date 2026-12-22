import { expect, test } from "bun:test";
import { SECTION_BAR_INTERACTIVE } from "./section-bar";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type Flow, type PlatformAdapter } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { FlowsSummaryRow } from "./flows-summary";

const platform: PlatformAdapter = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const at = "2026-12-20T12:00:00Z";
const flow: Flow = {
  id: "f", code: "FL-1", number: 1, captainId: "c", title: "Test storage", state: "active",
  createdAt: at, updatedAt: at, lastActivityAt: at, request: { turnIndex: 1 },
  progress: { total: 1, done: 0, inProgress: 1, needsYou: 0, todo: 0 },
  steps: [{ id: "s", key: "check", title: "Review tests", position: 0, status: "in_progress", after: [], updatedAt: at }],
};

function render(flows: Flow[]) {
  const client = createDefaultQueryClient();
  client.setQueryData(queryKeys.flows.list({ captainId: "c", state: "active", limit: 60 }), flows);
  return renderToStaticMarkup(
    <CoreProvider platform={platform} queryClient={client} autoConnectWorkspaceEvents={false}>
      <TooltipProvider><FlowsSummaryRow captainId="c" onOpen={() => undefined} /></TooltipProvider>
    </CoreProvider>,
  );
}

test("Flows starts expanded with a grey pill disclosure and a separate full-tab action", () => {
  const html = render([flow, { ...flow, id: "other", number: 2, code: "FL-2" }]);
  expect(html).toContain('data-section="flows"');
  expect(html).toContain('aria-expanded="true"');
  expect(html).toContain('aria-label="Open all flows"');
  expect(html).toContain("1 more in Flows");
  // Overview section header bars keep their light grey pill fill (TON-335).
  expect(html).toContain(SECTION_BAR_INTERACTIVE);
});

test("nothing is shown for empty or outcome-only flows", () => {
  expect(render([])).toBe("");
  expect(render([{ ...flow, outcomeCode: "OC-2" }])).toBe("");
});
