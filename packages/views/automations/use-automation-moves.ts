import { useDeleteAutomation, useDuplicateAutomation } from "@ton618/core";
import { toast } from "@ton618/ui";
import { useNavigation } from "../navigation";
import { useAfterAnswer } from "../navigation/page-at-click";

/** What the menu of an automation's page does that ends on another page: only for a person who is still on this one. */
export function useAutomationMoves(id: string): { remove: () => void; duplicate: (to: { captainId?: string; projectId?: string }) => void } {
  const nav = useNavigation();
  const afterAnswer = useAfterAnswer();
  const del = useDeleteAutomation();
  const dup = useDuplicateAutomation();
  const failed = (err: Error) => void toast.error(err.message);
  return {
    remove: () =>
      afterAnswer(del.mutateAsync(id), {
        done: (onPage) => {
          toast.success("Deleted");
          if (onPage) nav.push("/automations");
        },
        failed,
      }),
    duplicate: (to) =>
      afterAnswer(dup.mutateAsync({ id, ...to }), {
        done: (onPage, copy) => {
          if (onPage) nav.push(`/automations/${copy.id}`);
          else toast.success("Duplicated"); // the page of the copy says it otherwise
        },
        failed,
      }),
  };
}
