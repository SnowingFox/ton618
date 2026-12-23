import type * as React from "react";
import { Ton618ApiError, useCore } from "@ton618/core";
import { Notice, NoticeAction } from "@ton618/ui";

/** The chat column of a thread the server refused, or could not send. */
export function ThreadLoadFailed({ queryKey, error }: {
  /** What to ask for again. */
  queryKey: readonly unknown[];
  error: Error;
}): React.JSX.Element {
  const { queryClient } = useCore();
  const api = error instanceof Ton618ApiError ? error : undefined;
  // A refusal is final: asking again can't help.
  const gone = api?.status === 403 || api?.status === 404;
  return (
    <div data-slot="thread-load-failed" className="flex flex-1 flex-col items-center justify-center">
      <Notice
        form="block"
        live
        tone={gone ? "neutral" : "error"}
        details={gone ? [] : [{ label: "Message", value: error.message }, ...(api && api.code !== error.message ? [{ label: "Code", value: api.code }] : [])]}
        action={gone ? undefined : <NoticeAction onClick={() => void queryClient.refetchQueries({ queryKey, exact: true })}>Try again</NoticeAction>}
      >
        {gone ? "This thread was deleted, or it isn't shared with you." : "This thread could not load."}
      </Notice>
    </div>
  );
}
