import * as React from "react";
import { useGetThreadCode } from "@ton618/core";
import { toast } from "@ton618/ui";
import { CheckoutFixAction } from "./checkout-fix-button";
import type { SetupEnvironmentView } from "./setup-environment-model";
import { useThreadReadOnly } from "./thread-read-only";

/**
 * A cloud thread that was started without its project's code (TON-545): it can still get it, or the code came and files from
 * before are beside it. One line above the turn's work, or null. `threadId` is missing on earlier turns: nothing can be done there.
 */
export function ThreadCodeLine({ view, threadId }: { view: SetupEnvironmentView; threadId?: string }): React.JSX.Element | null {
  const readOnly = useThreadReadOnly();
  const text = view.earlierFiles
    ? `Files made before the code came are in ${view.earlierFiles}`
    : !view.code || !threadId
      ? null
      : view.code === "coming"
        ? `The code of ${view.repo} comes with the next message`
        : `Started without the code of ${view.repo}`;
  if (!text) return null;
  return (
    <div data-slot="thread-code" role="status" className="flex min-h-6 min-w-0 items-center gap-1.5 text-[13px] leading-[18px] text-muted-foreground-2">
      <span className="min-w-0 truncate" title={text}>{text}</span>
      {view.code === "missing" && threadId && !readOnly && (
        <>
          <span aria-hidden="true" className="text-muted-foreground-3">·</span>
          <GetCodeAction threadId={threadId} />
        </>
      )}
    </div>
  );
}

function GetCodeAction({ threadId }: { threadId: string }): React.JSX.Element {
  const get = useGetThreadCode();
  return <CheckoutFixAction label="Get the code" pending={get.isPending} onClick={() => get.mutate(threadId, { onError: (e) => toast.error(e.message) })} />;
}
