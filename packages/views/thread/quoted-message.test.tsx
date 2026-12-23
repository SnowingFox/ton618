import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, SHARED_REFS_ROOT, Ton618ApiError, parseSharedRef, queryKeys, useCore, type PlatformAdapter, type SharedContent, type TurnAttachment } from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { SharedRefView } from "./quoted-message";
import { AttachmentThumbnails } from "./turn-attachments";

const PLATFORM: PlatformAdapter = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined,
};
const NAV: NavigationAdapter = {
  pathname: "/", searchParams: new URLSearchParams(), hash: "", push: () => undefined, replace: () => undefined, back: () => undefined, forward: () => undefined,
};
const quote: TurnAttachment = { id: "quote:t-4/s-1", kind: "quote", name: "Quoted message", ref: "cap-1:t-4/s-1" };
const file: TurnAttachment = { id: "drive:drv-9:3", kind: "drive", name: "Drive file", ref: "cap-1:drv-9:3" };

function Seed({ content }: { content: Array<[string[], SharedContent]> }): null {
  const { queryClient } = useCore();
  queryClient.setQueryData(queryKeys.auth.me(), { userId: "me" });
  for (const [key, value] of content) {
    const full = [...SHARED_REFS_ROOT, "me", ...key];
    queryClient.setQueryData(full, value);
  }
  return null;
}
const draw = (attachments: TurnAttachment[], content: Array<[string[], SharedContent]> = []) =>
  renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={NAV}>
        <Seed content={content} />
        <AttachmentThumbnails attachments={attachments} />
      </NavigationProvider>
    </CoreProvider>,
  );

describe("what a message hands over", () => {
  test("a quote is one line that leads to that very message", () => {
    const html = draw([quote], [[["cap-1", "quote", "t-4/s-1"], {
      kind: "quote", threadCode: "TH-5", isCaptain: true, message: { ref: "t-4/s-1", turnId: "t-4", turnIndex: 4, from: "person", text: "Align\n the panel" },
    }]]);
    expect(html).toContain("Message in TH-5");
    expect(html).toContain("Align the panel");
    expect(html).toContain('href="/captains/cap-1#turn-t-4%2Fs-1"');
  });

  test("a Drive file shows its name now", () => {
    const html = draw([file], [[["cap-1", "drive", "drv-9:3"], {
      kind: "drive", file: { captainId: "cap-1", entryId: "drv-9", path: "briefs/plan.md", name: "plan.md", version: 3, mimeType: "text/markdown", sizeBytes: 9, url: "/api/drive/cap-1/files/briefs/plan.md?v=3" },
    }]]);
    expect(html).toContain("plan.md");
    expect(html).toContain("/files/briefs/plan.md?v=3");
  });

  test("without the right to read it nothing about it shows, and a failed read says so", () => {
    for (const [att, what] of [[quote, "message"], [file, "file"]] as const) {
      const shared = parseSharedRef(att)!;
      const closed = renderToStaticMarkup(<SharedRefView shared={shared} error={new Ton618ApiError("not found", { status: 404 })} />);
      expect(closed).toContain(`A ${what} you can&#x27;t open`);
      expect(closed).not.toContain("cap-1");
      const failed = renderToStaticMarkup(<SharedRefView shared={shared} error={new Error("Failed to fetch")} />);
      expect(failed).toContain(`Couldn&#x27;t load this ${what}`);
    }
  });

  test("while it loads the line keeps its height", () => {
    const html = draw([quote]);
    expect(html).toContain('data-slot="shared-ref-loading"');
    expect(html).toContain("h-7");
  });
});
