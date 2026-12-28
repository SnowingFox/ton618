import { describe, expect, test } from "bun:test";
import * as React from "react";
import { MentionChip } from "../composer/mention-chip";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  type ExecutionTarget,
  type Issue,
  type PlatformAdapter,
  type PullRequestInfo,
  type Thread,
  type ThreadDetail,
} from "@ton618/core";
import {
  IssueEntityChip,
  IssueHoverCardBody,
  IssueStatusGlyph,
  PREntityChip,
  PRHoverCardBody,
  ThreadEntityChip,
  ThreadHoverCardBody,
  extractSubagentSummaries,
  inferModelBrand,
  issueStatusMeta,
  resolveEffectiveIssueStatus,
  sortSubagentSummaries,
  type SubagentSummaryRow,
} from "./entity-chips";
import {
  buildEntityLookupMaps,
  resolveIssueAssignee,
} from "./entity-resolver-provider";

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

function makeIssue(overrides: Partial<Issue> = {}): Issue {
  return {
    id: "iss-1",
    code: "ENG-42",
    number: 42,
    title: "Align hover cards with flat aesthetic",
    description: "Trim heavy borders and **noisy** pills across entity cards.",
    status: "in_progress",
    priority: "high",
    createdAt: "2026-12-12T00:00:00Z",
    updatedAt: "2026-12-12T00:00:00Z",
    ...overrides,
  };
}

function makeThread(overrides: Partial<Thread> = {}): Thread {
  return {
    id: "thr-12",
    code: "TH-12",
    targetId: "tgt-cloud",
    cwd: "/workspace/ton618",
    title: "Polish entity chips and hover cards",
    harness: "claude-code",
    modelKey: "anthropic/claude-opus-4-6",
    routeId: "route-1",
    effort: "high",
    status: "idle",
    lastActivityAt: "2026-12-12T00:00:00Z",
    createdAt: "2026-12-12T00:00:00Z",
    updatedAt: "2026-12-12T00:00:00Z",
    ...overrides,
  };
}

const CLOUD_TARGET: ExecutionTarget = {
  id: "tgt-cloud",
  nodeId: "node-1",
  name: "Cloud",
  kind: "ssh",
  status: "online",
  harnesses: [],
  machineId: "mach-1",
  createdAt: "2026-12-12T00:00:00Z",
  updatedAt: "2026-12-12T00:00:00Z",
};

describe("IssueStatusGlyph and issue status helpers", () => {
  test("renders Multica 14x14 progress-ring geometry for all six statuses", () => {
    const todo = renderToStaticMarkup(
      React.createElement(IssueStatusGlyph, { status: "todo" }),
    );
    expect(todo).toContain('viewBox="0 0 14 14"');
    expect(todo).toContain('data-status="todo"');
    expect(todo).toContain("text-muted-foreground-2");
    expect(todo).toContain('<circle cx="7" cy="7" r="6"');

    const inProgress = renderToStaticMarkup(
      React.createElement(IssueStatusGlyph, { status: "in_progress" }),
    );
    expect(inProgress).toContain('data-status="in_progress"');
    expect(inProgress).toContain("text-warning-fg");
    expect(inProgress).toContain("A 3.5 3.5 0 0 1 7 10.5 Z");

    const inReview = renderToStaticMarkup(
      React.createElement(IssueStatusGlyph, { status: "in_review" }),
    );
    expect(inReview).toContain('data-status="in_review"');
    expect(inReview).toContain("text-success");
    expect(inReview).toContain("A 3.5 3.5 0 1 1 3.5 7 Z");

    const done = renderToStaticMarkup(
      React.createElement(IssueStatusGlyph, { status: "done" }),
    );
    expect(done).toContain('data-status="done"');
    expect(done).toContain("text-complete");
    expect(done).toContain('stroke="var(--overlay-fg)"');

    const needsYou = renderToStaticMarkup(
      React.createElement(IssueStatusGlyph, { status: "needs_you" }),
    );
    expect(needsYou).toContain('data-status="needs_you"');
    expect(needsYou).toContain("text-destructive");
    expect(needsYou).toContain('<circle cx="7" cy="7" r="6"');
    expect(needsYou).toContain('d="M 4.53 4.53 L 9.47 9.47"');

    const cancelled = renderToStaticMarkup(
      React.createElement(IssueStatusGlyph, { status: "cancelled" }),
    );
    expect(cancelled).toContain('data-status="cancelled"');
    expect(cancelled).toContain("text-muted-foreground-3");
    expect(cancelled).toContain("M 4.75 4.75 L 9.25 9.25");
  });

  test("issueStatusMeta handles needs_you cleanly", () => {
    expect(issueStatusMeta("needs_you")).toEqual({
      label: "Needs you",
      textClass: "text-destructive",
    });
  });

  test("resolveEffectiveIssueStatus lifts open needsYou issues and keeps closed issues closed", () => {
    expect(
      resolveEffectiveIssueStatus({ status: "in_progress", needsYou: true }),
    ).toBe("needs_you");
    expect(
      resolveEffectiveIssueStatus({ status: "needs_you", needsYou: false }),
    ).toBe("needs_you");
    expect(
      resolveEffectiveIssueStatus({ status: "done", needsYou: true }),
    ).toBe("done");
    expect(
      resolveEffectiveIssueStatus({ status: "cancelled", needsYou: true }),
    ).toBe("cancelled");
  });
});

describe("inferModelBrand", () => {
  test("maps model families to ProviderLogo identifiers", () => {
    expect(inferModelBrand("anthropic/claude-opus-4-6")).toBe("anthropic");
    expect(inferModelBrand("openrouter/anthropic/claude-sonnet-4-5")).toBe(
      "anthropic",
    );
    expect(inferModelBrand("openai/gpt-5.2-codex")).toBe("openai");
    expect(inferModelBrand("o1-preview")).toBe("openai");
    expect(inferModelBrand("openai/o3-mini")).toBe("openai");
    expect(inferModelBrand("google/gemini-2.5-pro")).toBe("google");
    expect(inferModelBrand("deepseek/deepseek-r1")).toBe("deepseek");
    expect(inferModelBrand("xai/grok-4")).toBe("grok");
    expect(inferModelBrand("qwen/qwen3-coder")).toBe("qwen");
    expect(inferModelBrand("moonshot/kimi-k2")).toBe("kimi");
    expect(inferModelBrand("zai/glm-4.7")).toBe("zai");
    expect(inferModelBrand("minimax/minimax-m2")).toBe("minimax");
    expect(inferModelBrand("mistral/mistral-large")).toBe("mistral");
  });

  test("falls back to harness when modelKey is absent", () => {
    expect(inferModelBrand(undefined, "claude-code")).toBe("anthropic");
    expect(inferModelBrand(undefined, "codex")).toBe("openai");
    expect(inferModelBrand(undefined, "opencode")).toBe("opencode");
    expect(inferModelBrand(undefined, undefined)).toBe("custom");
  });
});

describe("subagent extraction and sorting", () => {
  test("sorts active subagents before completed ones while preserving discovery order", () => {
    const unsorted: SubagentSummaryRow[] = [
      {
        id: "t1",
        index: 1,
        title: "Audit styles",
        model: "Claude Sonnet 4.6",
        modelBrand: "anthropic",
        durationMs: 42_000,
        status: "completed",
      },
      {
        id: "t2",
        index: 2,
        title: "Run integration suite",
        model: "GPT-5.2 Codex",
        modelBrand: "openai",
        durationMs: 18_000,
        status: "running",
      },
      {
        id: "t3",
        index: 3,
        title: "Review diff",
        model: "Claude Haiku 4.5",
        modelBrand: "anthropic",
        durationMs: 12_000,
        status: "completed",
      },
      {
        id: "t4",
        index: 4,
        title: "Wait for preview build",
        model: "Gemini 2.5 Pro",
        modelBrand: "google",
        durationMs: 65_000,
        status: "waiting",
      },
    ];

    const sorted = sortSubagentSummaries(unsorted);
    expect(sorted.map((s) => `${s.id}:${s.status}:${s.index}`)).toEqual([
      "t2:running:2",
      "t4:waiting:4",
      "t1:completed:1",
      "t3:completed:3",
    ]);
  });

  test("extractSubagentSummaries extracts, formats models, and sorts active-first", () => {
    const detail: ThreadDetail = {
      thread: makeThread({ modelKey: "anthropic/claude-opus-4-6" }),
      turns: [],
      blocks: [],
      tasks: [
        {
          taskId: "sub-done",
          kind: "subagent",
          title: "Scan design tokens",
          status: "completed",
          model: "anthropic/claude-haiku-4-5",
          durationMs: 60_000,
          startedAt: "2026-12-12T00:00:00Z",
          completedAt: "2026-12-12T00:01:00Z",
        },
        {
          taskId: "sub-live",
          kind: "subagent",
          title: "Verify hover cards",
          status: "running",
          model: "openai/gpt-5.2-codex",
          durationMs: 15_000,
          startedAt: "2026-12-12T00:01:00Z",
        },
      ],
      liveActive: true,
      latestSeq: 0,
    };

    const rows = extractSubagentSummaries(detail);
    expect(rows).toHaveLength(2);
    expect(rows[0]).toMatchObject({
      id: "sub-live",
      index: 2,
      title: "Verify hover cards",
      model: "GPT-5.2 Codex",
      modelBrand: "openai",
      status: "running",
    });
    expect(rows[1]).toMatchObject({
      id: "sub-done",
      index: 1,
      title: "Scan design tokens",
      model: "Claude Haiku 4.5",
      modelBrand: "anthropic",
      status: "completed",
    });
  });

  test("extractSubagentSummaries gives the same rows with or without the tasks list", () => {
    const base = {
      threadId: "t1",
      turnId: "turn-1",
      kind: "task" as const,
      createdAt: "2026-12-12T00:00:00Z",
      updatedAt: "2026-12-12T00:01:00Z",
    };
    const blocks = [
      {
        ...base,
        id: "task-owner",
        seq: 1,
        task: {
          taskId: "toolu_owner",
          callId: "toolu_owner",
          kind: "subagent",
          title: "Review the parser",
          status: "completed",
          output: "Async agent launched successfully.\nagentId: nativetwin1",
          startedAt: "2026-12-12T00:00:00Z",
          completedAt: "2026-12-12T00:01:00Z",
        },
      },
      {
        ...base,
        id: "task-twin",
        seq: 2,
        task: {
          taskId: "nativetwin1",
          kind: "subagent",
          title: "Review the parser",
          status: "running",
          startedAt: "2026-12-12T00:00:01Z",
        },
      },
    ] as unknown as ThreadDetail["blocks"];
    const withoutList: ThreadDetail = {
      thread: makeThread({ modelKey: "anthropic/claude-opus-4-6" }),
      turns: [],
      blocks,
      liveActive: false,
      latestSeq: 2,
    };
    const withList: ThreadDetail = {
      ...withoutList,
      tasks: blocks.flatMap((b) => (b.kind === "task" ? [b.task] : [])),
    };
    const rows = extractSubagentSummaries(withoutList);
    expect(rows.length).toBeGreaterThan(1);
    expect(rows).toEqual(extractSubagentSummaries(withList));
  });
});

describe("flat inline entity triggers", () => {
  test("chat typography is scoped to inline issue, thread, PR and mention triggers", () => {
    for (const chip of [
      <IssueEntityChip issue={makeIssue()} />,
      <ThreadEntityChip thread={makeThread()} />,
      <PREntityChip pr={{ number: 42, title: "Test", state: "open", url: "https://github.com/acme/app/pull/42" }} />,
      <MentionChip text="@readme" kind="mention" />,
    ]) {
      const html = renderWithCore(chip);
      for (const style of ["h-5", "py-0", "text-[12px]", "leading-5", "[&amp;_svg]:size-3"]) {
        expect(html).toContain("in-data-[slot=conversation-column]:" + style);
      }
    }
  });

  test("running inline ThreadEntityChip pins DotGridLoader to 8px inline style so chat chip SVG rules cannot enlarge it (TON-607)", () => {
    const html = renderWithCore(
      <ThreadEntityChip thread={makeThread({ code: "TH-2833", status: "running" })} />,
    );
    expect(html).toContain('data-slot="dot-grid-loader"');
    expect(html).toContain('width="8"');
    expect(html).toContain('height="8"');
    expect(html).toContain("width:8px;height:8px");
  });

  test("IssueEntityChip renders flat link style and lifts needsYou status", () => {
    const html = renderWithCore(
      React.createElement(IssueEntityChip, {
        issue: makeIssue({ status: "in_progress", needsYou: true }),
      }),
    );
    expect(html).toContain('data-slot="issue-entity-chip"');
    expect(html).toContain('data-issue-status="needs_you"');
    expect(html).toContain('data-status="needs_you"');
    expect(html).toContain("text-[var(--text-link)]");
    expect(html).not.toContain("bg-secondary/55");
    expect(html).not.toContain("border-border-1");
    expect(html).toContain("ENG-42");
  });

  test("ThreadEntityChip renders flat link with thread code", () => {
    const html = renderWithCore(
      React.createElement(ThreadEntityChip, {
        thread: makeThread({ code: "TH-12", status: "idle" }),
      }),
    );
    expect(html).toContain('data-slot="thread-entity-chip"');
    expect(html).toContain("text-[var(--text-link)]");
    expect(html).not.toContain("bg-secondary/55");
    expect(html).toContain("TH-12");
  });

  test("a missing code keeps a named thread neutral and navigable", () => {
    const html = renderWithCore(
      React.createElement(ThreadEntityChip, {
        thread: { id: "crew", title: "Restore the original destination after signing in with Safari" },
      }),
    );
    expect(html).toContain('href="/threads/crew"');
    expect(html).toContain('data-variant="reference"');
    expect(html).toContain("Restore the original destination");
    expect(html).toContain("truncate");
    expect(html).not.toContain("text-[var(--text-link)]");
  });

  test("PREntityChip renders flat inline link with subtle stack and checks dot", () => {
    const pr: PullRequestInfo = {
      number: 25,
      repo: "ton618",
      fullRepo: "acme/ton618",
      title: "Flatten hover cards",
      url: "https://github.com/acme/ton618/pull/25",
      state: "open",
      stackPosition: 1,
      stackSize: 3,
      checksState: "passing",
    };
    const html = renderWithCore(React.createElement(PREntityChip, { pr }));
    expect(html).toContain('data-slot="pr-entity-chip"');
    expect(html).toContain("text-[var(--text-link)]");
    expect(html).toContain("ton618#25");
    expect(html).toContain('data-slot="pr-entity-stack"');
    expect(html).toContain("1/3");
    expect(html).toContain('data-slot="pr-entity-checks"');
    expect(html).not.toContain("bg-secondary/55");
  });
});

describe("flat hover card bodies", () => {
  test("IssueHoverCardBody renders flat status, 4-bar priority, captain avatar, and hairline footer", () => {
    const html = renderToStaticMarkup(
      React.createElement(IssueHoverCardBody, {
        issue: makeIssue({
          status: "in_progress",
          needsYou: true,
          priority: "urgent",
          subIssueCount: 4,
          subIssueDoneCount: 2,
        }),
        assignee: {
          id: "cap-1",
          name: "Atlas",
          isCaptain: true,
          avatar: { kind: "pixel", value: "visor", background: "oklch(30% 0.004 286)" },
        },
        linkedThreads: [{ threadId: "thr-12", code: "TH-12", title: "Work" }],
        linkedPRs: [
          {
            key: "acme/ton618#25",
            label: "ton618#25",
            url: "https://github.com/acme/ton618/pull/25",
          },
        ],
        onNavigateThread: () => undefined,
        onOpenExternal: () => undefined,
      }),
    );

    expect(html).toContain('data-status="needs_you"');
    expect(html).toContain("Needs you");
    expect(html).toContain('data-slot="issue-priority-bars"');
    expect(html).toContain('data-priority="urgent"');
    expect(html).toContain("Urgent");
    expect(html).toContain('data-slot="captain-avatar"');
    expect(html).toContain("Atlas");
    expect(html).toContain("TH-12");
    expect(html).toContain("ton618#25");
    expect(html).toContain("2/4");
    expect(html).toContain("border-t-[0.5px] border-border-1/70");
    // No noisy pill backgrounds or uppercase section labels
    expect(html).not.toContain("bg-warning-subtle");
    expect(html).not.toContain("uppercase");
  });

  test("IssueHoverCardBody renders Normal priority and omits bottom divider when footer metadata is absent", () => {
    const html = renderToStaticMarkup(
      React.createElement(IssueHoverCardBody, {
        issue: makeIssue({ status: "todo", priority: "normal" }),
        linkedThreads: [],
        linkedPRs: [],
        onNavigateThread: () => undefined,
        onOpenExternal: () => undefined,
      }),
    );

    expect(html).toContain('data-priority="normal"');
    expect(html).toContain("Normal");
    expect(html).not.toContain("border-t-[0.5px]");
  });

  test("ThreadHoverCardBody renders two-line loading skeletons while subagents load", () => {
    const html = renderToStaticMarkup(
      React.createElement(ThreadHoverCardBody, {
        code: "TH-12",
        title: "Loading thread",
        href: "/threads/thr-12",
        status: "idle",
        isCaptain: false,
        subagents: [],
        subagentsLoading: true,
        onNavigate: () => undefined,
      }),
    );

    expect(html).toContain(">Subagents<");
    expect(html).toContain('data-slot="skeleton"');
    expect(html).not.toContain("No subagents");
  });

  test("ThreadHoverCardBody shows Captain (never Bot), ProviderLogo + readable model, sentence-case headings, and two-line subagent rows", () => {
    const subagents: SubagentSummaryRow[] = [
      {
        id: "s-run",
        index: 2,
        title: "Verify build output",
        model: "GPT-5.2 Codex",
        modelBrand: "openai",
        durationMs: 60_000,
        status: "running",
      },
      {
        id: "s-done-1",
        index: 1,
        title: "Inspect tokens",
        model: "Claude Haiku 4.5",
        modelBrand: "anthropic",
        durationMs: 12_000,
        status: "completed",
      },
      {
        id: "s-done-2",
        index: 3,
        title: "Check PR card",
        model: "Gemini 2.5 Pro",
        modelBrand: "google",
        durationMs: 8_000,
        status: "completed",
      },
      {
        id: "s-done-3",
        index: 4,
        title: "Extra hidden subagent",
        model: "Claude Opus 4.6",
        modelBrand: "anthropic",
        durationMs: 5_000,
        status: "completed",
      },
    ];

    const html = renderToStaticMarkup(
      React.createElement(ThreadHoverCardBody, {
        code: "TH-12",
        title: "Coordinate P4 hover cards",
        href: "/captains/thr-12",
        status: "running",
        isCaptain: true,
        projectName: "ton618",
        target: CLOUD_TARGET,
        rawModelKey: "anthropic/claude-opus-4-6",
        harness: "claude-code",
        issues: [makeIssue({ code: "ENG-42", status: "needs_you" })],
        subagents,
        subagentsLoading: false,
        onNavigate: () => undefined,
      }),
    );

    expect(html).toContain("Captain");
    expect(html).not.toContain(">Bot<");
    expect(html).toContain("Claude Opus 4.6");
    expect(html).toContain("ton618");
    expect(html).toContain("Cloud");
    expect(html).toContain(">Issues<");
    expect(html).toContain(">Subagents<");
    expect(html).not.toContain("uppercase");
    expect(html).not.toContain("tracking-wider");
    // Active subagent appears before completed subagent in the DOM
    expect(html.indexOf("Verify build output")).toBeLessThan(
      html.indexOf("Inspect tokens"),
    );
    expect(html).toContain("Subagent 2");
    expect(html).toContain("GPT-5.2 Codex");
    expect(html).toContain("1m 0s");
    // Capped at 3 visible subagents + "1 more"
    expect(html).not.toContain("Extra hidden subagent");
    expect(html).toContain("1 more");
  });

  test("PRHoverCardBody renders flat typography and hairline divider", () => {
    const html = renderToStaticMarkup(
      React.createElement(PRHoverCardBody, {
        pr: {
          number: 25,
          repo: "ton618",
          fullRepo: "acme/ton618",
          title: "Polish entity hover cards",
          url: "https://github.com/acme/ton618/pull/25",
          state: "open",
          headBranch: "feat/capy-p4-cards",
          baseBranch: "main",
          additions: 140,
          deletions: 52,
          checksState: "passing",
          reviewDecision: "APPROVED",
          stackPosition: 1,
          stackSize: 2,
        },
        onOpenExternal: () => undefined,
      }),
    );

    expect(html).toContain("Open");
    expect(html).toContain("acme/ton618#25");
    expect(html).toContain("Passing");
    expect(html).toContain("main ← feat/capy-p4-cards");
    expect(html).toContain("Layer 1 of 2");
    expect(html).toContain("+140");
    expect(html).toContain("−52");
    expect(html).toContain("Approved");
    expect(html).toContain("Open on GitHub");
    expect(html).toContain("border-t-[0.5px] border-border-1/70");
    expect(html).not.toContain("bg-success/12");
  });

  test("IssueHoverCardBody, PRHoverCardBody, and PREntityChip drop non-http(s) prUrl schemes", () => {
    const issueHtml = renderToStaticMarkup(
      React.createElement(IssueHoverCardBody, {
        issue: makeIssue(),
        linkedThreads: [],
        linkedPRs: [
          { key: "bad-js", label: "repo#1", url: "javascript:alert(1)" },
          { key: "bad-data", label: "repo#2", url: "data:text/html,<script>alert(1)</script>" },
          { key: "ok", label: "repo#3", url: "https://github.com/acme/repo/pull/3" },
        ],
        onNavigateThread: () => undefined,
        onOpenExternal: () => undefined,
      }),
    );
    expect(issueHtml).not.toContain("javascript:");
    expect(issueHtml).not.toContain("data:text/html");
    expect(issueHtml).toContain("repo#1");
    expect(issueHtml).toContain("repo#2");
    expect(issueHtml).toContain('href="https://github.com/acme/repo/pull/3"');

    const unsafePr: PullRequestInfo = {
      number: 9,
      repo: "ton618",
      title: "Untrusted PR",
      url: "javascript:alert(document.cookie)",
      state: "open",
    };
    const prCardHtml = renderToStaticMarkup(
      React.createElement(PRHoverCardBody, {
        pr: unsafePr,
        onOpenExternal: () => undefined,
      }),
    );
    expect(prCardHtml).not.toContain("javascript:");
    expect(prCardHtml).not.toContain("href=");
    expect(prCardHtml).not.toContain("Open on GitHub");
    expect(prCardHtml).toContain("Untrusted PR");

    const prChipHtml = renderWithCore(
      React.createElement(PREntityChip, { pr: unsafePr }),
    );
    expect(prChipHtml).not.toContain("javascript:");
    expect(prChipHtml).not.toContain("href=");
  });
});

describe("resolveIssueAssignee", () => {
  test("resolves captain avatar and name when issue belongs to a captain", () => {
    const captain = makeThread({
      id: "cap-atlas",
      title: "Atlas",
      isCaptain: true,
      captainAvatar: {
        kind: "pixel",
        value: "visor",
        background: "oklch(30% 0.004 286)",
      },
    });
    const crew = makeThread({
      id: "thr-9",
      code: "TH-9",
      title: "Implement flat cards",
    });

    const maps = buildEntityLookupMaps({
      threads: [crew],
      captains: [captain],
    });

    expect(
      resolveIssueAssignee(maps, makeIssue({ captainId: "cap-atlas" })),
    ).toEqual({
      id: "cap-atlas",
      name: "Atlas",
      isCaptain: true,
      avatar: captain.captainAvatar,
      code: "TH-12",
    });

    expect(
      resolveIssueAssignee(
        maps,
        makeIssue({ assignedThreadId: "thr-9", captainId: "cap-atlas" }),
      ),
    ).toEqual({
      id: "thr-9",
      name: "Implement flat cards",
      isCaptain: false,
      avatar: undefined,
      code: "TH-9",
    });
  });
});
