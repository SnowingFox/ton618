import { expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, type ChatBlock, type PlatformAdapter, type TurnRecord } from "@ton618/core";
import { NavigationProvider } from "../navigation";
import { TurnView } from "./turn-view";

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined } as PlatformAdapter;
const noop = () => undefined;
const nav = { pathname: "/threads/th", searchParams: new URLSearchParams(), hash: "", push: noop, replace: noop, back: noop, forward: noop };
const AT = "2026-12-23T20:00:00Z";
const turn = { id: "t", threadId: "th", userMessage: "Hi", harness: "claude-code", modelKey: "claude-opus-5-6", routeId: "r", status: "completed", startedAt: AT, completedAt: AT } as TurnRecord;
const block = (seq: number, patch: object) => ({ id: `b${seq}`, turnId: "t", seq, createdAt: AT, updatedAt: AT, ...patch }) as ChatBlock;
const text = (seq: number, content: string) => block(seq, { kind: "text", content });

// A link to `<turn>/answer` rings that part (TON-428). The answer is the turn's last text.
test.each([
  ["with work before it", [block(1, { kind: "thinking", content: "Hm" }), text(2, "The answer")]],
  ["of text only", [text(1, "First"), text(2, "The answer")]],
])("an answer %s is the one part named answer", (_, blocks) => {
  const html = renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={nav}><TurnView threadId="th" turn={turn} blocks={blocks} /></NavigationProvider>
    </CoreProvider>,
  );
  const parts = html.split('data-message-part="answer"');
  expect(parts).toHaveLength(2);
  expect(parts[1]!.replace(/<[^>]+>/g, " ")).toContain("The answer");
  expect(parts[1]).not.toContain("First");
});
