import { useQuery } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { ToolCallBlock } from "../protocol/blocks";
import { queryKeys } from "./keys";

/** What a tool call printed, for a block that came with only the beginning (`outputBytes`). The rest is read once the step is open. */
export function useToolOutput(threadId: string, block: ToolCallBlock, open: boolean) {
  const api = useApi();
  const all = useQuery({
    queryKey: queryKeys.threads.output(threadId, block.id),
    queryFn: ({ signal }) => api.getToolOutput(threadId, block.turnId, block.id, signal),
    enabled: open,
    staleTime: Infinity, // It has finished: its output stays as it is.
    refetchOnWindowFocus: false,
  });
  return {
    output: all.data ?? block.output,
    loading: open && all.isFetching,
    failed: all.isError && !all.isFetching,
    retry: () => void all.refetch(),
  };
}
