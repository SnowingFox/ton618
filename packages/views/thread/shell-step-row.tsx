import * as React from "react";
import { useToolOutput, type ToolCallBlock } from "@ton618/core";
import { NoticeAction, ShellToolView, TextShimmer, type ShellToolViewProps } from "@ton618/ui";
import { resolveShellExitCode, stringifyToolOutput } from "./transcript-model";

/** One command of the agent. A long output comes with its beginning only; opening the row reads the rest (TON-540). */
export function ShellStepRow({ block, threadId, command, cwd }: {
  block: ToolCallBlock;
  threadId?: string;
  command: string;
  cwd?: string;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const row: ShellToolViewProps = {
    command,
    cwd,
    output: block.error || stringifyToolOutput(block.output),
    status: block.status === "denied" ? "error" : block.status,
    exitCode: resolveShellExitCode(block),
    defaultExpanded: open,
    onExpandedChange: setOpen,
  };
  if (block.outputBytes === undefined || block.error || !threadId) return <ShellToolView {...row} />;
  return <ShortenedShellRow row={row} block={block} threadId={threadId} open={open} />;
}

function ShortenedShellRow({ row, block, threadId, open }: {
  row: ShellToolViewProps;
  block: ToolCallBlock;
  threadId: string;
  open: boolean;
}): React.JSX.Element {
  const { output, loading, failed, retry } = useToolOutput(threadId, block, open);
  return (
    <ShellToolView
      {...row}
      output={stringifyToolOutput(output)}
      outputNote={
        loading ? (
          <TextShimmer tone="tertiary">Loading the rest</TextShimmer>
        ) : failed ? (
          <NoticeAction onClick={retry}>The rest didn&apos;t load. Try again</NoticeAction>
        ) : undefined
      }
    />
  );
}
