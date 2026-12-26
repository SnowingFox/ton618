import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, type PlatformAdapter, type PullRequestInfo } from "@ton618/core";
import { OverviewPullRequests } from "./overview-pull-requests";

const PLATFORM: PlatformAdapter = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined };
const PULL = { number: 12, title: "Keep the order", url: "https://github.com/team/app/pull/12", state: "open" } as PullRequestInfo;

describe("pull requests of a captain whose Git hosts don't all answer (TON-505)", () => {
  const words = (pullRequests: PullRequestInfo[], missing?: string[]) => {
    const query = { isPending: false, error: null, refetch: async () => ({}) } as unknown as React.ComponentProps<typeof OverviewPullRequests>["query"];
    const html = renderToStaticMarkup(
      <CoreProvider platform={PLATFORM} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
        <OverviewPullRequests captainId="c" query={query} pullRequests={pullRequests} missing={missing} open onToggle={() => {}} />
      </CoreProvider>,
    );
    return html.replace(/<[^>]+>/g, " ").replace(/&#x27;/g, "'").replace(/\s+/g, " ").trim();
  };
  test("what is known stays, and the note names the repository that is missing", () => {
    const text = words([PULL], ["code.example.test/team/app"]);
    expect(text).toStartWith("Pull requests 1 ");
    expect(text).toContain("Keep the order");
    expect(text).toEndWith("The Git host of code.example.test/team/app didn't answer. Try again");
  });
  test("when nobody knows, it neither says that there are none nor counts them", () => {
    expect(words([], ["code.example.test/team/app", "git.example.com/team/web"])).toBe("Pull requests The Git hosts of 2 repositories didn't answer. Try again");
  });
  test("an empty list is empty only when every host answered", () => {
    expect(words([])).toBe("Pull requests 0 No recent pull requests");
  });
});
