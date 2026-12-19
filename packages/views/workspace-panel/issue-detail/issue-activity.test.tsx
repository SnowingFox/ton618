import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  type IssueEvent,
  type PlatformAdapter,
  type Thread,
} from "@galaxia/core";
import { ActorAvatar, ThreadChip } from "../issue-primitives";
import {
  CommentCard,
  EventsRow,
  NewActivityDivider,
  type ActorResolver,
} from "./issue-activity";
import type { ActivityEntry } from "../issue-model";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function renderWithCore(element: React.ReactElement): string {
  return renderToStaticMarkup(
    <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
      {element}
    </CoreProvider>,
  );
}

const CREW_THREAD: Thread = {
  id: "th-1",
  code: "TH-379",
  targetId: "t-1",
  cwd: "/w",
  title: "Publish @galaxia/cli to npm (TON-78)",
  harness: "claude-code",
  modelKey: "anthropic/claude-opus-5-5",
  routeId: "r-1",
  effort: "medium",
  status: "idle",
  lastActivityAt: "2026-12-14T10:00:00Z",
  createdAt: "2026-12-14T10:00:00Z",
  updatedAt: "2026-12-14T10:00:00Z",
} as Thread;

const RESOLVER: ActorResolver = {
  bot: { id: "bot-1", name: "Captain" },
  crewById: new Map([[CREW_THREAD.id, CREW_THREAD]]),
};

function makeEvent(id: string, overrides: Partial<IssueEvent> = {}): IssueEvent {
  return {
    id,
    issueId: "iss-1",
    kind: "status_changed",
    actorKind: "bot",
    actorId: "bot-1",
    actorName: "Captain",
    from: "in_progress",
    to: "needs_you",
    createdAt: "2026-12-14T10:00:00Z",
    ...overrides,
  };
}

describe("Issue activity feed components", () => {
  test("ActorAvatar and ThreadChip use the canonical square MessageSquare glyph", () => {
    const avatarHtml = renderToStaticMarkup(
      React.createElement(ActorAvatar, {
        kind: "thread",
        name: "Publish @galaxia/cli to npm (TON-78)",
        threadCode: "TH-379",
        size: 16,
      }),
    );
    expect(avatarHtml).toContain('data-slot="actor-thread-glyph"');
    expect(avatarHtml).toContain("lucide-message-square");
    expect(avatarHtml).not.toContain("lucide-message-circle");
    expect(avatarHtml).toContain("width:16px;height:16px");
    expect(avatarHtml).toContain("width:12px;height:12px");

    const chipHtml = renderToStaticMarkup(
      React.createElement(ThreadChip, { code: "TH-379", title: "Publish CLI", size: 14 }),
    );
    expect(chipHtml).toContain("lucide-message-square");
    expect(chipHtml).not.toContain("lucide-message-circle");
  });

  test("single EventsRow renders one truncated caption line with clickable neutral thread chips", () => {
    const entry: Extract<ActivityEntry, { kind: "events" }> = {
      kind: "events",
      id: "events:1",
      actor: { kind: "thread", id: "th-1", name: "Publish @galaxia/cli to npm (TON-78)" },
      createdAt: "2026-12-14T10:00:00Z",
      events: [
        makeEvent("1", {
          kind: "assignee_changed",
          actorKind: "thread",
          actorId: "th-1",
          actorName: "Publish @galaxia/cli to npm (TON-78)",
          to: "th-2",
          data: { threadCode: "TH-394", threadTitle: "Issue activity feed restyle (TON-80)" },
        }),
      ],
    };
    const html = renderWithCore(
      React.createElement(EventsRow, { entry, resolver: RESOLVER }),
    );
    expect(html).toContain('data-slot="activity-event-row"');
    expect(html).toContain("whitespace-nowrap");
    expect(html).toContain("truncate");
    expect(html).toContain("pl-4");
    expect(html).toContain('data-slot="thread-entity-chip"');
    expect(html).toContain('href="/threads/th-1"');
    expect(html).toContain('href="/threads/th-2"');
    expect(html).not.toContain("text-[var(--text-link)]");
    expect(html).toContain('data-variant="reference"');
    expect(html).toContain("assigned ");
    expect(html).toContain("TH-394</span>");
    expect(html).toContain("Issue activity feed restyle (TON-80)</span>");
    expect(html).toContain("·");
  });

  test("grouped EventsRow puts the expand chevron on the LEFT before the avatar and supports expanded state", () => {
    const entry: Extract<ActivityEntry, { kind: "events" }> = {
      kind: "events",
      id: "events:g1",
      actor: { kind: "bot", id: "bot-1", name: "Captain" },
      createdAt: "2026-12-14T10:04:00Z",
      events: [
        makeEvent("1", { createdAt: "2026-12-14T10:00:00Z" }),
        makeEvent("2", {
          kind: "priority_changed",
          from: "normal",
          to: "high",
          createdAt: "2026-12-14T10:02:00Z",
        }),
        makeEvent("3", {
          kind: "linked",
          data: { repo: "snowingfox/galaxia", prNumber: 56 },
          createdAt: "2026-12-14T10:04:00Z",
        }),
      ],
    };

    const collapsedHtml = renderWithCore(
      React.createElement(EventsRow, { entry, resolver: RESOLVER }),
    );
    expect(collapsedHtml).toContain('data-slot="activity-event-group"');
    expect(collapsedHtml).toContain('aria-expanded="false"');
    expect(collapsedHtml).toContain("made 3 updates");
    const chevronIdx = collapsedHtml.indexOf('data-slot="activity-expand-chevron"');
    const nameIdx = collapsedHtml.indexOf(">Captain<");
    expect(chevronIdx).toBeGreaterThan(-1);
    expect(chevronIdx).toBeLessThan(nameIdx);
    expect(collapsedHtml).not.toContain('data-open="true"');

    const expandedHtml = renderWithCore(
      React.createElement(EventsRow, { entry, resolver: RESOLVER, defaultOpen: true }),
    );
    expect(expandedHtml).toContain('aria-expanded="true"');
    expect(expandedHtml).toContain('data-open="true"');
    expect(expandedHtml).toContain('data-slot="activity-event-group-list"');
    expect(expandedHtml).toContain("changed status from ");
    expect(expandedHtml).toContain("changed priority from ");
    expect(expandedHtml).toContain("snowingfox/galaxia#56");
  });

  test("CommentCard renders thread author as a clickable neutral ThreadEntityChip with aligned square icon", () => {
    const entry: Extract<ActivityEntry, { kind: "comment" }> = {
      kind: "comment",
      id: "comment:1",
      actor: { kind: "thread", id: "th-1", name: "Publish @galaxia/cli to npm (TON-78)" },
      createdAt: "2026-12-14T10:00:00Z",
      body: "Ready to ship.",
    };
    const html = renderWithCore(
      React.createElement(CommentCard, { entry, resolver: RESOLVER }),
    );
    expect(html).toContain('data-slot="activity-comment-card"');
    expect(html).toContain('data-slot="actor-thread-glyph"');
    expect(html).toContain("lucide-message-square");
    expect(html).toContain('data-slot="thread-entity-chip"');
    expect(html).toContain('href="/threads/th-1"');
    expect(html).toContain("text-caption");
  });

  test("NewActivityDivider renders an accessible separator labeled New", () => {
    const html = renderToStaticMarkup(React.createElement(NewActivityDivider));
    expect(html).toContain('role="separator"');
    expect(html).toContain('aria-label="New activity"');
    expect(html).toContain('data-slot="activity-new-divider"');
    expect(html).toContain(">New<");
  });
});
