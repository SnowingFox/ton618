import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  type Flow,
  type FlowStep,
  type PlatformAdapter,
  type PullRequestInfo,
} from "@ton618/core";
import { FlowHoverBody, StepHoverBody } from "./flow-hover";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function makeStep(prs: FlowStep["prs"]): FlowStep {
  return {
    id: "step-1",
    key: "s1",
    title: "Ship PR link validation",
    status: "in_review",
    position: 0,
    after: [],
    prs,
    updatedAt: "2026-12-20T00:00:00Z",
  };
}

function makeFlow(step: FlowStep): Flow {
  return {
    id: "fl-1",
    code: "FL-1",
    number: 1,
    captainId: "cap-1",
    title: "Security hardening",
    state: "active",
    request: { turnIndex: 1, text: "Harden PR links", at: "2026-12-20T00:00:00Z" },
    steps: [step],
    progress: { total: 1, todo: 0, done: 0, inProgress: 0, inReview: 1, needsYou: 0, cancelled: 0 },
    createdAt: "2026-12-20T00:00:00Z",
    updatedAt: "2026-12-20T00:00:00Z",
    lastActivityAt: "2026-12-20T00:00:00Z",
  };
}

describe("FlowHoverBody and StepHoverBody prUrl scheme restriction", () => {
  test("never emits <a href> for javascript: or data: PR URLs while preserving https: links", () => {
    const step = makeStep([
      { url: "javascript:alert(1)", number: 1, repo: "acme/evil" },
      { url: "data:text/html,<script>alert(1)</script>", number: 2, repo: "acme/data" },
      { url: "https://github.com/acme/ton618/pull/42", number: 42, repo: "acme/ton618" },
    ]);
    const flow = makeFlow(step);
    const prIndex = new Map<string, PullRequestInfo>();

    const stepHtml = renderToStaticMarkup(
      <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
        <StepHoverBody flow={flow} step={step} working={false} prIndex={prIndex} />
      </CoreProvider>,
    );
    expect(stepHtml).not.toContain("javascript:");
    expect(stepHtml).not.toContain("data:text/html");
    expect(stepHtml).toContain('href="https://github.com/acme/ton618/pull/42"');
    expect(stepHtml).toContain("#1");
    expect(stepHtml).toContain("#2");

    const flowHtml = renderToStaticMarkup(
      <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
        <FlowHoverBody flow={flow} working={0} prIndex={prIndex} />
      </CoreProvider>,
    );
    expect(flowHtml).not.toContain("javascript:");
    expect(flowHtml).not.toContain("data:text/html");
    expect(flowHtml).toContain('href="https://github.com/acme/ton618/pull/42"');
  });
});
