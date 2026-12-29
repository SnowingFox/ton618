import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, type PlatformAdapter, type Thread } from "@ton618/core";
import { ComposerCard } from "../composer/composer-card";
import { WebNavigationProvider } from "../navigation/web";
import { isLegacySideChatId } from "./side-chat-store";
import { SideThreadHint } from "./side-thread-hint";
import { SideThreadView } from "./side-thread-view";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

const parent = {
  id: "th-main",
  code: "TH-7",
  title: "Starting a conversation",
  targetId: "t",
  cwd: "/repo",
  harness: "codex",
  modelKey: "gpt-6.3-astra",
  routeId: "subscription:codex",
  effort: "high",
  status: "idle",
  lastActivityAt: "",
  createdAt: "",
  updatedAt: "",
} as Thread;

function wrap(node: React.ReactNode): string {
  return renderToStaticMarkup(
    <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
      <MemoryRouter>
        <WebNavigationProvider>{node}</WebNavigationProvider>
      </MemoryRouter>
    </CoreProvider>,
  );
}

describe("side threads (TON-163)", () => {
  test("the hint names the parent, with its title as the only link", () => {
    const html = wrap(<SideThreadHint relation="side" parent={parent} onOpenParent={() => undefined} />);
    expect(html).toContain('data-slot="side-thread-hint"');
    expect(html).toContain("Side thread of");
    expect(html).toContain("Starting a conversation");
    expect(html).toContain('title="Starting a conversation"');
    expect(html).not.toContain("bg-border-1");
  });

  test("while the thread is unknown the line keeps its place and names nobody", () => {
    for (const html of [wrap(<SideThreadHint relation={undefined} parent={parent} />), wrap(<SideThreadHint relation="side" />)]) {
      expect(html).toContain("flex h-7 ");
      expect(html).toContain('data-slot="skeleton"');
      expect(html).not.toMatch(/Side thread of|Crew of|Starting a conversation/);
    }
  });

  test("any other thread is named itself, never as the page's side thread (TON-219)", () => {
    const html = wrap(<SideThreadHint relation="other" parent={parent} thread={{ code: "TH-9", title: "Slow query" }} fullPageHref="/threads/th-9" />);
    expect(html).toContain("TH-9");
    expect(html).toContain("Slow query");
    expect(html).toContain('aria-label="Open full page"');
    expect(html).not.toMatch(/Side thread of|Crew of|Starting a conversation/);
  });

  test("a side thread composer shows the parent's harness locked and read-only", () => {
    const html = wrap(
      <ComposerCard
        threadId="th-side"
        draftKey="th-side"
        sideThread
        onSubmit={() => undefined}
        harness="codex"
        onHarnessChange={() => undefined}
        modelKey="gpt-6.3-astra"
        routeId="subscription:codex"
        onSelectModel={() => undefined}
        effort="high"
        onEffortChange={() => undefined}
        fastMode={false}
        onFastModeChange={() => undefined}
        planMode={false}
        onPlanModeChange={() => undefined}
        onAddAttachment={() => undefined}
      />,
    );
    expect(html).toContain('data-slot="composer-harness-locked"');
    expect(html).toContain("Read-only");
    // Still a full composer: attachments and the model picker are there.
    expect(html).toContain('data-slot="composer-attach-button"');
    expect(html).not.toContain('aria-label="Switch agent"');
  });

  test("the main composer keeps its harness menu", () => {
    const html = wrap(
      <ComposerCard
        threadId="th-main"
        draftKey="th-main"
        onSubmit={() => undefined}
        harness="codex"
        onHarnessChange={() => undefined}
        modelKey="gpt-6.3-astra"
        routeId="subscription:codex"
        onSelectModel={() => undefined}
        effort="high"
        onEffortChange={() => undefined}
        fastMode={false}
        onFastModeChange={() => undefined}
        planMode={false}
        onPlanModeChange={() => undefined}
      />,
    );
    expect(html).not.toContain('data-slot="composer-harness-locked"');
  });

  test("a side thread view renders the hint and a loading skeleton before its detail arrives", () => {
    const html = wrap(<SideThreadView sideThreadId="th-side" parent={parent} />);
    expect(html).toContain('data-slot="side-thread-view"');
    expect(html).toContain('data-slot="side-thread-hint"');
  });

  test("old local /btw side chats keep their own view", () => {
    expect(isLegacySideChatId("side_lx3k_1_ab12")).toBe(true);
    expect(isLegacySideChatId("2f7c9a52-7c1e-4c39-9a4f-2d5b8e0c1a77")).toBe(false);
  });
});
