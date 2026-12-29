import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type CloudProjectSnapshots } from "@ton618/core";
import {
  fixtureProjectSnapshots,
  fixtureProjectSnapshotsUnsupported,
  fixtureSnapshotMainFailed,
  fixtureSnapshotMainMissing,
  fixtureSnapshotMainReady,
} from "@ton618/core/fixtures/cloud";
import { TooltipProvider } from "@ton618/ui";
import { CloudSnapshotsList } from "./cloud-snapshots-list";

function shown(data: CloudProjectSnapshots, canRebuild = true): string {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.cloud.snapshots("prj_web"), data);
  return renderToStaticMarkup(
    <CoreProvider
      platform={{ isDesktop: false, os: "web", apiBaseUrl: "https://example.com", wsBaseUrl: "wss://example.com", openExternal: () => undefined }}
      queryClient={queryClient}
      autoConnectWorkspaceEvents={false}
    >
      <TooltipProvider>
        <CloudSnapshotsList projectId="prj_web" canRebuild={canRebuild} />
      </TooltipProvider>
    </CoreProvider>,
  );
}
const text = (html: string) => html.replace(/<[^>]+>/g, "|").replace(/\|+/g, "|");

describe("the cloud snapshot of a project", () => {
  test("is one row, also when the server still has one of a branch", () => {
    const branch = { ...fixtureSnapshotMainReady, id: "snp_old", branch: "feat/old", isDefaultBranch: false };
    const html = shown({ ...fixtureProjectSnapshots, snapshots: [branch, fixtureSnapshotMainReady] });
    expect(html.match(/data-slot="cloud-snapshot-row"/g)).toHaveLength(1);
    expect(text(html)).toContain("|main|");
    expect(text(html)).toContain("|Rebuild|");
    expect(html).not.toContain("feat/old");
  });

  test("without one it can be built, by an admin", () => {
    const none = { ...fixtureProjectSnapshots, snapshots: [] };
    expect(text(shown(none))).toContain("None yet · built on the first cloud thread|Build now");
    expect(text(shown(none, false))).not.toContain("Build now");
  });

  test("a failed build says what is used now, a removed one that it comes back", () => {
    expect(text(shown({ ...fixtureProjectSnapshots, snapshots: [fixtureSnapshotMainFailed] }))).toContain("Last rebuild failed|· using the one from");
    expect(text(shown({ ...fixtureProjectSnapshots, snapshots: [fixtureSnapshotMainMissing] }))).toContain("Removed by the service · rebuilding on the next cloud thread");
  });

  test("says who doesn't allow any", () => {
    expect(text(shown(fixtureProjectSnapshotsUnsupported))).toContain("aren't available with this provider".replace("'", "&#x27;"));
    expect(text(shown({ ...fixtureProjectSnapshotsUnsupported, hostAllowsNone: true }))).toContain("Git host allows no snapshots of its code");
  });
});
