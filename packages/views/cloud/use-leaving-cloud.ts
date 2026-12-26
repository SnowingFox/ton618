import { useThreadCloudChanges, type Thread, type ThreadCloudChanges } from "@ton618/core";
import { leavingCloud, type LeavingCloud } from "./carried-work-model";

/** Both menus that move a thread ask here, so neither offers a move that the server refuses (TON-372). */
export function useLeavingCloud(thread: Pick<Thread, "id" | "runOn">): { leaving: LeavingCloud; changes: ThreadCloudChanges | undefined; again: () => void } {
  const onCloud = thread.runOn === "cloud";
  const query = useThreadCloudChanges(thread.id, { enabled: onCloud });
  return { leaving: leavingCloud(onCloud, query.data, query.isError), changes: query.data, again: () => void query.refetch() };
}
