import * as React from "react";
import { useParams } from "react-router-dom";
import { RouteErrorBoundary } from "../shell/route-error-boundary";
import { ThreadPage } from "../thread/thread-page";

/**
 * `/captains/:threadId` and `/workstreams/:threadId` — a captain or workstream thread IS a thread,
 * rendered with the unified workspace panel defaulting open in bot mode.
 */
export function CaptainPage(): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  return (
    <div className="flex h-full min-h-0 w-full">
      <div className="relative flex min-w-0 flex-1 flex-col">
        <RouteErrorBoundary resetKey={threadId}>
          <ThreadPage isBotRoute />
        </RouteErrorBoundary>
      </div>
    </div>
  );
}
