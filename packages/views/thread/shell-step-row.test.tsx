import { expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, useToolOutput, type PlatformAdapter, type ToolCallBlock } from "@ton618/core";
import { ShellStepRow } from "./shell-step-row";

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://shell-step.test", wsBaseUrl: "ws://shell-step.test", openExternal() {}, notify() {} } as unknown as PlatformAdapter;
const block = (extra: Partial<ToolCallBlock>) =>
  ({ id: "b", turnId: "t", seq: 1, kind: "tool_call", callId: "c", toolName: "Bash", category: "shell", status: "completed", input: { command: "ls" }, startedAt: "", ...extra }) as ToolCallBlock;

const row = (b: ToolCallBlock) => <ShellStepRow block={b} threadId="th" command="ls" />;

test("a shortened output gives way to the whole one, and a closed row reads nothing (TON-540)", () => {
  const client = createDefaultQueryClient();
  const b = block({ output: "the beginning", outputBytes: 9000 });
  let output: unknown;
  function Probe({ open }: { open: boolean }) {
    output = useToolOutput("th", b, open).output;
    return row(b);
  }
  const draw = (open: boolean) =>
    renderToStaticMarkup(<CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}><Probe open={open} /></CoreProvider>);
  expect(draw(false)).toContain("ls");
  expect(output).toBe("the beginning");
  expect(client.isFetching({ queryKey: queryKeys.threads.output("th", "b") })).toBe(0);
  client.setQueryData(queryKeys.threads.output("th", "b"), "all of it");
  draw(true);
  expect(output).toBe("all of it");
  client.clear();
});

test("a row with its whole output needs no server", () => {
  expect(renderToStaticMarkup(row(block({ output: "short" })))).toContain("ls");
});
